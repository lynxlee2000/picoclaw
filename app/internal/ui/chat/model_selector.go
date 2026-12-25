package chat

import (
	"context"
	"slices"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/modelpicker"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type chatModelState struct {
	picker        modelpicker.State
	data          client.ChatModelSnapshot
	sessions      map[conversation]protocol.SessionSettings
	sessionMutGen map[conversation]uint64
	gen           uint64
	sessionGen    uint64
	saving        bool
	loadedForGW   string
}

func (s *chatModelState) resetForGateway() {
	s.picker.Open = false
	s.data = client.ChatModelSnapshot{}
	s.loadedForGW = ""
	s.saving = false
	s.gen++
	s.sessionGen++
}

func (s *chatModelState) bumpSessionMut(conv conversation) uint64 {
	if s.sessionMutGen == nil {
		s.sessionMutGen = make(map[conversation]uint64)
	}
	s.sessionMutGen[conv]++
	return s.sessionMutGen[conv]
}

func modelPickerLabels(l locales.Messages) modelpicker.Labels {
	return modelpicker.Labels{
		TriggerLabel:        l.ModelPickerTrigger(),
		Placeholder:         l.ModelPickerSearch(),
		AllProviders:        l.ModelPickerAll(),
		Favorites:           l.ModelPickerFavorites(),
		AddProvider:         l.ModelPickerAddProvider(),
		ShowMore:            l.ModelPickerShowMore(),
		ShowLess:            l.ModelPickerShowLess(),
		NoModels:            l.ModelPickerNoModels(),
		NoFavorites:         l.ModelPickerNoFavorites(),
		ClearOption:         l.PrefNotSet(),
		OptionsTitle:        l.ModelPickerOptions(),
		ThinkingTitle:       l.ModelPickerThinking(),
		ThinkingAuto:        l.PrefAuto(),
		ThinkingUnsupported: l.ModelPickerThinkingUnsupported(),
		ThinkingChoices: map[string]string{
			"off":      l.PrefEffortOff(),
			"none":     l.PrefEffortOff(),
			"minimal":  l.PrefEffortMinimal(),
			"low":      l.PrefEffortLow(),
			"medium":   l.PrefEffortMedium(),
			"high":     l.PrefEffortHigh(),
			"xhigh":    l.PrefEffortXHigh(),
			"max":      l.PrefEffortMax(),
			"adaptive": l.PrefEffortAdaptive(),
		},
		SecurityTitle:       l.ModelPickerSecurity(),
		SecurityReadOnly:    l.ModelPickerSecurityReadOnly(),
		SecurityReadOnlySub: l.ModelPickerSecurityReadOnlySub(),
		SecurityDefault:     l.ModelPickerSecurityDefault(),
		SecurityDefaultSub:  l.ModelPickerSecurityDefaultSub(),
		SecurityFull:        l.ModelPickerSecurityFull(),
		SecurityFullSub:     l.ModelPickerSecurityFullSub(),
		FavoriteToggle:      l.ModelPickerFavoriteToggle(),
	}
}

func (p *Pane) activeSessionSettings() protocol.SessionSettings {
	if p.modelState.sessions == nil {
		return protocol.SessionSettings{}
	}
	return p.modelState.sessions[p.current]
}

func (p *Pane) setActiveSessionSettings(next protocol.SessionSettings) {
	if p.modelState.sessions == nil {
		p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
	}
	p.modelState.sessions[p.current] = next
}

func (p *Pane) effectiveChatModelID() string {
	if id := p.activeSessionSettings().ModelID; id != "" {
		return id
	}
	return p.modelState.data.DefaultModel
}

func (p *Pane) effectiveModelDefaultThinking(modelID string) string {
	for i := range p.modelState.data.Models {
		m := &p.modelState.data.Models[i]
		if m.ID == modelID && m.EffectiveParams.ThinkingLevel != nil {
			return *m.EffectiveParams.ThinkingLevel
		}
	}
	return ""
}

func (p *Pane) modelSupportsThinkingChoice(modelID, level string) bool {
	if level == "" {
		return true
	}
	for i := range p.modelState.data.Models {
		m := &p.modelState.data.Models[i]
		if m.ID == modelID {
			if rule, ok := m.ParameterRules["thinking_level"]; ok {
				return slices.Contains(rule.Choices, level)
			}
			return false
		}
	}
	return false
}

func (p *Pane) refreshModelState() {
	if !p.gateway.Available() {
		p.modelState.resetForGateway()
		return
	}
	ref := p.gateway
	conv := p.current
	p.modelState.gen++
	gen := p.modelState.gen
	mutGen := p.modelState.sessionMutGen[conv]
	p.store.SettingsWork(p.ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		snap, err := g.ChatModelState(ctx, conv.chat)
		if err != nil {
			return nil, err
		}
		return func() {
			if p.modelState.gen != gen || p.gateway != ref {
				return
			}
			sameGW := p.modelState.loadedForGW == ref.ID
			next := snap
			if sameGW {
				if !snap.HasDefault {
					next.DefaultModel = p.modelState.data.DefaultModel
					next.HasDefault = p.modelState.data.HasDefault
				}
				if !snap.HasPolicy {
					next.SecurityPolicy = p.modelState.data.SecurityPolicy
					next.PolicyETag = p.modelState.data.PolicyETag
					next.HasPolicy = p.modelState.data.HasPolicy
				}
			}
			p.modelState.data = next
			p.modelState.loadedForGW = ref.ID
			if conv.chat != "" && snap.HasSession && p.modelState.sessionMutGen[conv] == mutGen {
				if p.modelState.sessions == nil {
					p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
				}
				p.modelState.sessions[conv] = snap.Session
			}
		}, nil
	}, func(error) {})
}

func (p *Pane) refreshSessionModelSettings() {
	p.modelState.picker.Open = false
	if !p.gateway.Available() || p.current.chat == "" {
		return
	}
	if p.modelState.loadedForGW != p.gateway.ID {
		p.refreshModelState()
		return
	}
	ref := p.gateway
	conv := p.current
	p.modelState.sessionGen++
	gen := p.modelState.sessionGen
	mutGen := p.modelState.sessionMutGen[conv]
	p.store.SettingsWork(p.ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		settings, err := g.SessionSettings(ctx, conv.chat)
		if err != nil {
			return nil, err
		}
		return func() {
			if p.modelState.sessionGen != gen || p.gateway != ref || p.modelState.sessionMutGen[conv] != mutGen {
				return
			}
			if p.modelState.sessions == nil {
				p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
			}
			p.modelState.sessions[conv] = settings
		}, nil
	}, func(error) {})
}

func (p *Pane) selectChatModel(modelID string) {
	if !p.gateway.Available() || p.current.chat == "" {
		return
	}
	prev := p.activeSessionSettings()
	next := prev
	if modelID == p.modelState.data.DefaultModel {
		next.ModelID = ""
	} else {
		next.ModelID = modelID
	}
	patch := protocol.SessionSettingsPatch{ModelID: &next.ModelID}
	if next.ThinkingLevel != "" && !p.modelSupportsThinkingChoice(modelID, next.ThinkingLevel) {
		next.ThinkingLevel = ""
		patch.ThinkingLevel = &next.ThinkingLevel
	}
	p.setActiveSessionSettings(next)

	ref := p.gateway
	conv := p.current
	mutGen := p.modelState.bumpSessionMut(conv)
	p.store.SettingsWork(p.ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		saved, err := g.UpdateSessionSettings(ctx, conv.chat, patch)
		if err != nil {
			return nil, err
		}
		return func() {
			if p.gateway == ref && p.modelState.sessionMutGen[conv] == mutGen {
				if p.modelState.sessions == nil {
					p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
				}
				p.modelState.sessions[conv] = saved
			}
		}, nil
	}, func(err error) {
		if err != nil && p.gateway == ref && p.modelState.sessionMutGen[conv] == mutGen {
			if p.modelState.sessions == nil {
				p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
			}
			p.modelState.sessions[conv] = prev
			p.notify(err.Error())
		}
	})
}

func (p *Pane) selectChatThinking(level string) {
	if !p.gateway.Available() || p.current.chat == "" {
		return
	}
	prev := p.activeSessionSettings()
	next := prev
	next.ThinkingLevel = level
	p.setActiveSessionSettings(next)

	ref := p.gateway
	conv := p.current
	mutGen := p.modelState.bumpSessionMut(conv)
	patch := protocol.SessionSettingsPatch{ThinkingLevel: &level}
	p.store.SettingsWork(p.ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		saved, err := g.UpdateSessionSettings(ctx, conv.chat, patch)
		if err != nil {
			return nil, err
		}
		return func() {
			if p.gateway == ref && p.modelState.sessionMutGen[conv] == mutGen {
				if p.modelState.sessions == nil {
					p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
				}
				p.modelState.sessions[conv] = saved
			}
		}, nil
	}, func(err error) {
		if err != nil && p.gateway == ref && p.modelState.sessionMutGen[conv] == mutGen {
			if p.modelState.sessions == nil {
				p.modelState.sessions = make(map[conversation]protocol.SessionSettings)
			}
			p.modelState.sessions[conv] = prev
			p.notify(err.Error())
		}
	})
}

func (p *Pane) selectGlobalSecurityPolicy(policy string, l locales.Messages) {
	if !p.gateway.Available() || p.modelState.saving {
		return
	}
	prev := p.modelState.data.SecurityPolicy.Policy
	p.modelState.data.SecurityPolicy.Policy = policy
	p.modelState.saving = true
	ref := p.gateway
	etag := p.modelState.data.PolicyETag
	p.store.SettingsWork(p.ctx, ref, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		if err := g.UpdateSecurityPolicy(ctx, policy, etag); err != nil {
			return nil, err
		}
		return func() {
			if p.gateway != ref {
				return
			}
			p.modelState.saving = false
			p.notify(l.ModelPickerSecuritySaved())
			p.refreshModelState()
		}, nil
	}, func(err error) {
		if p.gateway == ref {
			p.modelState.saving = false
			if err != nil {
				p.modelState.data.SecurityPolicy.Policy = prev
				p.notify(err.Error())
				p.refreshModelState()
			}
		}
	})
}

func (p *Pane) favoriteModels() []string {
	if p.Prefs == nil {
		return nil
	}
	return p.Prefs.Value.FavoriteModels
}

func (p *Pane) handleFavoriteShortcuts(c *ui.Context, l locales.Messages) {
	if p.phone || !p.gateway.Available() || p.current.chat == "" || p.Prefs == nil || len(p.modelState.data.Models) == 0 {
		return
	}
	favs := p.Prefs.Value.FavoriteModels
	if len(favs) == 0 {
		return
	}
	eligibleFavs := make([]protocol.ModelView, 0, 4)
	for _, id := range favs {
		for i := range p.modelState.data.Models {
			m := p.modelState.data.Models[i]
			if m.ID == id && slices.Contains(m.Eligible, protocol.PurposeChat) {
				eligibleFavs = append(eligibleFavs, m)
				break
			}
		}
		if len(eligibleFavs) >= 4 {
			break
		}
	}
	for i, m := range eligibleFavs {
		if navigation.FavoriteModelShortcuts[i].Pressed(c) {
			p.selectChatModel(m.ID)
			p.notify(modelpicker.ModelTitle(m))
			return
		}
	}
}

func (p *Pane) modelPickerControl(c *ui.Context, palette theme.Palette, l locales.Messages, narrow bool) {
	if !p.gateway.Available() || len(p.modelState.data.Models) == 0 {
		p.modelState.picker.Open = false
		return
	}
	hasChatModel := false
	for i := range p.modelState.data.Models {
		if slices.Contains(p.modelState.data.Models[i].Eligible, protocol.PurposeChat) {
			hasChatModel = true
			break
		}
	}
	if !hasChatModel {
		p.modelState.picker.Open = false
		return
	}
	activeModel := p.effectiveChatModelID()
	sess := p.activeSessionSettings()
	var toggleFav func(string)
	if p.Prefs != nil {
		toggleFav = p.Prefs.ToggleFavoriteModel
	}
	canEditSecurity := p.modelState.data.HasPolicy && p.modelState.data.SecurityPolicy.CanManage
	features := modelpicker.ChatFeatures()
	features.SecurityFooter = canEditSecurity
	p.modelState.picker.View(c, modelpicker.Options{
		Features:           features,
		Labels:             modelPickerLabels(l),
		Palette:            palette,
		Accounts:           p.modelState.data.Accounts,
		Models:             p.modelState.data.Models,
		Purpose:            protocol.PurposeChat,
		SelectedModelID:    activeModel,
		SelectedThinking:   sess.ThinkingLevel,
		EffectiveThinking:  p.effectiveModelDefaultThinking(activeModel),
		SecurityPolicy:     p.modelState.data.SecurityPolicy.Policy,
		CanManageSecurity:  canEditSecurity && !p.modelState.saving,
		Favorites:          p.favoriteModels(),
		Compact:            p.phone || narrow,
		CloseOnModelSelect: false,
		BorderlessTrigger:  true,
		OnSelectModel:      p.selectChatModel,
		OnSelectThinking:   p.selectChatThinking,
		OnSelectSecurity:   func(pol string) { p.selectGlobalSecurityPolicy(pol, l) },
		OnToggleFavorite:   toggleFav,
		OnAddProvider:      p.OpenModelSettings,
	})
}
