package settings

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/skills"
)

func solidPNG(t *testing.T, c color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for y := 0; y < 32; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestSkillLogosLoadAndRenderFromPackage(t *testing.T) {
	if got := skillIcon(client.Skill{Name: "weather", Source: "workspace"}); got != "folder" {
		t.Fatalf("expected source-based fallback for weather without logo, got %q", got)
	}
	if got := skillIcon(client.Skill{Name: "github", Source: "builtin"}); got != "sparkle" {
		t.Fatalf("expected source-based fallback for github without logo, got %q", got)
	}

	local, cfgPath := startSettingsGateway(t)
	cfg, err := config.LoadConfig(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	ws := cfg.WorkspacePath()

	pngDir := filepath.Join(ws, "skills", "red-logo")
	svgDir := filepath.Join(ws, "skills", "svg-logo", "assets")
	plainDir := filepath.Join(ws, "skills", "weather")
	for _, dir := range []string{pngDir, svgDir, plainDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pngDir, "SKILL.md"), []byte("---\nname: red-logo\ndescription: Skill with PNG logo\n---\n# Red\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pngDir, "logo.png"), solidPNG(t, color.RGBA{R: 230, G: 30, B: 40, A: 255}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(svgDir), "SKILL.md"), []byte("---\nname: svg-logo\ndescription: Skill with SVG logo\n---\n# SVG\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(svgDir, "icon.svg"), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10" fill="#1d4ed8"/></svg>`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(plainDir, "SKILL.md"), []byte("---\nname: weather\ndescription: Weather without logo\n---\n# Weather\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	s := store.NewAppStore(t.Context(), nil, local)
	t.Cleanup(s.Close)
	events := make(chan func(), 128)
	s.Dispatch = func(fn func()) {
		select {
		case events <- fn:
		case <-t.Context().Done():
		}
	}
	if res := <-s.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}

	v, tt := fixtureView(1024, 700, false)
	v.store = s
	v.Open()
	t.Cleanup(v.Close)
	tt.Frame()

	if err := tt.Click(v.t("Skills")); err != nil {
		t.Fatal(err)
	}

	wait := func(cond func() bool) {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for !cond() {
			select {
			case fn := <-events:
				fn()
				tt.Frame()
			case <-timer.C:
				t.Fatalf("timed out waiting for skills and logos; loaded=%v busy=%v logos=%d", v.loaded, v.busy, len(v.skillLogos))
			}
		}
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
	}

	var redSkill, svgSkill, weatherSkill client.Skill
	findSkills := func() bool {
		if !v.loaded || v.busy {
			return false
		}
		redSkill, svgSkill, weatherSkill = client.Skill{}, client.Skill{}, client.Skill{}
		for _, item := range v.data.Skills {
			switch item.Name {
			case "red-logo":
				redSkill = item
			case "svg-logo":
				svgSkill = item
			case "weather":
				weatherSkill = item
			}
		}
		return redSkill.ID != "" && svgSkill.ID != "" && weatherSkill.ID != "" &&
			v.skillLogo(redSkill) != nil && v.skillLogo(svgSkill) != nil
	}
	wait(findSkills)

	if !redSkill.HasLogo || !svgSkill.HasLogo || weatherSkill.HasLogo {
		t.Fatalf("unexpected HasLogo flags: red=%v svg=%v weather=%v", redSkill.HasLogo, svgSkill.HasLogo, weatherSkill.HasLogo)
	}
	if _, ok := v.skillLogo(redSkill).(*ui.Bitmap); !ok {
		t.Fatalf("expected *ui.Bitmap for PNG logo, got %T", v.skillLogo(redSkill))
	}
	if _, ok := v.skillLogo(svgSkill).(*ui.SVG); !ok {
		t.Fatalf("expected *ui.SVG for SVG logo, got %T", v.skillLogo(svgSkill))
	}
	if v.skillLogo(weatherSkill) != nil {
		t.Fatal("expected nil logo for skill without logo file")
	}

	// Verify the PNG logo actually paints red pixels in the rendered frame.
	hasRedPixel := func(img image.Image) bool {
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, a := img.At(x, y).RGBA()
				if a > 0x8000 && r > 0xb000 && g < 0x5000 && bl < 0x5000 {
					return true
				}
			}
		}
		return false
	}
	if !hasRedPixel(tt.Image()) {
		t.Fatal("rendered Skills list did not paint the skill package PNG logo")
	}
	if tt.FramePending() {
		t.Fatal("Skills view did not settle after loading logos")
	}

	// Exercise narrow/mobile layout with logos rendered.
	tt.SetSize(375, 812)
	tt.Frame()
	if !hasRedPixel(tt.Image()) {
		t.Fatal("narrow Skills list did not paint the skill package PNG logo")
	}

	// Open the skill detail dialog and verify the detail header renders the logo cleanly.
	tt.SetSize(1024, 700)
	tt.Frame()
	if err := tt.Click("red-logo"); err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return v.form.open && !v.form.pending && !v.busy })
	if !hasRedPixel(tt.Image()) {
		t.Fatal("skill detail header did not paint the skill package PNG logo")
	}
}

func TestBuiltinWorkspaceSkillLogosRender(t *testing.T) {
	ws := filepath.Join("..", "..", "..", "..", "workspace")
	loader := skills.NewSkillsLoader(ws, "", "")
	managed := loader.ManagedSkills()
	if len(managed) == 0 {
		t.Fatal("expected built-in workspace skills")
	}
	items := make([]client.Skill, 0, len(managed))
	logos := make(map[string]skillLogoEntry, len(managed))
	for _, info := range managed {
		logo, ok := loader.SkillLogo(info)
		if !ok {
			t.Fatalf("built-in skill %q is missing a valid logo", info.Name)
		}
		img := icons.DecodeLogo(logo.Data)
		if img == nil {
			t.Fatalf("built-in skill %q logo (%s) failed to decode", info.Name, logo.ContentType)
		}
		item := client.Skill{
			ID:          loader.InstallationID(info),
			Revision:    info.Name,
			Enabled:     true,
			CanDelete:   true,
			HasLogo:     true,
			Name:        info.Name,
			Source:      info.Source,
			Description: info.Description,
		}
		items = append(items, item)
		logos[skillLogoKey(item)] = skillLogoEntry{image: img}
	}

	for _, dark := range []bool{false, true} {
		v, tt := fixtureView(1024, 1250, dark)
		v.page = Skills
		v.detail = true
		v.loaded = true
		v.data = fixtureData()
		v.data.Skills = items
		v.skillLogos = logos
		tt.Frame()
		name := "builtin-skills-light"
		if dark {
			name = "builtin-skills-dark"
		}
		saveView(t, tt, name)
	}
}
