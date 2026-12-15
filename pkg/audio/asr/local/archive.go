package local

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const BundleDirectory = "speech-runtime-" + engineVersion

// StageRuntime prepares a new release resource directory from a verified
// official archive. It excludes models. The packager signs the libraries with
// the rest of the application and removes this temporary directory afterwards.
func StageRuntime(ctx context.Context, platform, resources string) (string, error) {
	archive, ok := nativeArchive(platform)
	if !ok {
		return "", errors.ErrUnsupported
	}
	tmp, err := os.MkdirTemp("", "picoclaw-package-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	store := newStorage(tmp, []artifact{archive})
	if err = store.prepare(ctx, Options{}, true, func(string, int64, int64) {}); err != nil {
		return "", err
	}
	if err = os.MkdirAll(resources, 0o755); err != nil {
		return "", err
	}
	dir := filepath.Join(resources, BundleDirectory)
	if err = os.Mkdir(dir, 0o755); err != nil {
		return "", err
	}
	if err = unpack(store.path(archive), dir, archive); err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// Authenticate exactly the bytes we unpack, including on a cold offline start.
func verifiedArchive(path string, a artifact) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, a.Size+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != a.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != a.SHA256 {
		return nil, errChecksum
	}
	return data, nil
}

// Only top-level libraries may be staged for the backend loader. Keep the
// upstream runtime contract and license notices alongside them.
func unpack(path, dir string, a artifact) error {
	data, err := verifiedArchive(path, a)
	if err != nil {
		return err
	}
	gz, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	var total int64
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		_, name, ok := strings.Cut(h.Name, "/")
		if !ok || h.Typeflag != tar.TypeReg || !fs.ValidPath(name) || strings.ContainsAny(name, "\\:") {
			continue
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(name, "licenses/") {
			if mkdirErr := os.MkdirAll(filepath.Join(dir, filepath.Dir(name)), 0o755); mkdirErr != nil {
				return mkdirErr
			}
		} else if name != "contract.json" {
			if strings.Contains(name, "/") {
				continue
			}
			switch filepath.Ext(name) {
			case ".so", ".dylib", ".dll":
				mode = 0o755
			default:
				continue
			}
		}
		total += h.Size
		if total > 96<<20 {
			return errors.New("speech runtime exceeds staging limit")
		}
		dst, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY|os.O_EXCL, mode)
		if err != nil {
			return err
		}
		_, err = io.CopyN(dst, tr, h.Size)
		if e := dst.Close(); err == nil {
			err = e
		}
		if err != nil {
			return err
		}
	}
}
