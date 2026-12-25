package settings

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/host"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
)

// QRScanner is the optional native camera scanner provided on iOS and Android.
type QRScanner = host.QRScanner

type devicePageState struct {
	loaded, devicesLoaded     bool
	loading, probing, working bool
	reconnectingLocal         bool
	signingOutID              string
	probeNextLoad             bool

	ctx       context.Context
	cancel    context.CancelFunc
	gen       uint64
	loadGen   uint64
	scanGen   uint64
	qrGen     uint64
	qrCancel  context.CancelFunc
	lanGen    uint64
	lanCancel context.CancelFunc

	me      protocol.Device
	info    protocol.GatewayInfo
	items   []protocol.Device
	probes  map[string]client.RouteProbe
	errText string

	// In-page drill-down: "" (list), "self", "host", or "peer".
	selectedKind string
	selectedID   string

	// Desktop QR pairing modal state.
	qrOpen     bool
	qrLoading  bool
	qrTicket   protocol.PairingTicket
	qrImage    ui.ImageSource
	qrError    string
	qrKnownIDs map[string]bool

	// Mobile / remote pair modal state.
	pairOpen       bool
	pairTab        int // 0 = QR / link, 1 = manual address + code
	pairLink       string
	pairAddress    string
	pairCode       string
	pairName       string
	pairError      string
	pairBusy       bool
	scanner        QRScanner
	scanningLAN    bool
	scannedLANOnce bool
	discoveredLAN  []landiscovery.DiscoveredGateway

	// Custom route modal state.
	routeOpen  bool
	routeURL   string
	routeError string
	routeBusy  bool
}

func (v *View) tf(key string, args map[string]any) string {
	return locales.Catalog.Format(v.locale, "pref"+key, args)
}

func (v *View) devicesPage(c *ui.Context) {
	if v.dev.errText != "" {
		v.warning(c, v.dev.errText)
	}
	var gateways []store.GatewaySummary
	var activeNode *store.GatewaySummary
	if v.store != nil {
		gateways = v.store.GatewaysSummary()
		for i := range gateways {
			if gateways[i].Active {
				activeNode = &gateways[i]
				break
			}
		}
	}
	isLocalHost := v.store != nil && v.store.LocalAvailable()

	switch v.dev.selectedKind {
	case "self":
		v.deviceSelfDetail(c, activeNode, isLocalHost)
		return
	case "host":
		v.deviceHostDetail(c, activeNode)
		return
	case "peer":
		for _, d := range v.dev.items {
			if d.ID == v.dev.selectedID {
				v.devicePeerDetail(c, d)
				return
			}
		}
		v.dev.selectedKind = ""
		v.dev.selectedID = ""
	}

	v.deviceList(c, gateways, activeNode, isLocalHost)
}

func (v *View) deviceList(c *ui.Context, gateways []store.GatewaySummary, activeNode *store.GatewaySummary, isLocalHost bool) {
	t, p := c.Theme(), v.palette

	// Top action row: desktop shows QR pairing button; mobile shows connect/scan button.
	ui.Row(c.Key("devices-actions")).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		ui.Spacer(c)
		if activeNode != nil && v.store != nil {
			if withIcon(c, ui.Button(c.Key("devices-refresh"), ""), "refresh", v.t("Retry")).Disabled(v.dev.loading || v.dev.probing).Clicked() {
				if isLocalHost && !activeNode.Connected && v.dev.errText != "" {
					v.dev.loading = true
					v.dev.errText = ""
					v.reconnectLocalThen(func() { v.loadDevices(true) })
				} else {
					v.loadDevices(true)
				}
			}
		}
		if isLocalHost {
			if withIcon(c, ui.PrimaryButton(c.Key("devices-add-qr"), ""), "qrcode", v.t("AddDevice")).Disabled(activeNode == nil).Clicked() {
				v.openPairQR()
			}
		} else {
			if withIcon(c, ui.PrimaryButton(c.Key("devices-add-remote"), ""), "qrcode", v.t("PairDevice")).Disabled(v.store == nil).Clicked() {
				v.openPairRemoteModal()
			}
		}
	})

	// Section 1: This Device
	v.deviceSectionTitle(c, v.t("ThisDevice"))
	v.panel(c.Key("this-device-card")).PaddingY(0).Children(func() {
		selfName := defaultLocalDeviceName()
		selfPlatform := currentPlatform()
		online := activeNode != nil && activeNode.Connected
		routeSub := ""
		if isLocalHost {
			selfName = firstText(v.dev.info.HostName, localHostName(), v.dev.me.Name, selfName)
			selfPlatform = firstText(v.dev.info.Platform, selfPlatform)
			if activeNode != nil && !online && v.dev.loaded && v.dev.errText == "" && v.dev.info.GatewayID != "" {
				online = true
			}
			if summary := v.routeKindSummary(v.activeRoutes(activeNode)); summary != "" {
				routeSub = summary
			}
		} else {
			selfName = firstText(v.dev.me.Name, selfName)
			selfPlatform = firstText(v.dev.me.Platform, selfPlatform)
			if activeNode != nil && activeNode.Endpoint != "" {
				routeSub = v.routeKindLabel(protocol.ClassifyURLRoute(activeNode.Endpoint))
			}
		}
		statusLabel := v.t("OfflineStatus")
		if online {
			statusLabel = v.t("Online")
			if routeSub != "" {
				statusLabel += " · " + routeSub
			}
		} else if !isLocalHost && activeNode == nil {
			statusLabel = v.t("Disconnected")
		}
		if v.deviceRow(c.Key("self-row"), true, platformGlyph(selfPlatform), selfName, statusLabel, online) {
			v.dev.selectedKind = "self"
			v.dev.selectedID = ""
			v.probeActiveGatewayRoutes()
		}
	})

	// Section 2: Phones and Computers
	v.deviceSectionTitle(c, v.t("PhonesAndComputers"))
	peers := v.sortedPeers(isLocalHost)
	showHostInPeers := !isLocalHost && activeNode != nil
	if !showHostInPeers && len(peers) == 0 {
		v.empty(c.Key("devices-empty"), "devices", v.t("NoOtherDevices")+"\n"+v.t("NoOtherDevicesHint"), func() {
			if isLocalHost && activeNode != nil {
				if withIcon(c, ui.PrimaryButton(c.Key("empty-add-device"), ""), "qrcode", v.t("AddDevice")).Clicked() {
					v.openPairQR()
				}
			} else if !isLocalHost && v.store != nil {
				if withIcon(c, ui.PrimaryButton(c.Key("empty-pair-device"), ""), "qrcode", v.t("PairDevice")).Clicked() {
					v.openPairRemoteModal()
				}
			}
		})
	} else {
		v.panel(c.Key("peer-devices-card")).PaddingY(0).Children(func() {
			rowIdx := 0
			if showHostInPeers {
				hostName := firstText(v.dev.info.HostName, activeNode.Name, protocol.HostPort(activeNode.Endpoint))
				hostPlat := firstText(v.dev.info.Platform, activeNode.Platform, "macos")
				sub := v.t("OfflineStatus")
				if activeNode.Connected {
					sub = v.t("Online") + " · " + v.t("DeviceHostBadge")
				}
				if v.deviceRow(c.Key("host-gateway-row"), rowIdx == 0, platformGlyph(hostPlat), hostName, sub, activeNode.Connected) {
					v.dev.selectedKind = "host"
					v.dev.selectedID = activeNode.ID
					v.probeActiveGatewayRoutes()
				}
				rowIdx++
			}
			for _, dev := range peers {
				sub := v.deviceStatusLine(c.Now(), dev)
				if v.deviceRow(c.Key("peer-"+dev.ID), rowIdx == 0, platformGlyph(dev.Platform), dev.Name, sub, dev.Online) {
					v.dev.selectedKind = "peer"
					v.dev.selectedID = dev.ID
				}
				rowIdx++
			}
		})
	}

	// Section 3 (Mobile / Multi-Gateway): Switch or Sign Out of Gateways
	if !isLocalHost && (len(gateways) > 0 || activeNode != nil) {
		v.deviceSectionTitle(c, v.t("GatewaysTitle"))
		v.panel(c.Key("saved-gateways-card")).PaddingY(0).Children(func() {
			for i, gw := range gateways {
				isCurrent := gw.Active
				routeText := v.routeKindLabel(protocol.ClassifyURLRoute(gw.Endpoint))
				sub := fmt.Sprintf("%s · %s", routeText, protocol.HostPort(gw.Endpoint))
				v.line(c.Key("gw-"+gw.ID), i == 0, true).Children(func() {
					v.deviceIconTile(c, platformGlyph(firstText(gw.Platform, "macos")))
					ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
							ui.Text(c, firstText(gw.HostName, gw.Name, gw.ID)).FontSize(t.Rem(1)).FontWeight(550).TextColor(p.Text).SingleLine().Ellipsis("…")
							if isCurrent {
								v.badge(c, v.t("CurrentGateway"))
							}
						})
						ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
							if gw.Connected {
								v.statusDot(c, t.Success)
							} else {
								v.statusDot(c, p.TextMuted.Alpha(.45))
							}
							ui.Text(c, sub).FontSize(t.Rem(.85)).TextColor(p.TextMuted).SingleLine().Ellipsis("…")
						})
					})
					ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
						if !isCurrent {
							if ui.Button(c.Key("switch-"+gw.ID), v.t("SwitchGateway")).Disabled(v.dev.working).Clicked() {
								v.switchGateway(gw.ID)
							}
						}
						if ui.Button(c.Key("logout-"+gw.ID), v.t("SignOutGateway")).Disabled(v.dev.working).Clicked() {
							targetID := gw.ID
							targetName := firstText(gw.HostName, gw.Name, gw.ID)
							v.confirm(
								v.t("SignOutGateway"),
								v.tf("SignOutGatewayConfirm", map[string]any{"name": targetName}),
								v.t("SignOutGateway"),
								func() { v.signOutGateway(targetID) },
							)
						}
					})
				})
			}
		})
	}
}

func (v *View) deviceSectionTitle(c *ui.Context, title string) {
	t, p := c.Theme(), v.palette
	ui.Text(c, title).FontSize(t.Rem(.9)).FontWeight(550).TextColor(p.TextMuted).PaddingLeft(t.Space(1.5)).MarginBottom(-t.Space(3))
}

func (v *View) deviceIconTile(c *ui.Context, glyph string) {
	t, p := c.Theme(), v.palette
	size := t.Space(10.5)
	ui.Box(c).Size(size, size).Shrink(0).Radius(size * .28).Center().Background(p.Surface2).Children(func() {
		icons.Draw(c, glyph, size*.52, p.TextMuted)
	})
}

func (v *View) statusDot(c *ui.Context, color ui.Color) {
	d := c.Theme().Space(1.8)
	ui.Box(c).Size(d, d).Shrink(0).Radius(theme.PillRadius).Background(color)
}

func (v *View) deviceRow(c *ui.Context, first bool, glyph, title, subtitle string, online bool) bool {
	t, p := c.Theme(), v.palette
	btn := ui.ButtonBase(c).FillWidth().PaddingY(t.Space(3.75)).Gap(t.Space(3.5)).AlignItems(ui.Center).Label(title)
	if !first {
		btn.BorderWidth(1, 0, 0, 0).BorderColor(p.Line)
	}
	if btn.Hovered() {
		btn.Background(p.Surface2.Alpha(.55))
	}
	btn.Children(func() {
		v.deviceIconTile(c, glyph)
		ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.75)).Children(func() {
			ui.Text(c, title).FontSize(t.Rem(1)).FontWeight(550).TextColor(p.Text).SingleLine().Ellipsis("…").FillWidth()
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
				if online {
					v.statusDot(c, t.Success)
				}
				ui.Text(c, subtitle).FontSize(t.Rem(.86)).TextColor(p.TextMuted).SingleLine().Ellipsis("…")
			})
		})
		icons.Draw(c, "chev-r", t.Space(4.25), p.TextMuted.Alpha(.75))
	})
	return btn.Clicked()
}

func (v *View) deviceDetailHeader(c *ui.Context, glyph, title, subtitle string, online bool) {
	t, p := c.Theme(), v.palette
	ui.Row(c.Key("device-detail-back-row")).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		if withIcon(c, ui.Button(c.Key("device-detail-back"), ""), "chev-l", v.t("BackToDevices")).Clicked() {
			v.dev.selectedKind = ""
			v.dev.selectedID = ""
		}
		ui.Spacer(c)
	})
	v.panel(c.Key("device-detail-hero")).PaddingY(t.Space(5)).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(4)).Children(func() {
			size := t.Space(13)
			ui.Box(c).Size(size, size).Shrink(0).Radius(size * .28).Center().Background(p.Surface2).Children(func() {
				icons.Draw(c, glyph, size*.52, p.Brand)
			})
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(1)).Children(func() {
				ui.Text(c, title).FontSize(t.Rem(1.2)).FontWeight(650).TextColor(p.Text).SingleLine().Ellipsis("…")
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
					if online {
						v.statusDot(c, t.Success)
					} else {
						v.statusDot(c, p.TextMuted.Alpha(.45))
					}
					ui.Text(c, subtitle).FontSize(t.Rem(.9)).TextColor(p.TextMuted)
				})
			})
		})
	})
}

func (v *View) deviceSelfDetail(c *ui.Context, activeNode *store.GatewaySummary, isLocalHost bool) {
	t := c.Theme()
	name := defaultLocalDeviceName()
	plat := currentPlatform()
	online := activeNode != nil && activeNode.Connected
	if isLocalHost {
		name = firstText(v.dev.info.HostName, localHostName(), v.dev.me.Name, name)
		plat = firstText(v.dev.info.Platform, plat)
		if activeNode != nil && !online && v.dev.loaded && v.dev.errText == "" && v.dev.info.GatewayID != "" {
			online = true
		}
	} else {
		name = firstText(v.dev.me.Name, name)
		plat = firstText(v.dev.me.Platform, plat)
	}
	statusText := v.t("OfflineStatus")
	if online {
		statusText = v.t("Online")
	}
	v.deviceDetailHeader(c, platformGlyph(plat), name, statusText+" · "+v.platformLabel(plat), online)

	// Card 1: Device Info
	v.card(c.Key("self-info-card"), "info", v.t("DeviceInfo"), func() {
		v.kvRow(c, true, v.t("DeviceName"), name)
		v.kvRow(c, false, v.t("DevicePlatform"), v.platformLabel(plat))
		if ver := firstText(v.dev.info.Version, v.version); ver != "" {
			v.kvRow(c, false, v.t("Version"), ver)
		}
		var activeGatewayID string
		if activeNode != nil {
			activeGatewayID = activeNode.GatewayID
		}
		if gwID := firstText(v.dev.info.GatewayID, activeGatewayID); gwID != "" {
			v.kvRow(c, false, v.t("GatewayID"), gwID)
		}
		if activeNode != nil && activeNode.Endpoint != "" {
			activeKind := protocol.ClassifyURLRoute(activeNode.Endpoint)
			v.kvRow(c, false, v.t("DeviceRoute"), v.routeKindLabel(activeKind)+" · "+protocol.HostPort(activeNode.Endpoint))
		}
	})

	// Card 2: Multi-route panel (LAN / Tailscale / Custom / Cloud Relay placeholder)
	if activeNode != nil {
		v.routesCard(c, activeNode, isLocalHost)
	}

	// Mobile: Sign out / disconnect active Gateway
	if !isLocalHost && activeNode != nil {
		v.panel(c.Key("self-signout-card")).PaddingY(t.Space(4)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
					ui.Text(c, v.t("SignOutGateway")).FontSize(t.Rem(1)).FontWeight(550).TextColor(t.Danger)
					v.hint(c, firstText(v.dev.info.HostName, activeNode.Name, activeNode.Endpoint))
				})
				if withIcon(c, ui.Button(c.Key("detail-signout-btn"), ""), "log-out", v.t("SignOutGateway")).Disabled(v.dev.working).Clicked() {
					targetID := activeNode.ID
					targetName := firstText(v.dev.info.HostName, activeNode.Name, activeNode.ID)
					v.confirm(
						v.t("SignOutGateway"),
						v.tf("SignOutGatewayConfirm", map[string]any{"name": targetName}),
						v.t("SignOutGateway"),
						func() { v.signOutGateway(targetID) },
					)
				}
			})
		})
	}
}

func (v *View) deviceHostDetail(c *ui.Context, activeNode *store.GatewaySummary) {
	if activeNode == nil {
		v.dev.selectedKind = ""
		return
	}
	hostName := firstText(v.dev.info.HostName, activeNode.Name, protocol.HostPort(activeNode.Endpoint))
	hostPlat := firstText(v.dev.info.Platform, activeNode.Platform, "macos")
	sub := v.t("OfflineStatus")
	if activeNode.Connected {
		sub = v.t("Online") + " · " + v.t("DeviceHostBadge")
	}
	v.deviceDetailHeader(c, platformGlyph(hostPlat), hostName, sub, activeNode.Connected)

	v.card(c.Key("host-info-card"), "info", v.t("DeviceInfo"), func() {
		v.kvRow(c, true, v.t("DeviceName"), hostName)
		v.kvRow(c, false, v.t("DevicePlatform"), v.platformLabel(hostPlat))
		if ver := firstText(v.dev.info.Version, activeNode.Version); ver != "" {
			v.kvRow(c, false, v.t("Version"), ver)
		}
		if gwID := firstText(v.dev.info.GatewayID, activeNode.GatewayID); gwID != "" {
			v.kvRow(c, false, v.t("GatewayID"), gwID)
		}
		v.kvRow(c, false, v.t("DeviceRoute"), v.routeKindLabel(protocol.ClassifyURLRoute(activeNode.Endpoint))+" · "+protocol.HostPort(activeNode.Endpoint))
	})
	v.routesCard(c, activeNode, false)
}

func (v *View) devicePeerDetail(c *ui.Context, dev protocol.Device) {
	t := c.Theme()
	now := c.Now()
	sub := v.deviceStatusLine(now, dev)
	v.deviceDetailHeader(c, platformGlyph(dev.Platform), dev.Name, sub, dev.Online)

	v.card(c.Key("peer-info-card"), "info", v.t("DeviceInfo"), func() {
		v.kvRow(c, true, v.t("DeviceName"), dev.Name)
		v.kvRow(c, false, v.t("DevicePlatform"), v.platformLabel(dev.Platform))
		v.kvRow(c, false, v.t("DeviceID"), dev.ID)
		status := v.t("OfflineStatus")
		if dev.Online {
			status = v.t("Online")
		}
		v.kvRow(c, false, v.t("DeviceStatus"), status)
		if dev.ActiveRoute != "" {
			v.kvRow(c, false, v.t("DeviceRoute"), v.routeKindLabel(dev.ActiveRoute))
		}
		if dev.LastIP != "" {
			v.kvRow(c, false, v.t("DeviceLastIP"), dev.LastIP)
		}
		if !dev.CreatedAt.IsZero() {
			v.kvRow(c, false, v.t("DevicePairedAt"), dev.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
		if !dev.LastSeenAt.IsZero() {
			v.kvRow(c, false, v.t("DeviceLastSeen"), v.formatRelativeTime(now, dev.LastSeenAt))
		}
		if len(dev.Scopes) > 0 {
			v.kvRow(c, false, v.t("DeviceScopes"), strings.Join(dev.Scopes, ", "))
		}
	})

	if v.canManage && v.store != nil && v.gateway.Connection.Available() {
		v.panel(c.Key("peer-remove-card")).PaddingY(t.Space(4)).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(3)).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
					v.hint(c, v.t("RemoveDeviceConfirm"))
				})
				if withIcon(c, ui.Button(c.Key("remove-device-btn"), ""), "trash", v.t("RemoveDevice")).Disabled(v.dev.working).Clicked() {
					targetID := dev.ID
					v.confirm(v.t("RemoveDevice"), v.t("RemoveDeviceConfirm"), v.t("RemoveDevice"), func() {
						v.revokeDevice(targetID)
					})
				}
			})
		})
	}
}

func (v *View) routesCard(c *ui.Context, activeNode *store.GatewaySummary, isLocalHost bool) {
	t, p := c.Theme(), v.palette
	routes := v.activeRoutes(activeNode)
	v.card(c.Key("routes-card"), "wifi", v.t("RoutesTitle"), func() {
		v.hint(c, v.t("RoutesHint"))
		ui.Row(c.Key("routes-toolbar")).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).PaddingY(t.Space(2.5)).Wrap().Children(func() {
			if withIcon(c, ui.Button(c.Key("probe-routes"), ""), "refresh", v.t("ProbeRoutes")).Disabled(v.dev.probing || v.dev.working).Clicked() {
				v.probeActiveGatewayRoutes()
			}
			if !isLocalHost && len(routes) > 1 {
				if withIcon(c, ui.Button(c.Key("auto-route"), ""), "bolt", v.t("AutoRoute")).Disabled(v.dev.working).Clicked() {
					v.autoSwitchRoute(activeNode.ID)
				}
			}
			if withIcon(c, ui.Button(c.Key("add-route"), ""), "plus", v.t("AddRoute")).Disabled(v.dev.working).Clicked() {
				v.dev.routeOpen = true
				v.dev.routeURL = ""
				v.dev.routeError = ""
			}
		})

		for i, route := range routes {
			isActive := activeNode.Endpoint == route.URL
			probe, probed := v.dev.probes[route.URL]
			v.line(c.Key("route-"+route.URL), i == 0, true).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.75)).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.75)).Wrap().Children(func() {
						ui.Text(c, v.routeKindLabel(route.Kind)).FontSize(t.Rem(.98)).FontWeight(550).TextColor(p.Text)
						if isActive {
							v.badge(c, v.t("RouteActive"))
						}
						if route.Manual {
							v.badge(c, v.t("RouteManual"))
						}
					})
					ui.Text(c, route.URL).FontSize(t.Rem(.85)).TextColor(p.TextMuted).Selectable().SingleLine().Ellipsis("…")
					ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
						switch {
						case v.dev.probing && !probed:
							v.statusDot(c, p.TextMuted.Alpha(.45))
							ui.Text(c, v.t("RouteProbing")).FontSize(t.Rem(.82)).TextColor(p.TextMuted)
						case probed && probe.Reachable:
							v.statusDot(c, t.Success)
							ms := max(1, int(probe.Latency.Milliseconds()))
							ui.Text(c, fmt.Sprintf("%s · %d ms", v.t("RouteReachable"), ms)).FontSize(t.Rem(.82)).TextColor(p.TextMuted)
						case probed && !probe.Reachable:
							v.statusDot(c, t.Danger)
							ui.Text(c, v.t("RouteUnreachable")).FontSize(t.Rem(.82)).TextColor(t.Danger)
						default:
							if isActive && activeNode.Connected {
								v.statusDot(c, t.Success)
								ui.Text(c, v.t("Online")).FontSize(t.Rem(.82)).TextColor(p.TextMuted)
							}
						}
					})
				})
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.5)).Children(func() {
					if !isLocalHost && !isActive && route.Kind != protocol.RouteLocal {
						if ui.Button(c.Key("use-"+route.URL), v.t("UseRoute")).Disabled(v.dev.working).Clicked() {
							v.selectRoute(activeNode.ID, route.URL)
						}
					}
					if route.Manual && !isActive {
						if withIcon(c, ui.Button(c.Key("del-"+route.URL), ""), "trash", v.t("Delete")).Disabled(v.dev.working).Clicked() {
							v.removeManualRoute(activeNode.ID, route.URL)
						}
					}
				})
			})
		}

		// Reserved future Cloud Relay row
		v.line(c.Key("route-relay-placeholder"), len(routes) == 0, false).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.5)).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(t.Space(1.75)).Children(func() {
					icons.Draw(c, "cloud", t.Space(4), p.TextMuted)
					ui.Text(c, v.t("RouteRelay")).FontSize(t.Rem(.96)).FontWeight(550).TextColor(p.TextMuted)
				})
				v.hint(c, v.t("RouteRelayComing"))
			})
		})
	})
}

func (v *View) kvRow(c *ui.Context, first bool, label, value string) {
	t, p := c.Theme(), v.palette
	v.row(c, first, label, "", true, func() {
		ui.Text(c, value).FontSize(t.Rem(.92)).TextColor(p.TextMuted).Selectable()
	})
}

func (v *View) activeRoutes(activeNode *store.GatewaySummary) []protocol.EndpointRoute {
	var routes []protocol.EndpointRoute
	if activeNode != nil {
		routes = append(routes, activeNode.Routes...)
	}
	routes = append(routes, v.dev.info.Routes...)
	return protocol.NormalizeRoutes(routes)
}

func (v *View) sortedPeers(isLocalHost bool) []protocol.Device {
	peers := make([]protocol.Device, 0, len(v.dev.items))
	for _, d := range v.dev.items {
		if d.RevokedAt != nil {
			continue
		}
		if !isLocalHost && v.dev.me.ID != "" && d.ID == v.dev.me.ID {
			continue
		}
		peers = append(peers, d)
	}
	slices.SortStableFunc(peers, func(a, b protocol.Device) int {
		if a.Online != b.Online {
			if a.Online {
				return -1
			}
			return 1
		}
		return cmp.Or(b.LastSeenAt.Compare(a.LastSeenAt), cmp.Compare(a.Name, b.Name))
	})
	return peers
}

func (v *View) deviceStatusLine(now time.Time, d protocol.Device) string {
	plat := v.platformLabel(d.Platform)
	if d.Online {
		if d.ActiveRoute != "" && d.ActiveRoute != protocol.RouteLocal {
			return v.t("Online") + " · " + v.routeKindLabel(d.ActiveRoute)
		}
		return v.t("Online") + " · " + plat
	}
	return v.formatRelativeTime(now, d.LastSeenAt) + " · " + plat
}

func (v *View) formatRelativeTime(now, at time.Time) string {
	if at.IsZero() {
		return v.t("OfflineStatus")
	}
	d := max(0, now.Sub(at))
	switch {
	case d < time.Minute:
		return v.t("JustNow")
	case d < time.Hour:
		return v.tf("MinutesAgo", map[string]any{"count": fmt.Sprint(int(d.Minutes()))})
	case d < 24*time.Hour:
		return v.tf("HoursAgo", map[string]any{"count": fmt.Sprint(int(d.Hours()))})
	default:
		return v.tf("DaysAgo", map[string]any{"count": fmt.Sprint(int(d.Hours() / 24))})
	}
}

func (v *View) routeKindLabel(kind protocol.RouteKind) string {
	switch kind {
	case protocol.RouteLocal:
		return v.t("RouteLocal")
	case protocol.RouteLAN:
		return v.t("RouteLAN")
	case protocol.RouteTailscale:
		return v.t("RouteTailscale")
	case protocol.RouteRelay:
		return v.t("RouteRelay")
	default:
		return v.t("RouteDirect")
	}
}

func (v *View) routeKindSummary(routes []protocol.EndpointRoute) string {
	seen := make(map[protocol.RouteKind]bool)
	var labels []string
	for _, r := range routes {
		if r.Kind == protocol.RouteLocal || seen[r.Kind] {
			continue
		}
		seen[r.Kind] = true
		labels = append(labels, v.routeKindLabel(r.Kind))
	}
	return strings.Join(labels, " · ")
}

func (v *View) platformLabel(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "ios":
		return "iOS"
	case "android":
		return "Android"
	case "macos", "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	case "linux":
		return "Linux"
	case "cli":
		return "CLI"
	default:
		return v.t("UnknownPlatform")
	}
}

func platformGlyph(platform string) string {
	switch strings.ToLower(strings.TrimSpace(platform)) {
	case "ios", "android":
		return "smartphone"
	case "macos", "darwin", "windows", "linux":
		return "laptop"
	case "cli":
		return "terminal"
	default:
		return "devices"
	}
}

func currentPlatform() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

var cachedHostName = sync.OnceValue(func() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSpace(name), ".local")
})

func localHostName() string {
	return cachedHostName()
}

func defaultLocalDeviceName() string {
	if name := localHostName(); name != "" {
		return name
	}
	switch currentPlatform() {
	case "ios":
		return "iPhone"
	case "android":
		return "Android"
	case "macos":
		return "Mac"
	default:
		return "PicoBot"
	}
}

func firstText(values ...string) string {
	for _, val := range values {
		if s := strings.TrimSpace(val); s != "" {
			return s
		}
	}
	return ""
}
