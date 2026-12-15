package memory

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/providers"
)

func TestConcurrentBidirectionalPromoteAliasHistory(t *testing.T) {
	store, err := NewJSONLStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx := t.Context()
	var wg sync.WaitGroup
	ready := make(chan struct{})
	done := make(chan struct{})
	for _, pair := range [][2]string{{"alpha", "beta"}, {"beta", "alpha"}} {
		wg.Go(func() {
			<-ready
			for range 30 {
				if _, err := store.PromoteAliasHistory(ctx, pair[0], nil, []string{pair[1]}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	close(ready)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("opposite alias promotions deadlocked")
	}
}

func TestConcurrentSessionQueriesAndWrites(t *testing.T) {
	store, openErr := NewJSONLStore(t.TempDir())
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer store.Close()
	ctx := t.Context()
	const key, fork = "source", "fork"
	msg := providers.Message{Role: "user", Content: "searchable"}
	if err := store.AddFullMessage(ctx, key, msg); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for _, run := range []func(int) error{
		func(i int) error {
			return store.ForkSession(ctx, key, -1, fmt.Sprintf("%s-%d", fork, i), "branch", nil)
		},
		func(i int) error { return store.DeleteSession(ctx, fmt.Sprintf("%s-%d", fork, i)) },
		func(int) error {
			items, err := store.SearchSessions(ctx, "searchable", 50)
			if err == nil && len(items) == 0 {
				return fmt.Errorf("search missed the source session")
			}
			return err
		},
		func(int) error { return store.AddFullMessage(ctx, key, msg) },
	} {
		wg.Go(func() {
			<-start
			for i := range 20 {
				if err := run(i); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	close(start)
	wg.Wait()
	meta, err := store.GetSessionMeta(ctx, key)
	if err != nil || meta.Count != 21 {
		t.Fatalf("source metadata after concurrent writes = %+v, %v", meta, err)
	}
}

func TestSessionTitleClearFailureAndLateResult(t *testing.T) {
	store, openErr := NewJSONLStore(t.TempDir())
	if openErr != nil {
		t.Fatal(openErr)
	}
	defer store.Close()
	ctx := t.Context()
	begin := func() string {
		t.Helper()
		if err := store.AddMessage(ctx, "chat", "user", "first"); err != nil {
			t.Fatal(err)
		}
		request, started, err := store.BeginSessionTitle("chat", "first", true)
		if err != nil || !started || request == "" {
			t.Fatalf("could not start title: %v", err)
		}
		if _, again, err := store.BeginSessionTitle("chat", "first", true); err != nil || again {
			t.Fatalf("duplicate title claim: %v", err)
		}
		return request
	}
	old := begin()
	if err := store.TruncateHistory(ctx, "chat", 0); err != nil {
		t.Fatal(err)
	}
	current := begin()
	if changed, err := store.FinishSessionTitle("chat", old, "stale"); err != nil || changed {
		t.Fatalf("late result applied after clear: %v", err)
	}
	if changed, err := store.FinishSessionTitle("chat", current, ""); err != nil || changed {
		t.Fatalf("failed generation changed title: %v", err)
	}
	meta, err := store.GetSessionMeta(ctx, "chat")
	if err != nil || meta.Title != "first" || meta.TitleRequest != "" {
		t.Fatalf("failed to retain preview: %+v %v", meta, err)
	}
	if err := store.SetHistory(ctx, "chat", nil); err != nil {
		t.Fatal(err)
	}
	removed := begin()
	if err := store.DeleteSession(ctx, "chat"); err != nil {
		t.Fatal(err)
	}
	if changed, err := store.FinishSessionTitle(
		"chat",
		removed,
		"stale",
	); err != nil || changed ||
		store.sessionExists("chat") {
		t.Fatalf("late result recreated deleted session: %v", err)
	}
}
