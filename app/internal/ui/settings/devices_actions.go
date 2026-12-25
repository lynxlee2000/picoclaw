package settings

import (
	"context"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/landiscovery"
)

func (v *View) devContext() (context.Context, uint64) {
	if v.dev.ctx == nil {
		v.dev.ctx, v.dev.cancel = context.WithCancel(context.Background())
	}
	return v.dev.ctx, v.dev.gen
}

func (v *View) cancelQRLoad() {
	if v.dev.qrCancel != nil {
		v.dev.qrCancel()
		v.dev.qrCancel = nil
	}
	v.dev.qrGen++
	v.dev.qrLoading = false
}

func (v *View) cancelLANScan() {
	if v.dev.lanCancel != nil {
		v.dev.lanCancel()
		v.dev.lanCancel = nil
	}
	v.dev.lanGen++
	v.dev.scanningLAN = false
}

func (v *View) cancelDeviceWork() {
	v.cancelQRLoad()
	v.cancelLANScan()
	if v.dev.cancel != nil {
		v.dev.cancel()
		v.dev.cancel = nil
	}
	v.dev.ctx = nil
	v.dev.gen++
	v.dev.loadGen++
	v.dev.loading = false
	v.dev.probing = false
	v.dev.working = false
	v.dev.reconnectingLocal = false
	v.dev.signingOutID = ""
	v.dev.pairBusy = false
	v.dev.routeBusy = false
}

func (v *View) closeQRModal() {
	v.cancelQRLoad()
	v.dev.qrOpen = false
	v.dev.qrError = ""
	v.dev.qrKnownIDs = nil
}

func (v *View) closePairModal() {
	if v.dev.pairBusy {
		return
	}
	v.cancelLANScan()
	v.stopDeviceScanner()
	v.dev.pairOpen = false
	v.dev.pairError = ""
	v.dev.pairCode = ""
}

func (v *View) closeRouteModal() {
	if v.dev.routeBusy {
		return
	}
	v.dev.routeOpen = false
	v.dev.routeError = ""
}

func (v *View) closeDeviceModals() {
	v.cancelQRLoad()
	v.cancelLANScan()
	v.stopDeviceScanner()
	v.dev.qrOpen = false
	v.dev.qrError = ""
	v.dev.qrKnownIDs = nil
	v.dev.pairOpen = false
	v.dev.pairBusy = false
	v.dev.pairError = ""
	v.dev.pairCode = ""
	v.dev.routeOpen = false
	v.dev.routeBusy = false
	v.dev.routeError = ""
}

func (v *View) stopDeviceScanner() {
	v.dev.scanGen++
	if v.dev.scanner != nil {
		v.dev.scanner.Close()
		v.dev.scanner = nil
	}
}

// resetDevicesData drops cached device list and selection for a previous
// Gateway without cancelling an in-flight expected transition (pair / sign-out / reconnect).
func (v *View) resetDevicesData() {
	v.dev.loadGen++
	v.dev.loading = false
	v.dev.probing = false
	v.dev.selectedKind = ""
	v.dev.selectedID = ""
	v.dev.loaded = false
	v.dev.devicesLoaded = false
	v.dev.errText = ""
	v.dev.probes = nil
	v.dev.items = nil
	v.dev.me = protocol.Device{}
	v.dev.info = protocol.GatewayInfo{}
}

func (v *View) resetDevicesView() {
	v.cancelDeviceWork()
	v.closeDeviceModals()
	v.resetDevicesData()
}

func (v *View) consumeProbeNextLoad() bool {
	if !v.dev.probeNextLoad {
		return false
	}
	v.dev.probeNextLoad = false
	return true
}

func (v *View) deviceErrorText(err error) string {
	if err == nil {
		return ""
	}
	if _, ok := errors.AsType[*client.APIError](err); ok {
		return v.statusError(err)
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return v.t("Offline")
	}
	if _, ok := errors.AsType[net.Error](err); ok {
		return v.t("Offline")
	}
	return v.statusError(err)
}

// runDeviceAsync awaits a store result channel under the current Devices page
// context/generation and dispatches the completion onto the UI thread.
func runDeviceAsync[T any](v *View, ch <-chan store.Result[T], onResult func(store.Result[T])) {
	ctx, gen := v.devContext()
	runDeviceAsyncCtx(v, ctx, gen, ch, onResult)
}

func runDeviceAsyncCtx[T any](v *View, ctx context.Context, gen uint64, ch <-chan store.Result[T], onResult func(store.Result[T])) {
	go func() {
		select {
		case <-ctx.Done():
			return
		case res, ok := <-ch:
			if !ok {
				return
			}
			v.dispatchUI(func() {
				if !v.active || gen != v.dev.gen || ctx.Err() != nil {
					return
				}
				onResult(res)
			})
		}
	}()
}

// runDeviceAsyncWith runs an off-UI transform (such as QR PNG decoding) before
// dispatching the result back to the UI thread.
func runDeviceAsyncWith[T, U any](v *View, ctx context.Context, gen uint64, ch <-chan store.Result[T], transform func(store.Result[T]) U, onResult func(store.Result[T], U)) {
	go func() {
		select {
		case <-ctx.Done():
			return
		case res, ok := <-ch:
			if !ok {
				return
			}
			extra := transform(res)
			if ctx.Err() != nil {
				return
			}
			v.dispatchUI(func() {
				if !v.active || gen != v.dev.gen || ctx.Err() != nil {
					return
				}
				onResult(res, extra)
			})
		}
	}()
}

func (v *View) reconnectLocalThen(after func()) {
	if v.store == nil || !v.store.LocalAvailable() {
		if after != nil {
			after()
		}
		return
	}
	v.dev.reconnectingLocal = true
	runDeviceAsync(v, v.store.ConnectLocal(), func(res store.Result[store.SavedGateway]) {
		v.dev.reconnectingLocal = false
		if res.Err != nil {
			v.dev.loading = false
			v.dev.qrLoading = false
			v.dev.errText = v.deviceErrorText(res.Err)
			if v.dev.qrOpen {
				v.dev.qrError = v.deviceErrorText(res.Err)
			}
			v.refreshUI()
			return
		}
		v.Sync(v.store.SettingsState())
		if after != nil {
			after()
		}
		v.refreshUI()
	})
}

func (v *View) loadDevices(probe bool) {
	if v.store == nil || !v.gateway.Connection.Available() {
		v.dev.loading = false
		v.dev.probing = false
		return
	}
	ctx, devGen := v.devContext()
	v.dev.loadGen++
	gen := v.dev.loadGen
	v.dev.loading = true
	v.dev.errText = ""
	ref := v.gateway.Connection
	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		info, infoErr := g.Info(ctx)
		me, meErr := g.Me(ctx)
		devices, devErr := g.ListDevices(ctx)
		if infoErr != nil && meErr != nil && devErr != nil {
			return nil, infoErr
		}
		return func() {
			if !v.active || devGen != v.dev.gen || gen != v.dev.loadGen || v.gateway.Connection != ref {
				return
			}
			v.dev.loading = false
			v.dev.loaded = true
			if infoErr == nil {
				v.dev.info = info
			}
			if meErr == nil {
				v.dev.me = me
			}
			if devErr == nil {
				v.dev.devicesLoaded = true
				active := make([]protocol.Device, 0, len(devices))
				for _, d := range devices {
					if d.RevokedAt == nil {
						active = append(active, d)
					}
				}
				v.dev.items = active
				// Auto-close desktop QR modal once a newly paired device appears.
				// When the modal opened before the initial list load finished,
				// initialize the baseline first instead of mistaking existing devices for new ones.
				if v.dev.qrOpen {
					if v.dev.qrKnownIDs == nil {
						v.dev.qrKnownIDs = make(map[string]bool, len(active))
						for _, d := range active {
							v.dev.qrKnownIDs[d.ID] = true
						}
					} else {
						for _, d := range active {
							if !v.dev.qrKnownIDs[d.ID] {
								v.closeQRModal()
								v.notice = v.t("DevicePaired")
								break
							}
						}
					}
				}
				// Return to list if the inspected peer was revoked.
				if v.dev.selectedKind == "peer" && !slices.ContainsFunc(active, func(d protocol.Device) bool { return d.ID == v.dev.selectedID }) {
					v.dev.selectedKind = ""
					v.dev.selectedID = ""
				}
			}
			if probe {
				v.probeActiveGatewayRoutes()
			}
			v.refreshUI()
		}, nil
	}, func(err error) {
		if !v.active || devGen != v.dev.gen || gen != v.dev.loadGen || v.gateway.Connection != ref {
			return
		}
		v.dev.loading = false
		if err != nil {
			v.dev.errText = v.deviceErrorText(err)
		}
		v.refreshUI()
	})
}

func (v *View) probeActiveGatewayRoutes() {
	if v.store == nil || !v.gateway.Connection.Available() {
		return
	}
	gatewayID := v.gateway.Connection.ID
	v.dev.probing = true
	runDeviceAsync(v, v.store.ProbeGatewayRoutes(gatewayID), func(res store.Result[[]client.RouteProbe]) {
		if v.gateway.Connection.ID != gatewayID {
			return
		}
		v.dev.probing = false
		if res.Err == nil {
			if v.dev.probes == nil {
				v.dev.probes = make(map[string]client.RouteProbe, len(res.Value))
			} else {
				clear(v.dev.probes)
			}
			for _, probe := range res.Value {
				v.dev.probes[probe.Route.URL] = probe
			}
		}
		v.refreshUI()
	})
}

func (v *View) openPairQR() {
	if v.store == nil || !v.gateway.Connection.Available() {
		return
	}
	v.dev.qrOpen = true
	v.dev.qrError = ""
	if v.dev.loaded && v.dev.devicesLoaded {
		v.dev.qrKnownIDs = make(map[string]bool, len(v.dev.items))
		for _, d := range v.dev.items {
			v.dev.qrKnownIDs[d.ID] = true
		}
	} else {
		// Wait for the first loadDevices response to establish the existing baseline.
		v.dev.qrKnownIDs = nil
	}
	v.refreshPairQR()
}

func (v *View) refreshPairQR() {
	if v.store == nil || !v.gateway.Connection.Available() {
		return
	}
	v.refreshPairQRAttempt(true)
}

type decodedQR struct {
	img ui.ImageSource
	err error
}

func (v *View) refreshPairQRAttempt(allowReconnect bool) {
	if v.store == nil || !v.gateway.Connection.Available() || !v.dev.qrOpen {
		return
	}
	v.cancelQRLoad()
	devCtx, gen := v.devContext()
	qrCtx, qrCancel := context.WithCancel(devCtx)
	v.dev.qrCancel = qrCancel
	qrGen := v.dev.qrGen
	ref := v.gateway.Connection
	v.dev.qrLoading = true
	v.dev.qrError = ""
	runDeviceAsyncWith(v, qrCtx, gen, v.store.CreatePairingTicket(ref.ID), func(res store.Result[protocol.PairingTicket]) decodedQR {
		if res.Err != nil {
			return decodedQR{}
		}
		link := res.Value.PairLink
		if link == "" {
			link = protocol.EncodePairLink(res.Value)
		}
		if link == "" {
			return decodedQR{}
		}
		pngBytes, err := fileutil.QRCodePNG(link)
		if err != nil {
			return decodedQR{err: err}
		}
		img, err := ui.DecodeImage(pngBytes)
		return decodedQR{img: img, err: err}
	}, func(res store.Result[protocol.PairingTicket], qr decodedQR) {
		if !v.dev.qrOpen || qrGen != v.dev.qrGen || v.gateway.Connection.ID != ref.ID {
			return
		}
		if res.Err != nil && allowReconnect && ref.ID == "local" {
			if _, isAPI := errors.AsType[*client.APIError](res.Err); !isAPI {
				v.reconnectLocalThen(func() {
					if v.dev.qrOpen {
						v.refreshPairQRAttempt(false)
					}
				})
				return
			}
		}
		v.dev.qrLoading = false
		if res.Err != nil {
			v.dev.qrError = v.deviceErrorText(res.Err)
		} else {
			v.dev.qrTicket = res.Value
			if v.dev.qrTicket.PairLink == "" {
				v.dev.qrTicket.PairLink = protocol.EncodePairLink(v.dev.qrTicket)
			}
			v.dev.qrImage = qr.img
			if qr.err != nil {
				v.dev.qrError = v.t("Failed")
			}
		}
		v.refreshUI()
	})
}

func (v *View) openPairRemoteModal() {
	v.dev.pairOpen = true
	v.dev.pairTab = 0
	v.dev.pairLink = ""
	v.dev.pairAddress = ""
	v.dev.pairCode = ""
	if v.dev.pairName == "" {
		v.dev.pairName = defaultLocalDeviceName()
	}
	v.dev.pairError = ""
	v.dev.pairBusy = false
	v.dev.scannedLANOnce = false
	v.dev.discoveredLAN = nil
}

func (v *View) scanLANGateways() {
	if v.store == nil || v.dev.scanningLAN {
		return
	}
	v.cancelLANScan()
	devCtx, gen := v.devContext()
	lanCtx, lanCancel := context.WithCancel(devCtx)
	v.dev.lanCancel = lanCancel
	lanGen := v.dev.lanGen
	v.dev.scanningLAN = true
	v.dev.pairError = ""
	runDeviceAsyncCtx(v, lanCtx, gen, v.store.DiscoverLANGateways(1200*time.Millisecond), func(res store.Result[[]landiscovery.DiscoveredGateway]) {
		if !v.dev.pairOpen || lanGen != v.dev.lanGen {
			return
		}
		v.dev.scanningLAN = false
		v.dev.scannedLANOnce = true
		if res.Err != nil {
			v.dev.pairError = v.deviceErrorText(res.Err)
		} else {
			v.dev.discoveredLAN = res.Value
		}
		v.refreshUI()
	})
}

func (v *View) submitRemotePair() {
	if v.store == nil || v.dev.pairBusy {
		return
	}
	name := strings.TrimSpace(v.dev.pairName)
	if name == "" {
		name = defaultLocalDeviceName()
	}
	platform := currentPlatform()
	var ch <-chan store.Result[store.SavedGateway]
	if v.dev.pairTab == 0 {
		raw := strings.TrimSpace(v.dev.pairLink)
		if raw == "" {
			return
		}
		ch = v.store.PairWithLink(raw, name, platform)
	} else {
		addr := strings.TrimSpace(v.dev.pairAddress)
		code := strings.TrimSpace(v.dev.pairCode)
		if addr == "" || code == "" {
			return
		}
		if strings.HasPrefix(strings.ToLower(addr), "picobot://") {
			ch = v.store.PairWithLink(addr, name, platform)
		} else {
			ch = v.store.PairWithCode(addr, protocol.PairingRequest{
				Code:       code,
				DeviceName: name,
				Platform:   platform,
			})
		}
	}
	v.stopDeviceScanner()
	v.cancelLANScan()
	v.dev.pairBusy = true
	v.dev.pairError = ""
	runDeviceAsync(v, ch, func(res store.Result[store.SavedGateway]) {
		v.dev.pairBusy = false
		if res.Err != nil {
			v.dev.pairError = v.deviceErrorText(res.Err)
			v.refreshUI()
			return
		}
		v.dev.pairOpen = false
		v.dev.pairCode = ""
		v.dev.pairLink = ""
		_ = v.store.OpenMainChat(res.Value.ID)
		v.dev.probeNextLoad = true
		v.Sync(v.store.SettingsState())
		v.notice = v.t("DevicePaired")
		if v.consumeProbeNextLoad() {
			v.loadDevices(true)
		}
		v.refreshUI()
	})
}

func (v *View) submitAddRoute() {
	if v.store == nil || !v.gateway.Connection.Available() || v.dev.routeBusy {
		return
	}
	gatewayID := v.gateway.Connection.ID
	raw := strings.TrimSpace(v.dev.routeURL)
	v.dev.routeBusy = true
	v.dev.routeError = ""
	runDeviceAsync(v, v.store.AddGatewayRoute(gatewayID, protocol.EndpointRoute{URL: raw, Manual: true}), func(res store.Result[store.SavedGateway]) {
		if v.gateway.Connection.ID != gatewayID {
			v.dev.routeBusy = false
			return
		}
		v.dev.routeBusy = false
		if res.Err != nil {
			v.dev.routeError = v.deviceErrorText(res.Err)
			v.refreshUI()
			return
		}
		v.dev.routeOpen = false
		v.dev.routeURL = ""
		v.notice = v.t("RouteAdded")
		v.probeActiveGatewayRoutes()
		v.refreshUI()
	})
}

func (v *View) revokeDevice(deviceID string) {
	if v.store == nil || !v.gateway.Connection.Available() || v.dev.working {
		return
	}
	gatewayID := v.gateway.Connection.ID
	v.dev.working = true
	v.dev.errText = ""
	runDeviceAsync(v, v.store.RevokeDevice(gatewayID, deviceID), func(res store.Result[struct{}]) {
		if v.gateway.Connection.ID != gatewayID {
			v.dev.working = false
			return
		}
		v.dev.working = false
		if res.Err != nil {
			v.dev.errText = v.deviceErrorText(res.Err)
		} else {
			v.dev.selectedKind = ""
			v.dev.selectedID = ""
			v.notice = v.t("DeviceRemoved")
			v.loadDevices(false)
		}
		v.refreshUI()
	})
}

func (v *View) switchGateway(id string) {
	if v.store == nil || v.dev.working {
		return
	}
	if err := v.store.SwitchGateway(id); err != nil {
		v.dev.errText = v.deviceErrorText(err)
		v.refreshUI()
		return
	}
	v.dev.selectedKind = ""
	v.dev.selectedID = ""
	v.dev.probeNextLoad = true
	v.Sync(v.store.SettingsState())
	if v.consumeProbeNextLoad() {
		v.loadDevices(true)
	}
	v.refreshUI()
}

func (v *View) signOutGateway(id string) {
	if v.store == nil || v.dev.working {
		return
	}
	v.dev.working = true
	v.dev.signingOutID = id
	v.dev.errText = ""
	runDeviceAsync(v, v.store.DisconnectGateway(id), func(res store.Result[struct{}]) {
		v.dev.working = false
		v.dev.signingOutID = ""
		if res.Err != nil {
			v.dev.errText = v.deviceErrorText(res.Err)
			v.refreshUI()
			return
		}
		v.Sync(v.store.SettingsState())
		v.dev.selectedKind = ""
		v.dev.selectedID = ""
		if !v.gateway.Connection.Available() {
			v.resetDevicesData()
		} else if !v.dev.loaded && !v.dev.loading {
			v.loadDevices(false)
		}
		v.notice = v.t("SignedOut")
		v.refreshUI()
	})
}

func (v *View) selectRoute(gatewayID, rawURL string) {
	if v.store == nil || v.dev.working {
		return
	}
	v.dev.working = true
	v.dev.errText = ""
	runDeviceAsync(v, v.store.SelectGatewayRoute(gatewayID, rawURL), func(res store.Result[store.SavedGateway]) {
		v.dev.working = false
		if v.gateway.Connection.ID != gatewayID {
			return
		}
		if res.Err != nil {
			v.dev.errText = v.deviceErrorText(res.Err)
			v.refreshUI()
			return
		}
		v.Sync(v.store.SettingsState())
		v.notice = v.t("RouteSwitched")
		v.probeActiveGatewayRoutes()
		v.refreshUI()
	})
}

func (v *View) autoSwitchRoute(gatewayID string) {
	if v.store == nil || v.dev.working {
		return
	}
	v.dev.working = true
	v.dev.errText = ""
	runDeviceAsync(v, v.store.AutoSwitchRoute(gatewayID), func(res store.Result[store.SavedGateway]) {
		v.dev.working = false
		if v.gateway.Connection.ID != gatewayID {
			return
		}
		if res.Err != nil {
			v.dev.errText = v.deviceErrorText(res.Err)
			v.refreshUI()
			return
		}
		v.Sync(v.store.SettingsState())
		v.notice = v.t("RouteSwitched")
		v.probeActiveGatewayRoutes()
		v.refreshUI()
	})
}

func (v *View) removeManualRoute(gatewayID, rawURL string) {
	if v.store == nil || v.dev.working {
		return
	}
	v.dev.working = true
	v.dev.errText = ""
	runDeviceAsync(v, v.store.RemoveGatewayRoute(gatewayID, rawURL), func(res store.Result[store.SavedGateway]) {
		v.dev.working = false
		if v.gateway.Connection.ID != gatewayID {
			return
		}
		if res.Err != nil {
			v.dev.errText = v.deviceErrorText(res.Err)
		} else {
			v.notice = v.t("RouteRemoved")
			v.probeActiveGatewayRoutes()
		}
		v.refreshUI()
	})
}
