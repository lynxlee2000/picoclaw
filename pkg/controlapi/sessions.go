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
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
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

func sessionSummary(meta memory.SessionMeta) protocol.SessionSummary {
	var scope session.SessionScope
	_ = json.Unmarshal(meta.Scope, &scope)
	chat := scope.Values["chat"]
	if scope.Channel == "pico" {
		chat = strings.TrimPrefix(strings.TrimPrefix(chat, "direct:"), "pico:")
	}
	return protocol.SessionSummary{Key: meta.Key, Title: meta.ForkTitle, ChatID: chat,
		Channel: scope.Channel, UpdatedAt: meta.UpdatedAt, Count: meta.Count, ForkedFrom: meta.ForkedFrom, ForkIndex: meta.ForkIndex}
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
	mux.HandleFunc("POST /v1/sessions/{id}/fork", s.forkSession)
	mux.HandleFunc("POST /v1/sessions/{id}/stop", s.stopSession)
	mux.HandleFunc("DELETE /v1/sessions/{id}", s.deleteSession)
}

func (s *server) listSessions(w http.ResponseWriter, r *http.Request) {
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
			items = append(items, sessionSummary(meta))
		}
	}
	slices.SortStableFunc(items, func(a, b protocol.SessionSummary) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	respond(w, http.StatusOK, items[:min(limit, len(items))])
}

func (s *server) sessionError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.problemDetail(w, http.StatusNotFound, "session_not_found", "The session does not exist.")
	case errors.Is(err, agent.ErrSessionBusy):
		s.problemDetail(w, http.StatusConflict, "session_busy", "The session has an active turn.")
	case errors.Is(err, memory.ErrInvalidFork):
		s.problemDetail(w, http.StatusBadRequest, "invalid_fork", "The requested fork point is outside the session history.")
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
	meta, messages, next, err := b.JSONLStore().GetSessionPage(r.Context(), key, before, pageSize(r, 100, 500))
	if err != nil {
		s.sessionError(w, err)
		return
	}
	result := protocol.SessionDetail{SessionSummary: sessionSummary(meta), NextBefore: next, Messages: make([]protocol.Message, 0, len(messages))}
	for _, m := range messages {
		result.Messages = append(result.Messages, protocol.Message{Role: m.Role, Content: m.Content})
	}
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
		result.Models = append(result.Models, protocol.ModelUsage{Model: model.Model, UsageTotals: protocol.UsageTotals(model.Totals)})
	}
	respond(w, http.StatusOK, result)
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
	newKey, scope, err := s.options.Agent.PicoSession(chatID)
	if err != nil {
		s.sessionError(w, err)
		return
	}
	if err := b.JSONLStore().ForkSession(r.Context(), key, at, newKey, request.Title, scope); err != nil {
		s.sessionError(w, err)
		return
	}
	s.publish(events.KindControlSessionUpdated, map[string]string{"key": newKey})
	meta, err := b.JSONLStore().GetSessionMeta(r.Context(), newKey)
	if err != nil {
		s.sessionError(w, err)
		return
	}
	summary := sessionSummary(meta)
	summary.ChatID = chatID
	respond(w, http.StatusCreated, summary)
}

func (s *server) stopSession(w http.ResponseWriter, r *http.Request) {
	key := r.PathValue("id")
	if _, canonical, err := s.findSession(r.Context(), key); err == nil {
		key = canonical
	} else if !errors.Is(err, os.ErrNotExist) {
		s.sessionError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if err := s.options.Agent.HardAbortAndWait(ctx, key); err != nil {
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
