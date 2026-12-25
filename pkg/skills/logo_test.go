package skills

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func testPNGBytes(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	c := color.RGBA{R: r, G: g, B: b, A: 255}
	for y := 0; y < 8; y++ {
		for x := 0; x < 8; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSkillLogoDiscoveryAndPriority(t *testing.T) {
	pngData := testPNGBytes(t, 20, 120, 220)
	svgData := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`)

	t.Run("conventional root logo and assets fallback", func(t *testing.T) {
		ws := t.TempDir()
		dir := filepath.Join(ws, "skills", "demo")
		if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
			t.Fatal(err)
		}
		skillFile := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(skillFile, []byte("---\nname: demo\ndescription: Demo skill\n---\nBody.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		loader := NewSkillsLoader(ws, "", "")
		info := SkillInfo{Name: "demo", Path: skillFile, Source: "workspace"}

		if _, ok := loader.SkillLogo(info); ok {
			t.Fatal("expected no logo when no image exists")
		}

		if err := os.WriteFile(filepath.Join(dir, "assets", "Icon.PNG"), pngData, 0o600); err != nil {
			t.Fatal(err)
		}
		logo, ok := loader.SkillLogo(info)
		if !ok || logo.ContentType != "image/png" || !bytes.Equal(logo.Data, pngData) {
			t.Fatalf("expected assets/Icon.PNG, got ok=%v ct=%q len=%d", ok, logo.ContentType, len(logo.Data))
		}

		// Root logo.svg takes precedence over assets/Icon.PNG
		if err := os.WriteFile(filepath.Join(dir, "logo.svg"), svgData, 0o600); err != nil {
			t.Fatal(err)
		}
		logo, ok = loader.SkillLogo(info)
		if !ok || logo.ContentType != "image/svg+xml" || !bytes.Equal(logo.Data, svgData) {
			t.Fatalf("expected root logo.svg, got ok=%v ct=%q", ok, logo.ContentType)
		}
	})

	t.Run("frontmatter explicit logo overrides conventional files", func(t *testing.T) {
		ws := t.TempDir()
		dir := filepath.Join(ws, "skills", "custom")
		if err := os.MkdirAll(filepath.Join(dir, "brand"), 0o700); err != nil {
			t.Fatal(err)
		}
		skillFile := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(skillFile, []byte("---\nname: custom\ndescription: Custom\nlogo: brand/mark.png\n---\nBody.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "logo.svg"), svgData, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "brand", "mark.png"), pngData, 0o600); err != nil {
			t.Fatal(err)
		}
		loader := NewSkillsLoader(ws, "", "")
		logo, ok := loader.SkillLogo(SkillInfo{Name: "custom", Path: skillFile, Source: "workspace"})
		if !ok || logo.ContentType != "image/png" || !bytes.Equal(logo.Data, pngData) {
			t.Fatalf("expected frontmatter logo, got ok=%v ct=%q", ok, logo.ContentType)
		}
	})

	t.Run("metadata nested logo supported and emoji ignored", func(t *testing.T) {
		ws := t.TempDir()
		dir := filepath.Join(ws, "skills", "meta")
		if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o700); err != nil {
			t.Fatal(err)
		}
		skillFile := filepath.Join(dir, "SKILL.md")
		if err := os.WriteFile(skillFile, []byte("---\nname: meta\ndescription: Meta\nicon: \"🐙\"\nmetadata:\n  picoclaw:\n    logo: assets/badge.svg\n---\nBody.\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "assets", "badge.svg"), svgData, 0o600); err != nil {
			t.Fatal(err)
		}
		loader := NewSkillsLoader(ws, "", "")
		logo, ok := loader.SkillLogo(SkillInfo{Name: "meta", Path: skillFile, Source: "workspace"})
		if !ok || logo.ContentType != "image/svg+xml" {
			t.Fatalf("expected metadata.picoclaw.logo, got ok=%v ct=%q", ok, logo.ContentType)
		}
	})
}

func TestSkillLogoSecurityAndValidation(t *testing.T) {
	pngData := testPNGBytes(t, 255, 0, 0)
	ws := t.TempDir()
	outside := filepath.Join(ws, "outside.png")
	if err := os.WriteFile(outside, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(ws, "skills", "sec")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	skillFile := filepath.Join(dir, "SKILL.md")
	loader := NewSkillsLoader(ws, "", "")
	info := SkillInfo{Name: "sec", Path: skillFile, Source: "workspace"}

	// Path traversal in frontmatter must be rejected.
	if err := os.WriteFile(skillFile, []byte("---\nname: sec\ndescription: Sec\nlogo: ../../outside.png\n---\nBody.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.SkillLogo(info); ok {
		t.Fatal("path traversal logo must be rejected")
	}

	// Symlink escaping skill directory must be rejected.
	if err := os.Symlink(outside, filepath.Join(dir, "logo.png")); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.SkillLogo(info); ok {
		t.Fatal("symlink escaping skill directory must be rejected")
	}
	_ = os.Remove(filepath.Join(dir, "logo.png"))

	// Spoofed content with .png extension must be rejected.
	if err := os.WriteFile(filepath.Join(dir, "logo.png"), []byte("not a png image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.SkillLogo(info); ok {
		t.Fatal("spoofed png must be rejected")
	}

	// Oversized SVG must be rejected.
	_ = os.Remove(filepath.Join(dir, "logo.png"))
	bigSVG := append([]byte("<svg>"), bytes.Repeat([]byte(" "), MaxSkillLogoBytes)...)
	bigSVG = append(bigSVG, []byte("</svg>")...)
	if err := os.WriteFile(filepath.Join(dir, "logo.svg"), bigSVG, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := loader.SkillLogo(info); ok {
		t.Fatal("oversized logo must be rejected")
	}

	// Plugin skill returns false.
	if _, ok := loader.SkillLogo(SkillInfo{Name: "p:s", Path: "skills/s/SKILL.md", Source: "plugin:p", PluginID: "p"}); ok {
		t.Fatal("plugin skill should not read host filesystem")
	}
}
