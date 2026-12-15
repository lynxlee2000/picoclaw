package a2ui

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

type codeEditorState struct {
	state *editor.State
	code  string
	lang  string
	lines bool
}

type diffViewerState struct {
	state   *editor.DiffState
	oldText string
	newText string
	lang    string
	layout  string
}

func (p *passContext) renderCodeBlock(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	code := p.surf.ResolveString(comp.Props["code"], scope)
	lang := strings.TrimSpace(p.surf.ResolveString(comp.Props["language"], scope))
	title := strings.TrimSpace(p.surf.ResolveString(comp.Props["title"], scope))
	lineNums := true
	if v, ok := comp.Props["lineNumbers"].(bool); ok {
		lineNums = v
	}

	key := widgetKey{comp.ID, scope, comp.Component}
	cs, _ := p.st.widgets[key].(*codeEditorState)
	if cs == nil || cs.code != code || cs.lang != lang || cs.lines != lineNums {
		buf := editor.NewBuffer(code)
		if lang != "" {
			if l := editor.LanguageNamed(lang); l != nil {
				buf.SetLanguage(l)
			}
		} else if title != "" {
			if l := editor.LanguageFor(title); l != nil {
				buf.SetLanguage(l)
			}
		}
		ln := editor.LineNumbersOn
		if !lineNums {
			ln = editor.LineNumbersOff
		}
		cs = &codeEditorState{
			state: &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				FitContent:      true,
				SoftWrap:        true,
				LineNumbers:     ln,
				NoActiveLine:    true,
				NoScrollPastEnd: true,
				Label:           cmp.Or(title, lang, "Code"),
			},
			code:  code,
			lang:  lang,
			lines: lineNums,
		}
		p.st.widgets[key] = cs
	}

	box := ui.Column(c.Key(p.key(comp.ID, scope, "code-wrap"))).FillWidth().
		Background(t.Surface).Radius(t.Radius).Border(1, t.Border).Clip()
	p.applyWeight(box, comp)
	box.Children(func() {
		if title != "" || lang != "" {
			ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).
				Padding(t.Space(1.5), t.Space(2.5)).Background(t.SurfaceHover).Children(func() {
				if title != "" {
					ui.Text(c, title).Bold().FontSize(t.Rem(0.85))
				} else {
					ui.Spacer(c)
				}
				if lang != "" {
					ui.Badge(c, lang)
				}
			})
			ui.Divider(c)
		}
		editor.View(c.Key(p.key(comp.ID, scope, "code-ed")), cs.state).FillWidth()
	})
}

func (p *passContext) renderDiffView(c *ui.Context, comp proto.Component, scope string) {
	t := c.Theme()
	oldText := p.surf.ResolveString(comp.Props["oldText"], scope)
	newText := p.surf.ResolveString(comp.Props["newText"], scope)
	lang := strings.TrimSpace(p.surf.ResolveString(comp.Props["language"], scope))
	title := strings.TrimSpace(p.surf.ResolveString(comp.Props["title"], scope))
	layoutName, _ := comp.Props["layout"].(string)
	if layoutName == "" {
		layoutName = "unified"
	}

	key := widgetKey{comp.ID, scope, comp.Component}
	ds, _ := p.st.widgets[key].(*diffViewerState)
	if ds == nil || ds.oldText != oldText || ds.newText != newText || ds.lang != lang || ds.layout != layoutName {
		oldBuf := editor.NewBuffer(oldText)
		newBuf := editor.NewBuffer(newText)
		var detected *editor.Language
		if lang != "" {
			detected = editor.LanguageNamed(lang)
		} else if title != "" {
			detected = editor.LanguageFor(title)
		}
		if detected != nil {
			oldBuf.SetLanguage(detected)
			newBuf.SetLanguage(detected)
		}
		layout := editor.DiffUnified
		if layoutName == "split" {
			layout = editor.DiffSplit
		}
		ds = &diffViewerState{
			state: &editor.DiffState{
				Old:        oldBuf,
				New:        newBuf,
				Layout:     layout,
				FitContent: true,
				Wrap:       true,
			},
			oldText: oldText,
			newText: newText,
			lang:    lang,
			layout:  layoutName,
		}
		p.st.widgets[key] = ds
	}

	added, deleted := ds.state.Stats()
	box := ui.Column(c.Key(p.key(comp.ID, scope, "diff-wrap"))).FillWidth().
		Background(t.Surface).Radius(t.Radius).Border(1, t.Border).Clip()
	p.applyWeight(box, comp)
	box.Children(func() {
		ui.Row(c).FillWidth().Justify(ui.SpaceBetween).AlignItems(ui.Center).
			Padding(t.Space(1.5), t.Space(2.5)).Background(t.SurfaceHover).Children(func() {
			if title != "" {
				ui.Text(c, title).Bold().FontSize(t.Rem(0.85))
			} else {
				ui.Text(c, "Diff").Bold().FontSize(t.Rem(0.85))
			}
			ui.Row(c).Gap(t.Space(1)).AlignItems(ui.Center).Children(func() {
				if added > 0 {
					ui.Badge(c, fmt.Sprintf("+%d", added)).Background(t.Success.Alpha(0.16)).TextColor(t.Success)
				}
				if deleted > 0 {
					ui.Badge(c, fmt.Sprintf("-%d", deleted)).Background(t.Danger.Alpha(0.16)).TextColor(t.Danger)
				}
			})
		})
		ui.Divider(c)
		editor.DiffView(c.Key(p.key(comp.ID, scope, "diff-ed")), ds.state).FillWidth()
	})
}
