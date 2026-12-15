package local

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

func writeArchive(t *testing.T, b []byte) (string, artifact) {
	t.Helper()
	name := filepath.Join(t.TempDir(), "archive")
	if err := os.WriteFile(name, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return name, artifact{Size: int64(len(b)), SHA256: fmt.Sprintf("%x", sha256.Sum256(b))}
}

func TestStageOnlyPinnedRuntimeFiles(t *testing.T) {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	w := tar.NewWriter(gz)
	for _, name := range []string{"bundle/libtranscribe.so", "bundle/anything", "bundle/licenses/ggml/LICENSE", "bundle/sub/libggml.so", "bundle/licenses/../../escape", "bundle/../escape.dll"} {
		if err := w.WriteHeader(&tar.Header{Name: name, Size: 3, Mode: 0o755, Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, "abc"); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	name, a := writeArchive(t, b.Bytes())
	dir := t.TempDir()
	wrong := a
	wrong.SHA256 = "invalid"
	if err := unpack(name, dir, wrong); err != errChecksum {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatal("staging before SHA-256")
	}
	if err := unpack(name, dir, a); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatal(files, err)
	}
	for _, path := range []string{"libtranscribe.so", "licenses/ggml/LICENSE"} {
		if data, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(data) != "abc" {
			t.Fatal(path, err)
		}
	}
}

func TestPrivateCRTRejectsUnlistedFiles(t *testing.T) {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, name := range []string{"vcruntime140.dll", "vcruntime140_1.dll", "msvcp140.dll", "debug.dll", "plugin.exe"} {
		dst, err := w.Create(crtBase + name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(dst, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	path, a := writeArchive(t, b.Bytes())
	dir := t.TempDir()
	if err := stageCRT(path, dir, a); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 3 {
		t.Fatal(files, err)
	}
	if err := os.WriteFile(filepath.Join(dir, "msvcp140.dll"), []byte("tampered.dll"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := stageCRT(path, dir, a); err != nil {
		t.Fatal(err)
	}
	for _, dll := range crtFiles {
		data, err := os.ReadFile(filepath.Join(dir, dll))
		if err != nil || string(data) != dll {
			t.Fatal(dll, err)
		}
	}
}

// CI/release check against copies of the upstream packages, with no loading
// of foreign-architecture code and no download in the regular test suite.
func TestOfficialRuntimeArchives(t *testing.T) {
	dir := os.Getenv("PICOCLAW_ASR_RELEASES")
	if dir == "" {
		t.Skip("set PICOCLAW_ASR_RELEASES to the verified release download directory")
	}
	for platform, library := range map[string]string{"darwin/arm64": "libtranscribe.dylib", "darwin/amd64": "libtranscribe.dylib", "windows/amd64": "transcribe.dll", "linux/arm64": "libtranscribe.so", "linux/amd64": "libtranscribe.so"} {
		t.Run(platform, func(t *testing.T) {
			a, ok := nativeArchive(platform)
			if !ok {
				t.Fatal(platform)
			}
			out := t.TempDir()
			if err := unpack(filepath.Join(dir, a.Filename), out, a); err != nil {
				t.Fatal(err)
			}
			for _, file := range []string{library, "licenses/LICENSE", "licenses/ggml/LICENSE", "licenses/src/third_party/miniz/LICENSE", "licenses/src/third_party/silero_vad/LICENSE", "contract.json"} {
				if info, err := os.Stat(filepath.Join(out, file)); err != nil || info.Size() == 0 {
					t.Fatal(file, err)
				}
			}
			if platform == "windows/amd64" {
				if err := stageCRT(filepath.Join(dir, windowsCRT.Filename), out, windowsCRT); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
