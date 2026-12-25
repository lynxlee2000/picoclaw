package controlapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/channels"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/controlapi/sessionview"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/session"
)

func pageSize(r *http.Request, fallback, maximum int) int {
	n, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || n < 1 {
		return fallback
	}
	return min(n, maximum)
}

func (s *server) sessionSummary(meta memory.SessionMeta) protocol.SessionSummary {
	var scope session.SessionScope
	_ = json.Unmarshal(meta.Scope, &scope)
	chat := scope.ChatID()
	cfg := s.options.Agent.GetConfig()
	transport := scope.ChannelType()
	if cfg.Channels.Get(scope.Channel) != nil {
		transport = cfg.Channels.TypeOf(scope.Channel)
	}
	if publicID := channels.SessionCapabilitiesFor(nil, transport).PublicChatID; publicID != nil {
		chat = publicID(chat)
	}
	return protocol.SessionSummary{
		Key:        meta.Key,
		Title:      session.Title(meta, ""),
		ChatID:     chat,
		Channel:    scope.Channel,
		Transport:  transport,
		UpdatedAt:  meta.UpdatedAt,
		Count:      meta.MessageCount,
		ForkedFrom: meta.ForkedFrom,
		ForkIndex:  meta.ForkIndex,
	}
}

func (s *server) backends() []*session.JSONLBackend {
	registry := s.options.Agent.GetRegistry()
	var stores []*session.JSONLBackend
	seen := make(map[*memory.JSONLStore]bool)
	for _, id := range registry.ListAgentIDs() {
		if instance, ok := registry.GetAgent(id); ok {
			if backend, ok := instance.Sessions.(*session.JSONLBackend); ok {
				if store := backend.JSONLStore(); store != nil && !seen[store] {
					seen[store] = true
					stores = append(stores, backend)
				}
			}
		}
	}
	return stores
}

func (s *server) findSession(ctx context.Context, key string) (*session.JSONLBackend, string, error) {
	for _, backend := range s.backends() {
		canonical, found, err := backend.JSONLStore().ResolveSessionKey(ctx, key)
		if err != nil {
			return nil, "", err
		}
		if found {
			return backend, canonical, nil
		}
	}
	return nil, "", os.ErrNotExist
}

func (s *server) mountSessions(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions", s.listSessions)
	mux.HandleFunc("GET /v1/sessions/search", s.listSessions)
	mux.HandleFunc("GET /v1/sessions/{id}", s.sessionDetail)
	mux.HandleFunc("GET /v1/sessions/{id}/usage", s.sessionUsage)
	mux.HandleFunc("GET /v1/sessions/{id}/settings", s.getSessionSettings)
	mux.HandleFunc("PATCH /v1/sessions/{id}/settings", s.patchSessionSettings)
	mux.HandleFunc("GET "+protocol.ChatSettingsRoute, s.getSessionSettings)
	mux.HandleFunc("PATCH "+protocol.ChatSettingsRoute, s.patchSessionSettings)
	mux.HandleFunc("POST /v1/sessions/{id}/fork", s.forkSession)
	mux.HandleFunc("POST /v1/sessions/{id}/stop", s.stopSession)
	mux.HandleFunc("POST "+protocol.StopChatRoute, s.stopSession)
	mux.HandleFunc("DELETE /v1/sessions/{id}", s.deleteSession)
}

func (s *server) listSessions(w http.ResponseWriter, r *http.Request) {
	if chatID := r.URL.Query().Get(protocol.ChatIDQuery); chatID != "" {
		s.picoSession(w, r, chatID)
		return
	}
	limit := pageSize(r, 100, 500)
	query := r.URL.Query().Get("q")
	items := make([]protocol.SessionSummary, 0)
	for _, b := range s.backends() {
		var metas []memory.SessionMeta
		var err error
		if query == "" {
			metas, err = b.JSONLStore().ListSessionMetas(r.Context())
		} else {
			metas, err = b.JSONLStore().SearchSessions(r.Context(), query, limit)
		}
		if err != nil {
			s.problemDetail(w, http.StatusInternalServerError, "session_read_failed", err.Error())
			return
		}
		for _, meta := range metas {
			items = append(items, s.sessionSummary(meta))
		}
	}
	slices.SortStableFunc(items, func(a, b protocol.SessionSummary) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	respond(w, http.StatusOK, items[:min(limit, len(items))])
}

// Lookups and control commands use the same routing identity as an incoming
// chat, even before a new conversation has written its first message.
func (s *server) chatKey(w http.ResponseWriter, chatID string) (string, bool) {
	if chatID == "" || chatID == "*" || len(chatID) > 256 || strings.TrimSpace(chatID) != chatID {
		s.problemDetail(w, http.StatusBadRequest, "invalid_pico_chat_id", "Invalid Pico chat ID.")
		return "", false
	}
	key, _, err := s.options.Agent.SessionFor(pico.ConfiguredSessionMessage(s.options.Agent.GetConfig(), chatID))
	if err != nil {
		s.sessionError(w, err)
		return "", false
	}
	return key, true
}

func (s *server) picoSession(w http.ResponseWriter, r *http.Request, chatID string) {
	key, ok := s.chatKey(w, chatID)
	if !ok {
		return
	}
	b, canonical, err := s.findSession(r.Context(), key)
	if errors.Is(err, os.ErrNotExist) {
		respond(w, http.StatusOK, []protocol.SessionSummary{})
		return
	}
	if err != nil {
		s.sessionError(w, err)
		return
	}
	meta, err := b.JSONLStore().GetSessionMeta(r.Context(), canonical)
	if err != nil {
		s.sessionError(w, err)
		return
	}
	item := s.sessionSummary(meta)
	item.ChatID = chatID
	respond(w, http.StatusOK, []protocol.SessionSummary{item})
}

func (s *server) sessionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.problemDetail(w, http.StatusNotFound, "session_not_found", "The session does not exist.")
	case errors.Is(err, agent.ErrSessionBusy):
		s.problemDetail(w, http.StatusConflict, "session_busy", "The session has an active turn.")
	case errors.Is(err, agent.ErrTurnChanged):
		s.problemDetail(w, http.StatusConflict, protocol.ErrTurnChanged, "The requested turn is no longer active.")
	case errors.Is(err, memory.ErrInvalidFork):
		s.problemDetail(
			w,
			http.StatusBadRequest,
			"invalid_fork",
			"The requested fork point is outside the session history.",
		)
	case errors.Is(err, context.DeadlineExceeded):
		s.problemDetail(w, http.StatusConflict, "session_busy", "The session has an active turn.")
	default:
		s.problemDetail(w, http.StatusInternalServerError, "session_operation_failed", err.Error())
	}
}

func (s *server) sessionDetail(w http.ResponseWriter, r *http.Request) {
	b, key, err := s.findSession(r.Context(), r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	before := -1
	if vl := r.URL.Query().Get("before"); vl != "" {
		before, err = strconv.Atoi(vl)
		if err != nil || before < 0 {
			s.problemDetail(w, http.StatusBadRequest, "invalid_before", "Before must be a non-negative message index.")
			return
		}
	}
	meta, page, err := b.JSONLStore().GetSessionPage(r.Context(), key, before, pageSize(r, 100, 500))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	result := protocol.SessionDetail{
		SessionSummary: s.sessionSummary(meta),
		NextBefore:     page.Start,
		HistoryEpoch:   meta.HistoryEpoch,
	}
	caps := channels.SessionCapabilitiesFor(nil, result.ChatTransport())
	activity := caps.StructuredActivity() && hasScope(principalFrom(r).Device, "chat")
	query := r.URL.Query()
	view := sessionview.Options{
		A2UI:        activity,
		Attachments: caps.Attachments(),
		Thoughts:    activity && query.Get("include_thoughts") == "1",
		Tools:       activity && query.Get("include_tools") == "1",
		Usage:       activity && query.Get("include_usage") == "1",
	}
	result.Messages = view.Messages(page.Rows)
	respond(w, http.StatusOK, result)
}

func (s *server) sessionUsage(w http.ResponseWriter, r *http.Request) {
	b, key, err := s.findSession(r.Context(), r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	summary, err := b.SessionUsage(r.Context(), key)
	if err != nil {
		s.sessionError(w, err)
		return
	}
	result := protocol.SessionUsage{UsageTotals: protocol.UsageTotals(summary.Totals)}
	for _, model := range summary.Models {
		result.Models = append(
			result.Models,
			protocol.ModelUsage{Model: model.Model, UsageTotals: protocol.UsageTotals(model.Totals)},
		)
	}
	respond(w, http.StatusOK, result)
}

func (s *server) backendForScope(rawScope json.RawMessage) *session.JSONLBackend {
	var parsed session.SessionScope
	if err := json.Unmarshal(rawScope, &parsed); err != nil || parsed.AgentID == "" {
		return nil
	}
	registry := s.options.Agent.GetRegistry()
	if instance, ok := registry.GetAgent(parsed.AgentID); ok && instance != nil {
		if backend, ok := instance.Sessions.(*session.JSONLBackend); ok && backend.JSONLStore() != nil {
			return backend
		}
	}
	return nil
}

func (s *server) forkSession(w http.ResponseWriter, r *http.Request) {
	var request struct {
		AtIndex *int   `json:"at_index"`
		Title   string `json:"title"`
	}
	if !readJSON(w, r, &request) {
		return
	}
	if len(request.Title) > 256 {
		s.problemDetail(w, http.StatusBadRequest, "invalid_title", "Session titles can be at most 256 bytes.")
		return
	}
	b, key, err := s.findSession(r.Context(), r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	at := -1
	if request.AtIndex != nil {
		at = *request.AtIndex
	}
	chatID := strings.ToLower(rand.Text())
	newKey, scope, err := s.options.Agent.SessionFor(pico.ConfiguredSessionMessage(s.options.Agent.GetConfig(), chatID))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	dest := s.backendForScope(scope)
	if dest == nil {
		dest = b
	}
	if forkErr := b.JSONLStore().ForkSessionTo(
		r.Context(), dest.JSONLStore(), key, at, newKey, request.Title, scope,
	); forkErr != nil {
		s.sessionError(w, forkErr)
		return
	}
	s.publish(events.KindControlSessionUpdated, map[string]string{"key": newKey})
	meta, err := dest.JSONLStore().GetSessionMeta(r.Context(), newKey)
	if err != nil {
		s.sessionError(w, err)
		return
	}
	summary := s.sessionSummary(meta)
	summary.ChatID = chatID
	respond(w, http.StatusCreated, summary)
}

func (s *server) stopSession(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("id")
	if key == "" {
		var ok bool
		key, ok = s.chatKey(w, r.URL.Query().Get(protocol.ChatIDQuery))
		if !ok {
			return
		}
	}
	if _, canonical, err := s.findSession(r.Context(), key); err == nil {
		key = canonical
	} else if !errors.Is(err, os.ErrNotExist) {
		s.sessionError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.options.Agent.StopTurnAndWait(ctx, key, r.URL.Query().Get(protocol.TurnIDQuery)); err != nil {
		s.sessionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) deleteSession(w http.ResponseWriter, r *http.Request) {
	b, key, err := s.findSession(r.Context(), r.PathValue("id"))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.options.Agent.DeleteSession(ctx, b, key, r.URL.Query().Get("force") == "true"); err != nil {
		s.sessionError(w, err)
		return
	}
	s.publish(events.KindControlSessionDeleted, map[string]string{"key": key})
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) resolveSettingsSessionKey(w http.ResponseWriter, r *http.Request, requireExisting bool) (string, bool) {
	key := r.PathValue("id")
	if key == "" {
		var ok bool
		key, ok = s.chatKey(w, r.URL.Query().Get(protocol.ChatIDQuery))
		if !ok {
			return "", false
		}
	} else if len(key) > 256 || strings.ContainsAny(key, "\x00\r\n") {
		problem(w, http.StatusBadRequest, "invalid_session_id")
		return "", false
	}
	if _, canonical, err := s.findSession(r.Context(), key); err == nil {
		key = canonical
	} else if !errors.Is(err, os.ErrNotExist) {
		s.sessionError(w, err)
		return "", false
	} else if requireExisting {
		problem(w, http.StatusNotFound, "session_not_found")
		return "", false
	}
	return key, true
}

func (s *server) getSessionSettings(w http.ResponseWriter, r *http.Request) {
	key, ok := s.resolveSettingsSessionKey(w, r, false)
	if !ok {
		return
	}
	modelID, thinking := s.options.Agent.SessionSettings(key)
	respond(w, http.StatusOK, protocol.SessionSettings{
		ModelID:       modelID,
		ThinkingLevel: thinking,
	})
}

func (s *server) patchSessionSettings(w http.ResponseWriter, r *http.Request) {
	// /v1/sessions/{id}/settings requires an existing session; /v1/chat/settings
	// allows setting initial preferences before the first message of a new chat.
	requireExisting := r.PathValue("id") != ""
	key, ok := s.resolveSettingsSessionKey(w, r, requireExisting)
	if !ok {
		return
	}
	var patch protocol.SessionSettingsPatch
	if !readJSON(w, r, &patch) {
		return
	}
	if !requireExisting && s.options.Agent != nil {
		// Cap unmaterialized pre-creation overrides so a chat client cannot
		// exhaust memory or pin models via unbounded random chat IDs.
		const maxPreCreationOverrides = 64
		if s.options.Agent.SessionOverrideCount() >= maxPreCreationOverrides {
			if existingModel, existingThinking := s.options.Agent.SessionSettings(key); existingModel == "" && existingThinking == "" {
				problem(w, http.StatusTooManyRequests, "session_overrides_limit_reached")
				return
			}
		}
	}
	if err := s.options.Agent.SetSessionSettings(key, patch.ModelID, patch.ThinkingLevel); err != nil {
		s.problemDetail(w, http.StatusBadRequest, "invalid_session_settings", err.Error())
		return
	}
	modelID, thinking := s.options.Agent.SessionSettings(key)
	respond(w, http.StatusOK, protocol.SessionSettings{
		ModelID:       modelID,
		ThinkingLevel: thinking,
	})
}
