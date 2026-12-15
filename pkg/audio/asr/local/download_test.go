package local

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
)

const fixture = "a tiny test model for verifying downloads"

func testArtifact() artifact {
	return artifact{
		Filename: "test.gguf",
		SHA256:   fmt.Sprintf("%x", sha256.Sum256([]byte(fixture))),
		Size:     int64(len(fixture)),
		Repo:     "owner/test",
		Revision: "abc",
	}
}

func testManager(t *testing.T, handler http.HandlerFunc) *Manager {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	opts := Options{
		Model:  config.DefaultSpeechModel,
		Device: "auto",
		Idle:   5 * time.Minute,
		VAD:    true,
		Mirror: server.URL,
		Proxy:  "http://proxy.invalid",
	}
	m := New(t.Context(), t.TempDir(), opts, nil)
	t.Cleanup(m.Close)
	a := testArtifact()
	m.store.files = []artifact{a}
	m.store.space = func(string) (int64, error) { return 1 << 30, nil }
	m.state = State{ID: opts.Model, Status: NotInstalled, TotalBytes: a.Size}
	m.store.client = func(proxy string, timeout time.Duration) (*http.Client, error) {
		if proxy != opts.Proxy {
			t.Error("configured proxy lost")
		}
		c := *server.Client()
		return &c, nil
	}
	return m
}

func waitFor(t *testing.T, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for speech state")
		}
		time.Sleep(time.Millisecond)
	}
}

func waitStatus(t *testing.T, m *Manager, status string) {
	t.Helper()
	waitFor(t, func() bool {
		s := m.Status()
		if s.Status == Failed && status != Failed {
			t.Fatalf("speech operation failed: %+v", s)
		}
		return s.Status == status
	})
}

func TestDownloadCancelDiscardsPartialAndRestarts(t *testing.T) {
	var requests atomic.Int32
	const prefix = 8
	a := testArtifact()
	m := testManager(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/owner/test/resolve/abc/test.gguf" {
			t.Errorf("unexpected download path %s", r.URL.Path)
		}
		switch requests.Add(1) {
		case 1:
			w.Header().Set("Content-Length", fmt.Sprint(len(fixture)))
			_, _ = io.WriteString(w, fixture[:prefix])
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		case 2:
			if got := r.Header.Get("Range"); got != "" {
				t.Errorf("resumed a discarded download: %s", got)
			}
			_, _ = io.WriteString(w, fixture)
		default:
			t.Error("duplicate download")
		}
	})
	if _, _, err := m.Recognize(t.Context(), []float32{1}); !errors.Is(err, ErrNotInstalled) {
		t.Fatal(err)
	}
	if err := m.Load(); !errors.Is(err, ErrNotInstalled) {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.store.root); !errors.Is(err, os.ErrNotExist) || requests.Load() != 0 {
		t.Fatal("installation before confirmation")
	}
	var wg sync.WaitGroup
	for range 12 {
		wg.Go(func() {
			if err := m.Download(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	waitFor(t, func() bool { n, _ := m.store.partialSize(a); return n == prefix })
	if s := m.Status(); s.Installed || s.Available || s.Loaded || requests.Load() != 1 {
		t.Fatal(s)
	}
	if err := m.Delete(); !errors.Is(err, ErrBusy) {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.store.path(a)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("partial file promoted")
	}
	m.Cancel()
	waitStatus(t, m, NotInstalled)
	if s := m.Status(); s.DownloadedBytes != 0 || s.Progress != 0 || s.BytesPerSecond != 0 {
		t.Fatalf("progress after cancel: %+v", s)
	}
	if _, err := os.Stat(m.store.part(a)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("partial after cancel: %v", err)
	}
	if err := m.Download(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Installed)
	if s := m.Status(); !s.Installed || s.Loaded || s.Progress != 1 || s.DownloadedBytes != s.TotalBytes {
		t.Fatal(s)
	}
	if b, err := os.ReadFile(m.store.path(a)); err != nil || string(b) != fixture {
		t.Fatal(string(b), err)
	}
	if _, err := os.Stat(m.store.part(a)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("stale partial")
	}
	if b, err := os.ReadFile(
		filepath.Join(m.store.root, "manifest.json"),
	); err != nil || !bytes.Contains(b, []byte(a.SHA256)) ||
		bytes.Contains(b, []byte("proxy")) {
		t.Fatal("bad manifest", err)
	}
	if err := m.Download(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Installed)
	if requests.Load() != 2 {
		t.Fatal("downloaded verified file again")
	}
	if err := m.Delete(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.store.path(a)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("model still installed")
	}
}

func TestDownloadCancelKeepsVerifiedFilesAndShutdownKeepsPartials(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancel=%t", explicit), func(t *testing.T) {
			m := testManager(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, fixture[:5])
				w.(http.Flusher).Flush()
				<-r.Context().Done()
			})
			a := testArtifact()
			verified := a
			verified.Filename = "detector.gguf"
			m.store.files = []artifact{verified, a}
			m.state.TotalBytes += verified.Size
			if err := m.store.directories(true); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(m.store.path(verified), []byte(fixture), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := m.Download(); err != nil {
				t.Fatal(err)
			}
			waitFor(t, func() bool { n, _ := m.store.partialSize(a); return n == 5 })
			if explicit {
				m.Cancel()
				waitStatus(t, m, NotInstalled)
				if s := m.Status(); s.DownloadedBytes != verified.Size || s.Progress != .5 {
					t.Fatalf("wrong remaining progress: %+v", s)
				}
			} else {
				m.Close()
				if n, err := m.store.partialSize(a); err != nil || n != 5 {
					t.Fatalf("lost resume point: %d %v", n, err)
				}
			}
			if data, err := os.ReadFile(m.store.path(verified)); err != nil || string(data) != fixture {
				t.Fatalf("verified file changed: %v", err)
			}
		})
	}
}

func TestInterruptedTransferAndRangeHandling(t *testing.T) {
	for _, mode := range []string{"resume", "ignore", "wrong-offset", "unsatisfiable"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			m := testManager(t, func(w http.ResponseWriter, r *http.Request) {
				const split = 6
				n := calls.Add(1)
				if n == 1 {
					w.Header().Set("Content-Length", fmt.Sprint(len(fixture)))
					_, _ = io.WriteString(w, fixture[:split])
					w.(http.Flusher).Flush()
					return
				}
				if n == 2 && r.Header.Get("Range") != "bytes=6-" {
					t.Errorf("range = %q", r.Header.Get("Range"))
				}
				switch mode {
				case "wrong-offset":
					w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", len(fixture)-1, len(fixture)))
					w.WriteHeader(206)
					_, _ = io.WriteString(w, fixture[split:])
				case "ignore":
					_, _ = io.WriteString(w, fixture)
				case "unsatisfiable":
					if n == 2 {
						w.WriteHeader(416)
						return
					}
					if r.Header.Get("Range") != "" {
						t.Error("still resuming invalid range")
					}
					_, _ = io.WriteString(w, fixture)
				case "resume":
					http.ServeContent(w, r, "test", time.Time{}, strings.NewReader(fixture))
				}
			})
			if err := m.Download(); err != nil {
				t.Fatal(err)
			}
			if mode == "wrong-offset" {
				waitStatus(t, m, Failed)
				if m.Status().Installed || m.Status().Error != "download_failed" {
					t.Fatal(m.Status())
				}
				return
			}
			waitStatus(t, m, Installed)
			if calls.Load() < 2 {
				t.Fatal("expected retry")
			}
		})
	}
}

func TestCorruptionRequiresExplicitRepair(t *testing.T) {
	var calls atomic.Int32
	m := testManager(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			_, _ = io.WriteString(w, strings.Repeat("!", len(fixture)))
			return
		}
		_, _ = io.WriteString(w, fixture)
	})
	a := testArtifact()
	if err := m.store.directories(true); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(m.store.path(a), bytes.Repeat([]byte{1}, len(fixture)), 0o600); err != nil {
		t.Fatal(err)
	}
	m.inspect()
	waitStatus(t, m, Failed)
	if s := m.Status(); s.Error != "checksum_mismatch" || s.Installed || calls.Load() != 0 {
		t.Fatal(s)
	}
	if err := m.Download(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Installed)
	if calls.Load() != 2 {
		t.Fatal("corrupt response was not retried")
	}
	if err := os.WriteFile(m.store.path(a), []byte("short"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, m, Failed)
	if s := m.Status(); s.Installed || s.Loaded || calls.Load() != 2 {
		t.Fatal(s)
	}
}

func TestNeverPublishInvalidOrIncompleteModel(t *testing.T) {
	for _, mode := range []string{"checksum", "oversized", "disk", "symlink", "redirect"} {
		t.Run(mode, func(t *testing.T) {
			var requests atomic.Int32
			m := testManager(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				switch mode {
				case "checksum":
					_, _ = io.WriteString(w, strings.Repeat("x", len(fixture)))
				case "oversized":
					_, _ = io.WriteString(w, fixture+"extra")
				case "redirect":
					http.Redirect(w, r, "http://127.0.0.1/forbidden", http.StatusFound)
				default:
					t.Error("unexpected network request")
				}
			})
			a := testArtifact()
			want := "download_failed"
			switch mode {
			case "checksum":
				want = "checksum_mismatch"
			case "disk":
				want = "insufficient_space"
				m.store.space = func(string) (int64, error) { return 0, nil }
			case "symlink":
				want = "storage_failed"
				if err := m.store.directories(true); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(filepath.Join(t.TempDir(), "escape"), m.store.part(a)); err != nil {
					t.Skip(err)
				}
			}
			if err := m.Download(); err != nil {
				t.Fatal(err)
			}
			waitStatus(t, m, Failed)
			if s := m.Status(); s.Error != want || s.Installed || s.Available || s.Loaded {
				t.Fatalf("status = %+v", s)
			}
			if _, err := os.Stat(m.store.path(a)); !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}
			if (mode == "disk" || mode == "symlink") && requests.Load() != 0 {
				t.Fatal("request despite preflight failure")
			}
		})
	}
}

func TestTrustedCatalog(t *testing.T) {
	for _, platform := range []string{"darwin/arm64", "darwin/amd64", "linux/arm64", "linux/amd64", "windows/amd64"} {
		a, ok := nativeArchive(platform)
		if !ok || a.Size < 1 || len(a.SHA256) != 64 ||
			!strings.HasPrefix(a.url("https://mirror.test"), releases+"/transcribe-native-"+engineVersion) {
			t.Error(platform)
		}
	}
	if _, ok := nativeArchive("linux/386"); ok {
		t.Fatal("unsupported device")
	}
	for _, a := range []artifact{qwen, silero} {
		if len(a.Revision) != 40 || len(a.SHA256) != 64 ||
			!strings.HasPrefix(a.url("https://mirror.test/sub/"), "https://mirror.test/sub/handy-computer/") {
			t.Fatal(a)
		}
	}
	if !strings.HasPrefix(windowsCRT.url("https://mirror.test"), "https://download.visualstudio.microsoft.com/") {
		t.Fatal("a model mirror changed the Windows runtime source")
	}
}
