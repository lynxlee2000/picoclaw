package memory

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/providers/messageutil"
	"github.com/sipeed/picoclaw/pkg/transcript"
	"github.com/sipeed/picoclaw/pkg/usage"
)

const (
	// numLockShards is the fixed number of mutexes used to serialize
	// per-session access. Using a sharded array instead of a map keeps
	// memory bounded regardless of how many sessions are created over
	// the lifetime of the process — important for a long-running daemon.
	numLockShards = 64

	// maxLineSize is the maximum size of a single JSON line in a .jsonl
	// file. Tool results (read_file, web search, etc.) can be large, so
	// we set a generous limit. The scanner starts at 64 KB and grows
	// only as needed up to this cap.
	maxLineSize = 10 * 1024 * 1024 // 10 MB
)

// MaxSessionJSONLLineSize is the maximum size of a single JSONL record. Web
// readers that stream session files themselves use it so their limit matches
// the store instead of keeping a second copy.
const MaxSessionJSONLLineSize = maxLineSize

// SessionMeta holds per-session metadata stored in a .meta.json file.
//
// Scope is stored as raw JSON so pkg/memory can stay decoupled from the
// higher-level session package while still preserving structured scope data.
type SessionMeta struct {
	Key     string `json:"key"`
	Summary string `json:"summary"`
	// Count and Skip are physical record offsets. MessageCount excludes
	// skipped history and presentation deltas.
	MessageCount int `json:"message_count,omitempty"`
	// The chat list excludes thoughts, includes tool batches and counts cards
	// at creation. A missing value identifies metadata from older writers.
	DisplayCount *int  `json:"display_count,omitempty"`
	JournalBytes int64 `json:"journal_bytes,omitempty"`
	// Recovery records a missing final newline. The next append supplies
	// it in the same write as the new record, leaving earlier bytes intact.
	Unterminated bool `json:"unterminated,omitempty"`
	// Stable across appends. Rewriting the retained prefix invalidates all source cursors.
	HistoryEpoch        string `json:"history_epoch,omitempty"`
	PresentationVersion int    `json:"presentation_version"`
	GenUISequence       uint64 `json:"genui_sequence,omitempty"`
	// Recent claims survive a rollback or compaction. The retained journal
	// covers older requests without growing metadata with the conversation.
	RecentRequests []string `json:"recent_requests,omitempty"`
	Preview        string   `json:"preview,omitempty"`
	Title          string   `json:"title,omitempty"`
	TitleRequest   string   `json:"title_request,omitempty"`
	ForkedFrom     string   `json:"forked_from,omitempty"`
	ForkRowID      string   `json:"fork_row_id,omitempty"`
	// ForkIndex is the exclusive source record cursor, before any trailing
	// tool results copied to keep the group complete.
	ForkIndex         int             `json:"fork_index,omitempty"`
	ForkDisplayIndex  int             `json:"fork_display_index,omitempty"`
	ForkHistoryEpoch  string          `json:"fork_history_epoch,omitempty"`
	ForkGenUISequence uint64          `json:"fork_genui_sequence,omitempty"`
	ForkTitle         string          `json:"fork_title,omitempty"`
	ForkDepth         int             `json:"fork_depth,omitempty"`
	Skip              int             `json:"skip"`
	Count             int             `json:"count"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
	Scope             json.RawMessage `json:"scope,omitempty"`
	Aliases           []string        `json:"aliases,omitempty"`

	// Usage is the cumulative provider-reported usage of the session. Truncation,
	// compaction, and clearing do not reduce it. See usage.go.
	Usage *usage.Summary `json:"usage,omitempty"`
	// UsageTracked reports whether Usage is authoritative. Metadata written
	// before usage was tracked stays false until its counters are initialized
	// from the session file.
	UsageTracked bool `json:"usage_tracked,omitempty"`
}

func (m *SessionMeta) observeMessage(r transcript.Record) {
	*m.DisplayCount = max(0, *m.DisplayCount+r.VisibleDelta())
	m.PresentationVersion = 2
	if r.Presentation != nil {
		if r.Presentation.Epoch != "" {
			m.GenUISequence = r.Presentation.Sequence
		}
		return
	}
	m.MessageCount++
	if m.Preview == "" && !r.ModelOnly {
		m.Preview = transcript.Preview(r.Message)
	}
}

func (m *SessionMeta) summarizeRecords(records []transcript.Record) {
	m.Count, m.Skip, m.MessageCount, m.Preview = len(records), 0, 0, ""
	m.DisplayCount = new(int)
	m.Unterminated = false
	m.PresentationVersion = 2
	m.GenUISequence = 0
	m.HistoryEpoch = rand.Text()
	for _, r := range records {
		m.observeMessage(r)
	}
}

// MatchesJournal detects an interrupted append and unindexed legacy metadata.
func (m *SessionMeta) MatchesJournal(size int64) bool {
	if m.PresentationVersion != 2 || m.DisplayCount == nil || m.HistoryEpoch == "" || m.JournalBytes != size {
		return false
	}
	if size == 0 {
		return m.Count == 0 && m.Skip == 0 && m.MessageCount == 0
	}
	return m.Count > 0 && m.Skip >= 0 && m.Count >= m.Skip+m.MessageCount
}

// sessionIndex caches canonical session keys and their aliases. The index is
// built lazily from the metadata files and kept in sync by metadata writes so
// ResolveSessionKey does not scan the whole sessions directory on every call.
type sessionIndex struct {
	mu        sync.RWMutex
	canonical map[string]string
	loaded    bool
}

func (ix *sessionIndex) lookup(key string) (string, bool) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()

	if !ix.loaded {
		return "", false
	}
	canonical, ok := ix.canonical[key]
	return canonical, ok
}

// store updates an already-built index after metadata for canonical changed.
// It removes stale aliases before inserting the new ones.
func (ix *sessionIndex) store(canonical string, aliases []string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	if !ix.loaded {
		return
	}
	for key, value := range ix.canonical {
		if value == canonical {
			delete(ix.canonical, key)
		}
	}
	ix.canonical[canonical] = canonical
	for _, alias := range aliases {
		if alias != "" && alias != canonical {
			ix.canonical[alias] = canonical
		}
	}
}

func (ix *sessionIndex) remove(canonical string) {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	if !ix.loaded {
		return
	}
	for key, value := range ix.canonical {
		if key == canonical || value == canonical {
			delete(ix.canonical, key)
		}
	}
}

func (ix *sessionIndex) invalidate() {
	ix.mu.Lock()
	ix.loaded = false
	ix.canonical = nil
	ix.mu.Unlock()
}

func (ix *sessionIndex) load(dir, key string) (string, bool, error) {
	ix.mu.Lock()
	defer ix.mu.Unlock()

	if ix.loaded {
		canonical, ok := ix.canonical[key]
		return canonical, ok, nil
	}

	files, err := readSessionFiles(dir)
	if err != nil {
		return "", false, err
	}
	canonical := make(map[string]string, len(files))
	for i := range files {
		id := files[i].key
		canonical[id] = id
	}
	// An explicit alias takes precedence over a legacy file with that key.
	for i := range files {
		file := &files[i]
		for _, alias := range file.meta.Aliases {
			if alias != "" && alias != file.key {
				canonical[alias] = file.key
			}
		}
	}

	ix.canonical = canonical
	ix.loaded = true

	resolved, ok := canonical[key]
	return resolved, ok, nil
}

// JSONLStore implements Store using append-only JSONL files.
//
// Each session is stored as two files:
//
//	{sanitized_key}.jsonl      — one JSON-encoded message per line, append-only
//	{sanitized_key}.meta.json  — session metadata (summary, logical truncation offset)
//
// Messages are never physically deleted from the JSONL file. Instead,
// TruncateHistory records a "skip" offset in the metadata file and
// GetHistory ignores lines before that offset. This keeps all writes
// append-only, which is both fast and crash-safe.
type JSONLStore struct {
	dir   string
	index sessionIndex
	views viewCache
	pages TranscriptReader

	// durableWrites keeps the original fsync-per-write durability. When
	// false, message appends skip fsync and metadata files are replaced
	// without fsync (still atomically, via temp + rename): files stay
	// consistent after a crash, but the most recent writes may be lost on
	// power failure. Intended for flash-constrained devices where the
	// per-message fsync cost and flash wear are not acceptable.
	durableWrites bool
	skipRepair    bool
}

// StoreOption configures a JSONLStore created by NewJSONLStore.
type StoreOption func(*JSONLStore)

// WithDurableWrites controls whether writes are fsynced before they are
// acknowledged. It defaults to true; see JSONLStore.durableWrites for the
// trade-off when it is disabled.
func WithDurableWrites(durable bool) StoreOption {
	return func(s *JSONLStore) {
		s.durableWrites = durable
	}
}

// WithStartupRepair controls the startup reconciliation pass. Short-lived
// clients opening an existing directory can skip this full-history scan.
func WithStartupRepair(enabled bool) StoreOption {
	return func(s *JSONLStore) { s.skipRepair = !enabled }
}

// NewJSONLStore creates a new JSONL-backed store rooted at dir.
func NewJSONLStore(dir string, opts ...StoreOption) (*JSONLStore, error) {
	err := os.MkdirAll(dir, 0o755)
	if err != nil {
		return nil, fmt.Errorf("memory: create directory: %w", err)
	}
	s := &JSONLStore{dir: dir, durableWrites: true}
	for _, opt := range opts {
		opt(s)
	}
	if s.skipRepair {
		return s, nil
	}
	if err := s.repairSessionMetadata(); err != nil {
		return nil, err
	}
	return s, nil
}

// A completed append publishes the journal size with the summary. Reopen
// only mismatched or legacy journals instead of replaying every session.
func (s *JSONLStore) repairSessionMetadata() error {
	files, err := readSessionFiles(s.dir)
	if err != nil {
		return err
	}
	for i := range files {
		f := &files[i]
		repaired, repairErr := s.repairSessionMeta(f.key, f.meta)
		if repairErr != nil {
			log.Printf("memory: repairing session %q failed: %v", f.key, repairErr)
			continue
		}
		f.meta = repaired
	}
	s.backfillUsage(files)
	return nil
}

// Callers hold the session lock or own the store before it is shared.
func (s *JSONLStore) repairSessionMeta(key string, meta SessionMeta) (SessionMeta, error) {
	path := s.jsonlPath(key)
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		// A route lookup may precede the first message.
		return meta, nil
	}
	if err != nil || meta.MatchesJournal(info.Size()) {
		return meta, err
	}
	if err = meta.recount(path); err != nil {
		return meta, err
	}
	return meta, s.writeMeta(key, meta)
}

// A file-backed Web handler and the Gateway can open the same directory
// independently. Serialize accesses to the same sanitized path in-process.
var sessionLocks [numLockShards]sync.Mutex

// sessionLock returns a mutex for the given session key.
// Keys are mapped to a fixed pool of shards via FNV hash, so
// memory usage is O(1) regardless of total session count.
func (s *JSONLStore) sessionLock(key string) *sync.Mutex {
	return &sessionLocks[s.shardIndex(key)]
}

func (s *JSONLStore) shardIndex(key string) uint32 {
	return sessionShard(s.jsonlPath(key))
}

func sessionShard(path string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(path))
	return h.Sum32() % numLockShards
}

func (s *JSONLStore) jsonlPath(key string) string {
	return sessionBasePath(s.dir, key) + ".jsonl"
}

func (s *JSONLStore) metaPath(key string) string {
	return sessionBasePath(s.dir, key) + ".meta.json"
}

// sanitizeKey converts a session key to a safe filename component.
// Mirrors pkg/session.sanitizeFilename so that migration paths match.
// Replaces ':' with '_' (session key separator) and '/' and '\' with '_'
// so composite IDs (e.g. Telegram forum "chatID/threadID", Slack "channel/thread_ts")
// do not create subdirectories or break on Windows.
func sanitizeKey(key string) string {
	s := strings.ReplaceAll(key, ":", "_")
	s = strings.ReplaceAll(s, "/", "_")
	s = strings.ReplaceAll(s, "\\", "_")
	return s
}

// The store always addresses a key, including before its first write.
func (s *JSONLStore) readMeta(key string) (SessionMeta, error) {
	meta, _, err := readMetaFile(s.metaPath(key))
	if err != nil {
		return SessionMeta{}, err
	}
	if meta.Key == "" {
		meta.Key = key
	}
	return meta, nil
}

// writeMeta atomically writes the metadata file using the project's
// standard WriteFileAtomic (temp + fsync + rename). When durable writes are
// disabled the file is still replaced atomically, but without fsync.
func (s *JSONLStore) writeMeta(key string, meta SessionMeta) error {
	return s.writeManifest(key, journalManifest{SessionMeta: meta})
}

func (s *JSONLStore) writeManifest(key string, meta journalManifest) error {
	if strings.TrimSpace(meta.Key) == "" {
		meta.Key = key
	}
	data, err := json.Marshal(meta)
	if err != nil {
		return fmt.Errorf("memory: encode meta: %w", err)
	}
	if !s.durableWrites {
		return fileutil.WriteFileAtomicNoSync(s.metaPath(key), data, 0o644)
	}
	return fileutil.WriteFileAtomic(s.metaPath(key), data, 0o644)
}

func cloneRawJSON(data json.RawMessage) json.RawMessage {
	if len(data) == 0 {
		return nil
	}
	return append(json.RawMessage(nil), data...)
}

func normalizeAliases(canonicalKey string, aliases []string) []string {
	if len(aliases) == 0 {
		return nil
	}
	normalized := make([]string, 0, len(aliases))
	seen := make(map[string]struct{}, len(aliases))
	canonicalKey = strings.TrimSpace(canonicalKey)
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		if alias == "" || alias == canonicalKey {
			continue
		}
		if _, ok := seen[alias]; ok {
			continue
		}
		seen[alias] = struct{}{}
		normalized = append(normalized, alias)
	}
	if len(normalized) == 0 {
		return nil
	}
	return normalized
}

func (s *JSONLStore) sessionExists(key string) bool {
	if key == "" {
		return false
	}
	if _, err := os.Stat(s.jsonlPath(key)); err == nil {
		return true
	}
	if _, err := os.Stat(s.metaPath(key)); err == nil {
		return true
	}
	return false
}

// DeleteSession removes a session's JSONL data and metadata files. Missing
// files are ignored, so deleting an unknown session is a no-op. Used by
// automatic session pruning.
func (s *JSONLStore) DeleteSession(_ context.Context, sessionKey string) error {
	sessionKey = strings.TrimSpace(sessionKey)
	if !validSessionFileBase(SessionFileBase(sessionKey)) {
		return nil
	}
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	s.views.drop(sessionKey)
	var firstErr error
	for _, path := range []string{s.jsonlPath(sessionKey), s.metaPath(sessionKey)} {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = fmt.Errorf("memory: delete session file %s: %w", path, err)
		}
	}
	if firstErr == nil {
		s.index.remove(sessionKey)
	}
	return firstErr
}

// LastActivity returns when the session was last written: the newest of the
// metadata update time and the modification time of its files. It returns the
// zero time when the session is unknown. Used by automatic session pruning,
// where the JSONL store (not the seahorse index) is the source of truth.
func (s *JSONLStore) LastActivity(sessionKey string) time.Time {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return time.Time{}
	}
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	var last time.Time
	if meta, err := s.readMeta(sessionKey); err == nil {
		last = meta.UpdatedAt
	}
	for _, path := range []string{s.jsonlPath(sessionKey), s.metaPath(sessionKey)} {
		if info, err := os.Stat(path); err == nil && info.ModTime().After(last) {
			last = info.ModTime()
		}
	}
	return last
}

// GetSessionMeta returns the current metadata snapshot for sessionKey.
func (s *JSONLStore) GetSessionMeta(_ context.Context, sessionKey string) (SessionMeta, error) {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return SessionMeta{}, err
	}
	return s.repairSessionMeta(sessionKey, meta)
}

// UpsertSessionMeta stores structured session metadata while preserving
// summary/count/skip timestamps maintained by the core JSONL store.
func (s *JSONLStore) UpsertSessionMeta(
	_ context.Context,
	sessionKey string,
	scope json.RawMessage,
	aliases []string,
) error {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return err
	}
	normalizedAliases := normalizeAliases(sessionKey, aliases)
	if bytes.Equal(meta.Scope, scope) && slices.Equal(meta.Aliases, normalizedAliases) {
		return nil
	}
	meta.Scope = cloneRawJSON(scope)
	meta.Aliases = normalizedAliases
	now := time.Now()
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = now
	}
	meta.UpdatedAt = now

	if err := s.writeMeta(sessionKey, meta); err != nil {
		return err
	}
	s.index.store(sessionKey, meta.Aliases)
	return nil
}

// PromoteAliasHistory atomically promotes the first non-empty alias session
// into the canonical session when the canonical session is still empty.
//
// Main-session aliases (e.g. "agent:main:main" or its opaque form) are
// skipped during promotion.  The main session is a shared global fallback
// and promoting its history into individual sessions would attach stale
// messages to every new Web UI session (issue #2972).
func (s *JSONLStore) PromoteAliasHistory(
	_ context.Context,
	sessionKey string,
	scope json.RawMessage,
	aliases []string,
) (bool, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if sessionKey == "" {
		return false, nil
	}

	aliases = normalizeAliases(sessionKey, aliases)

	// Fast path for the common case: the canonical session already has
	// visible content, so promotion cannot do anything. This avoids reading
	// the canonical JSONL and repeating the check for every alias.
	hasContent, err := s.canonicalHasVisibleContent(sessionKey)
	if err != nil {
		return false, err
	}
	if hasContent {
		return false, nil
	}

	for _, alias := range aliases {
		if isMainSessionAlias(alias) {
			continue
		}
		unlock := s.lockSessionPair(sessionKey, alias)
		promoted, err := s.promoteAliasHistoryLocked(sessionKey, alias, scope, aliases)
		unlock()
		if promoted {
			// The canonical metadata and its aliases changed.
			s.index.invalidate()
		}
		if err != nil || promoted {
			return promoted, err
		}
	}

	return false, nil
}

// isMainSessionAlias reports whether alias is the legacy or opaque main-session
// key.  The main session ("agent:<agent>:main") is a shared fallback and should
// not have its history promoted into individual per-channel sessions.
func isMainSessionAlias(alias string) bool {
	if alias == "" {
		return false
	}
	// Legacy form: "agent:main:main" (exactly 3 colon-separated parts)
	// Must not match "agent:sales:direct:main" etc.
	if strings.HasPrefix(alias, "agent:") && strings.HasSuffix(alias, ":main") {
		parts := strings.SplitN(alias, ":", 4)
		if len(parts) == 3 {
			return true
		}
	}
	// Opaque form: "sk_v1_" + SHA256("agent:main:main")
	if strings.HasPrefix(alias, "sk_v1_") {
		for _, agentID := range []string{"main", "Main", "MAIN"} {
			legacy := "agent:" + agentID + ":main"
			hash := sha256.Sum256([]byte(legacy))
			if "sk_v1_"+hex.EncodeToString(hash[:]) == alias {
				return true
			}
		}
	}
	return false
}

// ResolveSessionKey returns the canonical session key for a candidate key.
// It short-circuits direct canonical keys when possible, then scans metadata
// once to resolve aliases or canonical metadata keys.
func (s *JSONLStore) ResolveSessionKey(_ context.Context, sessionKey string) (string, bool, error) {
	sessionKey = strings.TrimSpace(sessionKey)
	if !validSessionFileBase(SessionFileBase(sessionKey)) {
		return "", false, nil
	}

	if canonical, ok := s.index.lookup(sessionKey); ok {
		return canonical, true, nil
	}

	canonical, found, err := s.index.load(s.dir, sessionKey)
	if err != nil {
		return "", false, err
	}
	if found {
		return canonical, true, nil
	}

	// Preserve direct sessions that predate metadata files. This also covers
	// keys created while the index was being built.
	lock := s.sessionLock(sessionKey)
	lock.Lock()
	defer lock.Unlock()
	if canonical, ok := s.index.lookup(sessionKey); ok {
		return canonical, true, nil
	}
	if s.sessionExists(sessionKey) {
		return sessionKey, true, nil
	}

	return "", false, nil
}

func (s *JSONLStore) lockSessionPair(keyA, keyB string) func() {
	return s.lockSessionPairAcross(s, keyA, keyB)
}

func (s *JSONLStore) lockSessionPairAcross(target *JSONLStore, keyA, keyB string) func() {
	indexA, indexB := s.shardIndex(keyA), target.shardIndex(keyB)
	if indexA > indexB {
		indexA, indexB = indexB, indexA
	}
	lockA, lockB := &sessionLocks[indexA], &sessionLocks[indexB]
	lockA.Lock()
	if lockA == lockB {
		return lockA.Unlock
	}
	lockB.Lock()
	return func() {
		lockB.Unlock()
		lockA.Unlock()
	}
}

func (s *JSONLStore) promoteAliasHistoryLocked(
	sessionKey string,
	alias string,
	scope json.RawMessage,
	aliases []string,
) (bool, error) {
	canonicalMeta, err := s.readMeta(sessionKey)
	if err != nil {
		return false, err
	}
	canonicalHasContent, err := s.canonicalMetaHasVisibleContent(sessionKey, canonicalMeta)
	if err != nil {
		return false, err
	}
	if canonicalHasContent {
		return false, nil
	}

	aliasMeta, err := s.readMeta(alias)
	if err != nil {
		return false, err
	}
	aliasHistory, err := readRecords(s.jsonlPath(alias), aliasMeta.Skip)
	if err != nil {
		return false, err
	}
	aliasSummary := strings.TrimSpace(aliasMeta.Summary)
	if len(aliasHistory) == 0 && aliasSummary == "" {
		return false, nil
	}

	previousJSONL, hadPreviousJSONL, err := s.readRawJSONL(sessionKey)
	if err != nil {
		return false, err
	}

	now := time.Now()
	if canonicalMeta.CreatedAt.IsZero() {
		canonicalMeta.CreatedAt = now
	}
	canonicalMeta.Scope = cloneRawJSON(scope)
	canonicalMeta.Aliases = normalizeAliases(sessionKey, aliases)
	canonicalMeta.ForkedFrom = aliasMeta.ForkedFrom
	canonicalMeta.ForkIndex = aliasMeta.ForkIndex
	canonicalMeta.ForkDisplayIndex = aliasMeta.ForkDisplayIndex
	canonicalMeta.ForkHistoryEpoch = aliasMeta.ForkHistoryEpoch
	canonicalMeta.ForkGenUISequence = aliasMeta.ForkGenUISequence
	canonicalMeta.ForkRowID = aliasMeta.ForkRowID
	canonicalMeta.RecentRequests = slices.Clone(aliasMeta.RecentRequests)
	canonicalMeta.ForkTitle = aliasMeta.ForkTitle
	canonicalMeta.Title = aliasMeta.Title
	canonicalMeta.ForkDepth = aliasMeta.ForkDepth
	canonicalMeta.summarizeRecords(aliasHistory)
	canonicalMeta.UpdatedAt = now
	if aliasSummary != "" {
		canonicalMeta.Summary = aliasSummary
	}
	// The copied messages keep their usage fields, so the spend moves with the
	// counters instead of being summed again from the copy. The alias stops
	// reporting it once the canonical session holds it.
	moved := usageOf(s.jsonlPath(alias), aliasMeta)
	canonicalMeta.Usage = nonEmptyUsage(mergeUsage(usageOf(s.jsonlPath(sessionKey), canonicalMeta), moved))
	canonicalMeta.UsageTracked = true

	data, err := encodeRecords(aliasHistory)
	if err != nil {
		return false, err
	}
	canonicalMeta.JournalBytes = int64(len(data))
	if err := s.writeJournal(sessionKey, data); err != nil {
		return false, err
	}
	if err := s.writeMeta(sessionKey, canonicalMeta); err != nil {
		if rollbackErr := s.restoreRawJSONL(sessionKey, previousJSONL, hadPreviousJSONL); rollbackErr != nil {
			return false, fmt.Errorf("memory: write promoted meta: %w (rollback jsonl: %v)", err, rollbackErr)
		}
		return false, err
	}

	aliasMeta.Usage = nil
	aliasMeta.UsageTracked = true
	if err := s.writeMeta(alias, aliasMeta); err != nil {
		return true, fmt.Errorf("memory: clear promoted alias usage: %w", err)
	}
	return true, nil
}

func (s *JSONLStore) canonicalHasVisibleContent(sessionKey string) (bool, error) {
	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return false, err
	}
	return s.canonicalMetaHasVisibleContent(sessionKey, meta)
}

// canonicalMetaHasVisibleContent reports whether the canonical session has any
// visible content without reading the whole JSONL. Count/Skip cover sessions
// with current metadata; the file-size check keeps legacy metadata (where
// Count may be missing) safe.
func (s *JSONLStore) canonicalMetaHasVisibleContent(
	sessionKey string,
	meta SessionMeta,
) (bool, error) {
	if meta.Count > meta.Skip || strings.TrimSpace(meta.Summary) != "" {
		return true, nil
	}

	info, err := os.Stat(s.jsonlPath(sessionKey))
	if err == nil {
		return info.Size() > 0, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, fmt.Errorf("memory: stat canonical jsonl: %w", err)
}

func (s *JSONLStore) readRawJSONL(sessionKey string) ([]byte, bool, error) {
	data, err := os.ReadFile(s.jsonlPath(sessionKey))
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("memory: read jsonl: %w", err)
	}
	return data, true, nil
}

func (s *JSONLStore) restoreRawJSONL(sessionKey string, data []byte, existed bool) error {
	path := s.jsonlPath(sessionKey)
	if !existed {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("memory: remove jsonl rollback: %w", err)
		}
		return nil
	}
	if err := fileutil.WriteFileAtomic(path, data, 0o644); err != nil {
		return fmt.Errorf("memory: restore jsonl rollback: %w", err)
	}
	return nil
}

func (s *JSONLStore) AddMessage(ctx context.Context, sessionKey, role, content string) error {
	return s.AddFullMessage(ctx, sessionKey, providers.Message{Role: role, Content: content})
}

func (s *JSONLStore) AddFullMessage(ctx context.Context, sessionKey string, msg providers.Message) error {
	return s.AppendEntry(ctx, sessionKey, transcript.Entry{Message: msg})
}

// AddModelMessage stores private input or a delivery acknowledgement.
func (s *JSONLStore) AddModelMessage(ctx context.Context, key string, msg providers.Message) error {
	return s.AppendEntry(ctx, key, transcript.Entry{Message: msg, ModelOnly: true})
}

func (s *JSONLStore) AppendEntry(_ context.Context, sessionKey string, entry transcript.Entry) error {
	return s.addRecord(sessionKey, entry.Record())
}

func (s *JSONLStore) addRecord(sessionKey string, record transcript.Record) error {
	if messageutil.IsTransientAssistantThoughtMessage(record.Message) {
		return nil
	}

	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return err
	}
	return s.appendRecordLocked(sessionKey, record, &meta)
}

func (s *JSONLStore) appendRecordLocked(sessionKey string, record transcript.Record, meta *SessionMeta) error {
	now := time.Now()
	if record.CreatedAt == nil {
		record.CreatedAt = &now
	}
	line, err := encodeRecord(record)
	if err != nil {
		return err
	}
	path := s.jsonlPath(sessionKey)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0o600)
	created := os.IsNotExist(err)
	if created {
		f, err = os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY|os.O_APPEND, 0o600)
	}
	if err != nil {
		return fmt.Errorf("memory: open jsonl for append: %w", err)
	}
	before, err := f.Stat()
	if err != nil {
		f.Close()
		return fmt.Errorf("memory: stat jsonl: %w", err)
	}
	// Do not publish a new size over stale counters. Recovery uses the
	// same file boundary as startup and does not write a second meta file.
	if created {
		meta.summarizeRecords(nil)
	} else if !meta.MatchesJournal(before.Size()) {
		if err = meta.recount(path); err != nil {
			f.Close()
			return err
		}
	}
	if meta.Unterminated {
		line = append([]byte{'\n'}, line...)
		meta.Unterminated = false
	}
	n, writeErr := f.Write(line)
	if writeErr == nil && s.durableWrites {
		writeErr = f.Sync()
	}
	if closeErr := f.Close(); writeErr == nil {
		writeErr = closeErr
	}
	if writeErr == nil {
		if meta.Count == 0 && meta.CreatedAt.IsZero() {
			meta.CreatedAt = now
		}
		meta.JournalBytes = before.Size() + int64(n)
		meta.Count++
		meta.observeMessage(record)
		meta.UpdatedAt = now
		s.recordUsage(sessionKey, meta, record.Message)
		writeErr = s.writeMeta(sessionKey, *meta)
	}
	if writeErr == nil {
		return nil
	}

	// Never report a failed tool call while leaving its delivery in history.
	// Only undo this append. An external reader may have replaced the file.
	cause := fmt.Errorf("memory: append session record: %w", writeErr)
	current, err := os.Stat(path)
	if os.IsNotExist(err) {
		return cause
	}
	if err != nil {
		return errors.Join(cause, err)
	}
	if !os.SameFile(before, current) || current.Size() != before.Size()+int64(n) {
		return errors.Join(cause, errors.New("memory: log changed during rollback"))
	}
	if created {
		return errors.Join(cause, os.Remove(path))
	}
	return errors.Join(cause, os.Truncate(path, before.Size()))
}

func (s *JSONLStore) GetHistory(
	_ context.Context, sessionKey string,
) ([]providers.Message, error) {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return nil, err
	}

	// Pass meta.Skip so readMessages skips those lines without
	// unmarshaling them — avoids wasted CPU on truncated messages.
	msgs, err := readMessages(s.jsonlPath(sessionKey), meta.Skip)
	if err != nil {
		return nil, err
	}

	return msgs, nil
}

func (s *JSONLStore) GetSummary(
	_ context.Context, sessionKey string,
) (string, error) {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return "", err
	}
	return meta.Summary, nil
}

func (s *JSONLStore) SetSummary(
	_ context.Context, sessionKey, summary string,
) error {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return err
	}
	now := time.Now()
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = now
	}
	meta.Summary = summary
	meta.UpdatedAt = now

	return s.writeMeta(sessionKey, meta)
}

func (s *JSONLStore) TruncateHistory(
	_ context.Context, sessionKey string, keepLast int,
) error {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return err
	}

	rawCount, retainedRawLines, scanErr := scanRetainedMessageLines(s.jsonlPath(sessionKey))
	if scanErr != nil {
		return scanErr
	}
	originalSkip := meta.Skip
	meta.Count = rawCount
	if meta.Skip > meta.Count {
		meta.Skip = meta.Count
	}

	activeStart := sort.Search(len(retainedRawLines), func(i int) bool {
		return retainedRawLines[i] > meta.Skip
	})
	activeRetainedCount := len(retainedRawLines) - activeStart
	meta.MessageCount = min(max(keepLast, 0), activeRetainedCount)

	switch {
	case keepLast <= 0 || activeRetainedCount == 0:
		meta.Skip = meta.Count
		meta.Title, meta.TitleRequest, meta.Preview = "", "", ""
		meta.DisplayCount = new(int)
		meta.GenUISequence = 0
	case keepLast < activeRetainedCount:
		activeRawLines := retainedRawLines[activeStart:]
		meta.Skip = activeRawLines[activeRetainedCount-keepLast-1]
		if err = meta.recount(s.jsonlPath(sessionKey)); err != nil {
			return err
		}
	}
	if originalSkip != meta.Skip {
		meta.HistoryEpoch = rand.Text()
	}
	meta.UpdatedAt = time.Now()

	if err := s.writeMeta(sessionKey, meta); err != nil {
		return err
	}
	s.views.drop(sessionKey)
	return nil
}

func (s *JSONLStore) SetHistory(ctx context.Context, key string, history []providers.Message) error {
	return s.EditHistory(ctx, key, transcript.HistoryEdit{Replace: true, Messages: history})
}

// EditHistory removes a contiguous range while preserving the record identities
// of the remaining prefix and suffix. Only tool result contents may be pruned.
func (s *JSONLStore) EditHistory(ctx context.Context, key string, edit transcript.HistoryEdit) error {
	sessionKey := key
	history := edit.Messages
	var selection *transcript.HistoryEdit
	if edit.Replace {
		history = messageutil.FilterInvalidHistoryMessages(history)
	} else {
		if edit.Start < 0 || edit.End < edit.Start || edit.Start > len(history) ||
			edit.End > edit.SourceCount || len(history)-edit.Start > edit.SourceCount-edit.End {
			return errors.New("memory: invalid history edit")
		}
		selection = &edit
	}
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return err
	}
	previous := meta
	if edit.Summary != nil {
		meta.Summary = *edit.Summary
	}
	now := time.Now()
	if meta.CreatedAt.IsZero() {
		meta.CreatedAt = now
	}
	// The counters are left alone: they already cover every message appended
	// before this call. Initializing them first keeps the spend of the messages
	// this call drops.
	s.ensureUsageTracked(sessionKey, &meta)
	records, err := s.recordsForHistory(ctx, sessionKey, meta.Skip, history, selection)
	if err != nil {
		return err
	}
	meta.summarizeRecords(records)
	if len(history) == 0 {
		meta.Title, meta.TitleRequest = "", ""
	}
	meta.UpdatedAt = now

	for i := range records {
		if records[i].CreatedAt == nil {
			records[i].CreatedAt = &now
		}
	}

	if ctx != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err = s.commitJournal(sessionKey, previous, &meta, records); err != nil {
		return err
	}
	// The journal rename already committed this update. Removing the
	// previous metadata is housekeeping and must not make a caller retry
	// a successful commit. The next metadata write also drops the old copy.
	if cleanupErr := s.writeMeta(sessionKey, meta); cleanupErr != nil {
		log.Printf("memory: finalize history metadata for %q: %v", sessionKey, cleanupErr)
	}
	return nil
}

// Compact physically rewrites the JSONL file, dropping all logically
// skipped lines. This reclaims disk space that accumulates after
// repeated TruncateHistory calls.
//
// It also removes obsolete delivery records from untruncated journals.

func (s *JSONLStore) Compact(
	_ context.Context, sessionKey string,
) error {
	l := s.sessionLock(sessionKey)
	l.Lock()
	defer l.Unlock()

	meta, err := s.readMeta(sessionKey)
	if err != nil {
		return err
	}
	if meta.Skip == 0 {
		f, err := os.Open(s.jsonlPath(sessionKey))
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		found := false
		scanner := bufio.NewScanner(f)
		scanner.Buffer(nil, maxLineSize)
		for scanner.Scan() {
			if legacyDelivery(scanner.Bytes()) {
				found = true
				break
			}
		}
		f.Close()
		if err := scanner.Err(); err != nil {
			return err
		}
		if !found {
			return nil
		}
	}

	// Read only the active messages, skipping truncated lines
	// without unmarshaling them.
	active, err := readRecords(s.jsonlPath(sessionKey), meta.Skip)
	if err != nil {
		return err
	}

	// A retained suffix can start with edits for an already trimmed card.
	var replay genui.Replay
	for i := range active {
		if err = replay.Retain(active[i].Presentation, true); err != nil {
			return err
		}
	}
	if _, err = replay.Snapshot(); err != nil {
		return err
	}
	previous := meta
	s.ensureUsageTracked(sessionKey, &meta)
	meta.summarizeRecords(active)
	meta.UpdatedAt = time.Now()
	// Compaction preserves the logical contents. A later append folds
	// the equivalent layouts into one without an extra metadata write.
	return s.commitJournal(sessionKey, previous, &meta, active)
}

// A rewrite has one commit point: renaming the new journal. Until the
// rename, readers select the previous metadata from the prepared manifest.
// Ordinary append-only writes do not need to read or create a manifest.
func (s *JSONLStore) commitJournal(
	key string,
	previous SessionMeta,
	meta *SessionMeta,
	records []transcript.Record,
) error {
	if len(records) > 0 {
		records[0].Generation = meta.HistoryEpoch
	}
	data, err := encodeRecords(records)
	if err != nil {
		return err
	}
	meta.JournalBytes = int64(len(data))
	if err = s.writeManifest(key, journalManifest{SessionMeta: *meta, Previous: &previous}); err != nil {
		return err
	}
	if err = s.writeJournal(key, data); err != nil {
		return errors.Join(err, s.writeMeta(key, previous))
	}
	return nil
}

func encodeRecords(records []transcript.Record) ([]byte, error) {
	var buf bytes.Buffer
	for _, record := range records {
		line, err := encodeRecord(record)
		if err != nil {
			return nil, err
		}
		buf.Write(line)
	}
	return buf.Bytes(), nil
}

func (s *JSONLStore) writeJournal(key string, data []byte) error {
	write := fileutil.WriteFileAtomic
	if !s.durableWrites {
		write = fileutil.WriteFileAtomicNoSync
	}
	if err := write(s.jsonlPath(key), data, 0o600); err != nil {
		return err
	}
	s.views.drop(key)
	return nil
}

// ListSessions returns all known session keys by reading .meta.json files.
func (s *JSONLStore) ListSessions() []string {
	var keys []string
	_ = s.walkMetas(context.Background(), func(meta SessionMeta) { keys = append(keys, meta.Key) })
	return keys
}

// Metadata writes are atomic replacements. Listing does not need to open
// every transcript or repair it again after startup.
func (s *JSONLStore) walkMetas(ctx context.Context, visit func(SessionMeta)) error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		meta, found, err := readMetaFile(filepath.Join(s.dir, entry.Name()))
		if err != nil && !found {
			return err
		}
		if err == nil && meta.Key != "" {
			visit(meta)
		}
	}
	return nil
}

func (s *JSONLStore) Close() error {
	return nil
}
