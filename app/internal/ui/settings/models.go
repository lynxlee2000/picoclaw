package settings

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (v *View) locked() bool { return !v.data.Admin || v.busy || v.refreshFailed }
func (v *View) model(id string) *protocol.ModelView {
	for i := range v.data.Models {
		if v.data.Models[i].ID == id {
			return &v.data.Models[i]
		}
	}
	return nil
}

// Resolve duplicate names once per snapshot, not once per option in every picker.
func (v *View) modelLabel(m protocol.ModelView) string {
	if v.modelLabels == nil {
		type name struct{ provider, upstream string }
		counts := make(map[name]int, len(v.data.Models))
		for i := range v.data.Models {
			row := &v.data.Models[i]
			counts[name{row.ProviderName, row.UpstreamID}]++
		}
		v.modelLabels = make(map[string]string, len(v.data.Models))
		for i := range v.data.Models {
			row := &v.data.Models[i]
			label := row.ProviderName + " · " + row.UpstreamID
			if counts[name{row.ProviderName, row.UpstreamID}] > 1 {
				label += " · " + row.ID
			}
			v.modelLabels[row.ID] = label
		}
	}
	return v.modelLabels[m.ID]
}

func (v *View) modelSelect(c *ui.Context, label, purpose, current, empty string, fn func(string)) {
	opts := []string{empty}
	ids := []string{""}
	fallback := label == v.t("AddFallback")
	for i := range v.data.Models {
		m := &v.data.Models[i]
		if !slices.Contains(m.Eligible, purpose) {
			continue
		}
		if fallback && (m.ID == v.data.Default || slices.Contains(v.data.Chain, m.ID)) {
			continue
		}
		opts = append(opts, v.modelLabel(*m))
		ids = append(ids, m.ID)
	}
	i := slices.Index(ids, current)
	value := v.t("InvalidModel")
	if i >= 0 {
		value = opts[i]
	}
	v.selectValue(c, label, value, opts, c.Theme().Space(66), v.locked() || len(opts) == 1 && current == "", func(n int) {
		if n < len(ids) && ids[n] != current {
			fn(ids[n])
		}
	})
}

func (v *View) setChain(primary string, chain []string) {
	next := make([]string, 0, len(chain))
	for _, id := range chain {
		if id != primary && primary != "" {
			next = append(next, id)
		}
	}
	save := func() {
		v.save("PUT", "models/default-chain", client.DefaultChain{DefaultModel: primary, FallbackChain: next}, nil)
	}
	if primary != "" && slices.Contains(chain, primary) {
		var names []string
		for _, id := range append([]string{primary}, next...) {
			if m := v.model(id); m != nil {
				names = append(names, v.modelLabel(*m))
			}
		}
		v.confirm(v.t("ReorderChain"), strings.Join(names, " → "), v.t("Confirm"), save)
		return
	}
	save()
}
func (v *View) models(c *ui.Context) {
	t := c.Theme()
	d := &v.data
	if len(d.Models) == 0 {
		v.empty(c, "cube", v.t("EmptyModels"), func() {
			if withIcon(c, ui.PrimaryButton(c, ""), "server", v.t("GoAccounts")).Clicked() {
				v.show(Accounts)
			}
		})
		return
	}
	v.card(c, "image", v.t("Images"), func() {
		v.row(c, true, v.t("Vision"), v.t("VisionHint"), true, func() {
			v.modelSelect(c, v.t("Vision"), config.PurposeVision, d.Vision, v.t("NotSet"), func(id string) {
				v.patch(map[string]any{"agents": map[string]any{"defaults": map[string]any{"auxiliary": map[string]string{"vision": id}}}})
			})
		})
		setImage := func(id string, enabled bool) {
			v.patch(map[string]any{"tools": map[string]any{"image_generate": map[string]any{"model_name": id, "enabled": enabled}}})
		}
		v.row(c, false, v.t("Generation"), v.t("GenerationHint"), true, func() {
			v.modelSelect(c, v.t("Generation"), config.PurposeImage, d.Image, v.t("NotSet"), func(id string) {
				if id == "" && d.Generate {
					v.confirm(v.t("Clear"), v.t("ClearImage"), v.t("Clear"), func() { setImage("", false) })
					return
				}
				setImage(id, d.Generate)
			})
		})
		v.toggle(c, false, v.t("EnableImage"), v.t("EnableHint"), d.Generate, v.locked() || d.Image == "", func(enabled bool) { setImage(d.Image, enabled) })
	})
	v.card(c, "messages", v.t("Conversations"), func() {
		v.row(c, true, v.t("Default"), v.t("DefaultHint"), true, func() {
			v.modelSelect(c, v.t("Default"), config.PurposeChat, d.Default, v.t("NotSet"), func(id string) {
				if id == "" {
					v.confirm(v.t("ClearDefault"), v.t("ClearChain"), v.t("Clear"), func() { v.setChain("", nil) })
					return
				}
				v.setChain(id, d.Chain)
			})
		})
		if d.Default != "" {
			for i, id := range d.Chain {
				label := v.t("InvalidModel")
				if m := v.model(id); m != nil {
					label = v.modelLabel(*m)
				}
				v.row(c, false, fmt.Sprintf("%d. %s", i+1, label), v.t("Fallbacks"), true, func() {
					ui.Row(c).Gap(t.Space(1.5)).Children(func() {
						for j, op := range []string{"Up", "Down", "Remove"} {
							if message.Action(c.Key(op), []string{"arrow-up", "arrow-down", "x"}[j], v.t(op), v.locked() || j == 0 && i == 0 || j == 1 && i == len(d.Chain)-1) {
								chain := slices.Clone(d.Chain)
								switch j {
								case 0:
									chain[i], chain[i-1] = chain[i-1], chain[i]
								case 1:
									chain[i], chain[i+1] = chain[i+1], chain[i]
								case 2:
									chain = slices.Delete(chain, i, i+1)
								}
								v.setChain(d.Default, chain)
							}
						}
					})
				})
			}
			v.row(c, false, v.t("Fallbacks"), "", true, func() {
				v.modelSelect(c, v.t("AddFallback"), config.PurposeChat, "", v.t("AddFallback"), func(id string) {
					if id != "" {
						v.setChain(d.Default, append(slices.Clone(d.Chain), id))
					}
				})
			})
		}
		current := v.model(d.Default)
		v.row(c, false, v.t("CurrentParams"), v.paramSummary(current), true, func() {
			if withIcon(c, ui.Button(c, ""), "sliders", v.t("Params")).Disabled(v.locked() || current == nil).Clicked() {
				v.paramsForm(current)
			}
		})
		v.row(c, false, v.t("Global"), v.globalSummary(), true, func() {
			if withIcon(c, ui.Button(c, ""), "sliders", v.t("Adjust")).Disabled(v.locked()).Clicked() {
				v.paramsForm(nil)
			}
		})
	})
}

func (v *View) accounts(c *ui.Context) {
	v.filterBar(c, v.t("FilterModels"), func() {
		if !v.data.Admin {
			return
		}
		t := c.Theme()
		add := ui.PrimaryButton(c, "").Height(t.Space(10.5)).Disabled(v.busy)
		if v.compact {
			add.Label(v.t("AddAccount")).Tooltip(v.t("AddAccount")).Width(t.Space(10.5)).Padding(0).
				Children(func() { ui.Icon(c, icons.SVG("plus")).Size(t.Space(5), t.Space(5)) })
		} else {
			withIcon(c, add, "plus", v.t("AddAccount"))
		}
		if add.Clicked() {
			v.accountForm(nil)
		}
	})
	if v.flow.ID != "" {
		v.oauthPanel(c)
	}
	if len(v.data.Accounts) == 0 {
		v.empty(c, "server", v.t("EmptyAccounts"), nil)
		return
	}
}

func (v *View) providerHeader(c *ui.Context, a protocol.AccountView, open, empty bool) {
	manage := v.page == Accounts
	t := c.Theme()
	size := t.Space(11)
	if v.compact {
		size = t.Space(9)
	}
	var disclosure ui.CollapsibleParts
	head := ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2.5)).PaddingY(t.Space(4))
	if v.compact && manage && v.data.Admin {
		head.Column().AlignItems(ui.Stretch)
	}
	head.Children(func() {
		disclosure = ui.CollapsibleBase(c.Key("models"), &open)
		lead := disclosure.Trigger.Shrink(1).Grow(1).MinWidth(0).Label(a.Name).Description(a.APIBase).AlignItems(ui.Center).Gap(t.Space(3)).Radius(t.Radius)
		if v.compact && manage && v.data.Admin {
			lead.FillWidth().Grow(0)
		}
		lead.Children(func() {
			v.providerTile(c, a.APIBase, size)
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1)).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(t.Space(2)).Children(func() {
					ui.Text(c, a.Name).MaxWidthPercent(100).FontSize(t.Rem(1.06)).FontWeight(620)
					v.badge(c, fmt.Sprintf("%d / %d %s", a.EnabledCount, a.ModelCount, v.t("Enabled")))
				})
				address := a.APIBase
				if address == "" {
					address = a.Protocol
				}
				ui.Text(c, address).FillWidth().SingleLine().TruncateMiddle().Tooltip(address).FontSize(t.Rem(.86)).TextColor(t.TextMuted)
				if !a.Configured && a.AuthType != "none" {
					ui.Text(c, v.t("MissingKey")).FillWidth().TextColor(t.Danger).FontSize(t.Rem(.82))
				}
			})
			ink := t.TextMuted
			if lead.Hovered() {
				ink = t.Text
			}
			icons.Draw(c, "chev-down", t.Space(4.5), ink).Rotate(180 * disclosure.Progress())
		})
		if lead.Changed() {
			id := ""
			if open {
				id = a.ID
			}
			v.openProvider = &id
			v.filter = ""
		}
		if manage && v.data.Admin {
			v.providerActions(c, a)
		}
	})
	if empty && a.ModelCount == 0 {
		disclosure.Panel(func() {
			hint := v.t("EmptyModels")
			if !a.CanFetch && a.AuthType != "oauth" {
				hint = v.t("NoProbe")
			}
			v.line(c, false, false).Children(func() { v.hint(c, hint) })
		})
	}
}

func (v *View) providerActions(c *ui.Context, a protocol.AccountView) {
	t := c.Theme()
	id := a.ID
	addModel := func() { v.form = formState{open: true, kind: "manual", id: id, title: v.t("AddModel")} }
	ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Wrap().Justify(ui.End).Children(func() {
		var edit ui.Element
		if v.compact {
			edit = message.ActionButton(c, "sliders", v.t("EditAccount"), message.ActionOptions{Disabled: v.busy})
		} else {
			edit = withIcon(c, ui.Button(c, ""), "sliders", v.t("EditAccount")).Disabled(v.busy)
		}
		if edit.Clicked() {
			v.accountForm(&a)
		}
		if a.CanFetch {
			if withIcon(c, ui.Button(c, ""), "refresh", v.t("GetModels")).Disabled(v.busy).Clicked() {
				v.save("POST", "providers/"+id+"/refresh", nil, func() { v.openProvider = &id; v.filter = "" })
			}
		} else if a.AuthType == "oauth" && !a.Configured {
			if withIcon(c, ui.Button(c, ""), "lock", v.t("Login")).Disabled(v.busy).Clicked() {
				v.login(a)
			}
		} else if withIcon(c, ui.Button(c, ""), "plus", v.t("Manual")).Disabled(v.busy).Clicked() {
			addModel()
		}
		v.more(c, a.Name, func(menu *ui.Menu) {
			if a.CanFetch || a.AuthType == "oauth" && !a.Configured {
				if menu.Item(v.t("Manual")).Icon(icons.Menu("plus")).Chosen() {
					addModel()
				}
			}
			if a.CanFetch && menu.Item(v.t("Probe")).Icon(icons.Menu("activity")).Chosen() {
				v.probe("providers/" + id + "/test")
			}
			if a.AuthType == "oauth" {
				if a.Configured {
					if menu.Item(v.t("Logout")).Icon(icons.Menu("lock")).Chosen() {
						v.confirm(v.t("Logout"), v.t("ClearKeysConfirm"), v.t("Logout"), func() { v.save("POST", "oauth/logout", map[string]string{"provider_id": id}, nil) })
					}
				} else if a.CanFetch && menu.Item(v.t("Login")).Icon(icons.Menu("lock")).Chosen() {
					v.login(a)
				}
			}
			menu.Separator()
			if menu.Item(v.t("Delete")).Icon(icons.Menu("trash")).Danger().Chosen() {
				v.preview("providers/"+id, a.Name, true)
			}
		})
	})
}

func (v *View) globalSummary() string {
	var parts []string
	for i, value := range paramValues(v.data.Global)[:3] {
		if value != "" {
			parts = append(parts, v.t(parameterFields[i].label)+" "+value)
		}
	}
	if len(parts) == 0 {
		return v.t("Inherited")
	}
	return strings.Join(parts, " · ")
}

func (v *View) paramSummary(m *protocol.ModelView) string {
	if m == nil {
		return v.t("PickCurrent")
	}
	count := 0
	for _, value := range paramValues(m.Params) {
		if value != "" {
			count++
		}
	}
	if count == 0 {
		return v.t("Inherit")
	}
	return locales.In(v.locale).PrefParamCount(fmt.Sprint(count))
}

func (v *View) modelRow(c *ui.Context, m protocol.ModelView) {
	t := c.Theme()
	title := m.Name
	if title == "" {
		title = m.UpstreamID
	}
	meta := []string{}
	if title != m.UpstreamID {
		meta = append(meta, m.UpstreamID)
	}
	if m.Missing {
		meta = append(meta, v.t("Missing"))
	}
	if m.Enabled && len(m.Eligible) == 0 {
		meta = append(meta, v.t("Unknown"))
	}
	for _, use := range m.Eligible {
		if name := v.purpose(use); name != "" {
			meta = append(meta, name)
		}
	}
	meta = append(meta, v.paramSummary(&m))
	open := v.openModel == m.ID
	var disclosure ui.CollapsibleParts
	v.line(c, false, false).Gap(t.Space(2.5)).PaddingY(t.Space(3.5)).Children(func() {
		disclosure = ui.CollapsibleBase(c.Key("info"), &open)
		lead := disclosure.Trigger.Grow(1).Shrink(1).MinWidth(0).AlignItems(ui.Center).Gap(t.Space(2)).
			Radius(t.Radius).Label(v.t("Manage") + " " + title)
		lead.Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1)).Children(func() {
				ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
					ui.Text(c, title).MaxWidthPercent(100).FontWeight(550).FontSize(t.Rem(.95))
					if v.data.Default == m.ID {
						v.badge(c, v.t("Default")).TextColor(v.palette.Brand).Background(v.palette.Brand.Alpha(.1))
					}
				})
				v.hint(c, strings.Join(meta, " · "))
			})
			icons.Draw(c, "chev-r", t.Space(4), t.TextMuted).Rotate(90 * disclosure.Progress())
		})
		if lead.Changed() {
			if open {
				v.openModel = m.ID
			} else {
				v.openModel = ""
			}
		}
		if v.data.Admin {
			if !v.compact && slices.Contains(m.Eligible, config.PurposeChat) && m.ID != v.data.Default {
				if ui.Button(c, v.t("SetDefault")).FontSize(t.Rem(.9)).Disabled(v.busy).Clicked() {
					v.setChain(m.ID, v.data.Chain)
				}
			}
			if v.compact {
				if message.Action(c, "sliders", v.t("Params"), v.busy) {
					v.paramsForm(&m)
				}
			} else if withIcon(c, ui.Button(c, ""), "sliders", v.t("Params")).Disabled(v.busy).Clicked() {
				v.paramsForm(&m)
			}
		}
		enabled := m.Enabled
		if ui.Switch(c, &enabled).Label(v.t("Enable") + " " + title).Disabled(v.locked()).Changed() {
			v.save("PATCH", "models/by-id/"+m.ID, map[string]bool{"enabled": enabled}, func() {
				if enabled && v.data.Default == "" && m.Evidence()[config.PurposeChat] {
					v.offer = m.ID
				}
			})
		}
	})
	disclosure.Panel(func() { v.modelDetails(c, m) })
}

func (v *View) modelDetails(c *ui.Context, m protocol.ModelView) {
	t := c.Theme()
	v.hint(c, v.t("Purposes"))
	for _, use := range config.ModelPurposes() {
		state := v.t("Unknown")
		if supported, ok := m.Evidence()[use]; ok {
			if supported {
				state = v.t("Supported")
			} else {
				state = v.t("Rejected")
			}
		}
		if m.Problems[use] == "no_adapter" {
			state = v.t("NoAdapter")
		}
		if m.Problems[use] == "authentication_unavailable" {
			state = v.t("MissingKey")
		}
		if d, ok := m.Declarations[use]; ok {
			state += " · " + d.Document
		}
		v.hint(c, v.purpose(use)+" · "+state)
	}
	if !v.data.Admin {
		return
	}
	ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).MarginY(t.Space(3)).Children(func() {
		path := "models/by-id/" + m.ID
		if withIcon(c, ui.Button(c, ""), "book", v.t("Declare")).Disabled(v.locked()).Clicked() {
			v.declarationForm(m)
		}
		if slices.Contains(m.Eligible, config.PurposeChat) {
			if v.compact && m.ID != v.data.Default && ui.Button(c, v.t("SetDefault")).Disabled(v.locked()).Clicked() {
				v.setChain(m.ID, v.data.Chain)
			}
			if withIcon(c, ui.Button(c, ""), "activity", v.t("ProbeModel")).Disabled(v.locked()).Clicked() {
				v.confirm(v.t("ProbeModel"), v.t("Billable"), v.t("Confirm"), func() { v.probe(path + "/test") })
			}
		}
		if withIcon(c, ui.Button(c, ""), "trash", v.t("Delete")).Disabled(v.locked()).TextColor(t.Danger).Clicked() {
			v.preview(path, m.Name, false)
		}
	})
}

func (v *View) purpose(use string) string {
	return v.t(map[string]string{"chat": "Conversations", "vision": "Vision", "image_generation": "Generation", "transcription": "Transcription", "tts": "TTS", "video": "Video"}[use])
}
func (v *View) probe(route string) {
	v.problem = ""
	v.notice = ""
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		var result protocol.ModelTestResult
		_, err := g.Request(ctx, "POST", "/v1/"+route, nil, &result, "")
		return func() {
			if result.Success {
				v.notice = v.t("ProbePassed")
			} else {
				v.problem = v.t("Failed")
			}
		}, err
	})
}
func (v *View) preview(route, name string, provider bool) {
	v.problem = ""
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		var impact protocol.ModelImpact
		tag, err := g.Request(ctx, "GET", "/v1/"+route+"/impact", nil, &impact, "")
		return func() {
			if tag != v.data.ETag {
				v.problem = v.t("Conflict")
				v.reload()
				return
			}
			if len(impact.References) > 0 {
				v.showBindings(impact.References)
				return
			}
			title := v.t("RemoveModel")
			if provider {
				title = v.t("RemoveAccount")
			}
			v.confirm(title, fmt.Sprintf("%s · %s %d", name, v.t("Impact"), impact.Count), v.t("Delete"), func() { v.save("DELETE", route+"?preview_id="+url.QueryEscape(impact.PreviewID), nil, nil) })
		}, err
	})
}

func (v *View) showBindings(refs []config.ModelReference) {
	v.problem = ""
	v.form = formState{open: true, kind: "impact", title: v.t("InUse"), refs: slices.Clone(refs)}
}

func (v *View) bindingList(c *ui.Context, refs []config.ModelReference) {
	for i, ref := range refs {
		name := v.purpose(ref.Purpose)
		if m := v.model(ref.ModelID); m != nil {
			name += " · " + v.modelLabel(*m)
		}
		v.row(c.Key(ref.Path), i == 0, name, ref.Path, true, func() {
			if strings.HasPrefix(ref.Path, "sessions[") {
				v.hint(c, v.t("SessionInUse"))
				return
			}
			if ui.Button(c, v.t("Release")).Disabled(v.locked()).Clicked() {
				hint := "ReleaseHint"
				switch ref.Path {
				case "agents.defaults.model_name":
					hint = "ClearChain"
				case "agents.defaults.auxiliary.vision":
					hint = "ReleaseVision"
				case "voice.model_name", "voice.tts_model_name":
					hint = "ReleaseVoice"
				case "tools.load_video.model_name", "tools.image_generate.model_name", "agents.defaults.routing.light_model":
					hint = "ReleaseLink"
				}
				v.form.open = false
				v.confirm(v.t("Release"), name+"\n"+ref.Path+"\n"+v.t(hint), v.t("Release"), func() {
					v.save("POST", "models/by-id/"+url.PathEscape(ref.ModelID)+"/release", ref, nil)
				})
			}
		})
	}
}
