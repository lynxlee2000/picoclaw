package transcript

import "maps"

// Page positions are journal indices, independent of display expansion.
// DisplayStart and DisplayTotal are only used for Web search and navigation.
type Page struct {
	Cursor
	Rows                       []Row
	Start                      int
	DisplayStart, DisplayTotal int
	ContextTokens              int
	ContextModel               string
}

// Groups recognizes page boundaries. A batch of calls, deliveries produced
// during execution and all their results stay together. Rows from one card
// creation record always share the same group.
type Groups struct {
	pending map[string]bool
}

func (g *Groups) Clone() Groups { return Groups{pending: maps.Clone(g.pending)} }

func (g *Groups) Starts(row Row) bool {
	if len(g.pending) > 0 {
		switch {
		case row.Presentation:
			return false
		case row.Role == "tool" && g.pending[row.ToolCallID]:
			delete(g.pending, row.ToolCallID)
			return false
		default:
			clear(g.pending)
		}
	}
	if len(row.ToolCalls) > 0 {
		if g.pending == nil {
			g.pending = make(map[string]bool, len(row.ToolCalls))
		}
		for _, call := range row.ToolCalls {
			if call.ID != "" {
				g.pending[call.ID] = true
			}
		}
	}
	return true
}
