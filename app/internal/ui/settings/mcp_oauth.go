package settings

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
)

func (v *View) clearMCPLogin() {
	v.stopMCPPoll()
	v.mcpLogin, v.mcpCallback = "", ""
	v.mcpFlow = client.OAuthFlow{}
	v.mcpManual = false
	v.mcpAutoOpen = false
}

func (v *View) mcpAuthorize(name, action string) {
	if action == "cancel" {
		flowID := v.mcpFlow.ID
		ref := v.gateway.Connection
		v.clearMCPLogin()
		if v.busy && !v.writing {
			v.cancelTask()
		}
		v.problem = ""
		if flowID != "" && v.store != nil && ref.Available() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			v.store.SettingsWork(ctx, ref, func(work context.Context, g *client.GatewayClient) (func(), error) {
				var flow client.OAuthFlow
				_, err := g.Request(work, "POST", "/v1/oauth/mcp/cancel", map[string]string{
					"server":  name,
					"flow_id": flowID,
				}, &flow, "")
				return nil, err
			}, func(error) { cancel() })
		}
		v.refreshUI()
		return
	}
	if v.busy || v.store == nil || !v.gateway.Connection.Available() {
		return
	}
	v.stopMCPPoll()
	body := map[string]string{"server": name}
	if action == "login" {
		body["client"] = "picobot"
	}
	if action == "poll" {
		body["flow_id"] = v.mcpFlow.ID
		body["callback"] = strings.TrimSpace(v.mcpCallback)
	}
	v.problem = ""
	v.notice = ""
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		var flow client.OAuthFlow
		_, err := g.Request(ctx, "POST", "/v1/oauth/mcp/"+action, body, &flow, "")
		if err != nil {
			if action == "poll" {
				if api, ok := errors.AsType[*client.APIError](err); ok && (api.Status == http.StatusUnauthorized || api.Status == http.StatusForbidden) {
					return nil, err
				}
				return func() {
					v.stopMCPPoll()
					v.problem = v.statusError(err)
					if isFatalMCPPollError(err) {
						v.clearMCPLogin()
					} else if v.mcpLogin == name && v.mcpFlow.ID != "" {
						v.watchMCPLogin()
					}
				}, nil
			}
			return nil, err
		}
		return func() {
			v.stopMCPPoll()
			v.mcpCallback = ""
			switch flow.Status {
			case "pending":
				if flow.ID == "" && action == "poll" {
					flow.ID = v.mcpFlow.ID
				}
				if flow.AuthURL == "" && action == "poll" {
					flow.AuthURL = v.mcpFlow.AuthURL
				}
				v.mcpLogin, v.mcpFlow = name, flow
				if action == "login" {
					v.mcpManual = false
					if flow.AuthURL != "" {
						v.mcpAutoOpen = false
						v.openMCPLogin(flow.AuthURL)
					} else {
						v.mcpAutoOpen = true
					}
				} else {
					v.mcpAutoOpen = false
				}
				v.watchMCPLogin()
			case "success":
				v.clearMCPLogin()
				v.notice = v.t("Saved")
				v.reload()
			case "error":
				v.clearMCPLogin()
				v.problem = v.t("MCPAuthFailed")
			case "cancelled":
				v.clearMCPLogin()
			default:
				v.clearMCPLogin()
				if action == "logout" {
					v.notice = v.t("Saved")
					v.reload()
				}
			}
		}, nil
	})
}

func (v *View) openMCPLogin(target string) {
	v.openExternalURL(target, true)
}

func (v *View) stopMCPPoll() {
	if v.mcpStop != nil {
		v.mcpStop()
		v.mcpStop = nil
	}
}

func isFatalMCPPollError(err error) bool {
	api, ok := errors.AsType[*client.APIError](err)
	if !ok {
		return false
	}
	switch api.Status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusGone:
		return true
	}
	return false
}

// Keep checking while the browser covers the app, even if rendering is paused.
func (v *View) watchMCPLogin() {
	v.stopMCPPoll()
	if v.store == nil || !v.gateway.Connection.Available() || v.mcpFlow.ID == "" {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	v.mcpStop = cancel
	id, name := v.mcpFlow.ID, v.mcpLogin
	ref := v.gateway.Connection
	const maxTransientFailures = 5
	var check func(failures int)
	check = func(failures int) {
		wait := time.Second
		if v.mcpFlow.AuthURL == "" {
			wait = 350 * time.Millisecond
		}
		v.store.SettingsWork(ctx, ref, func(work context.Context, g *client.GatewayClient) (func(), error) {
			select {
			case <-work.Done():
				return nil, work.Err()
			case <-time.After(wait):
			}
			var result client.OAuthFlow
			_, err := g.Request(work, "POST", "/v1/oauth/mcp/poll", map[string]string{"server": name, "flow_id": id}, &result, "")
			if err != nil {
				return nil, err
			}
			return func() {
				if ctx.Err() != nil || !v.active || v.mcpFlow.ID != id || v.gateway.Connection != ref {
					return
				}
				if result.Status == "pending" {
					if result.AuthURL != "" && v.mcpFlow.AuthURL == "" {
						v.mcpFlow.AuthURL = result.AuthURL
						if v.mcpAutoOpen {
							v.mcpAutoOpen = false
							v.openMCPLogin(result.AuthURL)
						}
						v.refreshUI()
					}
					check(0)
					return
				}
				// Converge terminal status immediately even if v.busy is true so
				// we never discard a completed flow and poll an expired flow_id.
				v.clearMCPLogin()
				switch result.Status {
				case "success":
					v.problem = ""
					v.notice = v.t("Saved")
					if v.ReturnFromOAuth != nil {
						v.ReturnFromOAuth()
					}
					if v.busy {
						if v.writing {
							v.loadAfterWrite = true
						} else {
							v.refreshAfterEdit = true
						}
					} else {
						v.reload()
					}
				case "cancelled":
					// Cancelled externally or locally; leave without error.
				default:
					v.problem = v.t("MCPAuthFailed")
				}
				v.refreshUI()
			}, nil
		}, func(err error) {
			if err == nil || ctx.Err() != nil || !v.active || v.mcpFlow.ID != id || v.gateway.Connection != ref {
				return
			}
			if !isFatalMCPPollError(err) && failures+1 < maxTransientFailures {
				check(failures + 1)
				return
			}
			v.clearMCPLogin()
			v.problem = v.t("MCPAuthFailed")
			v.refreshUI()
		})
	}
	check(0)
}

func (v *View) mcpOAuthPanel(c *ui.Context) {
	t := c.Theme()
	v.card(c, "lock", "OAuth · "+v.mcpLogin, func() {
		v.hint(c, v.t("MCPWaiting"))
		ui.Row(c).Wrap().Gap(t.Space(2)).Children(func() {
			if ui.Button(c.Key("mcp-verify"), v.t("Verify")).Disabled(v.OpenURL == nil || v.busy || v.mcpFlow.AuthURL == "").Clicked() {
				v.openMCPLogin(v.mcpFlow.AuthURL)
			}
			if ui.Button(c.Key("mcp-cancel"), v.t("Cancel")).Clicked() {
				v.mcpAuthorize(v.mcpLogin, "cancel")
			}
		})
		if ui.Button(c.Key("mcp-manual"), v.t("MCPManual")).Disabled(v.busy).Clicked() {
			v.mcpManual = !v.mcpManual
		}
		if v.mcpManual {
			v.hint(c, v.t("MCPRemote"))
			ui.Column(c.Key("mcp-callback-field")).FillWidth().Gap(t.Space(1)).Children(func() {
				ui.Text(c, v.t("MCPCallback")).FontSize(t.Rem(.9)).FontWeight(550)
				e := ui.TextInput(c.Key("MCPCallback"), &v.mcpCallback).Bind(&v.mcpCallbackHandle).
					Label(v.t("MCPCallback")).Placeholder("http://127.0.0.1:…/callback?…").
					Disabled(v.busy).Password().
					FillWidth().Height(t.Space(10)).Radius(t.Space(2.5))
				v.revealEditor(e)
			})
			if ui.PrimaryButton(c.Key("mcp-poll"), v.t("Poll")).Disabled(v.busy || strings.TrimSpace(v.mcpCallback) == "").Clicked() {
				v.mcpAuthorize(v.mcpLogin, "poll")
			}
		}
	})
}
