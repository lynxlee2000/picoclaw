package message

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPrimitivesDisclosurePopoverAndBanner(t *testing.T) {
	disclosureOpen := false
	popoverOpen := false
	dismissed := false
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c).FillWidth().Gap(c.Theme().Space(2)).Children(func() {
			CompactionDivider(c, "Compacting…")
			NoticeRow(c, "shield-clock", c.Theme().TextMuted, "Approved")
			Disclosure(c.Key("disc"), &disclosureOpen, func(float32) {
				ui.Text(c, "Switched model")
			}, func() {
				ui.Text(c, "Primary timed out")
			})
			btn := ActionButton(c.Key("stats"), "chart-bar", "Turn usage", ActionOptions{Active: popoverOpen})
			if btn.Clicked() {
				popoverOpen = !popoverOpen
			}
			MetricPopover(c.Key("stats-pop"), btn, &popoverOpen, MetricPopoverOptions{
				Title:  "Turn usage",
				Anchor: ui.AnchorTopStart,
				Attach: ui.AnchorBottomStart,
				Items:  []MetricItem{{Label: "Model", Value: "gpt-5"}},
			})
			if !dismissed && ErrorBanner(c, "Upstream error", "Dismiss") {
				dismissed = true
			}
		})
	}, 640, 480)
	tester.Frame()

	if !tester.HasText("Compacting…") || !tester.HasText("Approved") {
		t.Fatalf("missing divider/notice text: %q", tester.Texts())
	}

	tester.Click("Switched model")
	tester.Frame()
	tester.Advance(time.Second)
	if !tester.HasText("Primary timed out") {
		t.Fatalf("disclosure did not expand: %q", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Turn usage"); !ok {
		t.Fatal("missing Turn usage button")
	}
	tester.Click("Turn usage")
	tester.Frame()
	if !tester.HasText("gpt-5") {
		t.Fatalf("metric popover did not open: %q", tester.Texts())
	}
	tester.Click("Turn usage")
	tester.Frame()
	if tester.HasText("gpt-5") {
		t.Fatal("metric popover did not close")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Dismiss"); !ok {
		t.Fatal("missing Dismiss button")
	}
	tester.Click("Dismiss")
	tester.Frame()
	if tester.HasText("Upstream error") {
		t.Fatal("error banner did not dismiss")
	}
}
