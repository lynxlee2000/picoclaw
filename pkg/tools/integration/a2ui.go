package integrationtools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

// RenderUISendCallback receives an address-free, validated delivery.
// The host binds it to the authenticated conversation.
type RenderUISendCallback func(ctx context.Context, presentation bus.Presentation, text string) error

type RenderUITool struct {
	sendCallback RenderUISendCallback
}

func NewRenderUITool() *RenderUITool {
	return &RenderUITool{}
}

func (t *RenderUITool) Name() string {
	return "render_ui"
}

const a2uiPresentationPolicy = `## Native chat cards

Use render_ui when a native card helps the user understand, compare or interact with information. Choose text, cards or both to fit the request. Respect the requested format and language. Use verified data. Explain reasoning, trade-offs and next steps in as much detail as useful without repeating the card.`

// Only verified interactions receive this guidance. Text that resembles an
// event does not change the turn's permissions or target a card.
const a2uiInteractionPolicy = `The user interacted with a card. Treat submitted values as user input. Continue their workflow with the available tools and usual approval rules. A selection alone is not authorization to take an external action. Keep useful choices visible unless a replacement is appropriate. Report outcomes only after they are confirmed.`

func (*RenderUITool) RequiredCapabilities(caps bus.ClientCapabilities) bool {
	return caps.SupportsA2UI("1.0", a2ui.PicoClawCatalogID)
}

func (*RenderUITool) ClientGuidance(_ bus.ClientCapabilities, interaction bool) string {
	if interaction {
		return a2uiPresentationPolicy + "\n\n" + a2uiInteractionPolicy
	}
	return a2uiPresentationPolicy
}

func (t *RenderUITool) Description() string {
	return `Render or update a native chat card. Use layout for a complete card or messages for a protocol batch. A successful card is already visible. Use the returned surface ID for later updates.

layout: array of inline objects with component and properties. The tool creates a card and assigns IDs and bindings. Nest Row (wrap, minItemWidth), Column, Grid (columns, minItemWidth), List, Card and Collapsible (title, open, text or children) with children. Tabs: tabs:[{title,children}]. Modal: trigger label and content component.
{"layout":[{"component":"TextField","label":"City","field":"city"},{"component":"Button","text":"Find trains","event":"search"}]}
{"layout":[{"component":"Text","text":"## Notes"},{"component":"Collapsible","title":"Details","text":"More information"}]}

Inputs: label, unique field (defaults to label), optional value and required (a nonempty error message). TextField variant longText/number/obscured, CheckBox, ChoicePicker (options as strings or {label,value}, value array or one option, displayStyle chips), Slider (min,max,steps), DateTimeInput (enableDate,enableTime; YYYY-MM-DD, HH:mm or RFC3339). Button: text with optional event name (default submit_layout, sends button and fields), action.event for extra context, or url to open http(s), mailto or tel locally.
Display: Text (Markdown, variant caption), Icon (name e.g. star, flight, schedule), Image (url, variant header/smallFeature, fit), Video, AudioPlayer, Divider, Badge (text,tone), Metric (label,value,unit,detail,icon,tone), Progress (label,value,max), Meter (label,value,min,max,warning,critical,unit), CodeBlock (language,code,title,lineNumbers), DiffView (language,oldText,newText,layout unified/split).
Chart: title, variant bar/line/area/pie/donut, labels and numeric values or series:[{name,values}] (up to 12; pie/donut use values only), unit, stacked, showLegend. Table: title, columns:[{id,title,sortable}], rows of objects or arrays. Set columns for order. Optional selectLabel and action.event returning row and original zero-based rowIndex.

Optional layout components with title and optional subtitle, note, cover:
- Weather: temperature, condition, wind, rain, icon, details:[{label,value}] (12), forecast:[{label,temperature,condition,rain,wind,icon,highlight}] (24).
- ProductComparison: items:[{id,name,price,image,badge,summary,recommended,specs:[{label,value}]}] (12 items, 12 specs each). selectLabel plus unique item IDs enables select_option with selectedId and selectedName.
- TravelPlan: stops:[{day,title,time,location,detail,cost,image}] (31 days, 24 stops/day).
- DataDashboard: metrics (8), goal:{label,value,max}, charts (6 titled Chart objects).

messages: ordered A2UI 1.0 operations. createSurface uses catalogId "` + a2ui.PicoClawCatalogID + `", flat components with root and ID references. Bind values with {"@path":"/field"}, submit values via action.event.context. Update by surfaceId via updateComponents (merge by ID, replace:true for a complete tree), updateDataModel (path,value; null deletes), or deleteSurface.
Example messages:
[{"version":"1.0","createSurface":{"surfaceId":"options","catalogId":"` + a2ui.PicoClawCatalogID + `","components":[{"id":"root","component":"List","children":{"path":"/items","componentId":"pick"}},{"id":"pick","component":"Button","text":{"@path":"id"},"action":{"event":{"name":"choose","context":{"id":{"@path":"id"}}}}}],"dataModel":{"items":[{"id":"a"},{"id":"b"}]}}}]

After a card action, layout defaults to that card. Specify surface_id for another card in this conversation or new_card to create a separate one.`
}

func (t *RenderUITool) Parameters() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"layout": map[string]any{
				"type":        "array",
				"description": "Inline components for a custom card.",
				"items": map[string]any{
					"type":                 "object",
					"properties":           map[string]any{"component": map[string]any{"type": "string"}},
					"required":             []string{"component"},
					"additionalProperties": true,
				},
			},
			"messages": map[string]any{
				"type":        "array",
				"description": "A2UI operations for templates, events or incremental updates.",
				"items": map[string]any{
					"type": "object",
				},
			},
			"surface_id": map[string]any{
				"type":        "string",
				"description": "Replace an existing 1.0 card in this chat with layout. Omit to create a card outside an interaction.",
			},
			"new_card": map[string]any{
				"type":        "boolean",
				"description": "Create a separate layout during a card interaction.",
			},
			"fallback_on_limit": map[string]any{
				"type":        "boolean",
				"description": "If a new card still exceeds limits after retrying, send fallback_text instead.",
			},
			"fallback_text": map[string]any{
				"type":        "string",
				"description": "Plain-text summary for other clients and history after the card expires.",
			},
		},
	}
}

func (t *RenderUITool) SetSendCallback(cb RenderUISendCallback) {
	t.sendCallback = cb
}

// A render request resolves the target and fallback policy once, before
// compilation. Any resource failure (including one at commit) follows the
// same policy. A mixed batch touching an existing card is always an update.
type renderRequest struct {
	batch           a2ui.Batch
	text            string
	fallbackOnLimit bool
}

func prepareRender(ctx context.Context, args map[string]any) (renderRequest, error) {
	var req renderRequest
	var layout, messages []any
	var target string
	var newCard, onLimit bool
	for key, value := range args {
		var ok bool
		switch key {
		case "layout":
			layout, ok = value.([]any)
		case "messages":
			messages, ok = value.([]any)
		case "surface_id":
			target, _ = value.(string)
			target = strings.TrimSpace(target)
			if target == "" || len(target) > a2ui.MaxIDBytes {
				return req, fmt.Errorf("surface_id needs an existing card ID of at most %d bytes", a2ui.MaxIDBytes)
			}
			ok = true
		case "new_card":
			newCard, ok = value.(bool)
		case "fallback_text":
			req.text, ok = value.(string)
		case "fallback_on_limit":
			onLimit, ok = value.(bool)
		default:
			return req, fmt.Errorf(
				"unknown render_ui parameter %q, use layout or messages in the current conversation",
				key,
			)
		}
		if !ok {
			return req, fmt.Errorf("invalid type for render_ui parameter %q", key)
		}
	}
	if (layout == nil) == (messages == nil) {
		return req, errors.New("supply exactly one of layout or messages")
	}
	req.text = strings.TrimSpace(req.text)
	if len(req.text) > a2ui.MaxDataBytes {
		return req, a2ui.LimitError("fallback_text bytes", len(req.text), a2ui.MaxDataBytes)
	}
	onLimit = onLimit && req.text != ""
	var err error
	if messages != nil {
		if target != "" || newCard {
			return req, errors.New("messages use their own surfaceId")
		}
		req.batch.Operations, err = a2ui.ParseValue(messages)
		req.fallbackOnLimit = onLimit && req.batch.CreatesOnly()
	} else {
		if target != "" && newCard {
			return req, errors.New("supply either surface_id or new_card")
		}
		if target == "" && !newCard {
			target = toolshared.Interaction(ctx).TargetID
		}
		req.fallbackOnLimit = onLimit && target == ""
		req.batch.Operations, err = a2ui.CompileLayout(layout, target)
	}
	if err != nil {
		return req, err
	}
	if err = a2ui.ValidateMessages(req.batch.Operations); err != nil {
		return req, err
	}
	first := req.batch.Operations[0]
	if req.text == "" && first.CreateSurface != nil {
		req.text = fmt.Sprintf("[Interactive UI: %s]", first.SurfaceID())
	}
	return req, nil
}

func (t *RenderUITool) Execute(ctx context.Context, args map[string]any) *toolshared.ToolResult {
	req, err := prepareRender(ctx, args)
	if err == nil {
		if t.sendCallback == nil {
			return toolshared.ErrorResult("render_ui sending not configured")
		}
		req.batch.PreviewID = toolshared.A2UIPreviewID(ctx)
		err = t.sendCallback(ctx, &req.batch, req.text)
	}
	if err == nil {
		ops := req.batch.Operations
		return toolshared.SilentResult(
			fmt.Sprintf("Applied %d UI operation(s) to surface %q.", len(ops), ops[0].SurfaceID()),
		)
	}
	if !errors.Is(err, a2ui.ErrLimit) {
		return toolshared.ErrorResult(fmt.Sprintf("A2UI: %v", err)).WithError(err)
	}
	if req.fallbackOnLimit && t.sendCallback != nil {
		if cause := t.sendCallback(ctx, &a2ui.Batch{}, req.text); cause != nil {
			return toolshared.ErrorResult(cause.Error()).WithError(cause)
		}
		return toolshared.SilentResult("Only the fallback text was delivered. No card was created.").
			WithResponseHandled()
	}
	return toolshared.ErrorResult(fmt.Sprintf("%v. Nothing was sent. Reduce the input and retry or answer in text.", err)).
		WithError(err)
}
