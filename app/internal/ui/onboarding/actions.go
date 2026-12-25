package onboarding

import (
	"context"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// ParsePairLink extracts Gateway endpoint and pairing code from a picobot://pair URL.
func ParsePairLink(raw string) (endpoint, code string, ok bool) {
	if link, err := protocol.DecodePairLink(raw); err == nil && len(link.Routes) > 0 && link.Code != "" {
		return link.Routes[0].URL, link.Code, true
	}
	return "", "", false
}

func (v *View) beginModelWork() (context.Context, uint64) {
	v.cancelModelWork()
	v.modelCtx, v.modelCancel = context.WithCancel(context.Background())
	return v.modelCtx, v.modelGen
}

func (v *View) cancelModelWork() {
	if v.modelCancel != nil {
		v.modelCancel()
		v.modelCancel = nil
	}
	v.modelGen++
	v.modelBusy = false
	v.fetchingModels = false
	v.savingModel = false
}

func (v *View) cancelConnectWork() {
	v.connectGen++
	v.connecting = false
}

func (v *View) cancelAllWork() {
	v.cancelModelWork()
	v.cancelConnectWork()
}

func (v *View) nextConnectGen() uint64 {
	v.connectGen++
	return v.connectGen
}

func (v *View) dispatch(fn func()) {
	if v.store != nil {
		if d := v.store.Dispatcher(); d != nil {
			d(fn)
			return
		}
	}
	fn()
}

func (v *View) startLocalInBackground() {
	if v.store == nil || !v.store.LocalAvailable() || v.connecting {
		return
	}
	if v.gateway.Available() && v.snapshot.ActiveGatewayID == "local" {
		return
	}
	gen := v.nextConnectGen()
	v.connecting = true
	v.gatewayErr = ""
	if v.step == StepModel {
		v.modelErr = ""
	}
	res := v.store.ConnectLocal()
	go func() {
		r := <-res
		v.dispatch(func() {
			if v.connectGen != gen {
				return
			}
			v.connecting = false
			if r.Err == nil {
				_ = v.store.OpenMainChat(r.Value.ID)
				if v.active {
					v.Sync(v.store.Snapshot())
					v.refreshUI()
				}
				return
			}
			if !v.active {
				return
			}
			l := locales.In(v.locale)
			v.gatewayErr = l.OnboardLocalFailed()
			if v.step == StepModel {
				v.modelErr = l.OnboardLocalFailed()
			}
			v.refreshUI()
		})
	}()
}

func (v *View) pairRemote(l locales.Messages) {
	if v.store == nil || v.connecting {
		return
	}
	addr := strings.TrimSpace(v.remoteAddr)
	code := strings.TrimSpace(v.pairCode)
	if addr == "" || code == "" {
		return
	}
	v.pairEndpoint(addr, code, l)
}

func (v *View) pairEndpoint(endpoint, code string, l locales.Messages) {
	if v.store == nil || v.connecting {
		return
	}
	gen := v.nextConnectGen()
	v.connecting = true
	v.gatewayErr = ""
	v.scanErr = ""
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	res := v.store.PairWithCode(endpoint, protocol.PairingRequest{
		Code:       code,
		DeviceName: l.Brand(),
		Platform:   platform,
	})
	go func() {
		r := <-res
		v.dispatch(func() {
			if !v.active || v.connectGen != gen {
				return
			}
			v.connecting = false
			if r.Err != nil {
				v.gatewayErr = l.OnboardConnectFailed()
				v.refreshUI()
				return
			}
			v.pairCode = ""
			_ = v.store.OpenMainChat(r.Value.ID)
			v.Sync(v.store.Snapshot())
			v.goStep(StepAppearance)
		})
	}()
}

// HandlePairLink routes a picobot://pair deep link into onboarding while active.
func (v *View) HandlePairLink(raw string) {
	if !v.active {
		return
	}
	v.stopScanner()
	v.connecting = false
	v.pairLink(raw, locales.In(v.locale))
}

func (v *View) pairLink(raw string, l locales.Messages) {
	if v.store == nil || v.connecting {
		return
	}
	gen := v.nextConnectGen()
	v.connecting = true
	v.gatewayErr = ""
	v.scanErr = ""
	platform := runtime.GOOS
	if platform == "darwin" {
		platform = "macos"
	}
	res := v.store.PairWithLink(raw, l.Brand(), platform)
	go func() {
		r := <-res
		v.dispatch(func() {
			if !v.active || v.connectGen != gen {
				return
			}
			v.connecting = false
			if r.Err != nil {
				v.gatewayErr = l.OnboardConnectFailed()
				v.refreshUI()
				return
			}
			v.pairCode = ""
			_ = v.store.OpenMainChat(r.Value.ID)
			v.Sync(v.store.Snapshot())
			v.goStep(StepAppearance)
		})
	}()
}

func (v *View) startScanner() {
	v.stopScanner()
	v.scanStarted = true
	gen := v.scannerGen
	if v.StartQRScanner == nil {
		v.scanErr = locales.In(v.locale).OnboardMobileScanFailed()
		v.refreshUI()
		return
	}
	scanner, err := v.StartQRScanner(func(raw string) {
		v.dispatch(func() {
			if !v.active || v.step != StepGateway || v.scannerGen != gen {
				return
			}
			v.stopScanner()
			l := locales.In(v.locale)
			if _, _, ok := ParsePairLink(raw); !ok {
				v.scanErr = l.OnboardMobileScanInvalid()
				v.refreshUI()
				return
			}
			v.pairLink(raw, l)
		})
	})
	if err != nil {
		v.scanErr = locales.In(v.locale).OnboardMobileScanFailed()
		v.refreshUI()
		return
	}
	v.scanner = scanner
	v.scanErr = ""
	v.refreshUI()
}

func (v *View) stopScanner() {
	v.scannerGen++
	if v.scanner != nil {
		v.scanner.Close()
		v.scanner = nil
	}
}

func (v *View) discardCreatedProvider() {
	acctID := v.createdAcctID
	v.createdAcctID = ""
	if acctID == "" || v.store == nil || !v.gateway.Available() {
		return
	}
	ref := v.gateway
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		defer cancel()
		var impact protocol.ModelImpact
		tag, err := g.Request(ctx, "GET", "/v1/providers/"+url.PathEscape(acctID)+"/impact", nil, &impact, "")
		if err != nil || len(impact.References) > 0 {
			return nil, nil
		}
		route := "providers/" + url.PathEscape(acctID)
		if impact.PreviewID != "" {
			route += "?preview_id=" + url.QueryEscape(impact.PreviewID)
		}
		_ = g.ApplySettings(ctx, "DELETE", route, nil, tag)
		return nil, nil
	}, func(error) {
		cancel()
	})
}

func (v *View) loadModelState() {
	if v.store == nil || !v.gateway.Available() {
		return
	}
	ctx, gen := v.beginModelWork()
	v.modelBusy = true
	ref := v.gateway
	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		snap, err := g.Settings(ctx, "models")
		if err != nil {
			return nil, err
		}
		return func() {
			if v.modelGen != gen || !v.active {
				return
			}
			v.data = snap
			v.settingsLoaded = true
			preset := findPreset(v.providerID)
			if v.baseURL == "" {
				v.baseURL = v.resolveProtocolBase(preset)
			}
		}, nil
	}, func(err error) {
		if v.modelGen != gen || !v.active {
			return
		}
		v.modelBusy = false
		if err != nil && v.step == StepModel {
			v.modelErr = locales.In(v.locale).OnboardModelSaveFailed()
		}
		v.refreshUI()
	})
}

func (v *View) validateProviderInput(l locales.Messages, preset providerPreset) (string, string, bool) {
	base := strings.TrimSpace(v.baseURL)
	if base == "" {
		base = v.resolveProtocolBase(preset)
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		v.modelErr = l.OnboardModelNeedBase()
		return "", "", false
	}
	key := strings.TrimSpace(v.apiKey)
	if v.authMode == "api_key" && key == "" && v.createdAcctID == "" {
		v.modelErr = l.OnboardModelNeedKey()
		return "", "", false
	}
	if v.authMode == "oauth" && preset.ID == "anthropic" && strings.TrimSpace(v.oauthToken) == "" && !v.oauthReady {
		v.modelErr = l.OnboardModelNeedKey()
		return "", "", false
	}
	if v.authMode == "oauth" && preset.ID != "anthropic" && !v.oauthReady {
		v.modelErr = l.OnboardModelNeedKey()
		return "", "", false
	}
	return base, key, true
}

func (v *View) providerBody(l locales.Messages, preset providerPreset, base, key string) map[string]any {
	name := preset.Name
	if name == "" {
		name = l.OnboardProviderCustom()
	}
	body := map[string]any{
		"name":      name,
		"protocol":  preset.Protocol,
		"auth_type": v.authMode,
		"api_base":  base,
	}
	if v.authMode == "api_key" && key != "" {
		body["key_action"] = "replace"
		body["api_keys"] = []string{key}
	}
	return body
}

func findNewProviderID(before, after []protocol.AccountView, proto, base string) string {
	seen := make(map[string]bool, len(before))
	for _, a := range before {
		seen[a.ID] = true
	}
	for _, a := range after {
		if !seen[a.ID] {
			return a.ID
		}
	}
	normBase := strings.TrimRight(strings.TrimSpace(base), "/")
	for i := len(after) - 1; i >= 0; i-- {
		a := after[i]
		if a.Protocol == proto && strings.TrimRight(a.APIBase, "/") == normBase {
			return a.ID
		}
	}
	if len(after) > 0 {
		return after[len(after)-1].ID
	}
	return ""
}

func buildFetchedOptions(models []protocol.ModelView, accountID string) []fetchedOption {
	var chatOnly, fallback []fetchedOption
	for _, m := range models {
		if m.ProviderID != accountID {
			continue
		}
		label := m.UpstreamID
		if m.Name != "" && m.Name != m.UpstreamID {
			label = m.Name + " (" + m.UpstreamID + ")"
		}
		opt := fetchedOption{ID: m.ID, UpstreamID: m.UpstreamID, Label: label}
		if slices.Contains(m.Eligible, protocol.PurposeChat) || m.Evidence()[protocol.PurposeChat] {
			chatOnly = append(chatOnly, opt)
		} else {
			fallback = append(fallback, opt)
		}
	}
	if len(chatOnly) > 0 {
		return chatOnly
	}
	return fallback
}

func (v *View) fetchModels(l locales.Messages) {
	if v.store == nil || !v.gateway.Available() || v.modelBusy || v.savingModel {
		return
	}
	preset := findPreset(v.providerID)
	base, key, ok := v.validateProviderInput(l, preset)
	if !ok {
		return
	}
	v.modelErr = ""
	ctx, gen := v.beginModelWork()
	v.modelBusy = true
	v.fetchingModels = true
	ref := v.gateway
	existingAcct := v.createdAcctID
	body := v.providerBody(l, preset, base, key)

	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		snap, err := g.Settings(ctx, "models")
		if err != nil {
			return nil, err
		}
		acctID := existingAcct
		if acctID == "" {
			before := snap.Accounts
			if err := g.ApplySettings(ctx, "POST", "providers", body, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
			acctID = findNewProviderID(before, snap.Accounts, preset.Protocol, base)
			if acctID != "" {
				createdID, createdSnap := acctID, snap
				v.dispatch(func() {
					if v.modelGen == gen && v.active && v.gateway == ref && v.createdAcctID == "" {
						v.createdAcctID = createdID
						v.data = createdSnap
						v.settingsLoaded = true
					}
				})
			}
		} else {
			if err := g.ApplySettings(ctx, "PATCH", "providers/"+url.PathEscape(acctID), body, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
		}
		if acctID != "" {
			if err := g.ApplySettings(ctx, "POST", "providers/"+url.PathEscape(acctID)+"/refresh", nil, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
		}
		options := buildFetchedOptions(snap.Models, acctID)
		return func() {
			if v.modelGen != gen || !v.active {
				return
			}
			v.data = snap
			v.settingsLoaded = true
			v.createdAcctID = acctID
			v.fetchedModels = options
			v.fetchFailed = len(options) == 0
			if len(options) > 0 {
				v.selectedModel = options[0].ID
				v.modelInput = options[0].UpstreamID
			}
		}, nil
	}, func(err error) {
		if v.modelGen != gen || !v.active {
			return
		}
		v.modelBusy = false
		v.fetchingModels = false
		if err != nil {
			v.fetchFailed = true
			v.modelErr = l.OnboardModelSaveFailed()
		}
		v.refreshUI()
	})
}

func (v *View) startOAuth(l locales.Messages) {
	if v.store == nil || !v.gateway.Available() || v.modelBusy || v.savingModel {
		return
	}
	preset := findPreset(v.providerID)
	base := strings.TrimSpace(v.baseURL)
	if base == "" {
		base = v.resolveProtocolBase(preset)
	}
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") {
		v.modelErr = l.OnboardModelNeedBase()
		return
	}
	v.modelErr = ""
	ctx, gen := v.beginModelWork()
	v.modelBusy = true
	ref := v.gateway
	existingAcct := v.createdAcctID
	body := v.providerBody(l, preset, base, "")

	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		snap, err := g.Settings(ctx, "models")
		if err != nil {
			return nil, err
		}
		acctID := existingAcct
		if acctID == "" {
			before := snap.Accounts
			if err := g.ApplySettings(ctx, "POST", "providers", body, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
			acctID = findNewProviderID(before, snap.Accounts, preset.Protocol, base)
			if acctID != "" {
				createdID, createdSnap := acctID, snap
				v.dispatch(func() {
					if v.modelGen == gen && v.active && v.gateway == ref && v.createdAcctID == "" {
						v.createdAcctID = createdID
						v.data = createdSnap
						v.settingsLoaded = true
					}
				})
			}
		} else {
			if err := g.ApplySettings(ctx, "PATCH", "providers/"+url.PathEscape(acctID), body, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
		}
		var flow client.OAuthFlow
		_, err = g.Request(ctx, "POST", "/v1/oauth/login", map[string]string{
			"provider_id": acctID,
			"method":      "device_code",
		}, &flow, snap.ETag)
		if err != nil {
			return nil, err
		}
		return func() {
			if v.modelGen != gen || !v.active {
				return
			}
			v.data = snap
			v.settingsLoaded = true
			v.createdAcctID = acctID
			v.oauthFlow = flow
			if flow.Status == "success" {
				v.oauthFlow = client.OAuthFlow{}
				v.oauthReady = true
			} else {
				v.openOAuthURL()
			}
		}, nil
	}, func(err error) {
		if v.modelGen != gen || !v.active {
			return
		}
		v.modelBusy = false
		if err != nil {
			v.modelErr = l.OnboardModelSaveFailed()
		}
		v.refreshUI()
	})
}

func (v *View) openOAuthURL() {
	if v.OpenURL == nil {
		return
	}
	target := v.oauthFlow.AuthURL
	if target == "" {
		target = v.oauthFlow.VerifyURL
	}
	u, err := url.Parse(target)
	if err == nil && u.Scheme == "https" && u.User == nil && u.Hostname() != "" {
		go func() { _ = v.OpenURL(target) }()
	}
}

func (v *View) pollOAuth(l locales.Messages) {
	if v.store == nil || !v.gateway.Available() || v.oauthFlow.ID == "" || v.modelBusy {
		return
	}
	ctx, gen := v.beginModelWork()
	v.modelBusy = true
	flowID := v.oauthFlow.ID
	tag := v.data.ETag
	ref := v.gateway
	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		var flow client.OAuthFlow
		_, err := g.Request(ctx, "POST", "/v1/oauth/flows/"+url.PathEscape(flowID)+"/poll", nil, &flow, tag)
		if err != nil {
			return nil, err
		}
		return func() {
			if v.modelGen != gen || !v.active {
				return
			}
			v.oauthFlow = flow
			switch flow.Status {
			case "success":
				v.oauthFlow = client.OAuthFlow{}
				v.oauthReady = true
			case "error", "expired":
				v.oauthFlow = client.OAuthFlow{}
				v.modelErr = l.OnboardModelSaveFailed()
			}
		}, nil
	}, func(err error) {
		if v.modelGen != gen || !v.active {
			return
		}
		v.modelBusy = false
		if err != nil {
			v.modelErr = l.OnboardModelSaveFailed()
		}
		v.refreshUI()
	})
}

func (v *View) saveModelAndFinish(l locales.Messages) {
	if v.store == nil || !v.gateway.Available() {
		v.modelErr = l.OnboardLocalFailed()
		return
	}
	preset := findPreset(v.providerID)
	base, key, ok := v.validateProviderInput(l, preset)
	if !ok {
		return
	}
	upstreamID := strings.TrimSpace(v.modelInput)
	selectedID := v.selectedModel
	if selectedID == "" && upstreamID == "" {
		if v.authMode != "oauth" && preset.SupportsFetch && !v.fetchFailed {
			v.modelErr = l.OnboardModelFetchPrompt()
		} else {
			v.modelErr = l.OnboardModelNeedID()
		}
		return
	}

	v.modelErr = ""
	ctx, gen := v.beginModelWork()
	v.modelBusy = true
	v.savingModel = true
	ref := v.gateway
	existingAcct := v.createdAcctID
	authMode := v.authMode
	oauthToken := strings.TrimSpace(v.oauthToken)
	body := v.providerBody(l, preset, base, key)

	v.store.SettingsWork(ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		snap, err := g.Settings(ctx, "models")
		if err != nil {
			return nil, err
		}
		acctID := existingAcct
		if acctID == "" {
			before := snap.Accounts
			if err := g.ApplySettings(ctx, "POST", "providers", body, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
			acctID = findNewProviderID(before, snap.Accounts, preset.Protocol, base)
			if acctID != "" {
				createdID, createdSnap := acctID, snap
				v.dispatch(func() {
					if v.modelGen == gen && v.active && v.gateway == ref && v.createdAcctID == "" {
						v.createdAcctID = createdID
						v.data = createdSnap
						v.settingsLoaded = true
					}
				})
			}
		} else {
			if err := g.ApplySettings(ctx, "PATCH", "providers/"+url.PathEscape(acctID), body, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
		}

		// Complete Anthropic token OAuth if entered inline.
		if authMode == "oauth" && preset.ID == "anthropic" && oauthToken != "" {
			if err := g.ApplySettings(ctx, "POST", "oauth/login", map[string]string{
				"provider_id": acctID,
				"method":      "token",
				"token":       oauthToken,
			}, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
		}

		// Locate or create the requested model under this provider account.
		var target *protocol.ModelView
		for i := range snap.Models {
			m := &snap.Models[i]
			if selectedID != "" && m.ID == selectedID {
				target = m
				break
			}
			if m.ProviderID == acctID && strings.EqualFold(m.UpstreamID, upstreamID) {
				target = m
				break
			}
		}
		if target == nil && acctID != "" && upstreamID != "" {
			if err := g.ApplySettings(ctx, "POST", "providers/"+url.PathEscape(acctID)+"/models", map[string]string{
				"name":        upstreamID,
				"upstream_id": upstreamID,
			}, snap.ETag); err != nil {
				return nil, err
			}
			snap, err = g.Settings(ctx, "models")
			if err != nil {
				return nil, err
			}
			for i := range snap.Models {
				m := &snap.Models[i]
				if m.ProviderID == acctID && strings.EqualFold(m.UpstreamID, upstreamID) {
					target = m
					break
				}
			}
		}
		if target == nil {
			return nil, &client.APIError{Code: "model_not_found", Status: 404}
		}

		// Ensure the model is enabled and chat-eligible before setting it as default.
		patch := map[string]any{"enabled": true}
		if !target.Metadata.HasCapabilities() && !slices.Contains(target.Eligible, protocol.PurposeChat) {
			patch["capability_overrides"] = protocol.ModelOverrides{
				Input:  []string{"text"},
				Output: []string{"text"},
			}
		}
		if err := g.ApplySettings(ctx, "PATCH", "models/by-id/"+url.PathEscape(target.ID), patch, snap.ETag); err != nil {
			return nil, err
		}
		snap, err = g.Settings(ctx, "models")
		if err != nil {
			return nil, err
		}
		if err := g.ApplySettings(ctx, "PUT", "models/default-chain", client.DefaultChain{
			DefaultModel:  target.ID,
			FallbackChain: []string{},
		}, snap.ETag); err != nil {
			return nil, err
		}
		return func() {
			if v.modelGen != gen || !v.active {
				return
			}
			v.createdAcctID = ""
			v.complete()
		}, nil
	}, func(err error) {
		if v.modelGen != gen || !v.active {
			return
		}
		v.modelBusy = false
		v.savingModel = false
		if err != nil {
			v.modelErr = l.OnboardModelSaveFailed()
		}
		v.refreshUI()
	})
}
