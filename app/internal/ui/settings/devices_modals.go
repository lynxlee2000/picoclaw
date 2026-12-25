package settings

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (v *View) renderDeviceModals(c *ui.Context) {
	if v.dev.qrOpen {
		v.renderPairQRModal(c)
	}
	if v.dev.pairOpen {
		v.renderPairRemoteModal(c)
	}
	if v.dev.routeOpen {
		v.renderAddRouteModal(c)
	}
}

func (v *View) renderPairQRModal(c *ui.Context) {
	t, p := c.Theme(), v.palette
	width, _ := c.Size()
	_, right, _, left := c.SafeArea()
	panelW := min(t.Rem(28), max(0, width-left-right-t.Space(6)))
	qrSize := min(t.Space(52), max(t.Space(36), panelW-t.Space(14)))

	v.modalShell(c, modalShellOptions{
		key:           "pair-qr-modal",
		open:          &v.dev.qrOpen,
		maxWidthRem:   28,
		scrollKey:     "pair-qr-scroll",
		scrollReserve: t.Space(38),
		blockDismiss:  v.dev.qrLoading,
		header: func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				icons.Draw(c, "qrcode", t.Space(5), p.Brand)
				ui.Text(c, v.t("PairQRTitle")).Bold().FontSize(t.Rem(1.15)).Grow(1).MinWidth(0)
				if ui.ButtonBase(c.Key("close-qr")).Size(t.Space(7.5), t.Space(7.5)).Center().Radius(theme.PillRadius).Label(v.t("Cancel")).Children(func() {
					icons.Draw(c, "x", t.Space(4.25), p.TextMuted)
				}).Clicked() {
					v.closeQRModal()
				}
			})
		},
		body: func() {
			v.hint(c, v.t("PairQRHint"))
			if v.dev.qrError != "" {
				v.warning(c, v.dev.qrError)
			}

			// QR Code Display
			ui.Column(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2.5)).PaddingY(t.Space(2)).Children(func() {
				if v.dev.qrLoading {
					ui.Box(c).Size(qrSize, qrSize).Center().Radius(t.Space(3)).Background(p.Surface2).Children(func() {
						ui.Spinner(c).Size(t.Space(7), t.Space(7))
					})
				} else if v.dev.qrImage != nil {
					// Always keep a crisp white quiet zone around the QR code, even in dark mode.
					ui.Box(c).Padding(t.Space(3)).Radius(t.Space(3.5)).Background(ui.RGB(255, 255, 255)).Border(1, p.Line).Children(func() {
						ui.Image(c, v.dev.qrImage).Size(qrSize, qrSize)
					})
				}

				// Countdown / expiration
				if !v.dev.qrTicket.ExpiresAt.IsZero() {
					rem := v.dev.qrTicket.ExpiresAt.Sub(c.Now()).Truncate(time.Second)
					if rem > 0 {
						c.After(time.Second)
						clock := fmt.Sprintf("%d:%02d", int(rem.Minutes()), int(rem.Seconds())%60)
						ui.Text(c, v.tf("PairExpires", map[string]any{"time": clock})).FontSize(t.Rem(.85)).TextColor(p.TextMuted)
					} else {
						ui.Text(c, v.t("PairExpired")).FontSize(t.Rem(.85)).TextColor(t.Danger)
					}
				}
			})

			// Included routes summary
			routes := v.dev.qrTicket.Routes
			hasRemote := false
			for _, r := range routes {
				if r.Kind != protocol.RouteLocal {
					hasRemote = true
					break
				}
			}
			if len(routes) > 0 {
				ui.Column(c).FillWidth().Gap(t.Space(1.5)).Children(func() {
					ui.Text(c, v.t("PairQRRoutes")).FontSize(t.Rem(.85)).FontWeight(550).TextColor(p.TextMuted)
					ui.Row(c).FillWidth().Wrap().Gap(t.Space(1.5)).Children(func() {
						for _, r := range routes {
							v.badge(c, v.routeKindLabel(r.Kind)+" · "+protocol.HostPort(r.URL))
						}
					})
				})
			}
			if !v.dev.qrLoading && !hasRemote && v.dev.qrTicket.Code != "" {
				v.warning(c, v.t("PairQRLoopbackWarn"))
			}

			// Manual code fallback + copy action
			if v.dev.qrTicket.Code != "" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Padding(t.Space(2.5), t.Space(3), t.Space(2.5)).Radius(t.Space(2.5)).Background(p.Surface2).Children(func() {
					ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
						ui.Text(c, v.t("PairCode")).FontSize(t.Rem(.78)).TextColor(p.TextMuted)
						ui.Text(c, v.dev.qrTicket.Code).FontSize(t.Rem(.92)).FontWeight(600).Selectable().SingleLine().Ellipsis("…")
					})
					if withIcon(c, ui.Button(c.Key("copy-pair-code"), ""), "copy", v.t("CopyPairCode")).Clicked() {
						c.WriteClipboard(v.dev.qrTicket.Code)
						c.AddToast(ui.Toast{ID: feedbackToast, Title: v.t("Copied"), Timeout: 1500 * time.Millisecond})
					}
				})
			}
		},
		footer: func() {
			ui.Row(c).FillWidth().Justify(ui.End).Gap(t.Space(2)).Wrap().Children(func() {
				if v.dev.qrTicket.PairLink != "" {
					if withIcon(c, ui.Button(c.Key("copy-pair-link"), ""), "link", v.t("CopyPairLink")).Clicked() {
						c.WriteClipboard(v.dev.qrTicket.PairLink)
						c.AddToast(ui.Toast{ID: feedbackToast, Title: v.t("Copied"), Timeout: 1500 * time.Millisecond})
					}
				}
				if withIcon(c, ui.Button(c.Key("refresh-pair-qr"), ""), "refresh", v.t("RefreshQR")).Disabled(v.dev.qrLoading).Clicked() {
					v.refreshPairQR()
				}
			})
		},
	})
	if !v.dev.qrOpen {
		v.closeQRModal()
	}
}

func (v *View) renderPairRemoteModal(c *ui.Context) {
	t, p := c.Theme(), v.palette

	v.modalShell(c, modalShellOptions{
		key:           "pair-remote-modal",
		open:          &v.dev.pairOpen,
		maxWidthRem:   30,
		scrollKey:     "pair-remote-scroll-" + strconv.Itoa(v.dev.pairTab),
		scrollReserve: t.Space(45),
		blockDismiss:  v.dev.pairBusy,
		header: func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				icons.Draw(c, "qrcode", t.Space(5), p.Brand)
				ui.Text(c, v.t("PairDevice")).Bold().FontSize(t.Rem(1.15)).Grow(1).MinWidth(0)
				if ui.ButtonBase(c.Key("close-pair-remote")).Size(t.Space(7.5), t.Space(7.5)).Center().Radius(theme.PillRadius).Label(v.t("Cancel")).Disabled(v.dev.pairBusy).Children(func() {
					icons.Draw(c, "x", t.Space(4.25), p.TextMuted)
				}).Clicked() {
					v.closePairModal()
				}
			})
			v.segments(c.Key("pair-mode-seg"), v.t("PairDevice"), &v.dev.pairTab, v.dev.pairBusy, v.t("PairByLink"), v.t("PairManual"))
			if v.dev.pairTab != 0 && v.dev.scanner != nil {
				v.stopDeviceScanner()
			}
		},
		body: func() {
			if v.dev.pairError != "" {
				v.warning(c, v.dev.pairError)
			}

			if v.dev.pairTab == 0 {
				if v.dev.scanner != nil {
					ui.WebView(c.Key("qr-camera-preview"), v.dev.scanner.Preview()).FillWidth().Height(t.Space(56)).Radius(t.Space(3))
					if ui.Button(c.Key("stop-qr-scan"), v.t("StopScan")).FillWidth().Clicked() {
						v.stopDeviceScanner()
					}
				} else if v.StartQRScanner != nil {
					if withIcon(c, ui.PrimaryButton(c.Key("start-qr-scan"), ""), "qrcode", v.t("ScanQR")).FillWidth().Disabled(v.dev.pairBusy).Clicked() {
						v.dev.scanGen++
						sgen := v.dev.scanGen
						scanner, err := v.StartQRScanner(func(link string) {
							v.dispatchUI(func() {
								if !v.active || !v.dev.pairOpen || v.dev.pairTab != 0 || v.dev.scanGen != sgen {
									return
								}
								v.stopDeviceScanner()
								v.dev.pairTab = 0
								v.dev.pairLink = link
								v.submitRemotePair()
							})
						})
						if err != nil {
							v.dev.pairError = v.deviceErrorText(err)
						} else {
							v.dev.scanner = scanner
							v.dev.pairError = ""
						}
					}
				}
				linkInput := ui.TextInput(c.Key("pair-link-input"), &v.dev.pairLink).Label(v.t("PairLinkLabel")).
					Placeholder(v.t("PairLinkPlaceholder")).Disabled(v.dev.pairBusy).FillWidth()
				v.revealEditor(linkInput)
				if linkInput.Submitted() && strings.TrimSpace(v.dev.pairLink) != "" && !v.dev.pairBusy {
					v.submitRemotePair()
				}
			} else {
				// LAN mDNS discovery helper to pick a local Gateway without typing its IP.
				ui.Row(c.Key("pair-lan-scan-row")).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					label := v.t("ScanLAN")
					if v.dev.scanningLAN {
						label = v.t("ScanningLAN")
					}
					if withIcon(c, ui.Button(c.Key("scan-lan-btn"), ""), "wifi", label).Disabled(v.dev.scanningLAN || v.dev.pairBusy).Clicked() {
						v.scanLANGateways()
					}
					ui.Spacer(c)
				})
				if len(v.dev.discoveredLAN) > 0 {
					ui.Column(c.Key("discovered-lan-list")).FillWidth().Gap(t.Space(1.5)).Children(func() {
						ui.Text(c, v.t("DiscoveredLAN")).FontSize(t.Rem(.82)).TextColor(p.TextMuted)
						for _, gw := range v.dev.discoveredLAN {
							urls := gw.URLs()
							if len(urls) == 0 {
								continue
							}
							targetURL := urls[0]
							title := firstText(gw.HostName, gw.GatewayID)
							sub := protocol.HostPort(targetURL)
							btn := ui.ButtonBase(c.Key("lan-gw-"+gw.GatewayID)).FillWidth().Padding(t.Space(2), t.Space(2.5), t.Space(2)).
								Radius(t.Space(2.25)).Background(p.Surface2).Gap(t.Space(2.5)).AlignItems(ui.Center).Label(title).Disabled(v.dev.pairBusy)
							btn.Children(func() {
								icons.Draw(c, platformGlyph(gw.Platform), t.Space(4.25), p.Brand)
								ui.Column(c).Grow(1).MinWidth(0).Children(func() {
									ui.Text(c, title).FontSize(t.Rem(.92)).FontWeight(550).SingleLine().Ellipsis("…")
									ui.Text(c, sub).FontSize(t.Rem(.8)).TextColor(p.TextMuted).SingleLine().Ellipsis("…")
								})
							})
							if btn.Clicked() {
								v.dev.pairAddress = targetURL
							}
						}
					})
				} else if v.dev.scannedLANOnce && !v.dev.scanningLAN {
					v.hint(c, v.t("NoLANFound"))
				}
				addrInput := ui.TextInput(c.Key("pair-addr-input"), &v.dev.pairAddress).Label(v.t("PairAddress")).
					Placeholder("http://192.168.1.10:18790").Keyboard(ui.KeyboardURL).Disabled(v.dev.pairBusy).FillWidth()
				v.revealEditor(addrInput)
				codeInput := ui.TextInput(c.Key("pair-code-input"), &v.dev.pairCode).Label(v.t("PairCode")).
					Placeholder(v.t("PairCode")).Disabled(v.dev.pairBusy).FillWidth()
				v.revealEditor(codeInput)
				if codeInput.Submitted() && strings.TrimSpace(v.dev.pairAddress) != "" && strings.TrimSpace(v.dev.pairCode) != "" && !v.dev.pairBusy {
					v.submitRemotePair()
				}
			}

			nameInput := ui.TextInput(c.Key("pair-name-input"), &v.dev.pairName).Label(v.t("PairDeviceName")).
				Placeholder(defaultLocalDeviceName()).Disabled(v.dev.pairBusy).FillWidth()
			v.revealEditor(nameInput)
		},
		footer: func() {
			ready := false
			if v.dev.pairTab == 0 {
				ready = strings.TrimSpace(v.dev.pairLink) != ""
			} else {
				ready = strings.TrimSpace(v.dev.pairAddress) != "" && strings.TrimSpace(v.dev.pairCode) != ""
			}
			ui.Row(c).FillWidth().Justify(ui.End).Gap(t.Space(2)).Children(func() {
				if ui.Button(c.Key("cancel-pair-remote"), v.t("Cancel")).Disabled(v.dev.pairBusy).Clicked() {
					v.closePairModal()
				}
				if ui.PrimaryButton(c.Key("submit-pair-remote"), v.t("ConnectNow")).Disabled(!ready || v.dev.pairBusy).Clicked() {
					v.submitRemotePair()
				}
			})
		},
	})
	if !v.dev.pairOpen {
		v.closePairModal()
	}
}

func (v *View) renderAddRouteModal(c *ui.Context) {
	t, p := c.Theme(), v.palette

	v.modalShell(c, modalShellOptions{
		key:           "add-route-modal",
		open:          &v.dev.routeOpen,
		maxWidthRem:   28,
		scrollKey:     "add-route-scroll",
		scrollReserve: t.Space(36),
		blockDismiss:  v.dev.routeBusy,
		header: func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				ui.Text(c, v.t("AddRoute")).Bold().FontSize(t.Rem(1.1)).Grow(1).MinWidth(0)
				if ui.ButtonBase(c.Key("close-add-route")).Size(t.Space(7.5), t.Space(7.5)).Center().Radius(theme.PillRadius).Label(v.t("Cancel")).Disabled(v.dev.routeBusy).Children(func() {
					icons.Draw(c, "x", t.Space(4.25), p.TextMuted)
				}).Clicked() {
					v.closeRouteModal()
				}
			})
		},
		body: func() {
			v.hint(c, v.t("RouteURLHint"))
			if v.dev.routeError != "" {
				v.warning(c, v.dev.routeError)
			}
			input := ui.TextInput(c.Key("custom-route-url"), &v.dev.routeURL).Label(v.t("RouteURL")).
				Placeholder("https://macbook.tailxxxx.ts.net").Keyboard(ui.KeyboardURL).AutoFocus().Disabled(v.dev.routeBusy).FillWidth()
			v.revealEditor(input)
			if input.Submitted() && strings.TrimSpace(v.dev.routeURL) != "" && !v.dev.routeBusy {
				v.submitAddRoute()
			}
		},
		footer: func() {
			ready := strings.TrimSpace(v.dev.routeURL) != ""
			ui.Row(c).FillWidth().Justify(ui.End).Gap(t.Space(2)).Children(func() {
				if ui.Button(c.Key("cancel-add-route"), v.t("Cancel")).Disabled(v.dev.routeBusy).Clicked() {
					v.closeRouteModal()
				}
				if ui.PrimaryButton(c.Key("save-add-route"), v.t("Save")).Disabled(!ready || v.dev.routeBusy).Clicked() {
					v.submitAddRoute()
				}
			})
		},
	})
	if !v.dev.routeOpen {
		v.closeRouteModal()
	}
}
