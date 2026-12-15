package memory

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestDurableRequestClaims(t *testing.T) {
	dir := t.TempDir()
	open := func() *JSONLStore {
		s, err := NewJSONLStore(dir, WithDurableWrites(false))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	}
	ctx := t.Context()
	stores := []*JSONLStore{open(), open()}
	const key = "chat"
	const id = "msg-one"
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := range 16 {
		wg.Go(func() {
			ok, err := stores[i%2].ClaimRequest(ctx, key, id)
			if err != nil {
				t.Error(err)
			}
			if ok {
				admitted.Add(1)
			}
		})
	}
	wg.Wait()
	if admitted.Load() != 1 {
		t.Fatalf("admitted %d copies", admitted.Load())
	}
	s := open()
	if ok, err := s.ClaimRequest(ctx, key, id); err != nil || ok {
		t.Fatal("interrupted request was re-admitted", err)
	}
	if ok, err := s.ClaimRequest(ctx, "other", id); err != nil || !ok {
		t.Fatal("another chat inherited this receipt", err)
	}
	if err := s.AppendEntry(
		ctx,
		key,
		transcript.Entry{ID: id, Message: providers.Message{Role: "user", Content: "first"}},
	); err != nil {
		t.Fatal(err)
	}
	for i := range recentRequestLimit {
		if ok, err := s.ClaimRequest(ctx, key, fmt.Sprintf("msg-%d", i)); err != nil || !ok {
			t.Fatal(i, err)
		}
	}
	reopened := open()
	if ok, err := reopened.ClaimRequest(ctx, key, id); err != nil || ok {
		t.Fatal("retained user row duplicated after receipt eviction", err)
	}
	if err := s.SetHistory(ctx, key, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ClaimRequest(ctx, key, "msg-1"); err != nil || ok {
		t.Fatal("rewrite lost a recent receipt", err)
	}
	if err := s.DeleteSession(ctx, key); err != nil {
		t.Fatal(err)
	}
	if ok, err := reopened.ClaimRequest(ctx, key, "msg-1"); err != nil || !ok {
		t.Fatal("deleted conversation kept its receipt", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := s.ClaimRequest(canceled, key, "msg-cancel"); !errors.Is(err, context.Canceled) || ok {
		t.Fatal("canceled request admitted", err)
	}
}
