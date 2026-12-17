package composer

import "github.com/egoist/mygo/ui"

type inputHistory struct {
	entries []Draft
	index   int // Zero is the unsent draft, one is the newest message.
	caret   int
}

// Leave vertical movement inside the editor, including soft-wrapped lines.
func (c *Composer) atEdge(up bool, caret int) bool {
	if up && caret == 0 || !up && caret == c.doc.Text().Len() {
		return true
	}
	r, ok := c.doc.CaretRect()
	boxes := c.doc.VisibleParagraphs()
	if !ok || len(boxes) == 0 {
		return false
	}
	if up {
		return boxes[0].Index == 0 && r.Y <= boxes[0].Top+1
	}
	last := boxes[len(boxes)-1]
	return last.Index == c.doc.Text().ParagraphCount()-1 && r.Y+r.H >= last.Top+last.Height-1
}

func (c *Composer) browse(key ui.Key, history func() []Draft) bool {
	h := &c.history
	up := key == ui.KeyUp
	a, caret := c.doc.Selection()
	if a != caret || (!up && h.index == 0) || !c.atEdge(up, caret) {
		return false
	}
	if h.index == 0 {
		entries := history()
		if len(entries) == 0 {
			return false
		}
		h.entries = append([]Draft{c.Draft()}, entries...)
		h.caret = caret
	} else {
		if up && h.index == len(h.entries)-1 {
			return true
		}
		// Keep edits local to this trip through history.
		h.entries[h.index] = c.Draft()
	}
	if up {
		h.index++
	} else {
		h.index--
	}
	c.loadDraft(h.entries[h.index])
	if h.index == 0 {
		c.doc.SetSelection(h.caret, h.caret)
		*h = inputHistory{}
	} else {
		// A recalled slash command should not trap the next arrow in the picker.
		c.active = c.detect()
		c.dismissed = c.active
	}
	return true
}
