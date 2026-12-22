package memory

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// Pause inside the scan, after the file and committed size have been captured.
type pausedPageRead struct {
	context.Context
	checks           int
	started, release chan struct{}
}

func (c *pausedPageRead) Err() error {
	c.checks++
	if c.checks == 4 {
		close(c.started)
		<-c.release
	}
	return c.Context.Err()
}

func TestPageSnapshotAllowsConcurrentAppend(t *testing.T) {
	s := newTestStore(t)
	const key = "snapshot"
	history := make([]providers.Message, 500)
	for i := range history {
		history[i] = providers.Message{Role: "assistant", Content: fmt.Sprint(i)}
	}
	if err := s.SetHistory(t.Context(), key, history); err != nil {
		t.Fatal(err)
	}
	ctx := &pausedPageRead{Context: t.Context(), started: make(chan struct{}), release: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(ctx.release) })
	defer resume()
	type result struct {
		page transcript.Page
		err  error
	}
	done := make(chan result, 1)
	go func() { _, page, err := s.GetSessionPage(ctx, key, -1, 1); done <- result{page, err} }()
	select {
	case <-ctx.started:
	case <-time.After(2 * time.Second):
		t.Fatal("scan did not start")
	}
	wrote := make(chan error, 1)
	go func() { wrote <- s.AddMessage(t.Context(), key, "assistant", "new") }()
	select {
	case err := <-wrote:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("a page reader blocked the session writer")
	}
	resume()
	read := <-done
	if read.err != nil || len(read.page.Rows) != 1 || read.page.Rows[0].Content != "499" {
		t.Fatalf("snapshot crossed the committed boundary: %+v", read)
	}
	cached := &pausedPageRead{Context: t.Context(), checks: 10}
	_, page, err := s.GetSessionPage(cached, key, -1, 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Content != "new" || cached.checks > 16 {
		t.Fatalf("append re-scanned the prefix: %+v %v, %d checks", page, err, cached.checks)
	}
	_, page, err = s.GetSessionPage(t.Context(), key, page.Start, 2)
	if err != nil || len(page.Rows) != 2 || page.Rows[0].Content != "498" || page.DisplayStart != 498 ||
		page.DisplayTotal != 501 {
		t.Fatalf("older page: %+v %v", page, err)
	}
}

func TestIndexedPagesFollowTruncationReplacementAndRestart(t *testing.T) {
	dir := t.TempDir()
	s, err := NewJSONLStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	const key = "chat"
	check := func(content string, start, count int) {
		t.Helper()
		meta, page, cause := s.GetSessionPage(ctx, key, -1, 1)
		if cause != nil || len(page.Rows) != 1 || page.Rows[0].Content != content || page.Start != start ||
			page.DisplayTotal != count ||
			meta.DisplayCount == nil ||
			*meta.DisplayCount != count {
			t.Fatalf("page: %+v meta: %+v %v", page, meta, cause)
		}
	}
	if err = s.AddMessage(ctx, key, "user", "first"); err != nil {
		t.Fatal(err)
	}
	presentTestCard(t, s, key, "x", "original", true)
	check("original", 1, 2)
	presentTestCard(t, s, key, "x", "revision", false)
	check("revision", 1, 2)
	_, err = s.Present(
		ctx,
		key,
		nil,
		&transcript.Output{
			Messages: []a2ui.Message{[]byte(`{"version":"1.0","deleteSurface":{"surfaceId":"x"}}`)},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	check("first", 0, 1)
	if err = s.AddMessage(ctx, key, "assistant", "after"); err != nil {
		t.Fatal(err)
	}
	check("after", 4, 2)
	if err = s.TruncateHistory(ctx, key, 1); err != nil {
		t.Fatal(err)
	}
	check("after", 0, 1)
	if err = s.Compact(ctx, key); err != nil {
		t.Fatal(err)
	}
	check("after", 0, 1)
	if err = s.SetHistory(ctx, key, []providers.Message{{Role: "user", Content: "new"}}); err != nil {
		t.Fatal(err)
	}
	check("new", 0, 1)
	if err = s.DeleteSession(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err = s.AddMessage(ctx, key, "user", "reborn"); err != nil {
		t.Fatal(err)
	}
	check("reborn", 0, 1)
	reopened, err := NewJSONLStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	s = reopened
	check("reborn", 0, 1)
}

func TestTranscriptReaderOffsetsIncludeCRLFAndSkippedRecords(t *testing.T) {
	dir := t.TempDir()
	data := "\r\n" + `{"role":"user","content":"old"}` + "\r\ninvalid\n" + `{"model_only":true,"role":"user","content":"secret"}` + "\n\n" + `{"role":"assistant","content":"last"}`
	if err := os.WriteFile(filepath.Join(dir, "chat.jsonl"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	var reader TranscriptReader
	_, page, err := reader.Page(t.Context(), dir, "chat", -1, 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Content != "last" || page.Rows[0].Index != 2 ||
		page.Start != 2 ||
		page.DisplayTotal != 2 {
		t.Fatalf("offset or hidden row mismatch: %+v %v", page, err)
	}
}

func BenchmarkIndexedChatPage(b *testing.B) {
	store, err := NewJSONLStore(b.TempDir(), WithDurableWrites(false))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	rows := make([]providers.Message, 12000)
	for i := range rows {
		rows[i] = providers.Message{Role: "assistant", Content: strings.Repeat("x", 512)}
	}
	if err = store.SetHistory(b.Context(), "room", rows); err != nil {
		b.Fatal(err)
	}
	if _, _, err = store.GetSessionPage(b.Context(), "room", -1, 1); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, p, e := store.GetSessionPage(b.Context(), "room", -1, 1); e != nil || len(p.Rows) != 1 {
			b.Fatal(e)
		}
	}
}

func TestMetadataLookupDoesNotMaterializeAnEmptySession(t *testing.T) {
	dir := t.TempDir()
	store, err := NewJSONLStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	meta, err := store.GetSessionMeta(t.Context(), "not-created")
	if err != nil || meta.Key != "not-created" {
		t.Fatalf("lookup: %+v %v", meta, err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		t.Fatalf("lookup created files: %v %v", files, err)
	}
}

func TestAppendRecoversJournalTail(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tail    string
		reopen  bool
		visible int
	}{
		{"interrupted metadata", "{\"role\":\"user\",\"content\":\"two\"}\n", false, 3},
		{"unterminated record", `{"role":"user","content":"two"}`, true, 3},
		{"partial record", `{"role":"user","content":"unfin`, true, 2},
		{"partial record before repair", `{"role":"user","content":"unfin`, false, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := t.Context()
			store := newTestStore(t)
			const key = "recovered"
			if err := store.AddMessage(ctx, key, "user", "first"); err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.GetSessionPage(ctx, key, -1, 10); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(store.jsonlPath(key), os.O_APPEND|os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.WriteString(tc.tail)
			if closeErr := f.Close(); err != nil || closeErr != nil {
				t.Fatalf("simulate interruption: %v %v", err, closeErr)
			}
			if tc.reopen {
				dir := store.dir
				if err = store.Close(); err != nil {
					t.Fatal(err)
				}
				if store, err = NewJSONLStore(dir); err != nil {
					t.Fatal(err)
				}
			}
			defer store.Close()
			if err = store.AddMessage(ctx, key, "assistant", "last"); err != nil {
				t.Fatal(err)
			}
			meta, page, err := store.GetSessionPage(ctx, key, -1, 10)
			if err != nil || meta.Count != 3 || meta.MessageCount != tc.visible ||
				meta.DisplayCount == nil || *meta.DisplayCount != tc.visible ||
				len(page.Rows) != tc.visible || page.Rows[tc.visible-1].Content != "last" {
				t.Fatalf("metadata and journal diverged: %+v %+v %v", meta, page, err)
			}
		})
	}
}

func TestHistoryEpochTracksRetainedPrefix(t *testing.T) {
	store := newTestStore(t)
	ctx := t.Context()
	const key = "epoch"
	epoch := func() string {
		t.Helper()
		m, _, err := store.GetSessionPage(ctx, key, -1, 1)
		if err != nil || m.HistoryEpoch == "" {
			t.Fatalf("missing journal identity: %+v %v", m, err)
		}
		return m.HistoryEpoch
	}
	if err := store.AddMessage(ctx, key, "user", "one"); err != nil {
		t.Fatal(err)
	}
	first := epoch()
	if err := store.AddMessage(ctx, key, "assistant", "two"); err != nil {
		t.Fatal(err)
	}
	if first != epoch() {
		t.Fatal("append invalidated an older page")
	}
	if err := store.TruncateHistory(ctx, key, 1); err != nil {
		t.Fatal(err)
	}
	second := epoch()
	if first == second {
		t.Fatal("truncate reused old cursors")
	}
	if err := store.SetHistory(ctx, key, []providers.Message{{Role: "user", Content: "replacement"}}); err != nil {
		t.Fatal(err)
	}
	if second == epoch() {
		t.Fatal("rewrite reused old cursors")
	}
}

func TestConcurrentTranscriptReadersSeeCommittedWindows(t *testing.T) {
	store, err := NewJSONLStore(t.TempDir(), WithDurableWrites(false))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	const key = "concurrent"
	appendText := func(i int) error { return store.AddMessage(ctx, key, "user", fmt.Sprint(i)) }
	if err = appendText(0); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for range 80 {
				meta, page, cause := store.GetSessionPage(ctx, key, -1, 11)
				if cause != nil || page.DisplayTotal != meta.MessageCount ||
					len(page.Rows) != min(11, meta.MessageCount) {
					t.Errorf(
						"inconsistent page: %d/%d/%d %v",
						page.DisplayTotal,
						meta.MessageCount,
						len(page.Rows),
						cause,
					)
					return
				}
				for j, row := range page.Rows {
					if row.Content != fmt.Sprint(page.Start+j) {
						t.Errorf("row %d: %q", page.Start+j, row.Content)
						return
					}
				}
			}
		})
	}
	for i := 1; i < 80; i++ {
		if err = appendText(i); err != nil {
			t.Fatal(err)
		}
	}
	wg.Wait()
}

func TestPageSnapshotSurvivesAtomicRewrite(t *testing.T) {
	store := newTestStore(t)
	ctx := t.Context()
	const key = "replace"
	if err := store.SetHistory(ctx, key, []providers.Message{
		{
			Role:    "user",
			Content: "old first",
		},
		{Role: "assistant", Content: "old second"},
		{Role: "user", Content: "old last"},
	}); err != nil {
		t.Fatal(err)
	}
	read := &pausedPageRead{Context: ctx, started: make(chan struct{}), release: make(chan struct{})}
	resume := sync.OnceFunc(func() { close(read.release) })
	defer resume()
	done := make(chan error, 1)
	go func() {
		_, page, err := store.GetSessionPage(read, key, -1, 1)
		if err == nil && (len(page.Rows) != 1 || page.Rows[0].Content != "old last") {
			err = fmt.Errorf("read mixed two files: %+v", page)
		}
		done <- err
	}()
	select {
	case <-read.started:
	case <-time.After(3 * time.Second):
		t.Fatal("no scan")
	}
	replaced := make(chan error, 1)
	go func() {
		replaced <- store.SetHistory(ctx, key, []providers.Message{{Role: "user", Content: "replacement"}})
	}()
	select {
	case err := <-replaced:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reader blocked replacement")
	}
	resume()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	_, page, err := store.GetSessionPage(ctx, key, -1, 1)
	if err != nil || len(page.Rows) != 1 || page.Rows[0].Content != "replacement" {
		t.Fatalf("stale snapshot: %+v, %v", page, err)
	}
}

func appendChatInput(t *testing.T, s *JSONLStore, text string) {
	t.Helper()
	if err := s.AddMessage(t.Context(), "room", "user", text); err != nil {
		t.Fatal(err)
	}
}

func deleteTestForm(t *testing.T, s *JSONLStore) {
	t.Helper()
	_, err := s.Present(
		t.Context(),
		"room",
		nil,
		&transcript.Output{
			CreatedAt: time.Now(),
			Messages:  []a2ui.Message{[]byte(`{"version":"1.0","deleteSurface":{"surfaceId":"form"}}`)},
		},
	)
	if err != nil {
		t.Fatal(err)
	}
}

func TestHistoryCutKeepsDeletionOfSurvivingCard(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	defer s.Close()
	appendChatInput(t, s, "retain head")
	presentTestCard(t, s, "room", "form", "first", true)
	appendChatInput(t, s, "drop middle")
	deleteTestForm(t, s)
	appendChatInput(t, s, "retain tail")
	presentTestCard(t, s, "room", "form", "last", true)
	view, err := s.Present(ctx, "room", nil, nil)
	if err != nil || len(view.Surfaces) != 1 || view.Surfaces[0].Fallback != "last" {
		t.Fatalf("setup %d %v", len(view.Surfaces), err)
	}
	history, err := s.GetHistory(ctx, "room")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.EditHistory(
		ctx,
		"room",
		transcript.HistoryEdit{Start: 1, End: 2, SourceCount: 3, Messages: []providers.Message{history[0], history[2]}},
	); err != nil {
		t.Fatal(err)
	}
	view, err = s.Present(ctx, "room", nil, nil)
	if err != nil || len(view.Surfaces) != 1 || view.Surfaces[0].Fallback != "last" {
		t.Errorf("successful EditHistory left %d cards, replay err=%v", len(view.Surfaces), err)
	}
}

func TestHistoryCutRetainsArchivedPromptAndRetiresDeletedCard(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	defer s.Close()
	appendChatInput(t, s, "drop first")
	presentTestCard(t, s, "room", "form", "first", true)
	appendChatInput(t, s, "retain me")
	deleteTestForm(t, s)
	h, loadErr := s.GetHistory(ctx, "room")
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	if err := s.EditHistory(
		ctx,
		"room",
		transcript.HistoryEdit{Start: 0, End: 1, SourceCount: 2, Messages: h[1:]},
	); err != nil {
		t.Fatal(err)
	}
	m, p, err := s.GetSessionPage(ctx, "room", -1, 100)
	if err != nil {
		t.Fatal(err)
	}
	if m.DisplayCount == nil || len(p.Rows) != 2 || p.DisplayTotal != 2 || p.Rows[0].Content != "drop first" || p.Rows[1].Content != "retain me" {
		t.Fatalf("unexpected page %+v, meta %+v", p, m)
	}
	if *m.DisplayCount != p.DisplayTotal {
		t.Errorf("list count %d, page count %d, row %q", *m.DisplayCount, p.DisplayTotal, p.Rows[0].Content)
	}
}

func TestCompactionCrashRetainsLogicalBoundary(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	defer s.Close()
	appendChatInput(t, s, "old")
	appendChatInput(t, s, "retained")
	if err := s.TruncateHistory(ctx, "room", 1); err != nil {
		t.Fatal(err)
	}
	before, loadErr := s.GetHistory(ctx, "room")
	if loadErr != nil {
		t.Fatal(loadErr)
	}
	b, err := os.ReadFile(s.jsonlPath("room"))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Compact(ctx, "room"); err != nil {
		t.Fatal(err)
	}
	// Model a crash after writing the metadata, before the journal rename.
	if err = os.WriteFile(s.jsonlPath("room"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	reopened, err := NewJSONLStore(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	after, err := reopened.GetHistory(ctx, "room")
	if err != nil {
		t.Fatal(err)
	}
	if len(before) != 1 || len(after) != 1 || after[0].Content != "retained" {
		t.Errorf("unexpected history after recovery: %v -> %v", before, after)
	}
}

func TestCardCacheFollowsCommitsFromOtherStores(t *testing.T) {
	ctx := t.Context()
	s := newTestStore(t)
	defer s.Close()
	appendChatInput(t, s, "head")
	a := presentTestCard(t, s, "room", "form", "first", true)
	s2, err := NewJSONLStore(s.dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s2.Close()
	b := presentTestCard(t, s2, "room", "form", "second", false)
	c, err := s.Present(ctx, "room", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Surfaces) != 1 {
		t.Fatalf("expected current card: %+v", c)
	}
	if c.Sequence != b.Sequence || c.Surfaces[0].Fallback != "second" {
		t.Errorf("original %d writer %d reader %d current=%q", a.Sequence, b.Sequence, c.Sequence, c.Surfaces[0].Fallback)
	}
	d := presentTestCard(t, s, "room", "form", "third", false)
	if d.Sequence <= b.Sequence {
		t.Errorf("duplicate card sequence %d for two commits", d.Sequence)
	}
}

// Both candidate journals have the same length. The generation at the
// commit point, not a size heuristic, must select the matching summary.
func TestJournalManifestSelectsHistoryAndSummaryTogether(t *testing.T) {
	ctx := t.Context()
	store := newTestStore(t)
	defer store.Close()
	const key = "paired"
	at := time.Unix(123, 0).UTC()
	write := func(text string) (SessionMeta, []byte) {
		t.Helper()
		h := []providers.Message{{Role: "user", Content: text, CreatedAt: &at}}
		if err := store.EditHistory(
			ctx,
			key,
			transcript.HistoryEdit{Replace: true, Messages: h, Summary: &text},
		); err != nil {
			t.Fatal(err)
		}
		m, err := store.readMeta(key)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(store.jsonlPath(key))
		if err != nil {
			t.Fatal(err)
		}
		return m, b
	}
	old, first := write("old")
	next, second := write("new")
	if len(first) != len(second) {
		t.Fatal("fixture requires equal-size journals")
	}
	if err := store.writeManifest(key, journalManifest{SessionMeta: next, Previous: &old}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{{"old", first}, {"new", second}} {
		if err := store.writeJournal(key, tc.data); err != nil {
			t.Fatal(err)
		}
		m, page, err := store.GetSessionPage(ctx, key, -1, 1)
		if err != nil || m.Summary != tc.name || len(page.Rows) != 1 || page.Rows[0].Content != tc.name {
			t.Fatalf("journal %q selected summary %q, rows %v, err %v", tc.name, m.Summary, page.Rows, err)
		}
	}
}

func TestForkPositionReusesMetadataAndReindexesAfterRewrite(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "parent"
	for _, entry := range []transcript.Entry{
		{ID: "first", Message: providers.Message{Role: "user", Content: "before"}},
		{ID: "question", Message: providers.Message{Role: "user", Content: "ask"}},
		{ID: "reply:question", Split: true, Message: providers.Message{Role: "assistant", Content: "one" + transcript.MessageSplitMarker + "two", ReasoningContent: "think"}},
	} {
		if err := s.AppendEntry(ctx, key, entry); err != nil {
			t.Fatal(err)
		}
	}
	selected := transcript.Row{ID: "reply:question:part:1", Index: 2}
	if err := s.ForkSession(ctx, key, 3, "branch", "", nil, selected); err != nil {
		t.Fatal(err)
	}
	fork, err := s.GetSessionMeta(ctx, "branch")
	if err != nil || fork.ForkDisplayIndex != 4 || fork.ForkTitle != "two" {
		t.Fatalf("unexpected fork %+v, %v", fork, err)
	}
	if err = s.AddMessage(ctx, key, "user", "append"); err != nil {
		t.Fatal(err)
	}
	var r TranscriptReader
	check := func(want int) {
		t.Helper()
		meta, lookupErr := s.GetSessionMeta(ctx, key)
		if lookupErr != nil {
			t.Fatal(lookupErr)
		}
		got, lookupErr := r.ForkPosition(ctx, s.dir, meta, fork)
		if lookupErr != nil || got != want {
			t.Fatalf("position=%d, want %d, lookupErr=%v", got, want, lookupErr)
		}
	}
	check(4)
	if len(r.cache[s.shardIndex(key)]) != 0 {
		t.Fatal("unchanged prefix scanned parent")
	}
	history, err := s.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.EditHistory(
		ctx,
		key,
		transcript.HistoryEdit{SourceCount: len(history), Start: 0, End: 1, Messages: history[1:]},
	); err != nil {
		t.Fatal(err)
	}
	check(4)
	cached := r.cache[s.shardIndex(key)][s.jsonlPath(key)]
	check(4)
	if cached == nil || r.cache[s.shardIndex(key)][s.jsonlPath(key)] != cached {
		t.Fatal("re-read the parent for a second page")
	}
	if err = s.SetHistory(ctx, key, nil); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func TestForkPositionTracksCardDeletion(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "cards"
	presentTestCard(t, s, key, "card", "caption", true)
	if err := s.AppendEntry(
		ctx,
		key,
		transcript.Entry{ID: "reply", Message: providers.Message{Role: "assistant", Content: "after"}},
	); err != nil {
		t.Fatal(err)
	}
	if err := s.ForkSession(ctx, key, -1, "branch", "", nil); err != nil {
		t.Fatal(err)
	}
	fork, err := s.GetSessionMeta(ctx, "branch")
	if err != nil || fork.ForkDisplayIndex != 1 {
		t.Fatal(fork, err)
	}
	if _, err = s.Present(ctx, key, nil, &transcript.Output{CreatedAt: time.Now(), Messages: []a2ui.Message{[]byte(`{"version":"1.0","deleteSurface":{"surfaceId":"card"}}`)}}); err != nil {
		t.Fatal(err)
	}
	meta, err := s.GetSessionMeta(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	var r TranscriptReader
	if pos, err := r.ForkPosition(ctx, s.dir, meta, fork); err != nil || pos != 0 {
		t.Fatalf("stale fork after card deletion: %d %v", pos, err)
	}
}

func TestSessionKeyPathEscapeBlocked(t *testing.T) {
	parent := t.TempDir()
	sessionsDir := filepath.Join(parent, "sessions")
	if err := os.MkdirAll(sessionsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, filepath.Base(parent)+".jsonl")
	secretFile := parent + ".jsonl"
	if err := os.WriteFile(secretFile, []byte(`{"role":"user","content":"secret"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(secretFile) })
	_ = outside

	store, err := NewJSONLStore(sessionsDir)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	for _, key := range []string{"..", " .. ", ".", " . ", ""} {
		if canonical, found, err := store.ResolveSessionKey(ctx, key); found || err != nil || canonical != "" {
			t.Fatalf("ResolveSessionKey(%q) = (%q, %v, %v), want not found", key, canonical, found, err)
		}
		var r TranscriptReader
		if _, _, err := r.Page(ctx, sessionsDir, key, 0, 10); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("TranscriptReader.Page(%q) err = %v, want ErrNotExist", key, err)
		}
	}
}

func TestForkSessionHandlesIDLessToolCall(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	if err := s.AppendEntry(ctx, "src", transcript.Entry{
		ID: "a1",
		Message: providers.Message{
			Role: "assistant",
			ToolCalls: []providers.ToolCall{
				{ID: "", Name: "legacy_tool"},
			},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.ForkSession(ctx, "src", -1, "dst", "", nil); err != nil {
		t.Fatalf("ForkSession with empty tool call ID failed: %v", err)
	}
}
