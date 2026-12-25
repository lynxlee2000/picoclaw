package composer_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/pkg/skills"
)

func editor(scope string) *composer.Composer {
	c := composer.New(scope)
	c.Register('@', &composer.Provider{Kind: "file", Title: "File", Items: []composer.Item{
		{ID: "app/README.md", Label: "README.md", Detail: "app", Caption: "app/README.md"},
		{ID: "docs/README.md", Label: "README.md", Detail: "docs", Caption: "docs/README.md"},
		{ID: "memory/周报.md", Label: "周报.md", Detail: "memory"},
	}})
	c.Register('$', &composer.Provider{Kind: "skill", Title: "Skill", Items: []composer.Item{
		{ID: "summarize", Label: "总结"},
		{ID: "review", Label: "代码审查"},
	}})
	c.Register('/', &composer.Provider{Kind: "command", Title: "Command", StartOnly: true, Items: []composer.Item{
		{ID: "help", Label: "help"},
	}})
	return c
}

func tester(t *testing.T, c *composer.Composer, compact bool) (*ui.Tester, *int) {
	t.Helper()
	n := 0
	width := 640
	if compact {
		width = 360
	}
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Fill().Padding(12).Children(func() {
			ui.Spacer(ctx)
			if c.View(ctx, composer.Options{Label: "Message", SubmitLabel: "Send", EmptyText: "No matches", Compact: compact, EnterSends: true, CanSubmit: true}) {
				n++
			}
		})
	}, width, 540)
	if compact {
		tt.UsePointer(ui.PointerTouch, 1)
	}
	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	return tt, &n
}

func TestSelectAndSubmit(t *testing.T) {
	c := editor("one")
	tt, sent := tester(t, c, false)
	tt.Type("请用 $su")
	if !tt.HasText("总结") {
		t.Fatalf("skill missing: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyTab)
	tt.Type(" 对照 @read")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Type(" 和 @app")
	tt.Key(0, ui.KeyEnter)
	tt.Type("。")
	if *sent != 0 {
		t.Fatal("picking submitted a message")
	}
	want := composer.Draft{
		{Text: "请用 "}, {Ref: &composer.Reference{Scope: "one", Kind: "skill", ID: "summarize", Label: "总结", Trigger: "$"}},
		{Text: " 对照 "}, {Ref: &composer.Reference{Scope: "one", Kind: "file", ID: "docs/README.md", Label: "docs/README.md", Trigger: "@"}},
		{Text: " 和 "}, {Ref: &composer.Reference{Scope: "one", Kind: "file", ID: "app/README.md", Label: "app/README.md", Trigger: "@"}},
		{Text: "。"},
	}
	if !reflect.DeepEqual(c.Draft(), want) {
		b, _ := json.Marshal(c.Draft())
		t.Fatalf("unexpected parts: %s", b)
	}
	tt.Key(ui.Shift, ui.KeyEnter)
	if *sent != 0 || !strings.HasSuffix(c.Draft().String(), "。\n") {
		t.Fatalf("shift-enter: %d %q", *sent, c.Draft())
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if *sent != 1 {
		t.Fatalf("submissions=%d", *sent)
	}
}

func TestTouchPickAndAtomicUndo(t *testing.T) {
	c := editor("one")
	tt, sent := tester(t, c, true)
	tt.SetDark(true)
	tt.Type("Review")
	for _, label := range []string{"$ Skill", "@ File", "/ Command", "@", "/", "$"} {
		if _, ok := tt.Find(label); ok {
			t.Fatalf("unexpected shortcut button %q", label)
		}
	}
	tt.Type(" @")
	if err := tt.Click("周报.md"); err != nil {
		t.Fatal(err)
	}
	if parts := c.Draft(); len(parts) != 2 || parts[1].Ref == nil || parts[1].Ref.ID != "memory/周报.md" {
		t.Fatalf("touch: %q", parts)
	}
	tt.Key(0, ui.KeyBackspace)
	if text := c.Draft().String(); text != "Review " {
		t.Fatalf("delete: %q", text)
	}
	tt.Command("undo")
	if parts := c.Draft(); len(parts) != 2 || parts[1].Ref == nil || parts[1].Ref.ID != "memory/周报.md" {
		t.Fatalf("undo: %q", parts)
	}
	if err := tt.Click("Send"); err != nil || *sent != 1 {
		t.Fatalf("send: %v (%d)", err, *sent)
	}
	c.Restore(nil)
	tt.Frame()
	tt.Command("undo")
	if len(c.Draft()) != 0 {
		t.Fatal("undo resurrected a sent draft")
	}
}

func TestAnotherProviderAndStableSelection(t *testing.T) {
	c := editor("one")
	issues := &composer.Provider{Kind: "issue", Title: "Issue", Status: "Loading"}
	c.Register('#', issues)
	tt, sent := tester(t, c, false)
	tt.Type("跟进 #")
	if !tt.HasText("Loading") {
		t.Fatalf("missing status: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if *sent != 0 {
		t.Fatal("submitted incomplete reference")
	}
	for i := range 100 {
		issues.Items = append(issues.Items, composer.Item{ID: fmt.Sprintf("org/project/%d", i), Label: fmt.Sprint(i)})
	}
	issues.Status = ""
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	if tt.HasText("0") {
		t.Fatal("escape did not close the picker")
	}
	tt.Type("4")
	tt.Key(0, ui.KeyUp)
	last := issues.Items[94]
	issues.Items = append([]composer.Item{last}, issues.Items[:94]...)
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	d := c.Draft()
	if len(d) != 2 || d[1].Ref == nil || d[1].Ref.Kind != "issue" || d[1].Ref.ID != "org/project/94" {
		t.Fatalf("selection lost after refresh: %q", d)
	}
}

func TestLiteralTextAndIME(t *testing.T) {
	for _, s := range []string{"lee@app", "https://example.org/@app", "abc /he", "\x60code @app", "\\@app"} {
		t.Run(s, func(t *testing.T) {
			c := editor("one")
			tt, _ := tester(t, c, false)
			tt.Type(s)
			if tt.HasText("README.md") || tt.HasText("help") || tt.HasText("No matches") {
				t.Fatalf("unexpected trigger %q", tt.Texts())
			}
			if d := c.Draft(); len(d) != 1 || d[0].Text != s {
				t.Fatalf("literal: %q", d)
			}
		})
	}
	c := editor("one")
	tt, n := tester(t, c, false)
	tt.Type("请 $")
	tt.Compose("zong", 4)
	tt.Key(0, ui.KeyEnter)
	if d := c.Draft(); *n > 0 || len(d) != 1 || d[0].Ref != nil {
		t.Fatalf("IME confirmed picker or submission: %q (%d)", d, *n)
	}
	tt.Compose("", 0)
	c.Restore(composer.Draft{{Text: "改 ，保留后文"}})
	tt.Frame()
	for range 5 {
		tt.Key(0, ui.KeyLeft)
	}
	tt.Type("@周")
	tt.Key(0, ui.KeyEnter)
	if d := c.Draft(); len(d) != 3 || d[0].Text != "改 " || d[1].Ref == nil || d[1].Ref.ID != "memory/周报.md" || d[2].Text != "，保留后文" {
		t.Fatalf("caret: %q", d)
	}
}

func TestRestoreAndClipboard(t *testing.T) {
	c := editor("one")
	tt, _ := tester(t, c, false)
	tt.Type("概括 @docs")
	tt.Key(0, ui.KeyEnter)
	tt.Command("selectAll")
	tt.Key(ui.Cmd, ui.KeyC)
	if got := tt.Clipboard(); got != "概括 @docs/README.md" {
		t.Fatalf("keyboard copy dropped a reference: %q", got)
	}
	tt.Command("copy")
	if got := tt.Clipboard(); got != "概括 @docs/README.md" {
		t.Fatalf("plain text dropped a reference: %q", got)
	}
	tt.Key(ui.Cmd, ui.KeyX)
	if len(c.Draft()) != 0 || tt.Clipboard() != "概括 @docs/README.md" {
		t.Fatalf("cut: draft=%q clipboard=%q", c.Draft(), tt.Clipboard())
	}
	tt.Command("undo")
	tt.Command("selectAll")
	data, err := json.Marshal(c.Draft())
	if err != nil {
		t.Fatal(err)
	}
	var saved composer.Draft
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	fresh := composer.New("one")
	fresh.Register('%', &composer.Provider{Kind: "file", Title: "File", Items: []composer.Item{{ID: "docs/README.md", Label: "文档说明"}}})
	fresh.Restore(saved)
	if d := fresh.Draft(); len(d) != 2 || d[1].Ref == nil || d[1].Ref.Trigger != "%" || d[1].Ref.Label != "文档说明" {
		t.Fatalf("restored: %q", d)
	}
	for _, other := range []*composer.Composer{editor("two"), composer.New("one")} {
		other.Restore(saved)
		if d := other.Draft(); len(d) != 1 || d[0].Text != tt.Clipboard() {
			t.Fatalf("rebound unavailable or foreign reference: %q", d)
		}
	}
	tt.Command("paste")
	if d := c.Draft(); len(d) != 1 || d[0].Text != tt.Clipboard() {
		t.Fatalf("paste inferred binding: %q", d)
	}
}

func TestDictationRetainsReferencesAndUndo(t *testing.T) {
	c := editor("voice")
	tt, sent := tester(t, c, false)
	tt.Type("说明 @")
	if err := tt.Click("周报.md"); err != nil {
		t.Fatal(err)
	}
	tt.Type("前后")
	tt.Key(0, ui.KeyLeft)
	original := c.Draft()
	c.InsertDictation("第一段")
	tt.Frame()
	first := c.Draft()
	c.InsertDictation("第二段")
	tt.Frame()
	if !strings.HasSuffix(c.Draft().String(), "前第一段第二段后") || *sent != 0 {
		t.Fatal(c.Draft().String())
	}
	tt.Command("undo")
	if !reflect.DeepEqual(first, c.Draft()) {
		t.Fatalf("undo second dictation = %+v, want %+v", c.Draft(), first)
	}
	tt.Command("undo")
	if !reflect.DeepEqual(original, c.Draft()) {
		t.Fatal("reference or typed content changed", c.Draft())
	}
}

func TestHistoryRespectsEditorNavigation(t *testing.T) {
	c := editor("one")
	tt := ui.NewTester(func(ctx *ui.Context) {
		c.View(ctx, composer.Options{
			Label: "Message", AutoFocus: true,
			History: func() []composer.Draft {
				return []composer.Draft{{{Text: "/help"}}, {{Text: "older"}}}
			},
		})
	}, 360, 540)
	long := strings.Repeat("自动换行", 20)
	tt.Type(long)
	tt.Key(0, ui.KeyUp)
	if got := c.Draft().String(); got != long {
		t.Fatal("history interrupted soft-wrapped navigation")
	}
	c.Restore(nil)
	tt.Type("draft")
	tt.Key(ui.Shift, ui.KeyLeft)
	tt.Key(0, ui.KeyUp)
	if got := c.Draft().String(); got != "draft" {
		t.Fatal("history replaced a selection")
	}
	c.Restore(nil)
	tt.Frame()
	for _, want := range []string{"/help", "older"} {
		tt.Key(0, ui.KeyUp)
		if got := c.Draft().String(); got != want {
			t.Fatalf("recalled %q, want %q", got, want)
		}
	}
}

func TestInlineComposerTouchAndKeyboard(t *testing.T) {
	c := editor("phone")
	sent := false
	tt := ui.NewTester(func(ctx *ui.Context) {
		if c.View(ctx, composer.Options{
			Inline: true, Compact: true, CanSubmit: true, Label: "Message", SubmitLabel: "Send",
			LeadingAction: func(size float32) { ui.ButtonBase(ctx).Label("Attach").Size(size, size) },
			TrailingMeta:  func(size float32) { ui.ButtonBase(ctx).Label("Mic").Size(size, size) },
		}) {
			sent = true
		}
	}, 320, 240)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()
	if _, ok := tt.Find("Send"); ok {
		t.Fatal("empty draft shows send")
	}
	closed, _ := tt.Find("Message")
	rest, _ := tt.Find("Attach")
	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(120 * time.Millisecond)
	middle, _ := tt.Find("Message")
	moving, _ := tt.Find("Attach")
	tt.Advance(time.Second)
	open, _ := tt.Find("Attach")
	before, _ := tt.Find("Message")
	if !(rest.Y < moving.Y && moving.Y < open.Y && closed.W < middle.W && middle.W < before.W) {
		t.Fatalf("field %v -> %v -> %v, actions %v -> %v -> %v", closed, middle, before, rest, moving, open)
	}
	tt.Type("你好")
	single, ok := tt.Find("Message")
	if !ok || single.Y != before.Y || single.H != before.H {
		t.Fatalf("editor moved on first input: %+v -> %+v", before, single)
	}
	tt.Key(0, ui.KeyEnter)
	tt.Type("第二行")
	tt.Advance(time.Second)
	multi, _ := tt.Find("Message")
	if multi.H <= single.H || !tt.Focused("Message") {
		t.Fatalf("editor did not grow or lost focus: %+v -> %+v", single, multi)
	}
	for _, label := range []string{"Attach", "Mic", "Send"} {
		button, ok := tt.Find(label)
		if !ok || button.Y < multi.Y+multi.H || button.X < 0 || button.X+button.W > 320 {
			t.Fatalf("%s outside second row: %v editor=%v", label, button, multi)
		}
	}
	if sent || c.Draft().String() != "你好\n第二行" {
		t.Fatalf("draft=%q sent=%v", c.Draft().String(), sent)
	}
	if err := tt.Click("Send"); err != nil || !sent {
		t.Fatalf("send=%v error=%v", sent, err)
	}
	c.Restore(nil)
	tt.Frame()
	tt.Advance(time.Second)
	empty, _ := tt.Find("Message")
	if empty.H != single.H {
		t.Fatalf("editor did not shrink after send: %v -> %v", multi, empty)
	}
	if err := tt.Click("Mic"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(100 * time.Millisecond)
	closing, _ := tt.Find("Attach")
	tt.Advance(time.Second)
	final, _ := tt.Find("Message")
	if !(rest.Y < closing.Y && closing.Y < open.Y) || final != closed {
		t.Fatalf("closing action row: %v, field %v want %v", closing, final, closed)
	}
}

type testGlass struct{ frames int }

func (g *testGlass) NativeView() uintptr {
	g.frames++
	return 1
}

func TestDrawerKeepsGlassAndDraft(t *testing.T) {
	c := editor("phone")
	glass := &testGlass{}
	var depth float32
	tt := ui.NewTester(func(ctx *ui.Context) {
		c.View(ctx, composer.Options{Label: "Message", Inline: true, Compact: true, Glass: glass, DrawerDepth: depth})
	}, 390, 200)
	tt.Frame()
	if err := tt.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tt.Type("草稿")
	for _, depth = range []float32{.1, .5, 1, .5, .1, 0} {
		before := glass.frames
		tt.Frame()
		if glass.frames == before {
			t.Fatalf("glass missing at %v", depth)
		}
	}
	tt.Type("继续")
	if got := c.Draft().String(); got != "草稿继续" {
		t.Fatalf("draft after drawer: %q", got)
	}
}

func TestSkillPickerAndChipRenderLogos(t *testing.T) {
	// Build a bright-red PNG logo to assert pixel output in both the $ picker and selected chip.
	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	red := color.RGBA{R: 230, G: 30, B: 40, A: 255}
	for y := 0; y < 24; y++ {
		for x := 0; x < 24; x++ {
			img.Set(x, y, red)
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	redLogo := icons.DecodeLogo(pngBuf.Bytes())
	if redLogo == nil {
		t.Fatal("failed to decode red PNG logo")
	}

	ws := filepath.Join("..", "..", "..", "..", "workspace")
	loader := skills.NewSkillsLoader(ws, "", "")
	items := []composer.Item{{ID: "red-skill", Label: "red-skill", Detail: "Custom red logo", Icon: redLogo}}
	for _, info := range loader.ManagedSkills() {
		logo, ok := loader.SkillLogo(info)
		if !ok {
			t.Fatalf("built-in skill %q missing logo", info.Name)
		}
		items = append(items, composer.Item{
			ID:     info.Name,
			Label:  info.Name,
			Detail: info.Description,
			Icon:   icons.DecodeLogo(logo.Data),
		})
	}
	items = append(items, composer.Item{ID: "plain-skill", Label: "plain-skill", Detail: "Fallback without logo"})

	c := composer.New("skills-logo")
	c.Register('$', &composer.Provider{Kind: "skill", Title: "Skills", Items: items})
	tt := ui.NewTester(func(ctx *ui.Context) {
		ui.Column(ctx).Fill().Justify(ui.End).Padding(16).Children(func() {
			c.View(ctx, composer.Options{Label: "Message", SubmitLabel: "Send", AutoFocus: true, CanSubmit: true})
		})
	}, 520, 420)
	tt.Frame()

	hasRed := func(m image.Image) bool {
		b := m.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				r, g, bl, a := m.At(x, y).RGBA()
				if a > 0x8000 && r > 0xb000 && g < 0x5000 && bl < 0x5000 {
					return true
				}
			}
		}
		return false
	}

	tt.Type("$")
	tt.Frame()
	if !hasRed(tt.Image()) {
		t.Fatal("$ picker did not paint skill logo")
	}
	if dir := os.Getenv("PICOBOT_SNAPSHOT_DIR"); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
		if f, err := os.Create(filepath.Join(dir, "composer-skill-picker.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}

	// Pick the first skill (red-skill) and verify the chip renders its logo inside the input.
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if got := c.Draft().String(); got != "$red-skill" {
		t.Fatalf("picked draft = %q, want $red-skill", got)
	}
	if !hasRed(tt.Image()) {
		t.Fatal("selected $skill chip did not paint skill logo")
	}
	if dir := os.Getenv("PICOBOT_SNAPSHOT_DIR"); dir != "" {
		if f, err := os.Create(filepath.Join(dir, "composer-skill-chip.png")); err == nil {
			_ = png.Encode(f, tt.Image())
			_ = f.Close()
		}
	}
}
