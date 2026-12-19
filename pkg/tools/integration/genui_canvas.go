package integrationtools

import (
	"errors"

	"github.com/sipeed/picoclaw/pkg/genui"
)

const canvasGuidance = "Offline diagrams (svg/mermaid) or custom visual/simulation sandboxes only when render_card cannot express them. " +
	"Supply id, kind, source and fallback_text. Revise in place with id + edits [{old_text,new_text}]. " +
	"No external resources. Do not mirror with send_file. Read genui-canvas for formats, libraries and events."

func NewRenderCanvasTool() *RenderTool { return &RenderTool{canvas: true} }

func canvasOp(op *genui.Op, a renderArgs) error {
	if len(a.Edits) > 0 {
		if a.Placement != "" || a.Chrome != "" || a.Libs != nil || a.MaxHeight != 0 {
			return errors.New("provide full source to change canvas options")
		}
		if a.Source != "" {
			return errors.New("choose source or edits")
		}
		for _, e := range a.Edits {
			if e.OldText == "" {
				return errors.New("missing old_text")
			}
		}
		op.Kind, op.Edits = genui.OpPatchCanvas, a.Edits
		return nil
	}
	op.Kind, op.Canvas = genui.OpUpsertCanvas, &a.CanvasDoc
	return nil
}
