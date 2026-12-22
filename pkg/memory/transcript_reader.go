package memory

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"github.com/sipeed/picoclaw/pkg/providers/messageutil"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

const maxShardCacheEntries = 16

// TranscriptReader caches record positions, never full model histories. A small
// bounded map per lock shard prevents thrashing between active sessions while
// capping retained indexes. A reader is reusable across directories and requires
// no background service.
type TranscriptReader struct {
	cache [numLockShards]map[string]*journalIndex
}

type journalIndex struct {
	file          os.FileInfo
	epoch         string
	skip          int
	next          int
	extendable    bool
	records       []recordPosition
	inputIDs      []string // Includes private user entries, without their bodies.
	anchors       func() map[string]int
	groups        []recordGroup
	batch         transcript.Groups
	surfaces      transcript.DeliveryIndex
	displayTotal  int
	thoughts      int
	preview       string
	contextTokens int
	contextModel  string
}

type recordPosition struct {
	offset  int64
	size    int
	index   int
	surface int // one-based index into surfaces.Rows, zero for ordinary entries
	display int
	group   bool
	replyID string
	bodies  int
	thought bool
}

type recordGroup struct {
	start   int // position in records
	display int
}

// Summary supplies the display counts of an older session without loading its
// bodies into a result slice. New journals already store this in SessionMeta.
func (r *TranscriptReader) Summary(ctx context.Context, dir, key string) (SessionMeta, error) {
	meta, _, err := r.Page(ctx, dir, key, 0, 0)
	return meta, err
}

// Page reads a committed file prefix. History replacement,
// compaction and deletion replace or unlink the file, leaving its open handle
// usable. The shard lock is never held during a scan or row decoding.
func (r *TranscriptReader) Page(
	ctx context.Context,
	dir, key string,
	before, limit int,
) (SessionMeta, transcript.Page, error) {
	var page transcript.Page
	meta, err := r.withIndex(ctx, dir, key, func(index *journalIndex, f *os.File) error {
		var err error
		page, err = index.readPage(ctx, f, before, limit)
		return err
	})
	return meta, page, err
}

// withIndex keeps the file and its immutable index on the same revision.
func (r *TranscriptReader) withIndex(
	ctx context.Context,
	dir, key string,
	visit func(*journalIndex, *os.File) error,
) (SessionMeta, error) {
	if err := ctx.Err(); err != nil {
		return SessionMeta{}, err
	}
	baseName := SessionFileBase(key)
	if !validSessionFileBase(baseName) {
		return SessionMeta{}, os.ErrNotExist
	}
	path := filepath.Join(dir, baseName+".jsonl")
	shard := sessionShard(path)
	lock := &sessionLocks[shard]
	lock.Lock()
	meta, found, err := ReadSessionMeta(dir, key)
	if err != nil {
		lock.Unlock()
		return meta, err
	}
	// Open relative to dir (not filepath.Dir(path)) to guarantee root confinement
	// and permit replacement of an open journal on Windows.
	f, err := os.OpenInRoot(dir, baseName+".jsonl")
	if err != nil {
		lock.Unlock()
		if found && errors.Is(err, os.ErrNotExist) {
			return meta, nil
		}
		return meta, err
	}
	info, err := f.Stat()
	var cached *journalIndex
	if entries := r.cache[shard]; entries != nil {
		cached = entries[path]
	}
	// Only one builder may extend the backing slices past the published
	// lengths. Current readers retain their immutable prefix. A concurrent
	// miss can build its own index without blocking writers or other readers.
	match := err == nil && cached != nil && cached.epoch == meta.HistoryEpoch && cached.skip == meta.Skip &&
		os.SameFile(cached.file, info)
	hit := match && cached.file.Size() == info.Size() && cached.file.ModTime().Equal(info.ModTime())
	if !hit && r.cache[shard] != nil {
		delete(r.cache[shard], path)
	}
	lock.Unlock()
	defer f.Close()
	if err != nil {
		return meta, err
	}
	if meta.Key == "" {
		meta.Key = key
	}
	index := cached
	if !hit {
		index = &journalIndex{file: info, epoch: meta.HistoryEpoch, skip: meta.Skip}
		var base int64
		if match && cached.extendable && cached.file.Size() < info.Size() {
			*index = *cached
			index.file = info
			index.batch = cached.batch.Clone()
			base = cached.file.Size()
		}
		if err = index.scan(ctx, f, base); err != nil {
			return meta, err
		}
		lock.Lock()
		entries := r.cache[shard]
		if entries == nil {
			entries = make(map[string]*journalIndex, 4)
			r.cache[shard] = entries
		}
		if _, exists := entries[path]; !exists {
			if len(entries) >= maxShardCacheEntries {
				// Evict one entry to keep per-shard memory strictly bounded.
				for k := range entries {
					delete(entries, k)
					break
				}
			}
			entries[path] = index
		}
		lock.Unlock()
	}
	if !meta.MatchesJournal(info.Size()) {
		// Legacy and interrupted writes can still supply a complete list
		// summary from the same read-only index without rewriting metadata.
		meta.DisplayCount = new(index.displayTotal - index.thoughts)
		meta.Preview = index.preview
	}
	return meta, visit(index, f)
}

// The tail of an append-only file cannot change a previous group except
// when a surface is removed. Only those operations need to rebuild offsets.
func (idx *journalIndex) scan(ctx context.Context, f *os.File, base int64) error {
	start := len(idx.records)
	skip := idx.skip
	if base != 0 {
		skip = 0
	}
	sharedSurfaces := base != 0
	source := io.NewSectionReader(f, base, idx.file.Size()-base)
	_, err := scanOffsets(ctx, source, skip, func(_ int, pos int64, data []byte) error {
		var rec transcript.Record
		if err := json.Unmarshal(data, &rec); err != nil {
			log.Printf("memory: skipping corrupt record at byte %d in %s: %v", base+pos, filepath.Base(f.Name()), err)
			return nil
		}
		if messageutil.IsTransientAssistantThoughtMessage(rec.Message) {
			return nil
		}
		if d := rec.Presentation; d != nil && d.Epoch != "" {
			if sharedSurfaces {
				idx.surfaces = idx.surfaces.Clone()
				sharedSurfaces = false
			}
			if start > 0 && len(d.Deleted) > 0 {
				start = 0
				idx.groups = nil
				idx.displayTotal = 0
			}
		}
		return idx.add(rec, base+pos, len(data))
	})
	if err != nil {
		return err
	}
	idx.extendable, err = endsAtRecordBoundary(f, idx.file.Size())
	if err != nil {
		return err
	}
	idx.groupRows(start)
	// Only a fork whose parent changed needs the display lookup. Each
	// immutable revision builds it at most once, without decoding any bodies.
	idx.anchors = sync.OnceValue(idx.replyOffsets)
	return nil
}

func (idx *journalIndex) add(rec transcript.Record, offset int64, size int) error {
	n := idx.next
	idx.next++
	if rec.Role == "user" && rec.ID != "" {
		idx.inputIDs = append(idx.inputIDs, rec.ID)
	}
	if d := rec.Presentation; d != nil && d.Epoch != "" {
		start := len(idx.surfaces.Rows)
		if err := idx.surfaces.Append(n, rec); err != nil {
			return err
		}
		for i := start; i < len(idx.surfaces.Rows); i++ {
			group := i == start && idx.batch.Starts(idx.surfaces.Rows[i])
			idx.records = append(idx.records, recordPosition{index: n, surface: i + 1, display: 1, group: group})
		}
		return nil
	}
	// Handled media can end a turn with a model-only acknowledgement.
	// Its token count still describes the latest model context.
	if u := rec.Usage; u != nil && u.ContextTokens > 0 {
		idx.contextTokens, idx.contextModel = u.ContextTokens, rec.ModelName
	}
	row, visible := rec.ForTranscript(n)
	if !visible {
		return nil
	}
	if idx.preview == "" {
		idx.preview = transcript.Preview(row.Message)
	}
	visibleCount, display, bodies := row.DisplayCounts()
	idx.thoughts += display - visibleCount
	p := recordPosition{offset: offset, size: size, index: n, display: display, group: idx.batch.Starts(row)}
	if row.Role == "assistant" && bodies > 0 {
		p.replyID, p.bodies, p.thought = row.ID, bodies, display > visibleCount
	}
	idx.records = append(idx.records, p)
	return nil
}

func (idx *journalIndex) groupRows(from int) {
	start := false
	for i := from; i < len(idx.records); i++ {
		p := idx.records[i]
		start = start || p.group
		if p.surface != 0 {
			row := idx.surfaces.Rows[p.surface-1]
			if row.SurfaceID == "" && row.Content == "" {
				continue
			}
		}
		if start || len(idx.groups) == 0 {
			idx.groups = append(idx.groups, recordGroup{start: i, display: idx.displayTotal})
			start = false
		}
		idx.displayTotal += p.display
	}
}

// visitReplies walks display positions without reading the journal. A
// removed surface no longer occupies a row. Evicted surfaces retain a caption.
func (idx *journalIndex) visitReplies(visit func(record int, id string, display int) bool) {
	offset := 0
	for _, p := range idx.records {
		if p.surface != 0 {
			row := idx.surfaces.Rows[p.surface-1]
			if row.SurfaceID == "" && row.Content == "" {
				continue
			}
			if !visit(p.index, row.ID, offset) {
				return
			}
		} else if p.bodies > 0 {
			start := offset
			if p.thought {
				start++
			}
			for j := range p.bodies {
				if !visit(p.index, transcript.SegmentID(p.replyID, j), start+j) {
					return
				}
			}
		}
		offset += p.display
	}
}

func (idx *journalIndex) replyOffsets() map[string]int {
	offsets := make(map[string]int)
	idx.visitReplies(func(_ int, id string, display int) bool {
		if id != "" {
			offsets[id] = display
		}
		return true
	})
	return offsets
}

// ForkPosition resolves a stored fork anchor in the current parent. Plain
// appends preserve the original offset. Rewrites and surface edits may move it.
func (r *TranscriptReader) ForkPosition(ctx context.Context, dir string, parent, fork SessionMeta) (int, error) {
	if fork.ForkHistoryEpoch != "" && fork.ForkHistoryEpoch == parent.HistoryEpoch &&
		fork.ForkSurfaceSequence == parent.SurfaceSequence {
		return fork.ForkDisplayIndex, nil
	}
	var position int
	_, err := r.withIndex(ctx, dir, parent.Key, func(idx *journalIndex, _ *os.File) error {
		if fork.ForkRowID != "" {
			position = idx.anchors()[fork.ForkRowID]
			return nil
		}
		// Legacy forks retained only an exclusive record cursor.
		idx.visitReplies(func(record int, _ string, display int) bool {
			if record >= fork.ForkIndex {
				return false
			}
			position = display
			return true
		})
		return nil
	})
	return position, err
}

func (idx *journalIndex) readPage(ctx context.Context, f *os.File, before, limit int) (transcript.Page, error) {
	page := transcript.Page{
		Cursor:        idx.surfaces.Cursor,
		DisplayTotal:  idx.displayTotal,
		ContextTokens: idx.contextTokens,
		ContextModel:  idx.contextModel,
	}
	end := len(idx.records)
	if before >= 0 {
		end = sort.Search(end, func(i int) bool { return idx.records[i].index >= before })
	}
	groups := sort.Search(len(idx.groups), func(i int) bool { return idx.groups[i].start >= end })
	if groups == 0 {
		return page, nil
	}
	first := max(0, groups-max(1, limit))
	g := idx.groups[first]
	if first > 0 {
		page.Start = idx.records[g.start].index
	}
	page.DisplayStart = g.display
	page.Rows = make([]transcript.Row, 0, end-g.start)
	var buf []byte
	for _, p := range idx.records[g.start:end] {
		if err := ctx.Err(); err != nil {
			return transcript.Page{}, err
		}
		if p.surface != 0 {
			row := idx.surfaces.Rows[p.surface-1]
			if row.SurfaceID != "" || row.Content != "" {
				page.Rows = append(page.Rows, row)
			}
			continue
		}
		if cap(buf) < p.size {
			buf = make([]byte, p.size)
		}
		buf = buf[:p.size]
		if _, err := f.ReadAt(buf, p.offset); err != nil {
			return transcript.Page{}, err
		}
		var rec transcript.Record
		if err := json.Unmarshal(buf, &rec); err != nil {
			return transcript.Page{}, err
		}
		if row, ok := rec.ForTranscript(p.index); ok {
			page.Rows = append(page.Rows, row)
		}
	}
	return page, nil
}
