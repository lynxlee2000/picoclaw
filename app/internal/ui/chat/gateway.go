package chat

import (
	"os"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// QRScanner is the native camera scanner supplied by the mobile host.
type QRScanner = host.QRScanner

func (p *Pane) stopScanner() {
	p.scannerGen++
	if p.scanner != nil {
		p.scanner.Close()
		p.scanner = nil
	}
}

// PairFromLink pairs directly from a picobot://pair?... deep link (for example
// scanned with the system camera or received via OnOpenURL).
func (p *Pane) PairFromLink(rawLink string, onPaired func()) bool {
	if _, err := protocol.DecodePairLink(rawLink); err != nil {
		return false
	}
	p.stopScanner()
	p.pairing = false
	p.pairError = ""
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	name, _ := os.Hostname()
	name = strings.TrimSuffix(strings.TrimSpace(name), ".local")
	if name == "" {
		name = locales.Brand()
	}
	p.connectWithCallback(p.store.PairWithLink(rawLink, name, platform), onPaired)
	return true
}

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
	p.connectWithCallback(result, nil)
}

func (p *Pane) connectWithCallback(result <-chan store.Result[store.SavedGateway], onPaired func()) {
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
				p.pairError = r.Err.Error()
				return
			}
			p.pairError = ""
			p.openMainChat(r.Value.ID)
			if onPaired != nil {
				onPaired()
			}
		})
	}()
}

func (p *Pane) pairDialog(c *ui.Context, l locales.Messages) {
	t := c.Theme()
	ui.Modal(c, &p.pairing, func() {
		ui.Text(c, l.ChatPair()).Bold().FontSize(t.Rem(1.1))
		if p.pairError != "" {
			ui.Text(c, p.pairError).TextColor(t.Danger).FontSize(t.Rem(.88)).FillWidth()
		}
		if p.scanner != nil {
			ui.WebView(c.Key("chat-qr-preview"), p.scanner.Preview()).FillWidth().Height(t.Space(56)).Radius(t.Space(3))
			if ui.Button(c.Key("chat-qr-stop"), l.PrefStopScan()).FillWidth().Clicked() {
				p.stopScanner()
			}
		} else if p.StartQRScanner != nil {
			if ui.PrimaryButton(c.Key("chat-qr-start"), l.PrefScanQR()).FillWidth().Clicked() {
				p.scannerGen++
				gen := p.scannerGen
				scanner, err := p.StartQRScanner(func(link string) {
					p.dispatch(func() {
						if p.ctx.Err() != nil || !p.pairing || p.scannerGen != gen {
							return
						}
						p.PairFromLink(link, nil)
					})
				})
				if err != nil {
					p.pairError = err.Error()
				} else {
					p.scanner = scanner
					p.pairError = ""
				}
			}
		}
		ui.TextInput(c, &p.address).Label(l.ChatAddress()).Placeholder(l.ChatAddress()).Keyboard(ui.KeyboardURL).AutoFocus().FillWidth()
		code := ui.TextInput(c, &p.code).Label(l.ChatCode()).Placeholder(l.ChatCode()).Password().FillWidth()
		ui.Row(c).FillWidth().Justify(ui.End).Gap(t.Space(2)).Children(func() {
			if ui.Button(c, l.ChatCancel()).Clicked() {
				p.stopScanner()
				p.pairing = false
			}
			addr := strings.TrimSpace(p.address)
			codeText := strings.TrimSpace(p.code)
			isLink := strings.HasPrefix(strings.ToLower(addr), "picobot://")
			ready := addr != "" && (isLink || codeText != "")
			if (ui.PrimaryButton(c, l.ChatPair()).Disabled(!ready).Clicked() || code.Submitted()) && ready {
				platform := runtime.GOOS
				if platform == "darwin" {
					platform = "macos"
				}
				p.stopScanner()
				if isLink {
					p.connect(p.store.PairWithLink(addr, l.Brand(), platform))
				} else {
					p.connect(p.store.PairWithCode(addr, protocol.PairingRequest{
						Code: codeText, DeviceName: l.Brand(), Platform: platform,
					}))
				}
				p.pairing = false
			}
		})
	})
	if !p.pairing {
		p.stopScanner()
		p.code = ""
	}
}
