package memory

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"sync"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// Active views are disposable projections. The session log is the only
// commit point. Entries are immutable and bounded independently of chat count.
type viewCache struct {
	mu      sync.Mutex
	entries []cachedView // most recently used first
}

type cachedView struct {
	key      string
	file     os.FileInfo
	epoch    string
	snapshot a2ui.State
}

func (v *viewCache) get(key string, meta SessionMeta, file os.FileInfo) (a2ui.State, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for i, entry := range v.entries {
		if entry.key == key && entry.epoch == meta.HistoryEpoch && entry.snapshot.Sequence == meta.SurfaceSequence &&
			os.SameFile(entry.file, file) &&
			meta.MatchesJournal(file.Size()) {
			copy(v.entries[1:i+1], v.entries[:i])
			v.entries[0] = entry
			return entry.snapshot, true
		}
	}
	return a2ui.State{}, false
}

func (v *viewCache) drop(key string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.entries = slices.DeleteFunc(v.entries, func(e cachedView) bool { return e.key == key })
}

func (v *viewCache) put(key, epoch string, file os.FileInfo, snapshot a2ui.State) {
	const maxCachedSessions = 8
	v.mu.Lock()
	defer v.mu.Unlock()
	v.entries = slices.DeleteFunc(v.entries, func(e cachedView) bool { return e.key == key })
	if len(v.entries) == maxCachedSessions {
		v.entries = v.entries[:maxCachedSessions-1]
	}
	v.entries = slices.Insert(v.entries, 0, cachedView{key: key, epoch: epoch, file: file, snapshot: snapshot})
}

func (s *JSONLStore) viewLocked(ctx context.Context, key string, meta SessionMeta) (a2ui.State, error) {
	// A file-backed Web client may delete and recreate this chat. Model
	// appends preserve file identity, replacements invalidate the cache.
	file, err := os.Stat(s.jsonlPath(key))
	if os.IsNotExist(err) {
		s.views.drop(key)
		return a2ui.State{}, nil
	}
	if err != nil {
		return a2ui.State{}, err
	}
	// Text and media deliveries do not advance the surface sequence. Avoid
	// replaying a large surface-free journal just to append an attachment.
	if meta.SurfaceSequence == 0 && meta.MatchesJournal(file.Size()) {
		return a2ui.State{}, nil
	}
	if snapshot, ok := s.views.get(key, meta, file); ok {
		return snapshot, nil
	}
	var replay transcript.Replay
	_, found, err := scanRecords(
		ctx,
		s.jsonlPath(key),
		meta.Skip,
		deliveryRecords,
		func(_ int, r transcript.Record) error {
			return replay.Append(r.Presentation)
		},
	)
	if err != nil || !found {
		return a2ui.State{}, err
	}
	view := replay.State()
	s.views.put(key, meta.HistoryEpoch, file, view)
	return view, nil
}

// Present validates and appends a delivery under the same lock as history
// mutations. A nil output reads the current snapshot without creating a chat.
func (s *JSONLStore) Present(
	ctx context.Context,
	key string,
	scope json.RawMessage,
	out *transcript.Output,
) (transcript.Commit, error) {
	lock := s.sessionLock(key)
	lock.Lock()
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return transcript.Commit{}, err
	}
	meta, err := s.readMeta(key)
	if err != nil {
		return transcript.Commit{}, err
	}
	current, err := s.viewLocked(ctx, key, meta)
	if err != nil || out == nil {
		return transcript.Commit{State: current}, err
	}
	next, record, err := out.Apply(current)
	if err != nil {
		return transcript.Commit{State: current}, err
	}
	if err := ctx.Err(); err != nil {
		return transcript.Commit{State: current}, err
	}
	if record.Presentation == nil {
		return transcript.Commit{State: current}, nil
	}
	if len(meta.Scope) == 0 {
		meta.Scope = cloneRawJSON(scope)
	}
	if err := s.appendRecordLocked(key, record, &meta); err != nil {
		s.views.drop(key)
		return transcript.Commit{State: current}, err
	}
	if file, statErr := os.Stat(s.jsonlPath(key)); statErr == nil {
		s.views.put(key, meta.HistoryEpoch, file, next)
	}
	return transcript.Commit{State: next}, nil
}
