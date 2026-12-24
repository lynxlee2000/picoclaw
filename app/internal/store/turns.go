package store

import (
	"time"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (chat *conversation) putTurn(id string, turn Turn) {
	if chat.turns == nil {
		chat.turns = make(map[string]Turn)
	}
	chat.turns[id] = turn
}

func (chat *conversation) settled(id string) bool {
	state := chat.turns[id].Status
	return state != "" && state != protocol.TurnRunning
}

// A final reply can precede the transport acknowledgement, including for
// commands that never emit RUN_STARTED or RUN_FINISHED.
func (chat *conversation) confirmInput(id string) {
	i := chat.index(id)
	if i < 0 {
		return
	}
	m := chat.messages[i]
	if m.Kind == "user" && (m.delivery == deliveryAccepted || m.awaitingReceipt()) {
		m = chat.edit(i)
		m.Queued, m.Done, m.delivery = false, true, deliveryLive
	}
}

func (chat *conversation) cancelInputs(ids []string) {
	for _, id := range ids {
		i := chat.index(id)
		if i < 0 {
			continue
		}
		m := chat.messages[i]
		if m.Kind != "user" || m.Steered || (!m.awaitingReceipt() && m.delivery != deliveryAccepted) {
			continue
		}
		m = chat.edit(i)
		m.Queued, m.Done, m.Stopped, m.delivery = false, true, true, deliveryCancelled
	}
}

func (chat *conversation) hasTurnOutput() bool {
	for i := len(chat.messages) - 1; i >= 0; i-- {
		if m := chat.messages[i]; m.TurnID == chat.turnID && m.Kind != "user" {
			return true
		}
	}
	return false
}

func (chat *conversation) running() bool {
	return chat.turns[chat.turnID].Status == protocol.TurnRunning
}

// Losing the socket says nothing about the outcome. The next snapshot
// resumes the same turn, or the journal supplies its terminal status.
func (chat *conversation) pauseTurn() {
	if chat.running() {
		turn := chat.turns[chat.turnID]
		turn.Status = ""
		chat.putTurn(chat.turnID, turn)
		chat.workingSince = time.Time{}
	}
}

// A session reply may arrive between the optimistic local echo and
// RUN_STARTED. Only the start confirms it precedes this turn. Commands
// without a run may themselves receive an unscoped reply.
func (chat *conversation) orderStartingInput(id string) {
	start := chat.index(id)
	if start < 0 || !chat.messages[start].PendingInput() || !chat.turns[id].StartedAt.IsZero() {
		return
	}
	next := start
	for i := start + 1; i < len(chat.messages); i++ {
		row := chat.messages[i]
		if row.PendingInput() {
			continue
		}
		if row.Kind != "assistant" || row.TurnID != "" || row.delivery == deliveryStored {
			break
		}
		copy(chat.messages[next+1:i+1], chat.messages[next:i])
		chat.messages[next] = row
		for j := next; j <= i; j++ {
			chat.positions[chat.messages[j].ID] = j
		}
		next++
	}
}

func (chat *conversation) beginTurn(p protocol.RunStartedPayload, created time.Time) {
	id, started := p.RunID, p.StartedAt.Time
	if id == "" || chat.turns[id].Status != "" {
		return
	}
	if started.IsZero() {
		started = created
	}
	if id != chat.turnID {
		if chat.running() {
			current := chat.turns[chat.turnID].StartedAt
			if started.Before(current) || started.Equal(current) && !chat.turns[id].CompletedAt.IsZero() {
				return
			}
			// The previous receipt may still be in flight. Do not invent its outcome.
			chat.finishTurn(chat.turnID, "", created, 0)
		}
		chat.turnID, chat.turnSurfaceChanges = id, chat.surfaceChanges
	}
	chat.orderStartingInput(id)
	// Resume on the local clock with the time already worked on the Gateway.
	chat.workingSince = time.Now().Add(-max(0, created.Sub(started)))
	if i := chat.index(id); i >= 0 && chat.messages[i].Kind == "user" && (chat.messages[i].Queued || chat.messages[i].awaitingReceipt()) {
		m := chat.edit(i)
		m.Queued = false
		if m.awaitingReceipt() {
			m.Done, m.delivery = true, deliveryAccepted
		}
	}
	turn := chat.turns[id]
	turn.StartedAt, turn.Status = started, protocol.TurnRunning
	chat.putTurn(id, turn)
}

func (chat *conversation) endTurn(p protocol.RunFinishedPayload, created time.Time) {
	chat.completeRun(p.RunID, p.Outcome.Status(), p.RunMetadata, created)
}

func (chat *conversation) completeRun(
	id string,
	status protocol.TurnStatus,
	meta protocol.RunMetadata,
	created time.Time,
) {
	if id == "" || status == "" {
		return
	}
	chat.cancelInputs(meta.CancelledInputIDs)
	if meta.Usage != nil {
		turn := chat.turns[id]
		turn.setUsage(*meta.Usage)
		chat.putTurn(id, turn)
		if chat.turnID == id {
			chat.applyUsage(protocol.TextEndMetadata{Usage: meta.Usage})
		}
	}
	chat.finishTurn(id, status, created, meta.ElapsedMS)
}

// Text, the terminal event and history can all report the same aggregate.
// Only the text frame may carry the model name. Never add the reports.
func (turn *Turn) setUsage(usage UsageMeta) {
	if usage.UsageTotals == (protocol.UsageTotals{}) {
		usage.UsageTotals = turn.Usage.UsageTotals
		if usage.ContextTokens == 0 {
			usage.ContextTokens = turn.Usage.ContextTokens
		}
	}
	usage.Model = firstText(usage.Model, turn.Usage.Model)
	turn.Usage = usage
	if turn.ElapsedMS == 0 {
		turn.ElapsedMS = usage.ElapsedMS
	}
}

func (chat *conversation) noteUsage(id string, usage *UsageMeta) {
	if id == "" || usage == nil {
		return
	}
	state := chat.turns[id]
	if chat.settled(id) && state.Usage != (UsageMeta{}) {
		// A non-streamed text delivery can follow the terminal receipt.
		state.Usage.Model = firstText(state.Usage.Model, usage.Model)
	} else {
		state.setUsage(*usage)
	}
	chat.putTurn(id, state)
}

// A successful turn closes progress indicators. Only a tool result can
// certify that the underlying call succeeded.
func activityEndState(status protocol.TurnStatus, kind string) string {
	switch status {
	case protocol.TurnStopped:
		return "stopped"
	case protocol.TurnFailed:
		return "failed"
	case protocol.TurnCompleted:
		if kind == "thought" || kind == "tool_feedback" {
			return "done"
		}
	}
	return "recorded"
}

// The HTTP confirmation or a successor can precede the terminal frame.
// A delayed frame owns its duration and rows, never the new turn's clock.
func (chat *conversation) finishTurn(id string, status protocol.TurnStatus, completed time.Time, elapsedMS int64) {
	turn := chat.turns[id]
	if chat.settled(id) {
		// A server duration also replaces the local HTTP completion estimate.
		if turn.Status == status && elapsedMS > 0 {
			turn.ElapsedMS, turn.CompletedAt = elapsedMS, completed
			chat.putTurn(id, turn)
		}
		return
	}
	if elapsedMS > 0 {
		turn.ElapsedMS = elapsedMS
	}
	turn.Status, turn.CompletedAt = status, completed
	chat.putTurn(id, turn)
	if chat.turnID == id {
		chat.workingSince = time.Time{}
		if chat.compactionID != "" {
			chat.applyCompaction("idle", "", completed)
		}
	}
	for i, m := range chat.messages {
		if m.TurnID != id {
			continue
		}
		switch m.Kind {
		case "user", "failover":
			if m.delivery == deliveryAccepted || m.delivery == deliveryTemporary || m.awaitingReceipt() {
				m = chat.edit(i)
				m.Queued, m.Done, m.delivery = false, true, deliveryLive
			}
		case "thought", "assistant", "normal":
			if m.Kind == "thought" && m.Done {
				continue
			}
			stopped := status == protocol.TurnStopped
			if !m.Done || stopped && !m.Stopped {
				m = chat.edit(i)
				m.Done, m.Stopped = true, m.Stopped || stopped
			}
			if m.Kind == "thought" {
				chat.finishActivity(m.ID, activityEndState(status, m.Kind))
			}
		case "tool":
			if m.ToolCard != nil && (m.ToolCard.State == "run" || m.ToolCard.State == "recorded" && status == protocol.TurnStopped) {
				chat.setToolState(i, activityEndState(status, m.Tag))
			}
		}
	}

}

// Edits retain their original turn. In particular an asynchronous update to
// an old message must not move that message into the currently active turn.
func (chat *conversation) editOutput(i int, id, kind, turnID string, created time.Time) *ChatMessage {
	if i < 0 {
		if turnID == "" && kind != "user" && chat.running() {
			turnID = chat.turnID
		}
		i = chat.addMessage(ChatMessage{ID: id, Kind: kind, TurnID: turnID, CreatedAt: created})
		return chat.messages[i]
	}
	m := chat.edit(i)
	if m.TurnID == "" {
		m.TurnID = turnID
	}
	return m
}

// The journal can split one record into several display rows. Read its
// usage once, including terminal records with no visible body.
func (turn *Turn) readRecord(m protocol.Message) {
	if m.TurnStatus != "" {
		turn.Status = m.TurnStatus
	}
	if m.CreatedAt != nil {
		if m.Role == "user" && !m.Steered {
			if turn.StartedAt.IsZero() || m.CreatedAt.Before(turn.StartedAt) {
				turn.StartedAt = *m.CreatedAt
			}
		} else if m.CreatedAt.After(turn.CompletedAt) {
			turn.CompletedAt = *m.CreatedAt
		}
	}
	if m.ElapsedMS > 0 {
		turn.ElapsedMS = m.ElapsedMS
	}
	if m.Usage != nil {
		turn.setUsage(*m.Usage)
	}
}

func (chat *conversation) mergeTurns(history map[string]Turn) {
	// Bound retained state to the same window as the transcript. Keep one
	// current turn even if its last output is still in transit.
	kept := make(map[string]Turn, len(history))
	for _, m := range chat.messages {
		if id := m.TurnID; id != "" {
			if live, ok := chat.turns[id]; ok {
				kept[id] = live
			}
		}
	}
	if state, ok := chat.turns[chat.turnID]; ok {
		kept[chat.turnID] = state
	}
	for id, saved := range history {
		current, ok := kept[id]
		if !ok {
			kept[id] = saved
			continue
		}
		if current.StartedAt.IsZero() {
			current.StartedAt = saved.StartedAt
		}
		if saved.Status != "" && current.Status != protocol.TurnRunning {
			current.Status = saved.Status
		}
		if current.Status != protocol.TurnRunning && saved.CompletedAt.After(current.CompletedAt) {
			current.CompletedAt = saved.CompletedAt
		}
		if saved.ElapsedMS > 0 {
			current.ElapsedMS = saved.ElapsedMS
		}
		if saved.Usage != (UsageMeta{}) {
			current.setUsage(saved.Usage)
		}
		kept[id] = current
	}
	chat.turns = kept
	// A reconnect can miss the terminal socket event. The journal does not
	// contain ephemeral progress frames, but those rows may still be visible.
	for i, m := range chat.messages {
		if m.Tag != "tool_feedback" || m.ToolCard == nil || m.ToolCard.State != "run" || !chat.settled(m.TurnID) {
			continue
		}
		chat.setToolState(i, activityEndState(kept[m.TurnID].Status, m.Tag))
	}
}
