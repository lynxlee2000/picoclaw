package local

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/sipeed/picoclaw/pkg/fileutil"
	"github.com/sipeed/picoclaw/pkg/utils"
)

var (
	errChecksum = errors.New("speech file checksum mismatch")
	errNoSpace  = errors.New("insufficient disk space for speech model")
	errNetwork  = errors.New("speech download failed")
)

// All names below come from the compiled catalog. Client-provided paths and
// on-disk manifests are never used to resolve artifacts.
type storage struct {
	root     string
	files    []artifact
	verified map[string]os.FileInfo
	space    func(string) (int64, error)
	client   func(string, time.Duration) (*http.Client, error)
}

func newStorage(home string, files []artifact) *storage {
	return &storage{
		root:     filepath.Join(home, "speech"),
		files:    files,
		verified: map[string]os.FileInfo{},
		space:    freeSpace,
		client:   utils.CreateHTTPClient,
	}
}

func (s *storage) path(a artifact) string { return filepath.Join(s.root, a.dir(), a.Filename) }
func (s *storage) part(a artifact) string {
	return filepath.Join(s.root, "downloads", a.Filename+".part")
}

// Never follow a link in the speech tree for a write or a native load.
func (s *storage) directories(create bool) error {
	for _, name := range []string{"", "models", "downloads", "runtime"} {
		dir := filepath.Join(s.root, name)
		if create {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return err
			}
		}
		fi, err := os.Lstat(dir)
		if !create && errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !fi.IsDir() {
			return fmt.Errorf("invalid speech directory %q", name)
		}
	}
	return nil
}

func fileInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected regular speech file")
	}
	return info, nil
}

func checksum(ctx context.Context, path string, a artifact) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	h := sha256.New()
	buf := make([]byte, 256<<10)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := f.Read(buf)
		h.Write(buf[:n])
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
	}
	if hex.EncodeToString(h.Sum(nil)) != a.SHA256 {
		return errChecksum
	}
	return nil
}

func (s *storage) valid(ctx context.Context, a artifact) (bool, error) {
	path := s.path(a)
	info, err := fileInfo(path)
	if err != nil {
		return false, err
	}
	if info == nil {
		return false, nil
	}
	if info.Size() != a.Size {
		return false, errChecksum
	}
	if prev := s.verified[path]; prev != nil && os.SameFile(info, prev) && info.ModTime().Equal(prev.ModTime()) {
		return true, nil
	}
	if err := checksum(ctx, path, a); err != nil {
		return false, err
	}
	s.verified[path] = info
	return true, nil
}

type reportFunc func(state string, downloaded, speed int64)

// prepare checks every required file on a cold start. Only the explicit
// download action may enter the network branch, including for repairs.
func (s *storage) prepare(ctx context.Context, o Options, download bool, report reportFunc) error {
	if err := s.directories(download); err != nil {
		return err
	}
	var needed, done int64
	var pending []artifact
	var corrupt bool
	for _, a := range s.files {
		ok, err := s.valid(ctx, a)
		if errors.Is(err, errChecksum) {
			corrupt = true
		} else if err != nil {
			return err
		}
		if ok {
			done += a.Size
			continue
		}
		pending = append(pending, a)
		n, err := s.partialSize(a)
		if err != nil {
			return err
		}
		needed += a.Size - n
		done += n
	}
	if !download || len(pending) == 0 {
		report(Verifying, done, 0)
	}
	if len(pending) == 0 {
		return nil
	}
	if !download {
		if corrupt {
			return errChecksum
		}
		return ErrNotInstalled
	}
	// Reserve space for unpacking the native package and writing metadata.
	if err := s.checkSpace(needed); err != nil {
		return err
	}
	client, err := s.client(o.Proxy, 0)
	if err != nil {
		return errNetwork
	}
	defer client.CloseIdleConnections()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || req.URL.Scheme != "https" || req.URL.User != nil {
			return errNetwork
		}
		return nil
	}
	for _, a := range pending {
		n, sizeErr := s.partialSize(a)
		if sizeErr != nil {
			return sizeErr
		}
		done -= n
		if err = s.fetch(ctx, client, a, o.Mirror, done, report); err != nil {
			return err
		}
		done += a.Size
	}
	// A manifest is an inventory for the owner, never a substitute for SHA-256.
	data, err := json.MarshalIndent(s.files, "", "  ")
	if err != nil {
		return err
	}
	return fileutil.WriteFileAtomic(filepath.Join(s.root, "manifest.json"), data, 0o600)
}

func (s *storage) checkSpace(n int64) error {
	free, err := s.space(s.root)
	if err != nil {
		return err
	}
	if free < n+(96<<20) {
		return errNoSpace
	}
	return nil
}

func (s *storage) partialSize(a artifact) (int64, error) {
	info, err := fileInfo(s.part(a))
	if err != nil || info == nil {
		return 0, err
	}
	if info.Size() > a.Size {
		return 0, nil
	}
	return info.Size(), nil
}

func (s *storage) discardPartials() error {
	if err := s.directories(false); err != nil {
		return err
	}
	for _, a := range s.files {
		path := s.part(a)
		if _, err := fileInfo(path); err != nil {
			return err
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (s *storage) remove() error {
	if err := s.directories(false); err != nil {
		return err
	}
	// Keep the pinned engine package, which can serve other models.
	files := []string{filepath.Join(s.root, "manifest.json")}
	for _, a := range s.files {
		files = append(files, s.part(a))
		if a.Repo != "" {
			files = append(files, s.path(a))
		}
	}
	// Also remove a detector left over from a previous VAD-enabled configuration.
	files = append(files, s.path(silero), s.part(silero))
	for _, path := range files {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		delete(s.verified, path)
	}
	return nil
}
