package local

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeEngine struct {
	opened, closed, active, calls atomic.Int32
	recognize                     func(context.Context) error
}

func (e *fakeEngine) open(context.Context, *storage, Options) (engine, error) {
	e.opened.Add(1)
	return e, nil
}
func (e *fakeEngine) Device() string { return "cpu" }
func (e *fakeEngine) Close()         { e.closed.Add(1) }
func (e *fakeEngine) Recognize(ctx context.Context, pcm []float32) (string, string, error) {
	e.calls.Add(1)
	if e.active.Add(1) > 1 {
		panic("overlapping native calls")
	}
	defer e.active.Add(-1)
	if e.recognize != nil {
		if err := e.recognize(ctx); err != nil {
			return "", "", err
		}
	}
	return "你好", "zh", nil
}

func installedManager(t *testing.T, e *fakeEngine) *Manager {
	t.Helper()
	m := testManager(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, fixture) })
	m.open = e.open
	if err := m.Download(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Installed)
	return m
}

func TestSingleSessionAndIdleRelease(t *testing.T) {
	e := new(fakeEngine)
	m := installedManager(t, e)
	m.opts.Idle = 100 * time.Millisecond
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			text, lang, err := m.Recognize(t.Context(), []float32{1})
			if text != "你好" || lang != "zh" || err != nil {
				t.Error(text, lang, err)
			}
		})
	}
	wg.Wait()
	if s := m.Status(); s.Status != Ready || s.Device != "cpu" || !s.Installed || !s.Loaded || e.opened.Load() != 1 ||
		e.calls.Load() != 4 {
		t.Fatal(s, e.opened.Load())
	}
	m.Reconfigure(m.opts)
	if err := m.Load(); err != nil || e.opened.Load() != 1 {
		t.Fatal(err)
	}
	waitStatus(t, m, Installed)
	if s := m.Status(); s.Loaded || s.Device != "" || !s.Available || e.closed.Load() != 1 {
		t.Fatal(s)
	}
	if _, _, err := m.Recognize(t.Context(), []float32{1}); err != nil {
		t.Fatal(err)
	}
	if err := m.Unload(); err != nil || e.closed.Load() != 2 || e.opened.Load() != 2 {
		t.Fatal(err)
	}
}

func TestCancelQueuedAndActiveRecognition(t *testing.T) {
	e := &fakeEngine{recognize: func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }}
	m := installedManager(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	results := make(chan error, 4)
	run := func(ctx context.Context) { _, _, err := m.Recognize(ctx, []float32{1}); results <- err }
	go run(ctx)
	waitFor(t, func() bool { return e.active.Load() == 1 })
	if !errors.Is(m.Unload(), ErrBusy) || !errors.Is(m.Delete(), ErrBusy) {
		t.Fatal("model was freed during recognition")
	}
	queued, stop := context.WithCancel(t.Context())
	defer stop()
	for range 3 {
		go run(queued)
	}
	waitFor(t, func() bool { return len(m.queue) == cap(m.queue) })
	if _, _, err := m.Recognize(t.Context(), []float32{1}); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	stop()
	for range 3 {
		if err := <-results; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	}
	if e.calls.Load() != 1 || e.closed.Load() != 0 {
		t.Fatal("queued request reached native session")
	}
	cancel()
	if err := <-results; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if e.active.Load() != 0 || m.Status().Status != Ready {
		t.Fatal(m.Status())
	}
	go run(t.Context())
	waitFor(t, func() bool { return e.active.Load() == 1 })
	m.Close()
	if err := <-results; !errors.Is(err, context.Canceled) || e.closed.Load() != 1 {
		t.Fatal(err)
	}
	if err := m.Download(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, _, err := m.Recognize(t.Context(), []float32{1}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestReloadDrainsCurrentSession(t *testing.T) {
	release := make(chan struct{})
	e := &fakeEngine{recognize: func(ctx context.Context) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			return nil
		}
	}}
	m := installedManager(t, e)
	result := make(chan error, 1)
	go func() { _, _, err := m.Recognize(t.Context(), []float32{1}); result <- err }()
	waitFor(t, func() bool { return e.active.Load() == 1 })
	o := m.opts
	o.Device = "cpu"
	done := make(chan struct{})
	go func() { m.Reconfigure(o); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("reload blocked on inference")
	}
	o.Idle = 47 * time.Second
	m.Reconfigure(o)
	if e.closed.Load() != 0 {
		t.Fatal("active engine freed")
	}
	close(release)
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.opts == o && !m.state.Loaded
	})
	if e.closed.Load() != 1 || m.Status().Loaded {
		t.Fatal("old session still loaded")
	}
}

func TestLoadFailureAndRetry(t *testing.T) {
	e := new(fakeEngine)
	m := installedManager(t, e)
	m.open = func(context.Context, *storage, Options) (engine, error) {
		return nil, errors.New("sensitive native error")
	}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Failed)
	if s := m.Status(); !s.Installed || s.Available || s.Loaded || s.Error != "load_failed" {
		t.Fatal(s)
	}
	m.open = e.open
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Ready)
	e.recognize = func(context.Context) error { return errors.New("backend error") }
	if _, _, err := m.Recognize(t.Context(), []float32{1}); !errors.Is(err, ErrInference) {
		t.Fatal(err)
	}
	if s := m.Status(); s.Status != Failed || s.Loaded || !s.Installed || e.closed.Load() != 1 {
		t.Fatal(s)
	}
	e.recognize = nil
	if _, _, err := m.Recognize(t.Context(), []float32{1}); err != nil || e.opened.Load() != 2 {
		t.Fatal(err)
	}
}

func TestNewProcessVerifiesWithoutNetwork(t *testing.T) {
	first := installedManager(t, new(fakeEngine))
	first.Close()
	second := testManager(t, func(http.ResponseWriter, *http.Request) { t.Error("implicit network access") })
	second.store.root = first.store.root
	second.inspect()
	waitStatus(t, second, Installed)
	if second.Status().Loaded {
		t.Fatal("loaded at startup")
	}
	// A changed file of the correct length still has to pass SHA-256.
	if err := os.WriteFile(second.store.path(testArtifact()), make([]byte, len(fixture)), 0o600); err != nil {
		t.Fatal(err)
	}
	third := testManager(t, func(http.ResponseWriter, *http.Request) { t.Error("automatic repair without consent") })
	third.store.root = first.store.root
	third.inspect()
	waitStatus(t, third, Failed)
	if third.Status().Error != "checksum_mismatch" {
		t.Fatal(third.Status())
	}
}

func TestReloadKeepsInstalledModelForQueuedRecognition(t *testing.T) {
	e := new(fakeEngine)
	m := installedManager(t, e)
	if _, _, err := m.Recognize(t.Context(), []float32{1}); err != nil {
		t.Fatal(err)
	}
	// Pause the reload while it still owns the engine. Queue a second
	// transcription before verification can start.
	unloading := make(chan struct{})
	resume := make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	var once sync.Once
	m.notify = func(state State) {
		if state.Status == Unloading {
			once.Do(func() { close(unloading); <-resume })
		}
	}
	o := m.opts
	o.Device = "cpu"
	m.Reconfigure(o)
	select {
	case <-unloading:
	case <-time.After(2 * time.Second):
		t.Fatal("no unload during reconfiguration")
	}
	done := make(chan error, 1)
	go func() { _, _, err := m.Recognize(t.Context(), []float32{1}); done <- err }()
	waitFor(t, func() bool { return len(m.queue) == 1 })
	release()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("queued recognition after reload: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("reload did not release the queue")
	}
	if _, _, err := m.Recognize(t.Context(), []float32{1}); err != nil {
		t.Fatal(err)
	}
	if s := m.Status(); s.Status != Ready || !s.Installed || e.closed.Load() != 1 {
		t.Fatalf("inconsistent model after reload: %+v", s)
	}
}

func TestReloadCoalescesOptionsWhileVerifying(t *testing.T) {
	m := testManager(t, func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, fixture) })
	e := new(fakeEngine)
	m.open = e.open
	inspecting := make(chan struct{})
	release := make(chan struct{})
	resume := sync.OnceFunc(func() { close(release) })
	defer resume()
	var once sync.Once
	var trap atomic.Bool
	m.notify = func(s State) {
		if trap.Load() && s.Status == Verifying {
			once.Do(func() { close(inspecting); <-release })
		}
	}
	if err := m.Download(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Installed)
	original := m.opts
	current := original
	current.Device = "cpu"
	trap.Store(true)
	m.Reconfigure(current)
	select {
	case <-inspecting:
	case <-time.After(2 * time.Second):
		t.Fatal("inspection did not start")
	}
	m.Reconfigure(original)
	m.Reconfigure(current)
	resume()
	waitFor(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.pending == nil && m.job == "" && m.opts == current
	})
	state := m.Status()
	_, _, err := m.Recognize(t.Context(), []float32{1})
	if !state.Installed || err != nil {
		t.Errorf(
			"unchanged artifacts after rapid reconfigure: status=%s installed=%v recognize=%v",
			state.Status,
			state.Installed,
			err,
		)
	}
}
