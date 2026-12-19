package integrationtools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/genui/audit"
	"github.com/sipeed/picoclaw/pkg/genui/prompt"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

type RenderTool struct {
	canvas bool
	send   func(context.Context, bus.Presentation, string) error
}

func NewRenderCardTool() *RenderTool { return &RenderTool{} }

func (t *RenderTool) SetSendCallback(f func(context.Context, bus.Presentation, string) error) {
	t.send = f
}

func (t *RenderTool) Name() string {
	if t.canvas {
		return "render_canvas"
	}
	return "render_card"
}

func (t *RenderTool) RequiredCapabilities(c bus.ClientCapabilities) bool {
	return c.GenUI != nil && (t.canvas && len(c.GenUI.Canvas) > 0 || !t.canvas && c.GenUI.Card)
}

func (t *RenderTool) ClientGuidance(c bus.ClientCapabilities, interaction bool) string {
	return prompt.Guidance(c, t.canvas, interaction)
}

func (t *RenderTool) Description() string {
	if t.canvas {
		return canvasGuidance
	}
	return genui.RenderCardDescription()
}

func (t *RenderTool) Parameters() map[string]any {
	p := map[string]any{}
	required := []string{"fallback_text"}
	fields := "id title fallback_text"
	if t.canvas {
		fields += " kind source summary aspectHint"
		required = append(required, "id")
		p["placement"] = map[string]any{"type": "string", "enum": []string{"auto", "inline", "stage"}}
		p["chrome"] = map[string]any{"type": "string", "enum": []string{"compact", "frameless", "toolbar"}}
		p["libs"] = map[string]any{"type": "array", "uniqueItems": true, "items": map[string]any{"type": "string"}}
		p["maxHeight"] = map[string]any{"type": "integer", "minimum": 160, "maximum": 680}
		p["interactive"] = map[string]any{"type": "boolean"}
		p["edits"] = map[string]any{"type": "array", "minItems": 1, "maxItems": 128, "items": map[string]any{"type": "object", "properties": map[string]any{
			"old_text": map[string]any{"type": "string", "minLength": 1},
			"new_text": map[string]any{"type": "string"},
		}, "required": []string{"old_text", "new_text"}, "additionalProperties": false}}
	} else {
		fields += " mode"
		p["card"] = map[string]any{"type": "object", "required": []string{"root"}, "properties": map[string]any{
			"root": map[string]any{"type": "object"}, "data": map[string]any{"type": "object"}, "surface": map[string]any{"type": "string"}, "accent": map[string]any{"type": "string"}, "stage": map[string]any{"type": "boolean"}, "compact": map[string]any{"type": "boolean"},
		}}
		p["patches"] = map[string]any{"type": "array", "minItems": 1, "maxItems": genui.MaxCardNodes, "items": map[string]any{"type": "object"}}
	}
	for _, k := range strings.Fields(fields) {
		p[k] = map[string]any{"type": "string"}
	}
	if t.canvas {
		p["kind"] = map[string]any{"type": "string", "enum": []string{"html", "svg", "mermaid"}}
	} else {
		p["mode"] = map[string]any{"type": "string", "enum": []string{"replace", "patch"}}
	}
	return map[string]any{"type": "object", "properties": p, "required": required, "additionalProperties": false}
}

type renderArgs struct {
	ID       string
	Title    string
	Mode     string
	Card     *genui.CardDoc
	Patches  []genui.Patch
	Fallback string `json:"fallback_text"`
	genui.CanvasDoc
	Edits []genui.Edit
}

func (t *RenderTool) Execute(ctx context.Context, args map[string]any) *toolshared.ToolResult {
	fields := t.Parameters()["properties"].(map[string]any)
	for k := range args {
		if _, ok := fields[k]; !ok {
			return toolshared.ErrorResult("Unexpected argument: " + k)
		}
	}
	var a renderArgs
	raw, e := json.Marshal(args)
	if e != nil || len(raw) > genui.MaxBatchBytes {
		return toolshared.ErrorResult("Invalid GenUI arguments")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&a); e != nil {
		return toolshared.ErrorResult(e.Error())
	}
	if t.send == nil || strings.TrimSpace(a.Fallback) == "" {
		return toolshared.ErrorResult("Missing sender or fallback_text")
	}
	if a.ID == "" && !t.canvas {
		if event := toolshared.Interaction(ctx); event.Kind == string(genui.KindCard) {
			a.ID = event.TargetID
		}
		if a.ID == "" && a.Mode != "patch" {
			a.ID = rand.Text()
		}
	}
	op := genui.Op{ID: a.ID, Title: a.Title}
	switch {
	case strings.TrimSpace(a.ID) == "":
		return toolshared.ErrorResult("Missing id")
	case t.canvas:
		e = canvasOp(&op, a)
	case a.Mode == "patch" && len(a.Patches) > 0 && a.Card == nil:
		op.Kind, op.Patches = genui.OpPatchCard, a.Patches
	case (a.Mode == "" || a.Mode == "replace") && a.Card != nil && len(a.Patches) == 0:
		op.Kind, op.Card = genui.OpUpsertCard, a.Card
	default:
		return toolshared.ErrorResult("Provide card or mode patch with patches")
	}
	if e == nil {
		e = op.Validate()
	}
	if e != nil {
		return toolshared.ErrorResult(e.Error()).WithError(e)
	}
	batch := &genui.Batch{Operations: []genui.Op{op}, PreviewID: toolshared.GenUIPreviewID(ctx)}
	libs := toolshared.GenUILibraries(ctx)
	var warnings string
	// Only the journal writer has the base document for a patch. Validate
	// the resulting revision there, without changing replay semantics.
	var feedback chan string
	if op.Kind == genui.OpPatchCard || op.Kind == genui.OpPatchCanvas {
		feedback = make(chan string, 1)
		batch.CheckUpdate = func(item genui.Item) error {
			msg, err := auditRender(item, libs)
			select {
			case feedback <- msg:
			default:
			}
			return err
		}
	} else {
		warnings, e = auditRender(genui.Item{Title: a.Title, Fallback: a.Fallback, Card: op.Card, Canvas: op.Canvas}, libs)
		if e != nil {
			return toolshared.ErrorResult(e.Error()).WithError(e)
		}
	}
	if e = t.send(ctx, batch, a.Fallback); e != nil {
		return toolshared.ErrorResult(e.Error()).WithError(e)
	}
	select {
	case warnings = <-feedback:
	default:
	}
	return toolshared.SilentResult(fmt.Sprintf("Published %s id=%q.%s", op.Kind, op.ID, warnings))
}

func auditRender(item genui.Item, libs []string) (string, error) {
	findings := audit.AuditFallback(item.Title, item.Fallback)
	findings = append(findings, audit.AuditCard(item.Card)...)
	findings = append(findings, audit.AuditCanvas(item.Canvas, libs)...)
	var warnings strings.Builder
	for _, f := range findings {
		msg := f.Error()
		if f.Severity == audit.SeverityError {
			return "", f
		}
		warnings.WriteString("\n" + msg)
	}
	return warnings.String(), nil
}
