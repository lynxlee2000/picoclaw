package chat

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// Start runs after the store's window dispatch has been installed.
func (p *Pane) Start() {
	if p.connecting {
		return
	}
	p.Update(store.Change{})
	if p.store.LocalAvailable() {
		// Desktop attaches to the running local Gateway or starts it in-process.
		p.connect(p.store.ConnectLocal())
		return
	}
	// Mobile can only talk to an existing paired Gateway.
	p.connecting = true
	go func() {
		result := <-p.store.Restore()
		p.dispatch(func() {
			if p.ctx.Err() != nil {
				return
			}
			p.connecting = false
			id, session := p.store.ActiveSession()
			if id != "" && session.ChatID == "" && session.Key == "" {
				p.openMainChat(id)
			} else {
				p.connectFailed = result.Err != nil
			}
		})
	}()
}

func (p *Pane) openMainChat(id string) {
	p.connectFailed = p.store.OpenMainChat(id) != nil
}

func (p *Pane) connect(result <-chan store.Result[store.SavedGateway]) {
	p.connecting, p.connectFailed = true, false
	go func() {
		r := <-result
		p.dispatch(func() {
			if p.ctx.Err() != nil {
				return
			}
			p.connecting = false
			if r.Err != nil {
				p.connectFailed = true
				return
			}
			p.openMainChat(r.Value.ID)
		})
	}()
}

func (p *Pane) pairDialog(c *ui.Context, l locales.Messages) {
	t := c.Theme()
	ui.Modal(c, &p.pairing, func() {
		ui.Text(c, l.ChatPair()).Bold().FontSize(t.Rem(1.1))
		ui.TextInput(c, &p.address).Label(l.ChatAddress()).Placeholder(l.ChatAddress()).Keyboard(ui.KeyboardURL).AutoFocus().FillWidth()
		code := ui.TextInput(c, &p.code).Label(l.ChatCode()).Placeholder(l.ChatCode()).Password().FillWidth()
		ui.Row(c).FillWidth().Justify(ui.End).Gap(t.Space(2)).Children(func() {
			if ui.Button(c, l.ChatCancel()).Clicked() {
				p.pairing = false
			}
			ready := strings.TrimSpace(p.address) != "" && strings.TrimSpace(p.code) != ""
			if (ui.PrimaryButton(c, l.ChatPair()).Disabled(!ready).Clicked() || code.Submitted()) && ready {
				platform := runtime.GOOS
				if platform == "darwin" {
					platform = "macos"
				}
				p.connect(p.store.PairWithCode(strings.TrimSpace(p.address), protocol.PairingRequest{
					Code: strings.TrimSpace(p.code), DeviceName: l.Brand(), Platform: platform,
				}))
				p.pairing = false
			}
		})
	})
	if !p.pairing {
		p.code = ""
	}
}
