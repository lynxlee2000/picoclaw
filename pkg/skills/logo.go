package skills

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

// MaxSkillLogoBytes bounds the size of a skill package logo file served to clients.
const MaxSkillLogoBytes = 512 << 10

// SkillLogo holds the validated bytes and MIME type of a skill package logo.
type SkillLogo struct {
	Data        []byte
	ContentType string
}

var (
	skillLogoStems      = []string{"logo", "icon"}
	skillLogoExtensions = []string{".svg", ".png", ".webp", ".jpg", ".jpeg", ".gif"}
	skillLogoDirs       = []string{".", "assets"}
)

// SkillLogo locates and reads a logo image bundled inside the skill's directory.
// It checks explicit frontmatter paths (logo/icon) first, then conventional logo
// files in the skill root and assets/ directory. Plugin skills have no host path
// and return false.
func (sl *SkillsLoader) SkillLogo(info SkillInfo) (SkillLogo, bool) {
	if info.IsPluginSkill() || info.Path == "" {
		return SkillLogo{}, false
	}
	skillDir := filepath.Dir(info.Path)
	root, err := os.OpenRoot(skillDir)
	if err != nil {
		return SkillLogo{}, false
	}
	defer root.Close()

	if raw, ok := sl.RawContent(info); ok {
		frontmatter, _ := splitFrontmatter(raw)
		if rel := extractLogoPath(frontmatter); rel != "" {
			if logo, ok := readSkillLogoFile(root, rel); ok {
				return logo, true
			}
		}
	}

	for _, dir := range skillLogoDirs {
		if logo, ok := findSkillLogoInDir(root, dir); ok {
			return logo, true
		}
	}
	return SkillLogo{}, false
}

func findSkillLogoInDir(root *os.Root, dir string) (SkillLogo, bool) {
	f, err := root.Open(dir)
	if err != nil {
		return SkillLogo{}, false
	}
	entries, err := f.ReadDir(-1)
	_ = f.Close()
	if err != nil || len(entries) == 0 {
		return SkillLogo{}, false
	}

	byLower := make(map[string]string, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if _, exists := byLower[lower]; !exists {
			byLower[lower] = entry.Name()
		}
	}

	for _, stem := range skillLogoStems {
		for _, ext := range skillLogoExtensions {
			actual, ok := byLower[stem+ext]
			if !ok {
				continue
			}
			rel := actual
			if dir != "." {
				rel = path.Join(dir, actual)
			}
			if logo, ok := readSkillLogoFile(root, rel); ok {
				return logo, true
			}
		}
	}
	return SkillLogo{}, false
}

func readSkillLogoFile(root *os.Root, relPath string) (SkillLogo, bool) {
	clean, ext, ok := cleanSkillLogoRelPath(relPath)
	if !ok {
		return SkillLogo{}, false
	}
	f, err := root.Open(filepath.FromSlash(clean))
	if err != nil {
		return SkillLogo{}, false
	}
	defer f.Close()

	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() <= 0 || st.Size() > MaxSkillLogoBytes {
		return SkillLogo{}, false
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxSkillLogoBytes+1))
	if err != nil || len(data) == 0 || len(data) > MaxSkillLogoBytes {
		return SkillLogo{}, false
	}

	contentType, ok := validateSkillLogoContent(ext, data)
	if !ok {
		return SkillLogo{}, false
	}
	return SkillLogo{Data: data, ContentType: contentType}, true
}

func cleanSkillLogoRelPath(raw string) (clean string, ext string, ok bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", false
	}
	lower := strings.ToLower(s)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "data:") {
		return "", "", false
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "\\") || strings.Contains(s, "\x00") {
		return "", "", false
	}
	s = strings.ReplaceAll(s, "\\", "/")
	clean = path.Clean(s)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", "", false
	}
	ext = strings.ToLower(path.Ext(clean))
	if !isSupportedSkillLogoExt(ext) {
		return "", "", false
	}
	return clean, ext, true
}

func isSupportedSkillLogoExt(ext string) bool {
	for _, allowed := range skillLogoExtensions {
		if ext == allowed {
			return true
		}
	}
	return false
}

func validateSkillLogoContent(ext string, data []byte) (string, bool) {
	if ext == ".svg" {
		if err := fileutil.ValidateStaticSVG(data); err != nil {
			return "", false
		}
		return "image/svg+xml", true
	}
	detected := http.DetectContentType(data)
	switch detected {
	case "image/png", "image/jpeg", "image/webp", "image/gif":
		return detected, true
	default:
		return "", false
	}
}

func extractLogoPath(frontmatter string) string {
	if strings.TrimSpace(frontmatter) == "" {
		return ""
	}
	var fields map[string]any
	if err := json.Unmarshal([]byte(frontmatter), &fields); err != nil {
		if err := yaml.Unmarshal([]byte(frontmatter), &fields); err != nil {
			return ""
		}
	}
	if fields == nil {
		return ""
	}
	for _, key := range []string{"logo", "icon"} {
		if s, ok := fields[key].(string); ok {
			if clean, _, valid := cleanSkillLogoRelPath(s); valid {
				return clean
			}
		}
	}
	meta, ok := fields["metadata"].(map[string]any)
	if !ok {
		return ""
	}
	for _, key := range []string{"logo", "icon"} {
		if s, ok := meta[key].(string); ok {
			if clean, _, valid := cleanSkillLogoRelPath(s); valid {
				return clean
			}
		}
	}
	for _, ns := range []string{"picoclaw", "nanobot", "openclaw"} {
		nested, ok := meta[ns].(map[string]any)
		if !ok {
			continue
		}
		for _, key := range []string{"logo", "icon"} {
			if s, ok := nested[key].(string); ok {
				if clean, _, valid := cleanSkillLogoRelPath(s); valid {
					return clean
				}
			}
		}
	}
	return ""
}
