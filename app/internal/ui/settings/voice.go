package settings

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (v *View) voice(c *ui.Context) {
	t := c.Theme()
	status := v.data.Audio
	values := status.Settings
	modes := []string{"auto", "local", "cloud"}
	labels := []string{v.t("Auto"), v.t("LocalMode"), v.t("CloudMode")}
	mode := max(0, slices.Index(modes, values.Provider))
	disabled := v.locked() || !status.CanManage
	patch := func(changes map[string]any) { v.patch(map[string]any{"voice": changes}) }
	local := func(field string, val any) { patch(map[string]any{"local": map[string]any{field: val}}) }
	v.card(c, "mic", v.t("Voice"), func() {
		v.row(c, true, v.t("Mode"), v.t([]string{"AutoHint", "LocalHint", "CloudHint"}[mode]), true, func() {
			idx := mode
			box := ui.Box(c.Key("voice-switch"))
			if v.compact {
				box.FillWidth()
			} else {
				box.Width(t.Space(69))
			}
			box.Children(func() {
				if v.segments(c, v.t("Mode"), &idx, disabled, labels...).Changed() {
					patch(map[string]any{"provider": modes[idx]})
				}
			})

		})
		if mode != 1 {
			v.row(c, false, v.t("Cloud"), v.t("CloudHelp"), true, func() {
				v.modelSelect(c, "asr", v.t("Cloud"), protocol.PurposeASR, values.CloudModel, v.t("AutoMatch"), func(id string) { patch(map[string]any{"model_name": id}) })
			})
			if mode == 2 && !status.Available {
				ui.Text(c, v.t("Unavailable")).FontSize(t.Rem(.87)).TextColor(t.Danger).MarginBottom(t.Space(4))
			}
		}
	})
	if mode == 2 {
		return
	}
	model := status.LocalModel()
	v.card(c, "monitor", v.t("Local"), func() {
		v.audioState(c, model, disabled)
		v.row(c, false, v.t("Device"), v.t("DeviceHelp"), true, func() {
			devices := []string{"auto", "cpu", "gpu"}
			options := []string{v.t("Auto"), "CPU", "GPU"}
			v.selectValue(c, v.t("Device"), options[max(0, slices.Index(devices, values.Device))], options, t.Space(38), disabled, func(i int) { local("device", devices[i]) })
		})
		v.toggle(c, false, v.t("Vad"), v.t("VadHelp"), values.VADEnabled, disabled, func(on bool) { local("vad_enabled", on) })
		v.row(c, false, v.t("Idle"), v.t("IdleHelp"), true, func() {
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2.5)).Children(func() {
				input := ui.TextInput(c.Key("idle"), &v.idle).Bind(&v.idleHandle).Width(t.Space(38)).Height(t.Space(10)).Radius(t.Space(2.5)).TextAlign(ui.End).Keyboard(ui.KeyboardNumber).Label(v.t("Idle")).Disabled(disabled)
				ui.Text(c, v.t("Seconds")).TextColor(v.palette.TextMuted)
				if input.Changed() {
					v.idleDirty = true
					v.idleDue = c.Now().Add(500 * time.Millisecond)
				}
				if v.idleDirty && !disabled {
					wait := v.idleDue.Sub(c.Now())
					if wait > 0 && !input.Submitted() && input.Focused() {
						c.After(wait)
					} else {
						v.flushIdle(!input.Focused() || input.Submitted())
					}
				}
			})
		})
	})
}

func (v *View) flushIdle(leaving bool) {
	if !v.idleDirty || v.locked() || !v.data.Audio.CanManage {
		return
	}
	last := v.data.Audio.Settings.IdleTimeoutSeconds
	n, err := strconv.Atoi(strings.TrimSpace(v.idle))
	if err != nil || n < 1 || n > 86400 {
		v.problem = v.t("IdleRange")
		if leaving {
			v.idle = fmt.Sprint(last)
			v.idleDirty = false
		}
		return
	}
	v.idleDirty = false
	v.problem = ""
	if n != last {
		v.patch(map[string]any{"voice": map[string]any{"local": map[string]any{"idle_timeout_seconds": n}}})
	}
}

func (v *View) audioState(c *ui.Context, m protocol.AudioModel, disabled bool) {
	t := c.Theme()
	name := cmp.Or(m.Name, v.data.Audio.Settings.Model, m.ID, protocol.DefaultSpeechModel)
	manage := v.data.Audio.CanManage && v.data.Admin
	stable := m.Installed && !slices.Contains([]string{"downloading", "verifying", "loading", "unloading", "failed", "unsupported"}, m.Status)
	v.row(c, true, v.t("LocalModel"), v.t("LocalHelp"), true, func() {
		group := ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2)).Wrap()
		if v.compact {
			group.FillWidth()
		} else {
			group.MaxWidthPercent(47).Justify(ui.End)
		}
		group.Children(func() {
			ui.Text(c, name).MaxWidthPercent(100).FontWeight(600).FontSize(t.Rem(.95)).TextColor(v.palette.Text)
			if !stable {
				return
			}
			state := v.t("Installed")
			if m.Loaded {
				state = v.t("Running")
				if m.Device != "" {
					state += " · " + strings.ToUpper(m.Device)
				}
			}
			v.badge(c, state)
			if manage {
				v.more(c, name, func(menu *ui.Menu) {
					if m.Loaded {
						if menu.Item(v.t("Unload")).Icon(icons.Menu("stop")).Chosen() {
							v.audioAction(m.ID, "unload")
						}
					} else if menu.Item(v.t("Load")).Icon(icons.Menu("play")).Chosen() {
						v.audioAction(m.ID, "load")
					}
					menu.Separator()
					if menu.Item(v.t("Delete")).Icon(icons.Menu("trash")).Danger().Chosen() {
						v.confirm(v.t("RemoveLocal"), name, v.t("Delete"), func() { v.audioAction(m.ID, "delete") })
					}
				})
			}
		})
	})
	if m.Status == "" || stable {
		return
	}
	hint := v.t("NotInstalled")
	size := localSize(m)
	if size != "" {
		hint += " · " + size
	}
	if !manage {
		hint = v.t("AdminDownload")
	}
	switch m.Status {
	case "downloading":
		hint = fmt.Sprintf("%s · %.1f%%", v.t("Downloading"), 100*m.Progress)
	case "verifying":
		hint = v.t("Verifying")
	case "loading", "unloading":
		hint = v.t("Wait")
	case "unsupported":
		hint = v.t("Unsupported")
	case "failed":
		hint = v.t("Failed") + " · " + m.Error
	}
	v.row(c, false, v.t("ModelState"), hint, manage, func() {
		if !manage {
			return
		}
		switch m.Status {
		case "downloading", "verifying":
			if withIcon(c, ui.Button(c, ""), "x", v.t("Cancel")).Disabled(disabled).Clicked() {
				v.audioAction(m.ID, "cancel")
			}
		case "loading", "unloading", "unsupported":
			return
		default:
			if m.Installed {
				ui.Row(c).Gap(t.Space(2)).Children(func() {
					if withIcon(c, ui.Button(c, ""), "play", v.t("Load")).Disabled(disabled).Clicked() {
						v.audioAction(m.ID, "load")
					}
					if withIcon(c, ui.Button(c, ""), "trash", v.t("Delete")).Disabled(disabled).Clicked() {
						v.confirm(v.t("RemoveLocal"), name, v.t("Delete"), func() { v.audioAction(m.ID, "delete") })
					}
				})
			} else if withIcon(c, ui.Button(c, ""), "download", v.t("Download")).Disabled(disabled).Clicked() {
				v.confirm(v.t("DownloadConfirm"), strings.TrimSpace(name+"  "+size), v.t("Download"), func() { v.audioAction(m.ID, "download") })
			}
		}
	})
	if m.Status == "downloading" {
		ui.Progress(c, m.Progress).Label(v.t("Downloading")).FillWidth().Height(t.Space(1)).MarginBottom(t.Space(4))
	}
}
func localSize(m protocol.AudioModel) string {
	if n := max(m.Size, m.TotalBytes); n > 0 {
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	}
	return ""
}
func (v *View) audioAction(id, op string) {
	v.problem = ""
	v.notice = ""
	v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		_, err := g.AudioAction(ctx, id, op)
		return func() {
			v.notice = v.t("Saved")
			v.reload()
		}, err
	})
}
func (v *View) AudioChanged(m *protocol.AudioModel) {
	if !v.active || m == nil {
		return
	}
	update := func(status *protocol.AudioStatus) {
		if id := status.LocalModel().ID; id != "" && id != m.ID {
			return
		}
		if status.Local != nil {
			status.Local = m
		} else if status.Provider == "local" {
			status.AudioModel = *m
		}
	}
	if v.page == Voice && v.loaded {
		update(&v.data.Audio)
	}
	if cached, ok := v.recent[pages[Voice].section]; ok {
		update(&cached.data.Audio)
		v.recent[pages[Voice].section] = cached
	}
}
