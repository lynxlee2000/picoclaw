package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func presentTestCard(t *testing.T, s *JSONLStore, key, id, text string, create bool) genui.Snapshot {
	t.Helper()
	op := genui.Op{ID: id, Kind: genui.OpUpsertCard, Card: &genui.CardDoc{Root: genui.Node{Type: "Button", Props: map[string]any{"text": text}, Action: &genui.Action{Type: "submit", Event: "pick"}}}}
	view, err := s.Present(
		t.Context(),
		key,
		nil,
		&transcript.Output{Text: text, CreatedAt: time.Now().UTC(), Operations: []genui.Op{op}},
	)
	if err != nil {
		t.Fatal(err)
	}
	return view.Snapshot
}

func TestForkCompletesToolGroupWithoutLaterCards(t *testing.T) {
	s, err := NewJSONLStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	calls := []providers.ToolCall{{ID: "a"}, {ID: "b"}}
	if err = s.AddFullMessage(ctx, "chat", providers.Message{Role: "assistant", ToolCalls: calls}); err != nil {
		t.Fatal(err)
	}
	for _, call := range calls {
		presentTestCard(t, s, "chat", call.ID, call.ID, true)
		if err = s.AddFullMessage(
			ctx,
			"chat",
			providers.Message{Role: "tool", ToolCallID: call.ID, Content: "shown"},
		); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.ForkSession(ctx, "chat", 2, "fork", "", nil); err != nil {
		t.Fatal(err)
	}
	history, err := s.GetHistory(ctx, "fork")
	if err != nil || len(history) != 3 || history[1].ToolCallID != "a" || history[2].ToolCallID != "b" {
		t.Fatalf("incomplete group: %+v %v", history, err)
	}
	view, err := s.Present(ctx, "fork", nil, nil)
	if err != nil || len(view.Items) != 1 || view.Items[0].Fallback != "a" {
		t.Fatalf("fork view: %+v %v", view, err)
	}
}

func TestSessionJournalProjectsModelAndTranscript(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	s, openErr := NewJSONLStore(dir)
	if openErr != nil {
		t.Fatal(openErr)
	}
	const key = "room"
	if _, err := s.Present(ctx, key, nil, nil); err != nil || s.sessionExists(key) {
		t.Fatal("read created a session")
	}
	if err := s.AddMessage(ctx, key, "user", "start"); err != nil {
		t.Fatal(err)
	}
	first := presentTestCard(t, s, key, "form", "pick a trip", true)
	input := providers.Message{Role: "user", Content: "private model event"}
	if err := s.AddModelMessage(ctx, key, input); err != nil {
		t.Fatal(err)
	}
	last := presentTestCard(t, s, key, "form", "day trip", false)
	if _, err := s.Present(
		ctx,
		key,
		nil,
		&transcript.Output{ID: "fallback", Text: "real fallback", CreatedAt: time.Now().UTC()},
	); err != nil {
		t.Fatal(err)
	}
	if err := s.AddMessage(ctx, key, "assistant", "end"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(sessionBasePath(dir, key) + ".view.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("second source of truth")
	}
	assertProjections := func(t *testing.T, store *JSONLStore) {
		t.Helper()
		history, err := store.GetHistory(ctx, key)
		if err != nil || len(history) != 3 || history[1].Content != "private model event" {
			t.Fatalf("model history: %v %v", history, err)
		}
		_, page, err := store.GetSessionPage(ctx, key, -1, 100)
		if err != nil || len(page.Rows) != 4 || page.Rows[1].Content != "day trip" ||
			page.Rows[2].Index != 4 || page.Rows[2].Content != "real fallback" || page.Sequence != 2 {
			t.Fatalf("page: %+v %v", page, err)
		}
		if page.Rows[1].CardID != first.Items[0].InstanceID {
			t.Fatal("lost creation anchor")
		}
		_, recent, err := store.GetSessionPage(ctx, key, -1, 2)
		if err != nil || recent.Start != 4 || recent.Rows[0].Content != "real fallback" || recent.Sequence != 2 {
			t.Fatal("incorrect page boundary")
		}
		view, err := store.Present(ctx, key, nil, nil)
		if err != nil || len(view.Items) != 1 || view.Items[0].Fallback != "day trip" ||
			view.Sequence != last.Sequence ||
			view.Epoch != last.Epoch {
			t.Fatalf("snapshot: %v %v", view, err)
		}
		cached, err := store.Present(ctx, key, nil, nil)
		if err != nil || cached.Items[0].Card != view.Items[0].Card {
			t.Fatal("read did not reuse immutable view")
		}
	}
	assertProjections(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, openErr = NewJSONLStore(dir)
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer s.Close()
	assertProjections(t, s)
	history, err := s.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.SetHistory(ctx, key, history); err != nil {
		t.Fatal(err)
	}
	assertProjections(t, s)
	for cut, want := range map[int]string{1: "", 2: "pick a trip", 4: "day trip", -1: "day trip"} {
		branch := fmt.Sprint("branch", cut)
		if err = s.ForkSession(ctx, key, cut, branch, "", nil); err != nil {
			t.Fatal(err)
		}
		fork, forkErr := s.Present(ctx, branch, nil, nil)
		if forkErr != nil {
			t.Fatal(forkErr)
		}
		if want == "" {
			if len(fork.Items) != 0 {
				t.Fatal("future card leaked into earlier fork")
			}
			continue
		}
		if len(fork.Items) != 1 || fork.Items[0].Fallback != want || fork.Epoch == first.Epoch ||
			fork.Items[0].InstanceID == first.Items[0].InstanceID {
			t.Fatalf("fork %d: %+v", cut, fork)
		}
	}
	if err = s.TruncateHistory(ctx, key, 2); err != nil {
		t.Fatal(err)
	}
	if err = s.Compact(ctx, key); err != nil {
		t.Fatal(err)
	}
	after, err := s.Present(ctx, key, nil, nil)
	if err != nil || len(after.Items) != 0 {
		t.Fatalf("orphaned update after truncate: %+v %v", after, err)
	}
	if err = s.DeleteSession(ctx, key); err != nil {
		t.Fatal(err)
	}
	after, err = s.Present(ctx, key, nil, nil)
	if err != nil || after.Sequence != 0 || s.sessionExists(key) {
		t.Fatalf("deleted display retained: %+v", after)
	}
}

func TestPresentationCacheAndEvictionReplay(t *testing.T) {
	s := newTestStore(t)
	var live genui.Snapshot
	for i := range genui.MaxItems + 3 {
		live = presentTestCard(t, s, "room", fmt.Sprint(i), fmt.Sprint("text ", i), true)
	}
	original, _ := json.Marshal(live)
	s.views.drop("room")
	restored, err := s.Present(t.Context(), "room", nil, nil)
	actual, _ := json.Marshal(restored.Snapshot)
	if err != nil || string(original) != string(actual) {
		t.Fatalf("cold replay differs: %v", err)
	}
	_, page, err := s.GetSessionPage(t.Context(), "room", -1, 100)
	if err != nil || len(page.Rows) != 67 || page.Rows[0].CardID != "" || page.Rows[0].Content != "text 0" ||
		page.Rows[3].CardID == "" {
		t.Fatalf("evicted text lost: %v", err)
	}
	event := pickEvent(restored.Items[0])
	if err = restored.CheckEvent(event); err != nil {
		t.Fatalf("cold index: %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = s.Present(
		canceled,
		"room",
		nil,
		&transcript.Output{Text: "canceled"},
	); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Fatal(err)
	}
	if err = s.SetHistory(t.Context(), "room", nil); err != nil {
		t.Fatal(err)
	}
	cleared, err := s.Present(t.Context(), "room", nil, nil)
	if err != nil || cleared.Sequence != 0 || len(cleared.Items) > 0 ||
		!errors.Is(cleared.CheckEvent(event), genui.ErrStaleAction) {
		t.Fatal("stale cache following clear")
	}
}

func TestBatchCreatesIndependentRowsAtOneForkPosition(t *testing.T) {
	store := newTestStore(t)
	out := transcript.Output{Text: "initial", CreatedAt: time.Now()}
	for _, id := range []string{"a", "b"} {
		out.Operations = append(
			out.Operations,
			genui.Op{
				Kind: genui.OpUpsertCard, ID: id, Card: &genui.CardDoc{Root: genui.Node{Type: "Divider"}},
			},
		)
	}
	if _, err := store.Present(t.Context(), "chat", nil, &out); err != nil {
		t.Fatal(err)
	}
	presentTestCard(t, store, "chat", "b", "changed", false)
	_, page, err := store.GetSessionPage(t.Context(), "chat", 1, 1)
	if err != nil || len(page.Rows) != 2 || page.Rows[0].Content != "initial" || page.Rows[1].Content != "changed" ||
		page.Rows[0].ID == page.Rows[1].ID ||
		page.Rows[0].Index != page.Rows[1].Index {
		t.Fatalf("page %+v error %v", page, err)
	}
	if err = store.ForkSession(t.Context(), "chat", 1, "fork", "", nil); err != nil {
		t.Fatal(err)
	}
	branch, err := store.Present(t.Context(), "fork", nil, nil)
	if err != nil || len(branch.Items) != 2 || branch.Items[1].Fallback != "initial" {
		t.Fatalf("branch %+v %v", branch, err)
	}
}

func TestCardRevisionsAndPrivateInputsDoNotConsumeAPage(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "long-live-form"
	if err := s.AddMessage(ctx, key, "user", "start"); err != nil {
		t.Fatal(err)
	}
	view := presentTestCard(t, s, key, "survey", "step 0", true)
	for i := 1; i <= 105; i++ {
		event := providers.Message{Role: "user", Content: "private"}
		if err := s.AddModelMessage(ctx, key, event); err != nil {
			t.Fatal(err)
		}
		presentTestCard(t, s, key, "survey", fmt.Sprint("step ", i), false)
	}
	_, latest, err := s.GetSessionPage(ctx, key, -1, 1)
	if err != nil || latest.Start != 1 || len(latest.Rows) != 1 ||
		latest.Rows[0].CardID != view.Items[0].InstanceID ||
		latest.Rows[0].Content != "step 105" ||
		latest.Sequence != 106 {
		t.Fatalf("last page: %+v, %v", latest, err)
	}
	_, previous, err := s.GetSessionPage(ctx, key, latest.Start, 1)
	if err != nil || previous.Start != 0 || len(previous.Rows) != 1 || previous.Rows[0].Content != "start" ||
		previous.Sequence != latest.Sequence {
		t.Fatalf("previous page: %+v, %v", previous, err)
	}
	seen := 0
	err = ScanTranscriptFile(ctx, s.jsonlPath(key), 0, func(row transcript.Row) bool {
		seen++
		if seen == 1 {
			// The lookahead and sequential reader must share one prefix.
			presentTestCard(t, s, key, "survey", "committed during scan", false)
		} else if row.Content != "step 105" {
			t.Fatalf("inconsistent lookahead: %s", row.Content)
		}
		return true
	})
	if err != nil || seen != 2 {
		t.Fatalf("scan %d %v", seen, err)
	}
}

func TestFailedCommitDoesNotSurviveAsAGhostDelivery(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "room"
	// An invalid JSON scope makes the metadata write fail after the append.
	bad := json.RawMessage("{")
	fallback := &transcript.Output{Text: "not delivered", CreatedAt: time.Now()}
	if _, err := s.Present(ctx, key, bad, fallback); err == nil || s.sessionExists(key) {
		t.Fatalf("failed first delivery created a conversation: %v", err)
	}
	original := presentTestCard(t, s, key, "form", "original", true)
	before, err := os.ReadFile(s.jsonlPath(key))
	if err != nil {
		t.Fatal(err)
	}
	update := &transcript.Output{Text: "uncommitted", CreatedAt: time.Now(), Operations: []genui.Op{
		{
			Kind: genui.OpPatchCard, ID: "form", Patches: []genui.Patch{{Path: "/field", Value: "new"}},
		},
	}}
	if _, err = s.Present(ctx, key, bad, update); err == nil {
		t.Fatal("metadata failure was ignored")
	}
	raw, err := os.ReadFile(s.jsonlPath(key))
	if err != nil || string(raw) != string(before) {
		t.Fatalf("failed update changed the log: %v", err)
	}
	recovered, err := s.Present(ctx, key, nil, nil)
	if err != nil || recovered.Sequence != original.Sequence || recovered.Items[0].Fallback != "original" {
		t.Fatalf("failed commit returned on replay: %v", err)
	}

	// Replace the file outside this store, as when another client recreates a chat.
	if err = os.Rename(s.jsonlPath(key), s.jsonlPath("detached")); err != nil {
		t.Fatal(err)
	}
	if err = s.AddMessage(ctx, key, "user", "fresh"); err != nil {
		t.Fatal(err)
	}
	current, err := s.Present(ctx, key, nil, nil)
	if err != nil || len(current.Items) != 0 {
		t.Fatal("an old card survived external replacement")
	}
}

// A history page only needs the final caption at the original position.
func BenchmarkCardHistoryPage(b *testing.B) {
	store, err := NewJSONLStore(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	store.durableWrites = false
	const key = "repeated-edits"
	nodes := make([]genui.Node, 100)
	for i := range nodes {
		nodes[i] = genui.Node{Type: "Text", Props: map[string]any{"text": "a descriptive line of the form"}}
	}
	for i := range 80 {
		op := genui.Op{ID: "live", Kind: genui.OpPatchCard, Patches: []genui.Patch{{Path: "/step", Value: i}}}
		if i == 0 {
			op = genui.Op{ID: "live", Kind: genui.OpUpsertCard, Card: &genui.CardDoc{Root: genui.Node{Type: "Stack", Children: nodes}}}
		}
		out := transcript.Output{
			Text:       fmt.Sprint("step ", i),
			CreatedAt:  time.Now(),
			Operations: []genui.Op{op},
		}
		if _, err = store.Present(b.Context(), key, nil, &out); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		_, page, cause := store.GetSessionPage(b.Context(), key, -1, 1)
		if cause != nil || len(page.Rows) != 1 || page.Rows[0].Content != "step 79" {
			b.Fatal("wrong revision", cause)
		}
	}
}

func TestHistoryRollbackNeverReusesPublishedRevision(t *testing.T) {
	s := newTestStore(t)
	const key = "abort"
	ctx := t.Context()
	if err := s.AddMessage(ctx, key, "user", "original request"); err != nil {
		t.Fatal(err)
	}
	first := presentTestCard(t, s, key, "form", "original", true)
	history, err := s.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.AddMessage(ctx, key, "user", "aborted request"); err != nil {
		t.Fatal(err)
	}
	aborted := presentTestCard(t, s, key, "form", "cancel this", false)
	oldClick := pickEvent(aborted.Items[0])
	if err = s.SetHistory(ctx, key, history); err != nil {
		t.Fatal(err)
	}
	s.views.drop(key)
	restored, err := s.Present(ctx, key, nil, nil)
	if err != nil || restored.Items[0].Fallback != "original" ||
		restored.Items[0].InstanceID != first.Items[0].InstanceID {
		t.Fatalf("rollback failed: %v", err)
	}
	if restored.Epoch == aborted.Epoch && restored.Sequence <= aborted.Sequence {
		t.Errorf("rollback moved the live cursor backwards: %d -> %d", aborted.Sequence, restored.Sequence)
	}
	if err = s.AddMessage(ctx, key, "user", "try again"); err != nil {
		t.Fatal(err)
	}
	replacement := presentTestCard(t, s, key, "form", "different choice", false)
	if replacement.CheckEvent(oldClick) == nil {
		t.Error("the aborted revision became clickable again")
	}
	_, page, err := s.GetSessionPage(ctx, key, -1, 10)
	if err != nil || len(page.Rows) != 3 || page.Rows[1].Content != "different choice" ||
		page.Sequence != replacement.Sequence {
		t.Fatal("rollback changed visible history or cursor")
	}
}

func TestSessionPageIncludesToolBatchAndInterleavedDeliveries(t *testing.T) {
	store, err := NewJSONLStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	const key = "page"
	add := func(m providers.Message) {
		t.Helper()
		if addErr := store.AddFullMessage(ctx, key, m); addErr != nil {
			t.Fatal(addErr)
		}
	}
	add(providers.Message{Role: "user", Content: "before"})
	add(
		providers.Message{
			Role:      "assistant",
			ToolCalls: []providers.ToolCall{{ID: "a", Name: "lookup"}, {ID: "b", Name: "lookup"}},
		},
	)
	presentTestCard(t, store, key, "card", "caption", true)
	add(providers.Message{Role: "tool", ToolCallID: "b", Content: "second"})
	add(providers.Message{Role: "tool", ToolCallID: "a", Content: "first"})
	add(providers.Message{Role: "assistant", Content: "after"})
	_, last, err := store.GetSessionPage(ctx, key, -1, 1)
	if err != nil || last.Start != 5 || len(last.Rows) != 1 {
		t.Fatalf("last = %+v, %v", last, err)
	}
	_, group, err := store.GetSessionPage(ctx, key, last.Start, 1)
	if err != nil || group.Start != 1 || len(group.Rows) != 4 || group.Rows[1].CardID == "" ||
		group.Rows[3].Content != "first" {
		t.Fatalf("split group = %+v, %v", group, err)
	}
	_, first, err := store.GetSessionPage(ctx, key, group.Start, 1)
	if err != nil || first.Start != 0 || len(first.Rows) != 1 || first.Rows[0].Content != "before" {
		t.Fatalf("first = %+v, %v", first, err)
	}
}

func pickEvent(i genui.Item) genui.ClientEvent {
	return genui.ClientEvent{ID: i.ID, InstanceID: i.InstanceID, Kind: i.Kind, Revision: i.Revision, Name: "pick"}
}

func TestCompactLegacyDelivery(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	key := "legacy"
	if e := s.AddMessage(ctx, key, "user", "keep"); e != nil {
		t.Fatal(e)
	}
	path := s.jsonlPath(key)
	f, e := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if e != nil {
		t.Fatal(e)
	}
	_, e = fmt.Fprintln(f, `{"delivery":{"unknown":true},"role":"assistant","content":"obsolete"}`+"\n"+`{"deliv\u0065ry":{},"role":"assistant","content":"obsolete"}`)
	if f.Close() != nil || e != nil {
		t.Fatal(e)
	}
	if e := s.AddMessage(ctx, key, "assistant", "reply"); e != nil {
		t.Fatal(e)
	}
	if h, e := s.GetHistory(ctx, key); e != nil || len(h) != 2 || h[0].Content != "keep" || h[1].Content != "reply" {
		t.Fatal(h, e)
	}
	presentTestCard(t, s, key, "new", "new card", true)
	if e := s.Compact(ctx, key); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(path)
	if e != nil || strings.Contains(string(b), "obsolete") || !strings.Contains(string(b), "keep") || !strings.Contains(string(b), "reply") || !strings.Contains(string(b), `"presentation"`) {
		t.Fatal(string(b), e)
	}
	meta, e := s.GetSessionMeta(ctx, key)
	if e != nil || meta.PresentationVersion != 2 || meta.GenUISequence != 1 {
		t.Fatal(meta, e)
	}
}
