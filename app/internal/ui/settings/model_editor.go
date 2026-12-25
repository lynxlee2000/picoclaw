package settings

import (
	"context"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func numberText(n *int) string {
	if n == nil {
		return ""
	}
	return strconv.Itoa(*n)
}

func (v *View) openModelEditor(m *protocol.ModelView) {
	v.paramsForm(m)
}

func (v *View) modelFields(c *ui.Context) {
	f, t := &v.form, c.Theme()
	m := v.model(f.id)
	if m == nil {
		return
	}
	md := m.Metadata
	section := func(key string) {
		ui.Divider(c).MarginY(t.Space(.75))
		ui.Text(c, v.t(key)).FontWeight(620).FontSize(t.Rem(.98))
	}
	if f.tab == 0 {
		if v.data.Admin {
			v.field(c, "AccountName", &f.name, "", false)
		}
		if v.data.Admin {
			if f.values["thinking_level"] != nil || f.values["temperature"] != nil || f.values["streaming"] != nil {
				section("Common")
			}
			v.modelOption(c, "thinking_level", "Thinking")
			if ptr := f.values["temperature"]; ptr != nil {
				v.field(c, "Temperature", ptr, v.t("Auto"), false)
			}
			v.modelOption(c, "streaming", "Stream")
		}
		if md.Limits.Context > 0 || md.Limits.Output > 0 || slices.Contains(m.Parameters, "max_tokens") {
			section("ModelLimits")
			row := ui.Row(c).FillWidth().Gap(t.Space(3))
			if v.compact {
				row.Column()
			}
			row.Children(func() {
				field := func(key, param string, value *string, n int) {
					box := ui.Column(c).MinWidth(0).Gap(t.Space(1))
					if v.compact {
						box.FillWidth()
					} else {
						box.Grow(1).Basis(0)
					}
					box.Children(func() {
						hint := v.t("Auto")
						if n > 0 {
							hint = strconv.Itoa(n)
						}
						if v.data.Admin && slices.Contains(m.Parameters, param) {
							placeholder := v.t("Auto")
							if param == "max_tokens" && m.EffectiveParams.MaxTokens != nil {
								placeholder = numberText(m.EffectiveParams.MaxTokens)
							}
							if param == "context_window" && m.EffectiveParams.ContextWindow != nil {
								placeholder = numberText(m.EffectiveParams.ContextWindow)
							}
							v.inputField(c, key, value, placeholder, false, n)
						} else {
							ui.Text(c, v.t(key)).TextColor(t.TextMuted)
							ui.Text(c, hint).FontWeight(600)
						}
					})
				}
				field("Context", "context_window", f.values["context_window"], md.Limits.Context)
				field("Output", "max_tokens", f.values["max_tokens"], md.Limits.Output)
			})
		}
		if v.data.Admin {
			advanced := false
			for _, field := range parameterFields[3:] {
				if field.key != "thinking_level" && field.key != "streaming" && f.values[field.key] != nil {
					advanced = true
				}
			}
			if advanced {
				ui.Divider(c)
				b := ui.ButtonBase(c.Key("advanced")).FillWidth().MinHeight(t.Space(9)).AlignItems(ui.Center).Label(v.t("Advanced"))
				b.Children(func() {
					ui.Text(c, v.t("Advanced")).Grow(1).FontWeight(600)
					glyph := "chev-r"
					if f.lazy {
						glyph = "chev-down"
					}
					icons.Draw(c, glyph, t.Space(4), t.TextMuted)
				})
				if b.Clicked() {
					f.lazy = !f.lazy
				}
				if f.lazy {
					for _, field := range parameterFields[3:] {
						if field.key == "thinking_level" || field.key == "streaming" {
							continue
						}
						if value := f.values[field.key]; value != nil {
							if len(f.rules[field.key].Choices) > 0 {
								v.modelOption(c, field.key, field.label)
							} else {
								v.field(c, field.label, value, v.t("Auto"), false)
							}
						}
					}
					if ui.Button(c, v.t("Reset")).Disabled(v.busy).Clicked() {
						for _, ptr := range f.values {
							*ptr = ""
						}
					}
				}
			}
		}
	} else {
		v.capabilityFields(c)
	}
	if m.Enabled && len(m.Eligible) == 0 && f.tab == 0 {
		problem := "Unknown"
		for _, reason := range m.Problems {
			if reason == "authentication_unavailable" {
				problem = "MissingKey"
				break
			}
			if reason == "no_adapter" {
				problem = "NoAdapter"
			}
		}
		v.warning(c, v.t(problem))
	}
	if f.tab == 0 && v.data.Admin && slices.Contains(m.Eligible, protocol.PurposeChat) {
		disabled := v.locked() || v.modelDirty(m)
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			if withIcon(c, ui.Button(c, ""), "activity", v.t("ProbeModel")).Disabled(disabled).Clicked() {
				v.confirm(v.t("ProbeModel"), v.t("Billable"), v.t("Confirm"), func() { v.probe("models/by-id/" + m.ID + "/test") })
			}
			if m.ID != v.data.Default && ui.Button(c, v.t("SetDefault")).Disabled(disabled).Clicked() {
				v.setChain(m.ID, v.data.Chain)
			}
		})
	}
	if v.notice != "" {
		v.hint(c, v.notice)
	}
}

var modeLabels = map[string]string{"text": "ModeText", "image": "ModeImage", "audio": "ModeAudio", "video": "ModeVideo", "pdf": "ModePDF"}
var effortLabels = map[string]string{"none": "EffortOff", "off": "EffortOff", "minimal": "EffortMinimal", "low": "EffortLow", "medium": "EffortMedium", "high": "EffortHigh", "xhigh": "EffortXHigh", "max": "EffortMax", "adaptive": "EffortAdaptive"}

func (v *View) modelFooter(c *ui.Context) {
	f, t := &v.form, c.Theme()
	m := v.model(f.id)
	if m == nil || !v.data.Admin {
		return
	}
	path := "models/by-id/" + m.ID
	dirty := v.modelDirty(m)
	locked := v.locked()
	ui.Divider(c)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(t.Space(2)).Children(func() {
		if withIcon(c, ui.ButtonBase(c), "trash", v.t("Delete")).TextColor(t.Danger).Disabled(locked || dirty).Clicked() {
			v.preview(path, m.Name, false)
		}
		ui.Spacer(c)
		if ui.Button(c, v.t("Cancel")).Disabled(v.writing).Clicked() {
			f.open = false
		}
		if ui.PrimaryButton(c, v.t("Save")).Disabled(locked || !dirty).Clicked() {
			v.saveModelFields(m)
		}
	})
}

func (v *View) saveModelFields(m *protocol.ModelView) {
	f := &v.form
	body := map[string]any{}
	if f.name != modelTitle(*m) {
		if strings.TrimSpace(f.name) == "" {
			v.problem = v.t("AccountName")
			return
		}
		body["name"] = strings.TrimSpace(f.name)
	}
	params := v.changedParams()
	if params == nil {
		return
	}
	if len(params) > 0 {
		body["params"] = params
	}
	if !reflect.DeepEqual(f.overrides, m.Overrides) {
		body["capability_overrides"] = f.overrides
	}
	if len(body) > 0 {
		v.save("PATCH", "models/by-id/"+m.ID, body, nil)
	}
}

func (v *View) modelDirty(m *protocol.ModelView) bool {
	f := &v.form
	for k, ptr := range f.values {
		if *ptr != f.committed[k] {
			return true
		}
	}
	return f.name != modelTitle(*m) || !reflect.DeepEqual(f.overrides, m.Overrides)
}

func (v *View) modelOption(c *ui.Context, key, label string) {
	f, t := &v.form, c.Theme()
	ptr := f.values[key]
	choices := f.rules[key].Choices
	if ptr == nil || len(choices) == 0 {
		return
	}
	ui.Text(c, v.t(label)).FontWeight(550).FontSize(t.Rem(.9))
	ui.Row(c.Key(key)).FillWidth().Wrap().Gap(t.Space(1.5)).Children(func() {
		for _, value := range append([]string{""}, choices...) {
			name := value
			if value == "" {
				name = v.t("Auto")
			} else if value == "true" {
				name = v.t("Enable")
			} else if value == "false" {
				name = v.t("EffortOff")
			} else if k := effortLabels[value]; k != "" {
				name = v.t(k)
			}
			selected := *ptr == value
			b := ui.ButtonBase(c.Key("option-" + value)).Label(name).AccessSelected(selected).Disabled(v.busy).Center().PaddingX(t.Space(2.75)).MinHeight(t.Space(8.5)).Radius(t.Space(2)).Background(v.palette.Surface2)
			if selected {
				b.Background(v.palette.Brand).TextColor(ui.Hex("#ffffff"))
			} else if b.Hovered() {
				b.Background(v.palette.Brand.Alpha(.14))
			}
			b.Children(func() { ui.Text(c, name).FontSize(t.Rem(.91)) })
			if b.Clicked() {
				*ptr = value
				v.problem = ""
			}
		}
	})
}

// Refresh the catalog independently of the name and parameter draft. Replacing
// manual capabilities is staged in the editor until the user saves.
func (v *View) refreshModel() {
	id, tag, section := v.form.id, v.data.ETag, pages[v.page].section
	v.problem, v.notice = "", ""
	v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		if err := g.ApplySettings(ctx, "POST", "models/by-id/"+id+"/discover", nil, tag); err != nil {
			return nil, err
		}
		data, err := g.Settings(ctx, section)
		return func() {
			v.acceptSnapshot(data)
			if m := v.model(id); m != nil && v.form.kind == "model" && v.form.id == id {
				v.applyModelRefresh(m)
			}
		}, err
	})
}
func (v *View) applyModelRefresh(m *protocol.ModelView) {
	old := v.form
	hasCapabilityDraft := !reflect.DeepEqual(old.overrides, old.committedOverrides)
	v.openModelEditor(m)
	f := &v.form
	f.tab, f.lazy = old.tab, old.lazy
	if old.name != old.title {
		f.name = old.name
	}
	for key, ptr := range old.values {
		if *ptr == old.committed[key] {
			continue
		}
		if f.values[key] == nil {
			continue
		}
		if choices := f.rules[key].Choices; len(choices) > 0 && *ptr != "" && !slices.Contains(choices, *ptr) {
			continue
		}
		*f.values[key] = *ptr
	}
	if hasCapabilityDraft {
		f.overrides = old.overrides
	} else {
		f.overrides = protocol.ModelOverrides{}
	}
}

func (v *View) modelInfoTitle(c *ui.Context, m *protocol.ModelView) {
	t, f := c.Theme(), &v.form
	lines := []string{v.t("Upstream") + " · " + m.UpstreamID}
	if brand, _, ok := strings.Cut(m.Metadata.CanonicalID, "/"); ok && brand != "" {
		lines = append(lines, v.t("ModelBrand")+" · "+brand)
	}
	if price := m.Metadata.Pricing; price != nil {
		if price.Input != nil {
			lines = append(lines, v.t("InputPrice")+" · $"+formatValue(price.Input))
		}
		if price.Output != nil {
			lines = append(lines, v.t("OutputPrice")+" · $"+formatValue(price.Output))
		}
	}
	info := strings.Join(lines, "\n")
	anchor := ui.ButtonBase(c.Key("model-info")).Label(f.title).Description(info).MinWidth(0).MaxWidthPercent(100).MinHeight(t.Space(8)).AlignItems(ui.Center).Gap(t.Space(1.5))
	if !f.modelInfo {
		anchor.Tooltip(info)
	}
	anchor.Children(func() {
		ui.Text(c, f.title).MinWidth(0).Shrink(1).FontWeight(620).FontSize(t.Rem(1.12)).MaxLines(2)
		icons.Draw(c, "info", t.Space(4), t.TextMuted).Shrink(0)
	})
	if anchor.Clicked() {
		f.modelInfo = !f.modelInfo
	}
	// Consume outside clicks before they can dismiss the underlying editor.
	if f.modelInfo {
		ui.Overlay(c, func() {
			if ui.ButtonBase(c.Key("info-backdrop")).Absolute().Top(0).Bottom(0).Left(0).Right(0).Background(ui.Transparent).Clicked() {
				f.modelInfo = false
			}
		})
	}
	ui.Popover(c, anchor, &f.modelInfo, func() {
		width, _ := c.Size()
		ui.Column(c).MaxWidth(min(t.Rem(23), width-t.Space(16))).Padding(t.Space(1.5), t.Space(2)).Gap(t.Space(1.5)).Children(func() {
			for _, line := range lines {
				ui.Text(c, line).FontSize(t.Rem(.9)).MaxWidthPercent(100)
			}
		})
	})
}
