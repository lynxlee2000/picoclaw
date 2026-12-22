package memory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/textutil"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

var ErrInvalidFork = errors.New("invalid fork position or destination")

func (s *JSONLStore) ListSessionMetas(ctx context.Context) ([]SessionMeta, error) {
	items := make([]SessionMeta, 0)
	if err := s.walkMetas(ctx, func(meta SessionMeta) {
		if !meta.UpdatedAt.IsZero() {
			items = append(items, meta)
		}
	}); err != nil {
		return nil, err
	}
	slices.SortStableFunc(items, func(a, b SessionMeta) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return items, nil
}

func (s *JSONLStore) GetSessionPage(
	ctx context.Context,
	key string,
	before, limit int,
) (SessionMeta, transcript.Page, error) {
	key, found, err := s.ResolveSessionKey(ctx, key)
	if err != nil {
		return SessionMeta{}, transcript.Page{}, err
	}
	if !found {
		return SessionMeta{}, transcript.Page{}, os.ErrNotExist
	}
	return s.pages.Page(ctx, s.dir, key, before, limit)
}

func (s *JSONLStore) SearchSessions(ctx context.Context, query string, limit int) ([]SessionMeta, error) {
	list, err := s.ListSessionMetas(ctx)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	items := make([]SessionMeta, 0)
	query = strings.ToLower(strings.TrimSpace(query))
	for _, meta := range list {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		match := strings.Contains(strings.ToLower(meta.ForkTitle+" "+meta.Title), query)
		if !match {
			err := ScanTranscriptFile(ctx, s.jsonlPath(meta.Key), meta.Skip, func(row transcript.Row) bool {
				match = strings.Contains(strings.ToLower(row.Content), query)
				return !match
			})
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
		}
		if match {
			items = append(items, meta)
		}
		if len(items) >= limit {
			break
		}
	}
	return items, nil
}

// ForkSession copies the source up to an exclusive record cursor (-1 for
// the entire history). The optional anchor verifies a displayed selection
// against the original record under the same lock as the copy.
func (s *JSONLStore) ForkSession(
	ctx context.Context,
	source string,
	at int,
	key, title string,
	scope json.RawMessage,
	anchor ...transcript.Row,
) error {
	return s.ForkSessionTo(ctx, s, source, at, key, title, scope, anchor...)
}

// ForkSessionTo copies the source session from s into target (which may be s
// or another agent's JSONLStore) under a deadlock-free striped lock pair.
func (s *JSONLStore) ForkSessionTo(
	ctx context.Context,
	target *JSONLStore,
	source string,
	at int,
	key, title string,
	scope json.RawMessage,
	anchor ...transcript.Row,
) error {
	if target == nil {
		target = s
	}
	canonical, found, err := s.ResolveSessionKey(ctx, source)
	if err != nil {
		return err
	}
	if !found {
		return os.ErrNotExist
	}
	unlock := s.lockSessionPairAcross(target, canonical, key)
	defer unlock()
	if !s.sessionExists(canonical) {
		return os.ErrNotExist
	}
	if key == "" || target.sessionExists(key) || len(anchor) > 1 {
		return ErrInvalidFork
	}
	meta, err := s.readMeta(canonical)
	if err != nil {
		return err
	}
	history, full, err := s.forkPrefix(ctx, canonical, meta.Skip, at)
	if err != nil {
		return err
	}
	if at < 0 {
		at = len(history)
	}
	now := time.Now().UTC()
	fork := SessionMeta{
		Key: key, ForkedFrom: canonical, ForkTitle: title, ForkIndex: at,
		ForkDepth: meta.ForkDepth + 1, CreatedAt: now, UpdatedAt: now, Scope: scope, UsageTracked: true,
	}
	if full {
		fork.Summary = meta.Summary
	}
	if len(anchor) != 0 {
		selected := anchor[0]
		if at == 0 || selected.Index != at-1 {
			return ErrInvalidFork
		}
		original, ok := history[selected.Index].OriginalRow(selected.Index, selected.ID)
		if !ok || original.Role != "assistant" || (selected.ID == "" && original.Content != selected.Content) {
			return ErrInvalidFork
		}
		fork.ForkRowID = original.ID
		if fork.ForkTitle == "" {
			fork.ForkTitle = original.Content
		}
	} else if at > 0 && fork.ForkTitle == "" {
		// Requests made by record cursor have no display row. Recover the
		// original caption, never a subsequent edit of the selected surface.
		r := history[at-1]
		if row, ok := r.ForTranscript(at - 1); ok && row.Role == "assistant" {
			fork.ForkTitle, fork.ForkRowID = row.Content, row.ID
		} else if r.Presentation != nil && len(r.Presentation.Surfaces) > 0 {
			fork.ForkTitle = r.Presentation.Surfaces[0].Fallback
		}
	}
	if at > 0 {
		fork.ForkDisplayIndex = forkDisplayOffset(history[:at], fork.ForkRowID)
		// A deletion after a partial fork point can already have shifted
		// earlier rows in the parent. Index that case on demand.
		if fork.ForkRowID != "" && (full || meta.SurfaceSequence == 0) {
			fork.ForkHistoryEpoch, fork.ForkSurfaceSequence = meta.HistoryEpoch, meta.SurfaceSequence
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if title == "" {
		fork.ForkTitle = textutil.TruncateRunesTotal(strings.Join(strings.Fields(fork.ForkTitle), " "), 60)
	}
	return target.writeFork(fork, history)
}

// The list can expose the original display position from metadata. The
// detail view resolves the immutable row ID against the current parent.
func forkDisplayOffset(records []transcript.Record, id string) int {
	offset := 0
	for i, r := range records {
		if d := r.Presentation; d != nil && d.Epoch != "" {
			offset -= len(d.Deleted)
			for _, surface := range d.Surfaces {
				if !surface.Created {
					continue
				}
				if a2ui.MessageID(surface.SurfaceID) == id {
					return max(0, offset)
				}
				offset++
			}
		} else if row, ok := r.ForTranscript(i); ok {
			n, total, bodies := row.DisplayCounts()
			if i == len(records)-1 && row.Role == "assistant" {
				for j := range bodies {
					if transcript.SegmentID(row.ID, j) == id {
						return max(0, offset+total-n+j)
					}
				}
				return max(0, offset+total-n)
			}
			offset += total
		}
	}
	return max(0, offset-1)
}

// Stop deliveries at the selected row, but keep the complete model tool group.
func (s *JSONLStore) forkPrefix(ctx context.Context, key string, skip, at int) ([]transcript.Record, bool, error) {
	if at < -1 {
		return nil, false, ErrInvalidFork
	}
	var records []transcript.Record
	pending := make(map[string]bool)
	full := true
	_, _, err := scanRecords(ctx, s.jsonlPath(key), skip, allRecords, func(_ int, r transcript.Record) error {
		if at >= 0 && len(records) >= at {
			if len(pending) == 0 {
				full = false
				return io.EOF
			}
			if r.Presentation != nil {
				full = false
				return nil
			}
			if r.Role != "tool" || !pending[r.ToolCallID] {
				return ErrInvalidFork
			}
		}
		if r.Presentation == nil {
			if r.Role == "tool" {
				delete(pending, r.ToolCallID)
			} else {
				clear(pending)
				for _, call := range r.ToolCalls {
					if call.ID != "" {
						pending[call.ID] = true
					}
				}
			}
		}
		records = append(records, r)
		return nil
	})
	if err != nil {
		return nil, false, err
	}
	if at > len(records) || len(pending) > 0 {
		return nil, false, ErrInvalidFork
	}
	return records, full, nil
}

func (s *JSONLStore) writeFork(fork SessionMeta, history []transcript.Record) error {
	key := fork.Key
	fork.summarizeRecords(history)
	transcript.Rekey(history)
	data, err := encodeRecords(history)
	if err != nil {
		return err
	}
	fork.JournalBytes = int64(len(data))
	if err := s.writeJournal(key, data); err != nil {
		return err
	}
	if err := s.writeMeta(key, fork); err != nil {
		return errors.Join(err, os.Remove(s.jsonlPath(key)))
	}
	s.index.store(key, nil)
	return nil
}
