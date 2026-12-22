package store

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"

	"time"
)

type ThumbnailCache struct {
	mu    sync.Mutex
	dir   string
	limit int64
}

func NewThumbnailCache(root string) *ThumbnailCache {
	c := &ThumbnailCache{dir: filepath.Join(root, "a2ui", "thumbnails"), limit: 50 << 20}
	if os.MkdirAll(c.dir, 0700) == nil {
		c.trim()
	}
	return c
}
func (c *ThumbnailCache) path(id string, r uint64, dark bool) string {
	return filepath.Join(c.dir, fmt.Sprintf("%x@%d-%t.png", sha256.Sum256([]byte(id)), r, dark))
}
func (c *ThumbnailCache) Read(id string, r uint64, dark bool) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.path(id, r, dark)
	b, err := os.ReadFile(path)
	if err == nil {
		now := time.Now()
		_ = os.Chtimes(path, now, now)
	}
	return b
}
func (c *ThumbnailCache) Put(id string, r uint64, dark bool, b []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(b) == 0 || int64(len(b)) > c.limit {
		return fmt.Errorf("invalid thumbnail size")
	}
	if err := os.WriteFile(c.path(id, r, dark), b, 0600); err != nil {
		return err
	}

	c.trim()
	return nil
}
func (c *ThumbnailCache) trim() {
	entries, _ := os.ReadDir(c.dir)
	var files []os.FileInfo
	var size int64
	for _, e := range entries {
		if f, err := e.Info(); err == nil && f.Mode().IsRegular() && filepath.Ext(f.Name()) == ".png" {
			files = append(files, f)
			size += f.Size()
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].ModTime().Before(files[j].ModTime()) })
	for _, f := range files {
		if size <= c.limit {
			break
		}
		if os.Remove(filepath.Join(c.dir, f.Name())) == nil {

			size -= f.Size()
		}
	}
}
