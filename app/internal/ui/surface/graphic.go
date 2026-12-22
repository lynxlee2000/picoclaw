package surface

import (
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func graphic(viewBox string, shapes []any) (*ui.SVG, float32) {
	raw, ratio := a2ui.GraphicSVG(viewBox, shapes)
	if raw == nil {
		return nil, 0
	}
	svg, _ := ui.ParseSVG(raw)
	return svg, ratio
}
