package local

import (
	"context"
	"errors"
	"os"
	"sync"
	"time"
)

const (
	NotInstalled = "not_installed"
	Downloading  = "downloading"
	Verifying    = "verifying"
	Installed    = "installed"
	Loading      = "loading"
	Ready        = "ready"
	Unloading    = "unloading"
	Failed       = "failed"
	Unsupported  = "unsupported"
)

var (
	ErrNotInstalled    = errors.New("local speech model not installed")
	ErrBusy            = errors.New("local speech model in use")
	ErrLoad            = errors.New("failed to load local speech model")
	ErrInference       = errors.New("local speech recognition failed")
	errDiscardDownload = errors.New("speech download canceled by user")
)

// State is a snapshot of the local model and the current operation.
type State struct {
	ID              string
	Name            string
	Engine          string
	Version         string
	Revision        string
	Filename        string
	Size            int64
	SHA256          string
	Status          string
	Error           string
	Progress        float64
	DownloadedBytes int64
	TotalBytes      int64
	BytesPerSecond  int64
	Device          string
	Installed       bool
	Loaded          bool
	Available       bool
}

type ModelEntry struct {
	State
	License     string
	Languages   []string
	Recommended bool
}

type Options struct {
	Model, Device string
	VAD           bool
	Idle          time.Duration
	Mirror, Proxy string
}

type engine interface {
	Recognize(ctx context.Context, pcm []float32) (text, language string, err error)
	Device() string
	Close()
}

type openEngine func(context.Context, *storage, Options) (engine, error)

// Manager owns one single-threaded transcribe.cpp session per Gateway.
// gate serializes native calls, changes of configuration and file operations.
// mu protects only short-lived state so status and cancellation remain responsive.
type Manager struct {
	ctx     context.Context
	stop    context.CancelFunc
	gate    chan struct{}
	queue   chan struct{}
	notify  func(State)
	open    openEngine
	store   *storage
	opts    Options
	engine  engine
	timer   *time.Timer
	lastUse time.Time

	mu       sync.Mutex
	state    State
	stateSeq uint64
	pending  *Options
	job      string
	cancel   context.CancelCauseFunc
}

func New(ctx context.Context, home string, o Options, notify func(State)) *Manager {
	files, model := catalog(o)
	ctx, stop := context.WithCancel(ctx)
	m := &Manager{
		ctx: ctx, stop: stop, gate: make(chan struct{}, 1), queue: make(chan struct{}, 4),
		store: newStorage(home, files), opts: o, state: model, notify: notify, open: openNative,
	}
	m.inspect()
	return m
}

// inspect is offline, even if a previous download was interrupted.
func (m *Manager) inspect() {
	if _, err := os.Lstat(m.store.root); !errors.Is(err, os.ErrNotExist) {
		_ = m.start("inspect")
	}
}

func (m *Manager) Status() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

func (m *Manager) publish(seq uint64, model State) {
	if m.notify == nil || m.ctx.Err() != nil {
		return
	}
	m.mu.Lock()
	stale := seq < m.stateSeq
	m.mu.Unlock()
	if stale {
		return
	}
	m.notify(model)
}

func (m *Manager) update(change func(*State)) {
	m.mu.Lock()
	before := m.state
	change(&m.state)
	snapshot := m.state
	var seq uint64
	changed := before != snapshot
	if changed {
		m.stateSeq++
		seq = m.stateSeq
	}
	m.mu.Unlock()
	if changed {
		m.publish(seq, snapshot)
	}
}

func (m *Manager) report(state string, done, speed int64) {
	m.update(func(s *State) {
		s.Status, s.DownloadedBytes, s.BytesPerSecond = state, done, speed
		if s.TotalBytes > 0 {
			s.Progress = float64(done) / float64(s.TotalBytes)
		}
	})
}

func failure(err error) string {
	switch {
	case errors.Is(err, errChecksum):
		return "checksum_mismatch"
	case errors.Is(err, errNoSpace):
		return "insufficient_space"
	case errors.Is(err, errNetwork):
		return "download_failed"
	case errors.Is(err, ErrLoad):
		return "load_failed"
	case errors.Is(err, ErrInference):
		return "inference_failed"
	default:
		return "storage_failed"
	}
}

func (m *Manager) finish(err error) {
	m.update(func(s *State) { m.settle(s, err) })
}

// Release the gate before notifying observers so that a download-complete
// event can immediately trigger a load, but only after the state is final.
func (m *Manager) finishJob(err error) {
	m.update(func(s *State) {
		m.settle(s, err)
		m.job, m.cancel = "", nil
		<-m.gate
	})
}

func (m *Manager) settle(s *State, err error) {
	if s.Status == Unsupported {
		return
	}
	s.BytesPerSecond = 0
	s.Error = ""
	s.Loaded = m.engine != nil
	s.Device = ""
	if s.Loaded {
		s.Device = m.engine.Device()
	}
	if errors.Is(err, ErrNotInstalled) || errors.Is(err, errChecksum) {
		s.Installed = false
	}
	switch {
	case err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, ErrNotInstalled):
		s.Status, s.Error = Failed, failure(err)
	case s.Loaded:
		s.Status = Ready
	case s.Installed:
		s.Status = Installed
	default:
		s.Status = NotInstalled
	}
	s.Available = s.Installed && s.Status != Failed
}

// Download and Load are shared Gateway jobs. A client disconnect must not
// cancel them for other devices. Only Download can access the network.
func (m *Manager) Download() error { return m.start("download") }
func (m *Manager) Load() error     { return m.start("load") }

func (m *Manager) start(job string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.ctx.Err(); err != nil {
		return err
	}
	if m.state.Status == Unsupported {
		return errors.ErrUnsupported
	}
	if m.job == job || (m.state.Loaded && job != "inspect") {
		return nil
	}
	if job == "load" && !m.state.Installed {
		return ErrNotInstalled
	}
	select {
	case m.gate <- struct{}{}:
	default:
		return ErrBusy
	}
	m.startJobLocked(job)
	return nil
}

// Both explicit requests and a configuration reload arrive here with the
// gate and mu held. The job owns the gate through verification and publish.
func (m *Manager) startJobLocked(job string) {
	ctx, cancel := context.WithCancelCause(m.ctx)
	m.job = job
	// Offline inspection belongs to the artifact set. Let it finish even
	// when a newer device or network setting supersedes the previous one.
	// The manager lifetime still cancels every job during shutdown.
	if job != "inspect" {
		m.cancel = cancel
	}
	m.state.Status, m.state.Error, m.state.Available = Verifying, "", false
	if job == "load" {
		m.state.Status = Loading
	}
	if job == "download" && !m.state.Installed {
		m.state.Status = Downloading
	}
	m.stateSeq++
	startSeq := m.stateSeq
	start := m.state
	go func() {
		defer cancel(nil)
		m.publish(startSeq, start)
		var err error
		if job == "load" {
			err = m.load(ctx)
		} else {
			err = m.prepare(ctx, job == "download")
		}
		m.finishJob(err)
	}()
}

func (m *Manager) Cancel() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel(errDiscardDownload)
	}
}

func (m *Manager) prepare(ctx context.Context, download bool) error {
	err := m.store.prepare(ctx, m.opts, download, m.report)
	// Only an explicit cancel discards partials. The writer has closed and we still own the gate.
	if download && err != nil && context.Cause(ctx) == errDiscardDownload {
		if err := m.store.discardPartials(); err != nil {
			return err
		}
		err = m.store.prepare(m.ctx, m.opts, false, m.report)
	}
	if err == nil || ctx.Err() == nil {
		m.update(func(s *State) { s.Installed = err == nil })
	}
	return err
}

func (m *Manager) load(ctx context.Context) error {
	if m.engine != nil {
		return nil
	}
	if !m.Status().Installed {
		return ErrNotInstalled
	}
	m.update(func(s *State) { s.Status, s.Error = Loading, "" })
	// Recheck file identity before remapping. The cold verification pass
	// has already published progress, so a warm reload stays in loading.
	if err := m.store.prepare(ctx, m.opts, false, func(string, int64, int64) {}); err != nil {
		if ctx.Err() == nil {
			m.update(func(s *State) { s.Installed = false })
		}
		return err
	}
	e, err := m.open(ctx, m.store, m.opts)
	if err != nil {
		return errors.Join(ErrLoad, err)
	}
	if err = ctx.Err(); err != nil {
		e.Close()
		return err
	}
	m.engine = e
	m.touch()
	return nil
}

func (m *Manager) touch() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	m.lastUse = time.Now()
	if m.opts.Idle <= 0 {
		return
	}
	m.timer = time.AfterFunc(m.opts.Idle, func() {
		select {
		case <-m.ctx.Done():
			return
		case m.gate <- struct{}{}:
		}
		defer func() { <-m.gate }()
		if m.engine != nil && time.Since(m.lastUse) >= m.opts.Idle {
			m.unload()
			m.finish(nil)
		}
	})
}

func (m *Manager) unload() {
	if m.timer != nil {
		m.timer.Stop()
		m.timer = nil
	}
	if m.engine != nil {
		m.update(func(s *State) { s.Status = Unloading; s.Available = false })
		m.engine.Close()
		m.engine = nil
	}
}

func (m *Manager) Unload() error { return m.release(false) }
func (m *Manager) Delete() error { return m.release(true) }

func (m *Manager) release(remove bool) error {
	if err := m.ctx.Err(); err != nil {
		return err
	}
	select {
	case m.gate <- struct{}{}:
	default:
		return ErrBusy
	}
	defer func() { <-m.gate }()
	if m.Status().Status == Unsupported {
		return errors.ErrUnsupported
	}
	m.unload()
	var err error
	if remove {
		err = m.store.remove()
		m.update(func(s *State) { s.Installed = false; s.DownloadedBytes = 0; s.Progress = 0 })
	}
	m.finish(err)
	return err
}

func (m *Manager) Recognize(ctx context.Context, pcm []float32) (string, string, error) {
	if err := m.ctx.Err(); err != nil {
		return "", "", err
	}
	if len(pcm) == 0 {
		return "", "", ErrInference
	}
	select {
	case m.queue <- struct{}{}:
	default:
		return "", "", ErrBusy
	}
	defer func() { <-m.queue }()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(m.ctx, cancel)
	defer stop()
	select {
	case <-ctx.Done():
		return "", "", ctx.Err()
	case m.gate <- struct{}{}:
	}
	defer func() { <-m.gate }()
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	state := m.Status()
	if state.Status == Unsupported {
		return "", "", errors.ErrUnsupported
	}
	if !state.Installed {
		return "", "", ErrNotInstalled
	}
	if err := m.load(ctx); err != nil {
		m.finish(err)
		return "", "", err
	}
	m.finish(nil)
	text, language, err := m.engine.Recognize(ctx, pcm)
	if errors.Is(err, ErrLoad) || (err != nil && ctx.Err() == nil) {
		m.unload()
		err = errors.Join(ErrInference, err)
	} else {
		m.touch()
	}
	if ctx.Err() != nil {
		text, language, err = "", "", ctx.Err()
	}
	m.finish(err)
	return text, language, err
}

// Reconfigure queues the latest options without blocking Gateway reload on
// an in-flight native inference. Only one goroutine waits for the gate.
func (m *Manager) Reconfigure(o Options) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil || (m.pending == nil && m.opts == o) {
		return
	}
	if m.pending == nil {
		go m.applyOptions()
	}
	m.pending = &o
	if m.cancel != nil {
		m.cancel(nil)
	}
}

func (m *Manager) applyOptions() {
	select {
	case <-m.ctx.Done():
		return
	case m.gate <- struct{}{}:
	}
	m.mu.Lock()
	o := *m.pending
	m.pending = nil
	if m.opts == o || m.ctx.Err() != nil {
		m.mu.Unlock()
		<-m.gate
		return
	}
	// Device, timeout and network changes do not change the artifact set.
	filesChanged := m.opts.Model != o.Model || m.opts.VAD != o.VAD
	m.opts = o
	m.mu.Unlock()

	m.unload()
	var model State
	if filesChanged {
		m.store.files, model = catalog(o)
	}
	m.mu.Lock()
	before := m.state
	if filesChanged {
		m.state = model
	}
	m.state.Loaded, m.state.Device = false, ""
	if m.state.Status == Unsupported || m.ctx.Err() != nil {
		snapshot := m.state
		var seq uint64
		changed := before != snapshot
		if changed {
			m.stateSeq++
			seq = m.stateSeq
		}
		<-m.gate
		m.mu.Unlock()
		if changed {
			m.publish(seq, snapshot)
		}
		return
	}
	m.startJobLocked("inspect")
	m.mu.Unlock()
}

func (m *Manager) Close() {
	m.stop()
	m.gate <- struct{}{}
	m.unload()
	m.finish(nil)
	<-m.gate
}
