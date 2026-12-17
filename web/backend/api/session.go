package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/routing"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/textutil"
	"github.com/sipeed/picoclaw/pkg/transcript"
	"github.com/sipeed/picoclaw/pkg/usage"
)

var gatewaySessionDo = (&http.Client{Timeout: 15 * time.Second}).Do

// registerSessionRoutes binds session list and detail endpoints to the ServeMux.
func (h *Handler) registerSessionRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/sessions", h.handleListSessions)
	mux.HandleFunc("GET /api/sessions/search", h.handleSearchSessions)
	mux.HandleFunc("GET /api/sessions/{id}/usage", h.handleGetSessionUsage)
	mux.HandleFunc("GET /api/sessions/{id}", h.handleGetSession)
	mux.HandleFunc("POST /api/sessions/{id}/fork", h.handleForkSession)
	mux.HandleFunc("DELETE /api/sessions/{id}", h.handleDeleteSession)
}

// sessionFile is a stored session with its retained message history.
type sessionFile struct {
	memory.SessionMeta
	storageKey string
	Rows       []transcript.Row
}

// sessionListItem is a lightweight summary returned by GET /api/sessions.
type sessionListItem struct {
	ID           string `json:"id"`
	Title        string `json:"title"`
	Preview      string `json:"preview"`
	MessageCount int    `json:"message_count"`
	Created      string `json:"created"`
	Updated      string `json:"updated"`
	ForkedFrom   string `json:"forked_from,omitempty"`
	ForkIndex    int    `json:"fork_index,omitempty"`
	ForkDepth    int    `json:"fork_depth,omitempty"`
}

// sessionUsage is the usage block exposed by the session API. The counters
// come from the shared transport shape; the session API adds the cumulative
// number of turns on top.
type sessionUsage struct {
	providers.TokenUsage
	Turns int `json:"turns,omitempty"`
}

func sessionMessageUsage(usage *providers.UsageInfo) *sessionUsage {
	tokens := usage.TokenUsage()
	if tokens == nil {
		return nil
	}
	return &sessionUsage{TokenUsage: *tokens}
}

// sessionUsageTotals converts a cumulative usage summary into the shape the
// session API exposes. Cache counters are a subset of the input tokens.
func sessionUsageTotals(summary usage.Summary) sessionUsage {
	return sessionUsage{
		TokenUsage: summary.Totals.TokenUsage(),
		Turns:      summary.Turns,
	}
}

// sessionContextUsage mirrors the live Pico context_usage payload so a stored
// session can restore the composer context ring after a reload.
type sessionContextUsage struct {
	UsedTokens       int `json:"used_tokens"`
	TotalTokens      int `json:"total_tokens"`
	CompressAtTokens int `json:"compress_at_tokens"`
	UsedPercent      int `json:"used_percent"`
}

// latestSessionContextUsage reconstructs context-window usage from the
// provider-reported prompt size persisted on the last assistant turn. Live Pico
// messages carry this data, but without it the composer ring disappeared on
// reload or when switching conversations.
func latestSessionContextUsage(cfg *config.Config, page transcript.Page) *sessionContextUsage {
	if cfg == nil || page.ContextTokens <= 0 {
		return nil
	}
	modelName := page.ContextModel
	if modelName == "" {
		modelName = cfg.Agents.Defaults.GetModelName()
	}
	var modelCfg *config.ModelConfig
	if modelName != "" {
		modelCfg, _ = cfg.GetModelConfig(modelName)
	}
	contextWindow, maxTokens := sessionContextLimits(cfg, modelCfg)
	compressAt := contextWindow - maxTokens
	if compressAt < 0 {
		compressAt = contextWindow
	}
	percent := 0
	if compressAt > 0 {
		percent = min(100, page.ContextTokens*100/compressAt)
	}
	return &sessionContextUsage{
		UsedTokens:       page.ContextTokens,
		TotalTokens:      contextWindow,
		CompressAtTokens: compressAt,
		UsedPercent:      percent,
	}
}

func sessionContextLimits(cfg *config.Config, modelCfg *config.ModelConfig) (contextWindow, maxTokens int) {
	if modelCfg != nil {
		maxTokens = modelCfg.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = cfg.Agents.Defaults.MaxTokens
	}
	if maxTokens <= 0 {
		maxTokens = 8192
	}

	if modelCfg != nil && modelCfg.ContextWindow > 0 {
		return modelCfg.ContextWindow, maxTokens
	}
	if cfg.Agents.Defaults.ContextWindow > 0 {
		return cfg.Agents.Defaults.ContextWindow, maxTokens
	}
	return maxTokens * 4, maxTokens
}

// sessionUsageSummary returns the cumulative usage of a stored session. The
// metadata counters are authoritative because they also cover turns truncated
// or cleared from the transcript. Sessions written before counters existed are
// summed from their messages by the memory store.
func (h *Handler) sessionUsageSummary(dir, sessionID string) (usage.Summary, error) {
	ref, err := h.findPicoJSONLSession(dir, sessionID)
	if err != nil {
		return usage.Summary{}, err
	}

	summary, err := memory.SessionUsageFor(dir, ref.Key)
	if err != nil {
		return usage.Summary{}, err
	}
	summary.SortModels()
	return summary, nil
}

// legacyPicoSessionPrefix is the legacy key prefix used by older Pico JSON/JSONL
// sessions before structured scope metadata existed.
const (
	legacyPicoSessionPrefix = "agent:main:pico:direct:pico:"
	picoSessionPrefix       = legacyPicoSessionPrefix

	// cronSessionKeyPrefix matches the keys built in pkg/tools/cron.go.
	cronSessionKeyPrefix   = "agent:cron-"
	cronSessionTitlePrefix = "[cron] "

	maxSessionTitleRunes      = 60
	sessionHistoryPageSize    = 50
	maxSessionHistoryPageSize = 200
)

func defaultToolFeedbackMaxArgsLength() int {
	defaults := config.AgentDefaults{}
	return defaults.GetToolFeedbackMaxArgsLength()
}

// extractLegacyPicoSessionID extracts the session UUID from an old Pico key.
// Returns the UUID and true if the key matches the Pico session pattern.
func extractLegacyPicoSessionID(key string) (string, bool) {
	if strings.HasPrefix(key, legacyPicoSessionPrefix) {
		return strings.TrimPrefix(key, legacyPicoSessionPrefix), true
	}
	return "", false
}

func inheritForkMeta(dir string, meta *memory.SessionMeta) {
	if meta.ForkedFrom == "" {
		for _, alias := range meta.Aliases {
			aliasMeta, _, aliasErr := memory.ReadSessionMeta(dir, alias)
			if aliasErr != nil || aliasMeta.ForkedFrom == "" {
				continue
			}
			meta.ForkedFrom = aliasMeta.ForkedFrom
			meta.ForkIndex = aliasMeta.ForkIndex
			meta.ForkDisplayIndex = aliasMeta.ForkDisplayIndex
			meta.ForkHistoryEpoch = aliasMeta.ForkHistoryEpoch
			meta.ForkGenUISequence = aliasMeta.ForkGenUISequence
			meta.ForkRowID = aliasMeta.ForkRowID
			meta.ForkTitle = aliasMeta.ForkTitle
			meta.ForkDepth = aliasMeta.ForkDepth
			break
		}
	}
}

func (h *Handler) readJSONLSession(dir, sessionKey string) (sessionFile, error) {
	meta, _, err := memory.ReadSessionMeta(dir, sessionKey)
	if err != nil {
		return sessionFile{}, err
	}
	if meta.Key == "" {
		meta.Key = sessionKey
	}
	inheritForkMeta(dir, &meta)
	rows, found, err := memory.ReadTranscript(dir, sessionKey, meta.Skip)
	if err != nil {
		return sessionFile{}, err
	}
	if !found {
		// A metadata-only session is not a conversation: the JSONL history is
		// the source of truth, and cleared sessions keep an empty file.
		return sessionFile{}, os.ErrNotExist
	}

	return sessionFile{
		storageKey: sessionKey, SessionMeta: meta, Rows: rows,
	}, nil
}

type picoJSONLSessionRef struct {
	meta        memory.SessionMeta
	hasMetadata bool
	ID          string
	Key         string
}

func extractPicoSessionIDFromScope(scope session.SessionScope) (string, bool) {
	if !strings.EqualFold(strings.TrimSpace(scope.ChannelType()), config.ChannelPico) {
		return "", false
	}

	candidates := []string{
		strings.TrimSpace(scope.Values["sender"]),
		strings.TrimSpace(scope.Values["chat"]),
	}
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if idx := strings.Index(candidate, "pico:"); idx >= 0 {
			sessionID := strings.TrimSpace(candidate[idx+len("pico:"):])
			if sessionID != "" {
				return sessionID, true
			}
		}
	}
	return "", false
}

func sessionRefFromMeta(meta memory.SessionMeta) (picoJSONLSessionRef, bool) {
	// Cron runs persist the target chat's scope, so their pico ID would equal the
	// real conversation's and shadow it. Use the sanitized key as ID instead.
	if strings.HasPrefix(meta.Key, cronSessionKeyPrefix) {
		return picoJSONLSessionRef{ID: memory.SessionFileBase(meta.Key), Key: meta.Key}, true
	}
	if len(meta.Scope) == 0 {
		if sessionID, ok := extractLegacyPicoSessionID(meta.Key); ok {
			return picoJSONLSessionRef{ID: sessionID, Key: meta.Key}, true
		}
		for _, alias := range meta.Aliases {
			if sessionID, ok := extractLegacyPicoSessionID(alias); ok {
				return picoJSONLSessionRef{ID: sessionID, Key: meta.Key}, true
			}
		}
		return picoJSONLSessionRef{}, false
	}
	var scope session.SessionScope
	if err := json.Unmarshal(meta.Scope, &scope); err != nil {
		return picoJSONLSessionRef{}, false
	}
	sessionID, ok := extractPicoSessionIDFromScope(scope)
	if !ok {
		if legacySessionID, ok := extractLegacyPicoSessionID(meta.Key); ok {
			return picoJSONLSessionRef{ID: legacySessionID, Key: meta.Key}, true
		}
		for _, alias := range meta.Aliases {
			if legacySessionID, ok := extractLegacyPicoSessionID(alias); ok {
				return picoJSONLSessionRef{ID: legacySessionID, Key: meta.Key}, true
			}
		}
		return picoJSONLSessionRef{}, false
	}
	return picoJSONLSessionRef{ID: sessionID, Key: meta.Key}, true
}

// Session metadata is published by atomic rename. A directory revision
// owns both the display order and the ID index. Readers share it without
// blocking on directory I/O. Transcript bodies still use a fresh file handle.
type sessionDirectory struct {
	dir   string
	info  os.FileInfo
	refs  []picoJSONLSessionRef
	byID  map[string]int
	byKey map[string]string
}

func (h *Handler) sessionDirectory(dir string) (*sessionDirectory, error) {
	stamp, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if cached := h.directory.Load(); cached != nil && cached.dir == dir && os.SameFile(cached.info, stamp) &&
		cached.info.ModTime().Equal(stamp.ModTime()) {
		return cached, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	refs := make([]picoJSONLSessionRef, 0)
	refIndexes := make(map[string]int)
	files := make(map[string]os.DirEntry)
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".jsonl") {
			files[strings.TrimSuffix(entry.Name(), ".jsonl")] = entry
		}
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		base := strings.TrimSuffix(entry.Name(), ".meta.json")
		meta, _, metaErr := memory.ReadSessionMeta(dir, base)
		if metaErr != nil {
			continue
		}
		ref, ok := sessionRefFromMeta(meta)
		if !ok || ref.Key == "" || ref.ID == "" {
			continue
		}
		file := files[base]
		if file == nil {
			continue
		}
		delete(files, base)
		info, statErr := file.Info()
		if statErr != nil {
			continue
		}
		if !meta.MatchesJournal(info.Size()) {
			meta.DisplayCount = nil
		}
		ref.meta, ref.hasMetadata = meta, true
		index, exists := refIndexes[ref.ID]
		if exists {
			// Alias metadata can remain beside a canonical session after promotion.
			// Prefer the scoped canonical record so history loads the latest JSONL.
			if len(meta.Scope) > 0 && len(refs[index].meta.Scope) == 0 {
				refs[index] = ref
			}
			continue
		}
		refIndexes[ref.ID] = len(refs)
		refs = append(refs, ref)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
			continue
		}
		name := entry.Name()
		base := strings.TrimSuffix(name, ".jsonl")
		if _, ok := files[base]; !ok {
			continue
		}
		ref, ok := jsonlSessionRefFromFilename(name)
		if !ok || ref.Key == "" || ref.ID == "" {
			continue
		}
		if _, exists := refIndexes[ref.ID]; exists {
			continue
		}
		info, statErr := entry.Info()
		if statErr != nil || info.Size() == 0 {
			continue
		}
		ref.meta = memory.SessionMeta{Key: ref.Key, CreatedAt: info.ModTime(), UpdatedAt: info.ModTime()}
		refIndexes[ref.ID] = len(refs)
		refs = append(refs, ref)
	}
	sort.Slice(refs, func(i, j int) bool {
		if refs[i].meta.UpdatedAt.Equal(refs[j].meta.UpdatedAt) {
			return refs[i].ID < refs[j].ID
		}
		return refs[i].meta.UpdatedAt.After(refs[j].meta.UpdatedAt)
	})
	byKey := make(map[string]string, len(refs))
	for i := range refs {
		refIndexes[refs[i].ID] = i
		byKey[refs[i].Key] = refs[i].ID
	}
	catalog := &sessionDirectory{dir: dir, info: stamp, refs: refs, byID: refIndexes, byKey: byKey}
	h.directory.Store(catalog)
	return catalog, nil
}

func (h *Handler) findPicoJSONLSession(dir, sessionID string) (picoJSONLSessionRef, error) {
	catalog, err := h.sessionDirectory(dir)
	if err != nil {
		return picoJSONLSessionRef{}, err
	}
	index, ok := catalog.byID[sessionID]
	if !ok {
		return picoJSONLSessionRef{}, os.ErrNotExist
	}
	return catalog.refs[index], nil
}

func jsonlSessionRefFromFilename(name string) (picoJSONLSessionRef, bool) {
	if !strings.HasSuffix(name, ".jsonl") {
		return picoJSONLSessionRef{}, false
	}
	base := strings.TrimSuffix(name, ".jsonl")
	if base == "" {
		return picoJSONLSessionRef{}, false
	}

	legacyPrefix := memory.SessionFileBase(legacyPicoSessionPrefix)
	if strings.HasPrefix(base, legacyPrefix) {
		sessionID := strings.TrimPrefix(base, legacyPrefix)
		if sessionID == "" {
			return picoJSONLSessionRef{}, false
		}
		return picoJSONLSessionRef{
			ID:  sessionID,
			Key: legacyPicoSessionPrefix + sessionID,
		}, true
	}

	if session.IsOpaqueSessionKey(base) {
		return picoJSONLSessionRef{
			ID:  base,
			Key: base,
		}, true
	}

	return picoJSONLSessionRef{}, false
}

func (h *Handler) readPicoSession(dir, sessionID string) (sessionFile, error) {
	ref, err := h.findPicoJSONLSession(dir, sessionID)
	if err != nil {
		return sessionFile{}, err
	}
	return h.readJSONLSession(dir, ref.Key)
}

// New forks store a parent key and an exclusive journal cursor. Old Web
// forks already carry the public chat ID and the display position.
func (h *Handler) hydrateForkDisplay(ctx context.Context, dir string, sess *sessionFile) {
	if sess.ForkedFrom == "" {
		return
	}
	parent, found, err := memory.ReadSessionMeta(dir, sess.ForkedFrom)
	if err != nil {
		return
	}
	if parent.Key == "" {
		parent.Key = sess.ForkedFrom
	}
	if !found {
		// A pre-metadata parent may have only a legacy Pico filename.
		if _, ok := sessionRefFromMeta(parent); !ok {
			return
		}
	}
	position, err := h.transcripts.ForkPosition(ctx, dir, parent, sess.SessionMeta)
	if err != nil {
		return
	}
	if ref, ok := sessionRefFromMeta(parent); ok {
		sess.ForkedFrom = ref.ID
	}
	sess.ForkIndex = position
}

func webSessionTitle(meta memory.SessionMeta, preview string) string {
	title := session.Title(meta, preview)
	if meta.ForkedFrom != "" {
		prefix := strings.Repeat("fork: ", min(maxSessionTitleRunes, max(1, meta.ForkDepth)))
		title = truncateRunes(prefix+title, maxSessionTitleRunes)
	}
	return title
}

func buildSessionListItem(sessionID string, sess memory.SessionMeta) sessionListItem {
	preview := sess.Preview
	count := 0
	if sess.DisplayCount != nil {
		count = *sess.DisplayCount
	}
	empty := count == 0 && strings.TrimSpace(sess.Summary) == ""
	if preview == "" && !empty {
		preview = "(empty)"
	}
	title := webSessionTitle(sess, preview)
	if empty {
		title, preview = "", ""
	}
	return sessionListItem{
		ID: sessionID, Title: title, Preview: preview, MessageCount: count,
		Created: sess.CreatedAt.Format(time.RFC3339), Updated: sess.UpdatedAt.Format(time.RFC3339),
		ForkedFrom: sess.ForkedFrom, ForkIndex: sess.ForkIndex, ForkDepth: sess.ForkDepth,
	}
}

func isEmptySession(sess sessionFile) bool {
	return len(sess.Rows) == 0 && strings.TrimSpace(sess.Summary) == ""
}

func truncateRunes(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 {
		return ""
	}
	return textutil.TruncateRunes(s, maxLen)
}

func (h *Handler) sessionsDir() (string, error) {
	dir, _, err := h.sessionConfig()
	return dir, err
}

func (h *Handler) sessionConfig() (string, *config.Config, error) {
	cfg, err := config.LoadConfig(h.configPath)
	if err != nil {
		return "", nil, err
	}
	return resolveSessionsDir(cfg.Agents.Defaults.Workspace), cfg, nil
}

func resolveSessionsDir(workspace string) string {
	if workspace == "" {
		home, _ := os.UserHomeDir()
		workspace = filepath.Join(home, ".picoclaw", "workspace")
	}

	// Expand ~ prefix
	if len(workspace) > 0 && workspace[0] == '~' {
		home, _ := os.UserHomeDir()
		if len(workspace) > 1 && workspace[1] == '/' {
			workspace = home + workspace[1:]
		} else {
			workspace = home
		}
	}

	return filepath.Join(workspace, "sessions")
}

// handleListSessions returns a list of Pico session summaries.
//
//	GET /api/sessions
func (h *Handler) handleListSessions(w http.ResponseWriter, r *http.Request) {
	dir, err := h.sessionsDir()
	if err != nil {
		http.Error(w, "failed to resolve sessions directory", http.StatusInternalServerError)
		return
	}

	catalog, err := h.sessionDirectory(dir)
	if errors.Is(err, os.ErrNotExist) {
		catalog = &sessionDirectory{}
	} else if err != nil {
		http.Error(w, "failed to list sessions", http.StatusInternalServerError)
		return
	}
	refs := catalog.refs
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 {
		limit = 20
	} else if limit > 500 {
		limit = 500
	}
	offset = max(0, min(offset, len(refs)))
	items := make([]sessionListItem, 0, min(limit, len(refs)-offset))
	for _, ref := range refs {
		if len(items) == limit {
			break
		}
		sess := ref.meta
		if sess.DisplayCount == nil {
			sess, err = h.transcripts.Summary(r.Context(), dir, ref.Key)
			if err != nil || !ref.hasMetadata && (sess.DisplayCount == nil || *sess.DisplayCount == 0) {
				continue
			}
		}
		// Offset counts visible sessions. A corrupt or empty legacy file
		// cannot consume a slot before it has qualified for the list.
		if offset > 0 {
			offset--
			continue
		}
		inheritForkMeta(dir, &sess)
		if parent, ok := catalog.byKey[sess.ForkedFrom]; ok {
			sess.ForkedFrom = parent
			sess.ForkIndex = sess.ForkDisplayIndex
		}
		item := buildSessionListItem(ref.ID, sess)
		if strings.HasPrefix(ref.Key, cronSessionKeyPrefix) {
			item.Title = cronSessionTitlePrefix + item.Title
		}
		items = append(items, item)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(items)
}

// handleGetSession returns a page of message history for a specific session.
//
//	GET /api/sessions/{id}
func (h *Handler) handleGetSession(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}

	limit := sessionHistoryPageSize
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, parseErr := strconv.Atoi(rawLimit)
		if parseErr != nil || parsed < 1 || parsed > maxSessionHistoryPageSize {
			http.Error(w, "invalid session history limit", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	before := -1
	if rawBefore := r.URL.Query().Get("before"); rawBefore != "" {
		parsed, parseErr := strconv.Atoi(rawBefore)
		if parseErr != nil || parsed < 0 {
			http.Error(w, "invalid session history cursor", http.StatusBadRequest)
			return
		}
		before = parsed
	}

	dir, cfg, err := h.sessionConfig()
	if err != nil {
		http.Error(w, "failed to resolve sessions directory", http.StatusInternalServerError)
		return
	}

	ref, err := h.findPicoJSONLSession(dir, sessionID)
	var sess sessionFile
	var window transcript.Page
	if err == nil {
		sess.SessionMeta, window, err = h.transcripts.Page(r.Context(), dir, ref.Key, before, limit)
		sess.Rows = window.Rows
		if err == nil && !ref.hasMetadata && window.DisplayTotal == 0 {
			err = os.ErrNotExist
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "session not found", http.StatusNotFound)
		} else {
			http.Error(w, "failed to parse session", http.StatusInternalServerError)
		}
		return
	}

	inheritForkMeta(dir, &sess.SessionMeta)
	for i := range sess.Rows {
		if sess.Rows[i].CreatedAt == nil {
			sess.Rows[i].CreatedAt = &sess.UpdatedAt
		}
	}
	h.hydrateForkDisplay(r.Context(), dir, &sess)
	history := projectHistory(sess.Rows, true)
	page := history.render(cfg.Agents.Defaults.GetToolFeedbackMaxArgsLength())

	w.Header().Set("Content-Type", "application/json")
	response := map[string]any{
		"id":            sessionID,
		"messages":      page,
		"start":         window.DisplayStart,
		"total":         window.DisplayTotal,
		"next_before":   window.Start,
		"history_epoch": sess.HistoryEpoch,
		"summary":       sess.Summary,
		"created":       sess.CreatedAt.Format(time.RFC3339),
		"updated":       sess.UpdatedAt.Format(time.RFC3339),
		"forked_from":   sess.ForkedFrom,
		"fork_index":    sess.ForkIndex,
	}
	if turns := history.turns(); len(turns) != 0 {
		response["turns"] = turns
	}
	if contextUsage := latestSessionContextUsage(cfg, window); contextUsage != nil {
		response["context_usage"] = contextUsage
	}
	json.NewEncoder(w).Encode(response)
}

// handleGetSessionUsage returns the cumulative token usage and cost of a
// session. The totals come from the session's usage counters, so they also
// cover turns that are no longer part of the transcript.
//
//	GET /api/sessions/{id}/usage
func (h *Handler) handleGetSessionUsage(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}

	dir, err := h.sessionsDir()
	if err != nil {
		http.Error(w, "failed to resolve sessions directory", http.StatusInternalServerError)
		return
	}

	summary, err := h.sessionUsageSummary(dir, sessionID)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, "session not found", http.StatusNotFound)
		} else {
			http.Error(w, "failed to read session usage", http.StatusInternalServerError)
		}
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sessionUsageTotals(summary))
}

func (h *Handler) handleForkSession(w http.ResponseWriter, r *http.Request) {
	parentID := r.PathValue("id")
	var request struct {
		MessageIndex *int   `json:"message_index"`
		MessageID    string `json:"message_id"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<16)
	if parentID == "" || json.NewDecoder(r.Body).Decode(&request) != nil {
		http.Error(w, "invalid fork request", http.StatusBadRequest)
		return
	}
	request.MessageID = strings.TrimSpace(request.MessageID)
	if request.MessageID == "" && (request.MessageIndex == nil || *request.MessageIndex < 0) {
		http.Error(w, "invalid fork request", http.StatusBadRequest)
		return
	}

	dir, cfg, err := h.sessionConfig()
	if err != nil {
		http.Error(w, "failed to resolve sessions directory", http.StatusInternalServerError)
		return
	}
	parent, err := h.readPicoSession(dir, parentID)
	if err != nil || isEmptySession(parent) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	entries := projectHistory(parent.Rows, true).parts
	forkIndex := -1
	if request.MessageID != "" {
		for i, entry := range entries {
			if entry.ID == request.MessageID {
				forkIndex = i
				break
			}
		}
		if forkIndex < 0 {
			http.Error(w, "session changed, reload before forking", http.StatusConflict)
			return
		}
	} else {
		forkIndex = *request.MessageIndex
		if forkIndex >= len(entries) {
			http.Error(w, "fork message not found", http.StatusBadRequest)
			return
		}
	}
	selected := parent.Rows[entries[forkIndex].Source]
	if selected.Split {
		selected.ID = entries[forkIndex].ID
	}
	if selected.Role != "assistant" || entries[forkIndex].Kind != "" {
		http.Error(w, "only assistant replies can be forked", http.StatusBadRequest)
		return
	}

	var idBytes [16]byte
	if _, readErr := rand.Read(idBytes[:]); readErr != nil {
		http.Error(w, "failed to create fork", http.StatusInternalServerError)
		return
	}
	id := hex.EncodeToString(idBytes[:])
	id = id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
	msg := pico.ConfiguredSessionMessage(cfg, id)
	route := routing.NewRouteResolver(cfg).ResolveRoute(msg.Context)
	allocation := session.AllocateRouteSession(
		session.AllocationInput{AgentID: route.AgentID, SessionPolicy: route.SessionPolicy, Context: msg.Context},
	)
	allocation.Scope.SetTransport(config.ChannelPico)
	scope, err := json.Marshal(allocation.Scope)
	if err != nil {
		http.Error(w, "failed to encode session scope", http.StatusInternalServerError)
		return
	}
	store, err := memory.NewJSONLStore(dir, memory.WithStartupRepair(false))
	if err != nil {
		http.Error(w, "failed to open session storage", http.StatusInternalServerError)
		return
	}
	defer store.Close()
	if err := store.ForkSession(
		r.Context(),
		parent.storageKey,
		selected.Index+1,
		allocation.SessionKey,
		"",
		scope,
		selected,
	); err != nil {
		if errors.Is(err, memory.ErrInvalidFork) {
			http.Error(w, "session changed, reload before forking", http.StatusConflict)
			return
		}
		http.Error(w, "failed to save fork", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"id": id, "forked_from": parentID, "fork_index": forkIndex})
}

// tryDeleteSessionViaGateway routes deletion through the live Gateway control
// plane so running turns are aborted, context engines are cleared, and live
// clients refresh instead of racing with direct disk removal.
func (h *Handler) tryDeleteSessionViaGateway(w http.ResponseWriter, r *http.Request, key string) bool {
	proxy := h.gatewayForProxy()
	if proxy == nil || proxy.token == "" {
		if embeddedGatewayPresent() {
			http.Error(w, "embedded gateway is unavailable", http.StatusServiceUnavailable)
			return true
		}
		return false
	}
	target := proxy.target
	target.Path = "/v1/sessions/" + key
	target.RawPath = "/v1/sessions/" + url.PathEscape(key)
	target.RawQuery = "force=true"

	req, err := http.NewRequestWithContext(r.Context(), http.MethodDelete, target.String(), nil)
	if err != nil {
		http.Error(w, "failed to build gateway delete request", http.StatusInternalServerError)
		return true
	}
	req.Header.Set("Authorization", "Bearer "+proxy.token)

	resp, err := gatewaySessionDo(req)
	if err != nil {
		http.Error(w, "failed to reach gateway", http.StatusBadGateway)
		return true
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNoContent, http.StatusOK:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
		w.WriteHeader(http.StatusNoContent)
		return true
	case http.StatusNotFound:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
		// Older standalone gateways may not implement deletion. Never edit an
		// embedded gateway's journal while the desktop app is using it.
		if !proxy.embedded && !strings.Contains(resp.Header.Get("Content-Type"), "json") {
			return false
		}
		http.Error(w, "session not found", http.StatusNotFound)
		return true
	case http.StatusUnauthorized:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
		http.Error(w, "gateway rejected session delete request", http.StatusBadGateway)
		return true
	default:
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 8<<10))
		http.Error(w, "failed to delete session", resp.StatusCode)
		return true
	}
}

// handleDeleteSession deletes a specific session.
//
//	DELETE /api/sessions/{id}
func (h *Handler) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if sessionID == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}

	dir, err := h.sessionsDir()
	if err != nil {
		http.Error(w, "failed to resolve sessions directory", http.StatusInternalServerError)
		return
	}

	ref, refErr := h.findPicoJSONLSession(dir, sessionID)
	gatewayKey := sessionID
	if refErr == nil && ref.Key != "" {
		gatewayKey = ref.Key
	}
	if h.tryDeleteSessionViaGateway(w, r, gatewayKey) {
		return
	}

	removed := false
	if refErr == nil {
		base := filepath.Join(dir, memory.SessionFileBase(ref.Key))
		for _, path := range []string{base + ".jsonl", base + ".meta.json"} {
			if err := os.Remove(path); err != nil {
				if os.IsNotExist(err) {
					continue
				}
				http.Error(w, "failed to delete session", http.StatusInternalServerError)
				return
			}
			removed = true
		}
	}

	if !removed {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}
