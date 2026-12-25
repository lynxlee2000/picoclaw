package chat

import (
	"slices"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// A heading keeps its own key as a running turn becomes a reply.
type turnKey string

type timelineRow struct {
	message *store.ChatMessage
	header  *turnHeader
	footer  *replyFooter
	active  bool
	waiting bool
	work    bool
}

type replyFooter struct {
	text    string
	sources []store.Source
	usage   *store.UsageMeta
}

type turnHeader struct {
	key        turnKey
	start      time.Time
	elapsedMS  int64
	status     protocol.TurnStatus
	continued  bool
	expandable bool
	expanded   bool
}

type turnGroup struct {
	id      string
	entries []*store.ChatMessage
}

// A late result joins its initiating turn without moving a queued prompt.
// Unscoped messages stay in their original contiguous run.
func groupTurns(messages []*store.ChatMessage) []turnGroup {
	var groups []turnGroup
	positions := make(map[string]int)
	for _, m := range messages {
		id := m.TurnID
		i, ok := positions[id]
		if !ok || id == "" && i != len(groups)-1 {
			i = len(groups)
			positions[id] = i
			groups = append(groups, turnGroup{id: id})
		}
		groups[i].entries = append(groups[i].entries, m)
	}
	return groups
}

func (p *Pane) timelineRows(s store.Snapshot) []timelineRow {
	messages := s.Messages
	if p.HideStream {
		messages = slices.DeleteFunc(slices.Clone(messages), func(m *store.ChatMessage) bool {
			if m.ApprovalCard != nil || m.ArtifactCard != nil || m.FailoverInfo != nil || m.Stopped || m.Surface != nil {
				return false
			}
			return s.Typing && !m.Done && (m.Kind == "assistant" || m.Kind == "thought" || m.Kind == "normal") && (m.TurnID == s.CurrentTurnID || s.CurrentTurnID == "")
		})
	}
	groups := groupTurns(messages)
	rows := make([]timelineRow, 0, len(s.Messages)+len(groups))
	pendingClock := s.Typing && !s.Usage.Compacting
	latestID := s.CurrentTurnID
	if latestID == "" {
		// A withdrawn or queued draft below the stopped work has never
		// started an execution. Reopening must not collapse that work.
		for i := len(groups) - 1; i >= 0; i-- {
			if s.Turns[groups[i].id].Status != "" {
				latestID = groups[i].id
				break
			}
		}
	}
	for _, group := range groups {
		turn := s.Turns[group.id]
		latest := group.id == latestID
		start := len(rows)
		rows = p.appendTurn(rows, group, turn, latest, latest && pendingClock)
		if group.id != "" {
			attachReplyFooter(rows[start:], turn)
		} else {
			// Unscoped messages (e.g. command replies) need not be related.
			for i := start; i < len(rows); i++ {
				attachReplyFooter(rows[i:i+1], store.Turn{})
			}
		}
		if latest && pendingClock {
			// Follow the work log, even when a queued prompt comes after it.
			rows[len(rows)-1].waiting = !slices.ContainsFunc(rows[start:], func(row timelineRow) bool {
				return !row.work && hasReplyContent(row.message)
			})
			pendingClock = false
		}
	}
	// A socket can replay a start before its prompt arrives in the HTTP page.
	if pendingClock {
		rows = append(rows, timelineRow{
			header:  &turnHeader{key: turnKey(s.CurrentTurnID), status: protocol.TurnRunning},
			waiting: true,
		})
	} else if !s.Typing && !s.Usage.Compacting && s.ChatConnected && len(rows) > 0 {
		// Cover the gap between sending a local prompt and RUN_STARTED.
		last := &rows[len(rows)-1]
		if m := last.message; m != nil && m.PendingInput() && s.Turns[m.TurnID].StartedAt.IsZero() {
			last.waiting = true
		}
	}
	return rows
}

func isReply(m *store.ChatMessage) bool {
	if m == nil || foldableWork(m) {
		return false
	}
	switch m.Kind {
	case "assistant", "normal", "voice", "artifact", "a2ui":
		return true
	}
	return false
}

func hasReplyContent(m *store.ChatMessage) bool {
	return isReply(m) && (strings.TrimSpace(m.Text) != "" || len(m.Media) > 0 ||
		m.ArtifactCard != nil || m.Surface != nil)
}

// Keep each delivery's position and selection, but put the actions after
// the last one. Expanding the work log must not change the copied Markdown.
func attachReplyFooter(rows []timelineRow, turn store.Turn) {
	var last *timelineRow
	var parts []string
	var footer replyFooter
	for i := range rows {
		m := rows[i].message
		if rows[i].work || !isReply(m) {
			continue
		}
		last = &rows[i]
		if !m.Done {
			return
		}
		// A rendered card's accessibility fallback is not a text reply.
		if m.Surface == nil && strings.TrimSpace(m.Text) != "" {
			parts = append(parts, m.Text)
		}
		footer.sources = append(footer.sources, m.Sources...)
		if hasUsageMeta(m.UsageMeta) {
			footer.usage = m.UsageMeta
		}
	}
	if last == nil {
		return
	}
	if hasUsageMeta(&turn.Usage) {
		usage := turn.Usage
		if usage.ElapsedMS == 0 {
			usage.ElapsedMS = turn.ElapsedMS
		}
		footer.usage = &usage
	}
	if len(parts) > 0 || len(footer.sources) > 0 || footer.usage != nil {
		footer.text = strings.Join(parts, "\n\n")
		last.footer = &footer
	}
}

func (p *Pane) appendTurn(rows []timelineRow, group turnGroup, state store.Turn, latest, clock bool) []timelineRow {
	turn := group.entries
	start, finish := state.StartedAt, state.CompletedAt
	if start.IsZero() {
		start = turn[0].CreatedAt
	}
	if finish.IsZero() {
		finish = turn[len(turn)-1].CreatedAt
	}
	// A continuation can start with several prompts. Keep their input
	// order and one turn-owned heading before any steps, live or replayed.
	hasPrompt := turn[0].Kind == "user"
	for len(turn) > 0 && turn[0].Kind == "user" {
		rows = append(rows, timelineRow{message: turn[0]})
		turn = turn[1:]
	}
	key := turnKey(group.id)
	if key == "" {
		key = turnKey(group.entries[0].ID)
	}
	header := turnHeader{key: key, start: start, elapsedMS: state.ElapsedMS, status: state.Status}
	if clock {
		rows = append(rows, timelineRow{header: &header})
	}
	if len(turn) == 0 {
		// An execution can finish without a visible text delivery.
		if state.Status == protocol.TurnFailed || state.Status == protocol.TurnCompleted && state.ElapsedMS > 0 {
			rows = append(rows, timelineRow{header: &header})
		}
		return rows
	}
	last := turn[len(turn)-1]
	answered, running := false, state.Status == protocol.TurnRunning
	for _, m := range turn {
		switch m.Kind {
		case "assistant", "normal", "voice", "artifact":
			answered = m.Done && isReply(m)
		case "a2ui":
			// A native card can be the only visible delivery. It may also
			// arrive mid-turn, so wait for the execution's own receipt.
			answered = answered || m.Done && state.Status == protocol.TurnCompleted
		case "approval", "approval_notice", "failover":
			// An unscoped notice after a reply may be a separate interaction.
			if group.id == "" {
				answered = false
			}
		case "thought":
			answered = false
		case "tool":
			answered = false
			// A tool can emit progress outside a model turn.
			running = running || m.ToolCard != nil && m.ToolCard.State == "run"
		}
	}
	measured := state.ElapsedMS > 0
	if !measured {
		state.ElapsedMS = elapsedBetween(start, finish)
	}
	collapse := (state.Status != "" || answered) && !running && !(state.Status == protocol.TurnStopped && latest)
	// Elapsed time belongs to the turn, independent of whether it contains
	// any steps to expand. Do not estimate it across an incomplete page.
	showSummary := !running && (state.Status == protocol.TurnFailed ||
		answered && state.ElapsedMS > 0 && (measured || hasPrompt))
	hasHeader := clock
	for i := 0; i < len(turn); {
		h := turnHeader{key: header.key, start: start, elapsedMS: state.ElapsedMS, status: state.Status}
		if turn[i].Kind == "user" {
			rows = append(rows, timelineRow{message: turn[i]})
			h.key = turnKey(turn[i].ID)
			if hasHeader {
				h.start, h.continued = turn[i].CreatedAt, true
			}
			i++
		}
		first := i
		lastCall := -1
		for i < len(turn) && turn[i].Kind != "user" {
			if m := turn[i]; m.Kind == "tool" && m.Tag != "tool_feedback" && m.ToolCard != nil {
				lastCall = i
			}
			i++
		}
		if collapse {
			for j := first; j < i; j++ {
				m := turn[j]
				work := foldableWork(m) || j < lastCall && isPlainText(m)
				if work && !p.pendingApproval(m.ApprovalCard) && !p.hiddenToolMessage(m) {
					h.expandable = true
					break
				}
			}
		}
		if h.expandable || !hasHeader && showSummary && first < i {
			if h.continued {
				end := finish
				if i < len(turn) {
					end = turn[i-1].CreatedAt
				}
				h.elapsedMS = elapsedBetween(h.start, end)
				if h.start.Before(start) || state.ElapsedMS > 0 && h.elapsedMS > state.ElapsedMS {
					h.elapsedMS = 0
				}
			}
			h.expanded = h.expandable && p.ui.expandedTurns[h.key]
			rows = append(rows, timelineRow{header: &h})
			hasHeader = true
		}
		// The tool's parent text describes work even when no answer has
		// arrived yet. Keep attachments, cards, and every later answer part.
		for j := first; j < i; j++ {
			m := turn[j]
			work := foldableWork(m) || j < lastCall && isPlainText(m)
			if p.pendingApproval(m.ApprovalCard) || p.hiddenToolMessage(m) || h.expandable && !h.expanded && work {
				continue
			}
			rows = append(
				rows,
				timelineRow{message: m, work: work, active: m == last && state.Status == protocol.TurnRunning},
			)
		}
	}
	return rows
}

func (p *Pane) hiddenToolMessage(m *store.ChatMessage) bool {
	if !p.HideTools || m == nil {
		return false
	}
	if m.ApprovalCard != nil || m.ArtifactCard != nil || m.FailoverInfo != nil || m.Stopped || m.Surface != nil {
		return false
	}
	if m.Kind == "tool" {
		return m.ToolCard == nil || (m.ToolCard.State != "error" && m.ToolCard.State != "failed")
	}
	return (m.Kind == "assistant" || m.Kind == "normal") && m.Tag == "tool_feedback" && len(m.Media) == 0
}

func elapsedBetween(start, end time.Time) int64 {
	if start.IsZero() || !end.After(start) {
		return 0
	}
	return max(1, end.Sub(start).Milliseconds())
}

func isPlainText(m *store.ChatMessage) bool {
	return (m.Kind == "assistant" || m.Kind == "normal") && m.Tag == "" && len(m.Media) == 0 && m.ArtifactCard == nil &&
		m.Surface == nil
}

// Once the turn settles, group its work by message kind so new tool
// outcomes inherit the same behavior. Pending approvals live in the composer.
func foldableWork(m *store.ChatMessage) bool {
	switch m.Kind {
	case "thought", "tool", "approval", "approval_notice", "failover":
		return true
	case "assistant", "normal":
		return m.Tag == "tool_feedback" && len(m.Media) == 0
	}
	return false
}
