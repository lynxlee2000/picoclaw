package plugins

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

const maxPackageFile = 2 << 20

func canonicalRoot(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	root, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(root)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", root)
	}
	return root, nil
}

// ResolvePath validates the filesystem-resolved target, including symlinks.
func ResolvePath(root, path string) (string, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("path escapes plugin boundary: %s", path)
	}
	return resolved, nil
}

// checkStaticPathBoundary verifies that relPath stays inside root lexically
// and via symlinks without requiring an unbuilt leaf path to exist. When the
// target exists on disk, ResolvePath validates it directly; otherwise the
// nearest existing ancestor is validated so symlinked parent directories that
// escape root are still caught during static validation.
func checkStaticPathBoundary(root, relPath string) (resolved string, exists bool, err error) {
	normalized := strings.ReplaceAll(relPath, "\\", "/")
	cleaned := path.Clean(normalized)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.HasPrefix(cleaned, "/") {
		return "", false, fmt.Errorf("path escapes plugin boundary: %s", relPath)
	}
	full := filepath.Join(root, filepath.FromSlash(cleaned))
	if _, statErr := os.Lstat(full); statErr == nil {
		resolved, err := ResolvePath(root, full)
		if err != nil {
			return "", true, err
		}
		return resolved, true, nil
	} else if !os.IsNotExist(statErr) {
		return "", false, statErr
	}
	cur := filepath.Dir(full)
	for {
		if _, statErr := os.Lstat(cur); statErr == nil {
			if _, err := ResolvePath(root, cur); err != nil {
				return "", false, err
			}
			return "", false, nil
		} else if !os.IsNotExist(statErr) {
			return "", false, statErr
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false, fmt.Errorf("path escapes plugin boundary: %s", relPath)
		}
		cur = parent
	}
}

// ReadPackageFile uses a traversal-resistant root handle for the actual open,
// so swapping a symlink after validation cannot redirect the read outside root.
func ReadPackageFile(root, path string) ([]byte, error) {
	return readPackageFile(root, path, maxPackageFile)
}

func readPackageFile(root, path string, maxBytes int64) ([]byte, error) {
	resolved, err := ResolvePath(root, path)
	if err != nil {
		return nil, err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(root)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	pathInfo, err := dir.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if !pathInfo.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	file, err := dir.Open(rel)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("not a regular file: %s", path)
	}
	if info.Size() > maxBytes {
		return nil, fmt.Errorf("package file exceeds %d bytes", maxBytes)
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("package file exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func componentExists(root, name string) bool {
	_, err := os.Lstat(filepath.Join(root, name))
	return !os.IsNotExist(err)
}
