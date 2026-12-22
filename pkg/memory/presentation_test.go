package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func presentTestCard(t *testing.T, s *JSONLStore, key, id, text string, create bool) a2ui.State {
	t.Helper()
	view, err := s.Present(
		t.Context(),
		key,
		nil,
		&transcript.Output{Text: text, CreatedAt: time.Now().UTC(), Messages: surfaceMessages(id, text, create)},
	)
	if err != nil {
		t.Fatal(err)
	}
	return view.State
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
	if err != nil || len(view.Surfaces) != 1 || view.Surfaces[0].Fallback != "a" {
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
		if page.Rows[1].SurfaceID != first.Surfaces[0].SurfaceID || page.Rows[1].Surface == nil || page.Rows[1].Surface.Revision != last.Surfaces[0].Revision || page.Rows[1].Surface.DataModel()["label"] != "day trip" {
			t.Fatal("lost creation anchor")
		}
		_, recent, err := store.GetSessionPage(ctx, key, -1, 2)
		if err != nil || recent.Start != 4 || recent.Rows[0].Content != "real fallback" || recent.Sequence != 2 {
			t.Fatal("incorrect page boundary")
		}
		view, err := store.Present(ctx, key, nil, nil)
		if err != nil || len(view.Surfaces) != 1 || view.Surfaces[0].Fallback != "day trip" ||
			view.Sequence != last.Sequence ||
			view.Epoch != last.Epoch {
			t.Fatalf("snapshot: %v %v", view, err)
		}
		cached, err := store.Present(ctx, key, nil, nil)
		if err != nil || &cached.Surfaces[0].Messages[0] != &view.Surfaces[0].Messages[0] {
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
			if len(fork.Surfaces) != 0 {
				t.Fatal("future card leaked into earlier fork")
			}
			continue
		}
		if len(fork.Surfaces) != 1 || fork.Surfaces[0].Fallback != want || fork.Epoch == first.Epoch ||
			fork.Surfaces[0].Revision == first.Surfaces[0].Revision {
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
	if err != nil || len(after.Surfaces) != 0 {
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
	var live a2ui.State
	for i := range a2ui.MaxSurfaces + 3 {
		live = presentTestCard(t, s, "room", fmt.Sprint(i), fmt.Sprint("text ", i), true)
	}
	original, _ := json.Marshal(live)
	s.views.drop("room")
	restored, err := s.Present(t.Context(), "room", nil, nil)
	actual, _ := json.Marshal(restored.State)
	if err != nil || string(original) != string(actual) {
		t.Fatalf("cold replay differs: %v", err)
	}
	_, page, err := s.GetSessionPage(t.Context(), "room", -1, 100)
	if err != nil || len(page.Rows) != a2ui.MaxSurfaces+3 || page.Rows[0].SurfaceID != "" || page.Rows[0].Content != "text 0" ||
		page.Rows[3].SurfaceID == "" {
		t.Fatalf("evicted text lost: %v", err)
	}
	event := restored.Surfaces[0]
	if got, ok := restored.Find(event.SurfaceID); !ok || got.Revision == "" || got.Revision != event.Revision {
		t.Fatal("cold index")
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
	if err != nil || cleared.Sequence != 0 || len(cleared.Surfaces) > 0 ||
		hasRevision(cleared.State, event) {
		t.Fatal("stale cache following clear")
	}
}

func TestBatchCreatesIndependentRowsAtOneForkPosition(t *testing.T) {
	store := newTestStore(t)
	out := transcript.Output{Text: "initial", CreatedAt: time.Now()}
	for _, id := range []string{"a", "b"} {
		out.Messages = append(out.Messages, surfaceMessages(id, "initial", true)...)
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
	if err != nil || len(branch.Surfaces) != 2 || branch.Surfaces[1].Fallback != "initial" {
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
		latest.Rows[0].SurfaceID != view.Surfaces[0].SurfaceID ||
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
	update := &transcript.Output{Text: "uncommitted", CreatedAt: time.Now(), Messages: surfaceMessages("form", "new", false)}
	if _, err = s.Present(ctx, key, bad, update); err == nil {
		t.Fatal("metadata failure was ignored")
	}
	raw, err := os.ReadFile(s.jsonlPath(key))
	if err != nil || string(raw) != string(before) {
		t.Fatalf("failed update changed the log: %v", err)
	}
	recovered, err := s.Present(ctx, key, nil, nil)
	if err != nil || recovered.Sequence != original.Sequence || recovered.Surfaces[0].Fallback != "original" {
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
	if err != nil || len(current.Surfaces) != 0 {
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
	nodes := []map[string]any{}
	children := []string{}
	for i := range 100 {
		id := fmt.Sprint("label", i)
		children = append(children, id)
		nodes = append(nodes, map[string]any{"id": id, "component": "Text", "text": "a descriptive line of the form"})
	}
	nodes = append(nodes, map[string]any{"id": "root", "component": "Column", "children": children})
	encoded, _ := json.Marshal(nodes)
	for i := range 80 {
		msgs := surfaceMessages("live", fmt.Sprint(i), false)
		if i == 0 {
			msgs = []a2ui.Message{[]byte(fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"live","catalogId":%q,"components":%s}}`, a2ui.BasicCatalog, encoded))}
		}
		out := transcript.Output{
			Text:      fmt.Sprint("step ", i),
			CreatedAt: time.Now(),
			Messages:  msgs,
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
	oldClick := aborted.Surfaces[0]
	if err = s.SetHistory(ctx, key, history); err != nil {
		t.Fatal(err)
	}
	s.views.drop(key)
	restored, err := s.Present(ctx, key, nil, nil)
	if err != nil || restored.Surfaces[0].Fallback != "original" ||
		restored.Surfaces[0].SurfaceID != first.Surfaces[0].SurfaceID {
		t.Fatalf("rollback failed: %v", err)
	}
	if restored.Epoch == aborted.Epoch && restored.Sequence <= aborted.Sequence {
		t.Errorf("rollback moved the live cursor backwards: %d -> %d", aborted.Sequence, restored.Sequence)
	}
	if err = s.AddMessage(ctx, key, "user", "try again"); err != nil {
		t.Fatal(err)
	}
	replacement := presentTestCard(t, s, key, "form", "different choice", false)
	if hasRevision(replacement, oldClick) {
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
	if err != nil || group.Start != 1 || len(group.Rows) != 4 || group.Rows[1].SurfaceID == "" ||
		group.Rows[3].Content != "first" {
		t.Fatalf("split group = %+v, %v", group, err)
	}
	_, first, err := store.GetSessionPage(ctx, key, group.Start, 1)
	if err != nil || first.Start != 0 || len(first.Rows) != 1 || first.Rows[0].Content != "before" {
		t.Fatalf("first = %+v, %v", first, err)
	}
}

func hasRevision(s a2ui.State, old a2ui.Surface) bool {
	v, ok := s.Find(old.SurfaceID)
	return ok && v.Revision == old.Revision
}
func surfaceMessages(id, text string, create bool) []a2ui.Message {
	if create {
		return []a2ui.Message{[]byte(fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":%q,"catalogId":%q,"components":[{"id":"root","component":"Text","text":{"@path":"/label"}}],"dataModel":{"label":%q}}}`, id, a2ui.BasicCatalog, text))}
	}
	return []a2ui.Message{[]byte(fmt.Sprintf(`{"version":"1.0","updateDataModel":{"surfaceId":%q,"path":"/label","value":%q}}`, id, text))}
}

func TestRollbackFirstSurfaceRetainsCursorAndOtherAsyncTurn(t *testing.T) {
	for _, overlap := range []bool{false, true} {
		t.Run(fmt.Sprintf("overlap=%v", overlap), func(t *testing.T) {
			store := newTestStore(t)
			key := "stop-first"
			if err := store.AddMessage(t.Context(), key, "user", "run"); err != nil {
				t.Fatal(err)
			}
			publish := func(id, turn string) a2ui.State {
				commit, err := store.Present(t.Context(), key, nil, &transcript.Output{TurnID: turn, Fallback: id, Messages: surfaceMessages(id, id, true)})
				if err != nil {
					t.Fatal(err)
				}
				return commit.State
			}
			if overlap {
				publish("other", "prior")
			}
			latest := publish("temporary", "active")
			history, err := store.GetHistory(t.Context(), key)
			if err != nil {
				t.Fatal(err)
			}
			prefix := 0
			if err = store.EditHistory(t.Context(), key, transcript.HistoryEdit{SourceCount: len(history), Messages: history, RevertSurfacesAfter: &prefix, RevertSurfaceTurnID: "active"}); err != nil {
				t.Fatal(err)
			}
			store.views.drop(key)
			after, err := store.Present(t.Context(), key, nil, nil)
			if err != nil || after.Epoch != latest.Epoch || after.Sequence <= latest.Sequence {
				t.Fatalf("lost cursor on cold replay: %+v %v", after, err)
			}
			if _, found := after.Find("temporary"); found {
				t.Fatal("interrupted delivery survived")
			}
			if _, found := after.Find("other"); found != overlap {
				t.Fatal("interrupted a different turn")
			}
			next := publish("temporary", "retry")
			if next.Sequence <= after.Sequence {
				t.Fatal("reused a published cursor")
			}
		})
	}
}
