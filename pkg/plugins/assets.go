package plugins

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

// maxPluginIconBytes bounds the size of a discovered plugin icon file,
// aligned with pkg/skills.MaxSkillLogoBytes (512 KiB).
const maxPluginIconBytes = 512 << 10

// supportedIconExtensions lists recognized plugin icon extensions in preference
// order. Agent Plugins 1.1.0 §4.3.1 mandates PNG support and permits additional
// formats such as WebP and SVG.
var supportedIconExtensions = []string{"png", "webp", "svg"}

// DiscoverIcon locates a usable portable plugin icon directly inside root/assets
// per Agent Plugins 1.1.0 §4.3.1. It returns a slash-separated path relative to
// the plugin root (for example "assets/icon.png"), or "" when no usable icon is
// present. Discovery failures never invalidate the plugin or produce fatal errors.
func DiscoverIcon(root string) string {
	if root == "" || !componentExists(root, "assets") {
		return ""
	}
	assetsDir, err := ResolvePath(root, "assets")
	if err != nil {
		return ""
	}
	info, err := os.Stat(assetsDir)
	if err != nil || !info.IsDir() {
		return ""
	}
	entries, err := os.ReadDir(assetsDir)
	if err != nil {
		return ""
	}
	candidates := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		ext, ok := iconCandidateExtension(name)
		if !ok {
			continue
		}
		candidates[ext] = name
	}
	for _, ext := range supportedIconExtensions {
		name, ok := candidates[ext]
		if !ok {
			continue
		}
		rel := filepath.Join("assets", name)
		data, err := readPackageFile(root, rel, maxPluginIconBytes)
		if err != nil || len(data) == 0 {
			continue
		}
		if !validIconBytes(ext, data) {
			continue
		}
		return "assets/" + name
	}
	return ""
}

// iconCandidateExtension enforces §4.3.1 filename rules: entirely lowercase,
// basename "icon", followed by exactly one recognized image-format extension.
func iconCandidateExtension(name string) (string, bool) {
	if name == "" || name != strings.ToLower(name) {
		return "", false
	}
	if !strings.HasPrefix(name, "icon.") {
		return "", false
	}
	ext := strings.TrimPrefix(name, "icon.")
	if ext == "" || strings.Contains(ext, ".") {
		return "", false
	}
	for _, supported := range supportedIconExtensions {
		if ext == supported {
			return ext, true
		}
	}
	return "", false
}

func validIconBytes(ext string, data []byte) bool {
	switch ext {
	case "png":
		_, err := png.DecodeConfig(bytes.NewReader(data))
		return err == nil
	case "webp":
		if len(data) < 20 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
			return false
		}
		switch string(data[12:16]) {
		case "VP8 ", "VP8L", "VP8X":
			return true
		default:
			return false
		}
	case "svg":
		return fileutil.ValidateStaticSVG(data) == nil
	default:
		return false
	}
}
