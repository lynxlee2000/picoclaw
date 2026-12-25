// Package composer provides a native message editor with pluggable context
// sources. It has no knowledge of Gateway requests or command execution.
package composer

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
)

// Item.ID is stable within a provider. Caption optionally disambiguates
// identical labels (for example, files in different directories) in the draft.
// Icon optionally renders a custom mark (such as a skill package logo) in the
// picker row and selected chip.
type Item struct {
	ID, Label, Detail, Caption string
	Icon                       ui.ImageSource
}

// Provider holds an in-memory snapshot. Publish a new Items slice on the UI
// thread when it changes. Status replaces the empty-state label while the
// source is loading or unavailable.
type Provider struct {
	Kind, Title string
	Items       []Item
	Status      string
	StartOnly   bool
	Accept      func(query string) bool
}

// Reference is identified by scope, kind and ID. Trigger and label are
// presentation only and may change between saving and restoring a draft.
type Reference struct {
	Scope   string `json:"scope"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Trigger string `json:"trigger"`
	Label   string `json:"label"`
}

// Part contains either literal text or a reference explicitly picked by the user.
type Part struct {
	Text string     `json:"text,omitempty"`
	Ref  *Reference `json:"ref,omitempty"`
}

type Draft []Part

func (d Draft) String() string {
	var b strings.Builder
	for _, part := range d {
		if r := part.Ref; r != nil {
			b.WriteString(r.Trigger)
			b.WriteString(r.Label)
		} else {
			b.WriteString(part.Text)
		}
	}
	return b.String()
}

type query struct {
	trigger    rune
	start, end int // rune offsets, as used by richtext.Document
	term       string
}

// Composer belongs to one editor. Multiple editors can share providers.
type Composer struct {
	doc               *richtext.Document
	editor            ui.Handle
	scope             string
	providers         map[rune]*Provider
	order             []rune
	active, dismissed query
	list              ui.ListState
	source, matches   []Item
	selected          string
	submit            bool
	history           inputHistory
}

func New(scope string) *Composer {
	return &Composer{
		doc:       richtext.NewDocument(richtext.NewText("")),
		scope:     scope,
		providers: make(map[rune]*Provider),
	}
}

// Version changes when the draft is edited, including through undo or redo.
func (c *Composer) Version() uint64 { return c.doc.Version() }

// Register associates a trigger with a source. Register once, before View.
func (c *Composer) Register(trigger rune, p *Provider) {
	if !unicode.IsGraphic(trigger) || unicode.IsSpace(trigger) || trigger == richtext.ObjectReplacement || p == nil || p.Kind == "" {
		panic("composer: invalid trigger or provider")
	}
	if _, ok := c.providers[trigger]; ok {
		panic(fmt.Sprintf("composer: duplicate trigger %q", trigger))
	}
	c.providers[trigger] = p
	c.order = append(c.order, trigger)
}

func boundary(r rune) bool {
	return unicode.IsSpace(r) || r == richtext.ObjectReplacement ||
		unicode.Is(unicode.Han, r) || strings.ContainsRune("([（【，。！？：、；", r)
}

// Match the token at the caret, not occurrences elsewhere in the document.
// Keep addresses, escaped triggers and code literal.
func (c *Composer) detect() query {
	a, z := c.doc.Selection()
	if a != z || z == 0 {
		return query{}
	}
	t := c.doc.Text()
	s := []rune(t.String())
	for i := z - 1; i >= 0; i-- {
		ch := s[i]
		if unicode.IsSpace(ch) || ch == richtext.ObjectReplacement {
			break
		}
		p := c.providers[ch]
		if p == nil || (i > 0 && (p.StartOnly || !boundary(s[i-1]))) {
			continue
		}
		if t.AttributesAt(i).Code || t.ParagraphStyleAt(i).CodeBlock || strings.Count(string(s[:i]), "`")%2 != 0 {
			return query{}
		}
		term := string(s[i+1 : z])
		if p.Accept != nil && !p.Accept(term) {
			return query{}
		}
		return query{ch, i, z, term}
	}
	return query{}
}

func (c *Composer) choices() (query, []Item, int) {
	q := c.detect()
	if q != c.active {
		c.active, c.dismissed, c.selected = q, query{}, ""
		c.list = ui.ListState{}
		c.source, c.matches = nil, nil
	}
	if q.trigger == 0 || q == c.dismissed {
		return query{}, nil, 0
	}
	// Cursor blinking and streaming replies rebuild the view even when the
	// query and catalog are unchanged. Only filter a snapshot once per query.
	items := c.providers[q.trigger].Items
	if len(items) != len(c.source) || (len(items) > 0 && &items[0] != &c.source[0]) {
		c.source, c.matches = items, nil
		needle := strings.ToLower(q.term)
		seen := make(map[string]bool)
		for _, it := range items {
			if it.ID == "" || it.Label == "" || seen[it.ID] {
				continue
			}
			seen[it.ID] = true
			if needle == "" || strings.Contains(strings.ToLower(it.Label+" "+it.Detail+" "+it.ID), needle) {
				c.matches = append(c.matches, it)
			}
		}
	}
	if c.selected != "" {
		for i, it := range c.matches {
			if it.ID == c.selected {
				return q, c.matches, i
			}
		}
		c.selected = ""
	}
	return q, c.matches, 0
}

func (c *Composer) reference(r rune, it Item) Reference {
	label := it.Caption
	if label == "" {
		label = it.Label
	}
	return Reference{Scope: c.scope, Kind: c.providers[r].Kind, ID: it.ID, Trigger: string(r), Label: label}
}

// Replace only the active token, as one edit. An attachment occupies a
// single character, so the editor handles selection, deletion and undo.
func (c *Composer) pick(q query, it Item) {
	if q.trigger == 0 || q != c.detect() {
		return
	}
	obj := chip(c.reference(q.trigger, it), it.Icon)
	c.doc.Edit(func(ed *richtext.Edit) {
		ed.ReplaceString(q.start, q.end, string(richtext.ObjectReplacement), richtext.Attributes{Attachment: obj})
		ed.Select(q.start+1, q.start+1)
	})
}

// Draft returns a detached snapshot. PlainText drops attachments, and the
// editor's JSON format does not include their application-specific Data.
func (c *Composer) Draft() Draft {
	return parts(c.doc.Text())
}

func parts(t richtext.Text) Draft {
	var out Draft
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 {
			out = append(out, Part{Text: b.String()})
			b.Reset()
		}
	}
	for _, run := range t.Runs(0, t.Len()) {
		at := run.Attributes.Attachment
		if at == nil {
			b.WriteString(run.Text)
			continue
		}
		for _, r := range run.Text {
			if r != richtext.ObjectReplacement {
				b.WriteRune(r)
			} else if ref, ok := at.Data.(Reference); ok {
				flush()
				out = append(out, Part{Ref: &ref})
			} else {
				b.WriteString(at.Name)
			}
		}
	}
	flush()
	return out
}

func (c *Composer) resolveItem(ref Reference) (Reference, ui.ImageSource, bool) {
	if ref.Scope == c.scope && ref.ID != "" {
		for _, r := range c.order {
			p := c.providers[r]
			if p.Kind == ref.Kind {
				for _, it := range p.Items {
					if it.ID == ref.ID {
						return c.reference(r, it), it.Icon, true
					}
				}
			}
		}
	}
	return Reference{}, nil, false
}

// Resolve checks a binding against the current catalog, never against a
// label that the user (or pasted text) could also have typed.
func (c *Composer) Resolve(ref Reference) (Reference, bool) {
	resolved, _, ok := c.resolveItem(ref)
	return resolved, ok
}

// Restore uses the current providers to rebuild the editor. Unavailable
// references remain readable as plain text. Restore(nil) clears undo too.
func (c *Composer) Restore(d Draft) {
	c.history = inputHistory{}
	c.loadDraft(d)
}

func (c *Composer) loadDraft(d Draft) {
	t := richtext.NewText("")
	for _, part := range d {
		if part.Ref == nil {
			t = t.Append(part.Text, richtext.Attributes{})
		} else if ref, icon, ok := c.resolveItem(*part.Ref); ok {
			t = t.Append(string(richtext.ObjectReplacement), richtext.Attributes{Attachment: chip(ref, icon)})
		} else {
			t = t.Append(part.Ref.Trigger+part.Ref.Label, richtext.Attributes{})
		}
	}
	c.doc.SetText(t)
	c.doc.SetSelection(t.Len(), t.Len())
	c.active, c.dismissed, c.submit = query{}, query{}, false
	c.source, c.matches, c.list = nil, nil, ui.ListState{}
}

// Focus returns typing to the current caret without changing the draft.
func (c *Composer) Focus(ctx *ui.Context) { c.editor.Focus(ctx) }

// Focused reports whether the composer editor currently owns focus.
func (c *Composer) Focused(ctx *ui.Context) bool { return c.editor.Focused(ctx) }

// PickerOpen reports whether a trigger completion popup is currently active.
func (c *Composer) PickerOpen() bool {
	return c != nil && c.active.trigger != 0 && c.active != c.dismissed
}

// InsertDictation inserts literal text at the caret without deleting a
// selection or rebuilding reference chips. The edit is undoable.
func (c *Composer) InsertDictation(text string) {
	_, caret := c.doc.Selection()
	c.doc.SetSelection(caret, caret)
	c.doc.InsertText(text)
}
