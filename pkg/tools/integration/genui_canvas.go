package integrationtools

import (
	"errors"

	"github.com/sipeed/picoclaw/pkg/genui"
)

const canvasGuidance = `Use render_canvas for offline interactive web apps, simulations, visual prototypes, infographics and diagrams. Supply stable id, title, kind (html, svg or mermaid), summary and complete source, or revise by id with edits [{old_text,new_text}] matching exactly once each. Use var(--bg), var(--surface), var(--text), var(--accent) for light and dark themes (or intentional full-bleed themed palettes with theme switcher). Use optional placement auto/inline/stage, chrome compact/frameless/toolbar and maxHeight 160..680 on full documents. Declare supported offline libs for /_pico/lib/ assets. No external images, fonts, CDN or network. Design for both inline chat width and full screen with legible typography and crisp interactive feedback. For meaningful submissions set interactive and call window.picoclaw.sendAction(...).`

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
