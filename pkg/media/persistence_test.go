package media

import (
	"os"
	"testing"
	"time"
)

func TestPersistentMediaRetention(t *testing.T) {
	dir := t.TempDir()
	const day = 24 * time.Hour
	open := func() *FileMediaStore {
		s, err := OpenFileMediaStore(dir, MediaCleanerConfig{Enabled: true, MaxAge: 30 * day, Interval: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	image := createTempFile(t, GeneratedDir(s), "image.png")
	document := createTempFile(t, t.TempDir(), "report.txt")
	store := func(path string, policy CleanupPolicy) string {
		ref, err := s.Store(path, MediaMeta{CleanupPolicy: policy}, "scope")
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	ref := store(image, CleanupPolicyDeleteOnCleanup)
	oldRef := store(image, CleanupPolicyDeleteOnCleanup)
	borrowed := store(document, CleanupPolicyForgetOnly)
	now := time.Now().Truncate(time.Second)
	for _, id := range []string{ref, oldRef, borrowed} {
		old := now.Add(-31 * day)
		if err := os.Chtimes(s.refPath(id), old, old); err != nil {
			t.Fatal(err)
		}
	}
	s.nowFunc = func() time.Time { return now.Add(-29 * day) }
	if _, err := s.Resolve(ref); err != nil {
		t.Fatal(err)
	}
	s = open()
	if _, err := s.Resolve(oldRef); err == nil {
		t.Fatal("expired reference survived restart")
	}
	if _, err := s.Resolve(borrowed); err == nil {
		t.Fatal("expired borrowed reference survived restart")
	}
	if _, err := os.Stat(document); err != nil {
		t.Fatalf("borrowed document removed: %v", err)
	}
	if _, err := os.Stat(image); err != nil {
		t.Fatalf("shared image removed before last reference expired: %v", err)
	}
	s.nowFunc = func() time.Time { return now.Add(2 * day) }
	if n := s.CleanExpired(); n != 1 {
		t.Fatalf("expired %d references, want 1", n)
	}
	for _, path := range []string{image, s.refPath(ref), s.refPath(oldRef), s.refPath(borrowed)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("expected cleanup of %s, got %v", path, err)
		}
	}
}

func TestPersistentMediaReleaseAndReplacement(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFileMediaStore(dir, MediaCleanerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	image := createTempFile(t, GeneratedDir(s), "picture.png")
	ref, err := s.Store(image, MediaMeta{}, "old")
	if err != nil {
		t.Fatal(err)
	}
	if writeErr := os.WriteFile(image, []byte("new"), 0o600); writeErr != nil {
		t.Fatal(writeErr)
	}
	other := createTempFile(t, GeneratedDir(s), "second.png")
	otherRef, err := s.Store(other, MediaMeta{}, "other")
	if err != nil {
		t.Fatal(err)
	}
	s, err = OpenFileMediaStore(dir, MediaCleanerConfig{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve(ref); err == nil {
		t.Error("an old link served a replacement file")
	}
	if err := s.ReleaseAll("other"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(s.refPath(otherRef)); !os.IsNotExist(err) {
		t.Fatalf("released reference not removed: %v", err)
	}
	if data, err := os.ReadFile(image); err != nil || string(data) != "new" {
		t.Errorf("replacement changed: %q, %v", data, err)
	}
}
