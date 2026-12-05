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
	store, err := NewJSONLStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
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
