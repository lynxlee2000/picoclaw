package plugins

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func validPNGBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDiscoverIcon(t *testing.T) {
	t.Run("prefers valid png", func(t *testing.T) {
		root, _ := canonicalRoot(t.TempDir())
		writeTestFile(t, root, "assets/icon.png", validPNGBytes(t))
		writeTestFile(t, root, "assets/icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
		if got := DiscoverIcon(root); got != "assets/icon.png" {
			t.Fatalf("DiscoverIcon = %q, want assets/icon.png", got)
		}
	})

	t.Run("ignores non-candidate filenames and nested icons", func(t *testing.T) {
		root, _ := canonicalRoot(t.TempDir())
		data := validPNGBytes(t)
		writeTestFile(t, root, "assets/icons/icon.png", data)
		writeTestFile(t, root, "assets/icon.png.backup", data)
		writeTestFile(t, root, "assets/Icon.png", data)
		writeTestFile(t, root, "assets/icon.PNG", data)
		if got := DiscoverIcon(root); got != "" {
			t.Fatalf("DiscoverIcon = %q, want empty", got)
		}
	})

	t.Run("falls back from corrupt png to safe svg", func(t *testing.T) {
		root, _ := canonicalRoot(t.TempDir())
		writeTestFile(t, root, "assets/icon.png", []byte("not a png"))
		writeTestFile(t, root, "assets/icon.svg", []byte(`<svg viewBox="0 0 16 16"><circle cx="8" cy="8" r="6"/></svg>`))
		if got := DiscoverIcon(root); got != "assets/icon.svg" {
			t.Fatalf("DiscoverIcon = %q, want assets/icon.svg", got)
		}
	})

	t.Run("rejects active svg content", func(t *testing.T) {
		root, _ := canonicalRoot(t.TempDir())
		writeTestFile(t, root, "assets/icon.svg", []byte(`<svg><script>alert(1)</script></svg>`))
		if got := DiscoverIcon(root); got != "" {
			t.Fatalf("DiscoverIcon accepted scripted svg: %q", got)
		}
	})

	t.Run("rejects symlink escaping plugin root", func(t *testing.T) {
		outside := t.TempDir()
		extIcon := filepath.Join(outside, "icon.png")
		if err := os.WriteFile(extIcon, validPNGBytes(t), 0o600); err != nil {
			t.Fatal(err)
		}
		root, _ := canonicalRoot(t.TempDir())
		if err := os.MkdirAll(filepath.Join(root, "assets"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(extIcon, filepath.Join(root, "assets", "icon.png")); err != nil {
			t.Skip("symlinks unavailable:", err)
		}
		if got := DiscoverIcon(root); got != "" {
			t.Fatalf("DiscoverIcon escaped plugin root: %q", got)
		}
	})

	t.Run("validates webp chunk headers", func(t *testing.T) {
		for _, chunk := range []string{"VP8 ", "VP8L", "VP8X"} {
			root, _ := canonicalRoot(t.TempDir())
			webp := append([]byte("RIFF\x18\x00\x00\x00WEBP"), []byte(chunk)...)
			webp = append(webp, 0, 0, 0, 0, 0, 0, 0, 0)
			writeTestFile(t, root, "assets/icon.webp", webp)
			if got := DiscoverIcon(root); got != "assets/icon.webp" {
				t.Fatalf("chunk %q: DiscoverIcon = %q, want assets/icon.webp", chunk, got)
			}
		}
		for _, bad := range [][]byte{
			[]byte("RIFF\x04\x00\x00\x00WEBP"), // truncated, missing chunk header
			[]byte("RIFF\x18\x00\x00\x00WEBPJUNK\x00\x00\x00\x00"),
		} {
			root, _ := canonicalRoot(t.TempDir())
			writeTestFile(t, root, "assets/icon.webp", bad)
			if got := DiscoverIcon(root); got != "" {
				t.Fatalf("DiscoverIcon accepted invalid webp %q: %q", bad, got)
			}
		}
	})

	t.Run("rejects icon larger than 512 KiB", func(t *testing.T) {
		root, _ := canonicalRoot(t.TempDir())
		bigSVG := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><!--` + string(bytes.Repeat([]byte("a"), maxPluginIconBytes)) + `--></svg>`)
		writeTestFile(t, root, "assets/icon.svg", bigSVG)
		if got := DiscoverIcon(root); got != "" {
			t.Fatalf("DiscoverIcon accepted oversized icon (%d bytes): %q", len(bigSVG), got)
		}
	})
}
