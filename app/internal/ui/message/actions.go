package message

import (
	"runtime"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/motion"
	"github.com/sipeed/picoclaw/app/locales"
)

// ActionFocus preserves typing on desktop and Android. On iOS MyGo 0.11
// interprets a tap retaining the same caret as a request for the edit menu.
// Let ordinary buttons take focus there. Selection and completion menus
// still need the original selection while choosing an item.
func ActionFocus(button ui.Element) ui.Element {
	if runtime.GOOS != "ios" {
		button.KeepFocus()
	}
	return button
}

// ActionOptions configures an icon-only message action button.
type ActionOptions struct {
	Disabled bool
	Active   bool
	Inline   bool // Compact rows in the transcript, separate from dialog controls.
}

func ActionSize(c *ui.Context) float32 {
	t := c.Theme()
	if w, _ := c.Size(); w < t.Rem(32) {
		return t.Rem(2.4)
	}
	return t.Rem(2)
}

func InlineActionHeight(c *ui.Context) float32 {
	t := c.Theme()
	if w, _ := c.Size(); w < t.Rem(32) {
		return t.Space(7)
	}
	return t.Space(6)
}

// ActionButton renders an icon-only, keyboard-accessible message action and
// returns the button element so callers can anchor popovers to it.
func ActionButton(c *ui.Context, name, label string, o ActionOptions) ui.Element {
	t := c.Theme()
	var width, height float32
	if o.Inline {
		height = InlineActionHeight(c)
		width = height + t.Space(1)
	} else {
		width = ActionSize(c)
		height = width
	}
	b := ActionFocus(ui.ButtonBase(c).Label(label).Tooltip(label)).Disabled(o.Disabled).
		Size(width, height).Center().Radius(t.Space(2)).Cursor(ui.CursorPointer).
		Background(ui.Transparent).
		Transition(ui.ElementTransition{Colors: true, Animation: &motion.ControlEase})
	color := t.TextMuted
	if b.Hovered() || b.Pressed() || o.Active {
		b.Background(t.SurfaceHover)
		color = t.Text
	}
	if name == "check" {
		color = t.Success
	}
	b.Children(func() {
		icon := icons.Draw(c, name, t.Rem(1.08), color).ContentTransition(motion.IconSwapTransition)
		if !o.Disabled {
			motion.PressScale(b, icon, 0.86)
		}
	})
	return b
}

// Action is an icon-only, keyboard-accessible message action.
func Action(c *ui.Context, name, label string, disabled bool) bool {
	return ActionButton(c, name, label, ActionOptions{Disabled: disabled}).Clicked()
}

func InlineAction(c *ui.Context, name, label string, disabled bool) bool {
	return ActionButton(c, name, label, ActionOptions{Disabled: disabled, Inline: true}).Clicked()
}

type copyState struct {
	until  time.Time
	failed bool
}

func Copy(c *ui.Context, text, label string) {
	copyWith(c, text, label, InlineAction)
}

// SelectionActions renders a vertical menu. Keep focus on the selected text
// until the user chooses to quote it.
func SelectionActions(c *ui.Context, text string, rowHeight float32, disabled bool) bool {
	t, l := c.Theme(), locales.In(c.Locale())
	item := func(c *ui.Context, name, label string, disabled bool) bool {
		b := ui.ButtonBase(c).Label(label).KeepFocus().Disabled(disabled).
			FillWidth().Height(rowHeight).PaddingX(t.Space(2.5)).Radius(t.Space(1.5)).
			Justify(ui.Start).AlignItems(ui.Center).Gap(t.Space(2.5))
		if b.Hovered() || b.Pressed() {
			b.Background(t.SurfaceHover)
		}
		b.Children(func() {
			color := t.TextMuted
			if name == "check" {
				color = t.Success
			}
			if name == "warning" {
				color = t.Danger
				b.Tooltip(label)
			}
			icons.Draw(c, name, t.Rem(1.1), color)
			ui.Text(c, label).FontSize(t.Rem(.93)).TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1)
		})
		return b.Clicked()
	}
	copyWith(c, text, l.MessageCopySelection(), item)
	return item(c, "quote", l.MessageQuoteSelection(), disabled)
}

func copyWith(c *ui.Context, text, label string, button func(*ui.Context, string, string, bool) bool) {
	l := locales.In(c.Locale())
	box := ui.Box(c)
	state := ui.Local(box, struct{}{}, func() copyState { return copyState{} })
	now := c.Now()
	icon := "copy"
	if remaining := state.until.Sub(now); remaining > 0 {
		c.After(remaining)
		if state.failed {
			icon, label = "warning", l.MessageCopyFailed()
		} else {
			icon, label = "check", l.MessageCopied()
		}
	}
	box.Children(func() {
		if button(c, icon, label, text == "") {
			c.WriteClipboardThen(text, func(err error) {
				state.failed = err != nil
				state.until = now.Add(1600 * time.Millisecond)
			})
		}
	})
}
