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
	g := "Use render_card for forms, comparisons, timelines and live calculations. Lead with a title and one visual focus, then structured details and actions. Layer tinted or outlined Stacks, Overlay, Timeline, Callout and Metric with sparkline. Use local bindings and set/toggle for immediate feedback. Use verified data and give a useful text fallback."
	if t.canvas {
		g = canvasGuidance
		if c.GenUI != nil {
			g += " Supported kinds: " + strings.Join(c.GenUI.Canvas, ", ")
		}
	}
	if interaction {
		g += " Treat submitted values as user input. Follow normal approval rules. A selection alone does not authorize external actions."
	}
	return g
}

func (t *RenderTool) Description() string {
	if t.canvas {
		return canvasGuidance
	}
	return `Render a native card. Reuse id to replace or use mode patch with patches [{path:"/qty",value:2}] or [{nodeId,node}]. Card has surface (default/tinted/hero/outlined/plain), accent (brand/blue/emerald/amber/rose/violet/slate), compact, stage, data and root. Each node has type, props, optional children, id, visible, each, filter, checks and action. Stack dir col/row, Grid cols 1..6 and optional minWidth in rem, Overlay, ScrollRow, Tabs, Collapsible, Modal, Divider, Text, Metric, Badge, Callout, Timeline, Image, Graphic, Progress, Meter, Chart, Table, Code, Diff, Media, Button, TextField, Choice, Switch, CheckBox, Slider, Stepper, DateTime. Bind inputs via props.path. Use {{ /qty * /price }}, {"$":"count(/items)"}, {"@":"/qty"} or @item and @index in each. Actions: set, toggle, inc, reset, batch, submit, openUrl, openStage. Example {"data":{"qty":1},"root":{"type":"Stack","children":[{"type":"Stepper","props":{"path":"/qty"}},{"type":"Button","props":{"text":"Reserve"},"action":{"type":"submit","event":"reserve","payload":{"qty":{"@":"/qty"}}}}]}}.`
}

func (t *RenderTool) Parameters() map[string]any {
	p := map[string]any{}
	required := []string{"fallback_text"}
	fields := "id title fallback_text"
	if t.canvas {
		fields += " kind source summary aspectHint"
		required = append(required, "id")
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
	if e == nil {
		e = t.send(ctx, &genui.Batch{Operations: []genui.Op{op}, PreviewID: toolshared.GenUIPreviewID(ctx)}, a.Fallback)
	}
	if e != nil {
		return toolshared.ErrorResult(e.Error()).WithError(e)
	}
	return toolshared.SilentResult(fmt.Sprintf("Published %s id=%q.", op.Kind, op.ID))
}
