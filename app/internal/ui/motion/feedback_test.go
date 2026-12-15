package motion_test

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
)

func TestPressScaleKeepsButtonHitArea(t *testing.T) {
	clicks := 0
	tt := ui.NewTester(func(c *ui.Context) {
		btn := ui.ButtonBase(c).Size(40, 40).Center().Label("Action")
		btn.Children(func() {
			face := ui.Box(c).Size(30, 30).Background(ui.RGB(230, 0, 0))
			motion.PressScale(btn, face, 0.8)
		})
		if btn.Clicked() {
			clicks++
		}
	}, 80, 80)
	tt.Frame()
	btn, ok := tt.AccessByRole(ui.RoleButton, "Action")
	if !ok {
		t.Fatal("missing Action button")
	}
	x, y := btn.Bounds.X+1, btn.Bounds.Y+btn.Bounds.H/2
	edgeX := int(btn.Bounds.X + 6)
	rest := tt.Image().RGBAAt(edgeX, int(y))
	tt.Press(x, y)
	tt.Advance(160 * time.Millisecond)
	if got := tt.Image().RGBAAt(edgeX, int(y)); got == rest {
		t.Fatal("button face did not shrink")
	}
	if pressed, _ := tt.AccessByRole(ui.RoleButton, "Action"); pressed.Bounds != btn.Bounds {
		t.Fatal("press scaled the button's accessible bounds")
	}
	tt.Release(x, y)
	tt.Advance(160 * time.Millisecond)
	if clicks != 1 {
		t.Fatalf("clicks = %d, want 1 from a press at the edge", clicks)
	}
	if got, pending := tt.Image().RGBAAt(edgeX, int(y)), tt.FramePending(); got != rest || pending {
		t.Fatalf("released button pixel = %v, want %v; pending frame = %v", got, rest, pending)
	}
}
