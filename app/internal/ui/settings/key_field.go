package settings

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
)

// The password input keeps one editor and selection across visibility changes.
// Only the open account editor holds the resolved values.
type keyViewState struct {
	visible   int // one-based; zero masks every field
	originals []string
}

func (v *View) keyField(c *ui.Context, index int, draft *string, preview string) {
	t := c.Theme()
	state := &v.form.keyView
	slot := index + 1
	shown := state.visible == slot
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Text(c, v.t("Key")).FontSize(t.Rem(.9)).FontWeight(550)
		box := ui.Row(c).FillWidth().Height(t.Space(10)).AlignItems(ui.Center).PaddingRight(t.Space(1)).Radius(t.Space(2.5)).Border(1, v.palette.LineStrong)
		box.Children(func() {
			e := ui.TextInput(c.Key("password"), draft).Label(v.t("Key")).Placeholder(preview).Disabled(v.busy).Grow(1).MinWidth(0).Height(t.Space(9.5)).Border(0, ui.Transparent).Background(ui.Transparent).FocusRing(false)
			if !shown {
				e.Password()
			}
			if e.Focused() {
				box.BorderColor(v.palette.Brand)
			}
			v.revealEditor(e)
			glyph, label := "eye", v.t("ShowKey")
			if shown {
				glyph, label = "eye-off", v.t("HideKey")
			}
			if message.ActionButton(c.Key("eye"), glyph, label, message.ActionOptions{Disabled: v.busy, Active: shown}).KeepFocus().Clicked() {
				if shown {
					state.visible = 0
				} else {
					state.visible = slot
				}
			}
		})
	})
}

func (v *View) loadAccountKeys() {
	id, tag, count := v.form.id, v.data.ETag, len(v.keyPreviews())
	if count == 0 || v.locked() {
		return
	}
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		keys := make([]string, count)
		for index := range keys {
			var result struct {
				Key string `json:"key"`
			}
			route := fmt.Sprintf("/v1/providers/%s/keys/%d/reveal", url.PathEscape(id), index)
			if _, err := g.Request(ctx, "POST", route, nil, &result, tag); err != nil {
				return nil, err
			}
			keys[index] = result.Key
		}
		return func() {
			f := &v.form
			if f.kind != "account" || !f.open || f.id != id || v.data.ETag != tag || len(v.keyPreviews()) != count {
				return
			}
			f.keyView.originals = keys
			f.secret = keys[0]
			f.override = append([]string(nil), keys[1:]...)
		}, nil
	})
}

// Unchanged slots are referenced by position, never resubmitted as literal
// secrets. This preserves file references and encrypted values.
func (v *View) keyChanges(body map[string]any) {
	f := &v.form
	old := f.keyView.originals
	values := append([]string{f.secret}, f.override...)
	var removed []int
	changed := false
	for i, value := range values {
		value = strings.TrimSpace(value)
		values[i] = value
		if i < len(old) {
			if value == old[i] {
				values[i] = ""
				continue
			}
			if value == "" {
				removed = append(removed, i)
			}
		} else if value == "" {
			continue
		}
		changed = true
	}
	if !changed {
		return
	}
	if len(v.keyPreviews()) == 0 {
		body["key_action"] = "replace"
		var keys []string
		for _, value := range values {
			if value != "" {
				keys = append(keys, value)
			}
		}
		body["api_keys"] = keys
		return
	}
	body["key_action"] = "update"
	body["api_keys"] = values
	if len(removed) > 0 {
		body["remove_slots"] = removed
	}
}
