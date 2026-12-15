package media

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStoreRejectsInvalidCleanupPolicy(t *testing.T) {
	dir := t.TempDir()
	store := NewFileMediaStore()
	path := createTempFile(t, dir, "bad.jpg")

	if _, err := store.Store(path, MediaMeta{CleanupPolicy: "bogus"}, "scope"); err == nil {
		t.Fatal("expected error for invalid cleanup policy, got nil")
	}
}

func TestResolveRefreshesIdleTTL(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	store := newTestStoreWithCleanup(10 * time.Minute)
	store.nowFunc = func() time.Time { return now }

	path := createTempFile(t, dir, "idle.jpg")
	ref, err := store.Store(path, MediaMeta{Source: "test"}, "scope")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	now = now.Add(20 * time.Minute)

	if _, err := store.Resolve(ref); err != nil {
		t.Fatalf("Resolve failed: %v", err)
	}

	if removed := store.CleanExpired(); removed != 0 {
		t.Fatalf("expected 0 removed after idle refresh, got %d", removed)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("file should remain after idle TTL refresh: %v", err)
	}
}

func TestStoreOpenAndResolveRejectReplacedOrSymlinkedFile(t *testing.T) {
	dir := t.TempDir()
	store := NewFileMediaStore()

	// Symlink cannot be registered directly.
	secret := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secret, []byte("secret-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	directLink := filepath.Join(dir, "direct-link.txt")
	if err := os.Symlink(secret, directLink); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Store(directLink, MediaMeta{Source: "test"}, "scope"); err == nil {
		t.Fatal("Store accepted a symlink path, want error")
	}

	// Register a legitimate regular file.
	path := filepath.Join(dir, "shared.txt")
	if err := os.WriteFile(path, []byte("hello-world!"), 0o600); err != nil {
		t.Fatal(err)
	}
	origInfo, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	ref, err := store.Store(path, MediaMeta{Filename: "shared.txt", Source: "test"}, "scope")
	if err != nil {
		t.Fatalf("Store failed: %v", err)
	}

	// Opening the original unchanged file succeeds.
	f, _, _, err := store.Open(ref)
	if err != nil {
		t.Fatalf("Open(unchanged) error = %v", err)
	}
	got, err := io.ReadAll(f)
	_ = f.Close()
	if err != nil || string(got) != "hello-world!" {
		t.Fatalf("Open(unchanged) content = %q, err = %v", got, err)
	}

	// Case 1: unlink and recreate with identical size AND identical mtime (inode swap).
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("evil-secret!"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, origInfo.ModTime(), origInfo.ModTime()); err != nil {
		t.Fatal(err)
	}
	if f, _, _, err := store.Open(ref); !errors.Is(err, ErrMediaChanged) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("Open(inode swap) error = %v, want ErrMediaChanged", err)
	}
	if _, err := store.Resolve(ref); !errors.Is(err, ErrMediaChanged) {
		t.Fatalf("Resolve(inode swap) error = %v, want ErrMediaChanged", err)
	}

	// Case 2: swap path for a symlink pointing to another file.
	path2 := filepath.Join(dir, "shared2.txt")
	if err := os.WriteFile(path2, []byte("secret-value"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref2, err := store.Store(path2, MediaMeta{Filename: "shared2.txt", Source: "test"}, "scope")
	if err != nil {
		t.Fatalf("Store(path2) failed: %v", err)
	}
	if err := os.Remove(path2); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, path2); err != nil {
		t.Fatal(err)
	}
	if f, _, _, err := store.Open(ref2); !errors.Is(err, ErrMediaChanged) {
		if f != nil {
			_ = f.Close()
		}
		t.Fatalf("Open(symlink swap) error = %v, want ErrMediaChanged", err)
	}
}
