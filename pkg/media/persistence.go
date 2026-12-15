package media

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/logger"
)

// Each ref has its own private record. Its mtime is the last access time, so
// resolving a borrowed file never changes the original file's timestamps.
type diskRef struct {
	Path    string    `json:"Path"`
	Scope   string    `json:"Scope"`
	Meta    MediaMeta `json:"Meta"`
	Size    int64     `json:"Size"`
	ModTime time.Time `json:"ModTime"`
}

// OpenFileMediaStore restores a Gateway's media references before serving requests.
func OpenFileMediaStore(dir string, cfg MediaCleanerConfig) (*FileMediaStore, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	s := NewFileMediaStoreWithCleanup(cfg)
	s.dir = dir
	refs := filepath.Join(dir, "refs")
	for _, path := range []string{dir, refs, GeneratedDir(s)} {
		if mkdirErr := os.MkdirAll(path, 0o700); mkdirErr != nil {
			return nil, mkdirErr
		}
		info, statErr := os.Lstat(path)
		if statErr != nil {
			return nil, statErr
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("expected a media directory at %s", path)
		}
	}
	entries, err := os.ReadDir(refs)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !entry.Type().IsRegular() || uuid.Validate(id) != nil {
			continue
		}
		if err := s.restoreRef("media://"+id, entry); err != nil {
			logger.WarnCF("media", "skipping unreadable media reference", map[string]any{"error": err.Error()})
		}
	}
	if cfg.Enabled && cfg.Interval > 0 {
		s.CleanExpired()
	}
	return s, nil
}

// GeneratedDir keeps Gateway outputs out of the system temporary directory.
func GeneratedDir(store MediaStore) string {
	if s, ok := store.(*FileMediaStore); ok && s.dir != "" {
		return filepath.Join(s.dir, "files")
	}
	return TempDir()
}

// CreateGeneratedFile creates a private, uniquely named file for a tool output.
func CreateGeneratedFile(store MediaStore, pattern string) (*os.File, error) {
	dir := GeneratedDir(store)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return os.CreateTemp(dir, pattern)
}

func (s *FileMediaStore) refPath(ref string) string {
	return filepath.Join(s.dir, "refs", strings.TrimPrefix(ref, "media://")+".json")
}

func (s *FileMediaStore) saveRef(ref, path string, meta MediaMeta, scope string, info os.FileInfo) error {
	path, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("media must be a regular file")
	}
	data, err := json.Marshal(diskRef{Path: path, Scope: scope, Meta: meta, Size: info.Size(), ModTime: info.ModTime()})
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(s.refPath(ref), data, 0o600)
}

func (s *FileMediaStore) restoreRef(ref string, entry os.DirEntry) error {
	data, err := os.ReadFile(s.refPath(ref))
	if err != nil {
		return err
	}
	var record diskRef
	if decodeErr := json.Unmarshal(data, &record); decodeErr != nil {
		return decodeErr
	}
	if !filepath.IsAbs(record.Path) || filepath.Clean(record.Path) != record.Path {
		return fmt.Errorf("invalid media path")
	}
	normalizedPolicy, policyErr := normalizeCleanupPolicy(record.Meta.CleanupPolicy)
	if policyErr != nil {
		return policyErr
	}
	record.Meta.CleanupPolicy = normalizedPolicy
	info, err := os.Lstat(record.Path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() != record.Size || !info.ModTime().Equal(record.ModTime) {
		// A path may have been reused while the Gateway was stopped.
		return os.Remove(s.refPath(ref))
	}
	index, err := entry.Info()
	if err != nil {
		return err
	}
	// A persisted record must never authorize deletion of a workspace file.
	if filepath.Dir(record.Path) != GeneratedDir(s) && filepath.Dir(record.Path) != TempDir() {
		record.Meta.CleanupPolicy = CleanupPolicyForgetOnly
	}
	s.register(ref, record.Path, record.Meta, record.Scope, info, index.ModTime())
	return nil
}
