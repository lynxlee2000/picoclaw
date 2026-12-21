// Package transcript defines the two projections of a session log. Model
// messages and client deliveries share one order but have different audiences.
package transcript

import (
	"crypto/rand"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

func PartID(recordID, part string) string {
	if recordID == "" {
		return ""
	}
	return recordID + ":" + part
}

// TurnStatus belongs to the journal and the chat protocol, never to a
// provider message. Intermediate entries have no terminal status.
type TurnStatus string

const (
	TurnCompleted TurnStatus = "completed"
	TurnStopped   TurnStatus = "stopped"
	TurnFailed    TurnStatus = "failed"
)

// Both full replay and transcript indexing decode the same record shape.
type logEntry[T any] struct {
	Generation        string            `json:"journal_generation,omitempty"`
	Presentation      *genui.Changes[T] `json:"presentation,omitempty"`
	ID                string            `json:"record_id,omitempty"`
	TurnID            string            `json:"turn_id,omitempty"`
	TurnStatus        TurnStatus        `json:"turn_status,omitempty"`
	CancelledInputIDs []string          `json:"cancelled_input_ids,omitempty"`
	ModelOnly         bool              `json:"model_only,omitempty"`
	Split             bool              `json:"split_on_marker,omitempty"`
	ToolState         string            `json:"tool_state,omitempty"`
	Steered           bool              `json:"steered,omitempty"`
	protocoltypes.Message
}

// Record is one JSONL entry with full card revisions.
type Record logEntry[genui.Item]

// HistoryEdit describes a compaction in source message coordinates.
// Messages contains the retained model history after dropping [Start, End).
// Compaction archives public chat bodies and keeps live GenUI cards and
// canvases in the display transcript while shrinking model context.
// SourceCount rejects a concurrent append, including during a summary call.
// Start == End describes an in-place prune of tool results or card revert.
type HistoryEdit struct {
	// Replace installs a checkpoint instead of selecting a source range.
	// A non-nil Summary is committed with the same journal generation.
	Replace     bool
	Summary     *string
	SourceCount int
	Start, End  int
	Messages    []protocoltypes.Message
	// Revert card revisions published after this many model messages. An
	// interrupted turn keeps its conversation, but not tentative controls.
	RevertCardsAfter *int
}

// Entry is a stored model message. Only Message crosses the provider
// boundary. Identity, visibility and execution status belong to the journal.
type Entry struct {
	protocoltypes.Message
	ID                string
	TurnID            string
	TurnStatus        TurnStatus
	CancelledInputIDs []string
	ToolState         string
	Steered           bool
	ModelOnly         bool
	Split             bool
}

// The model sees the stop boundary even when no answer text was produced.
// The client receives the partial text and a structured status instead.
const stopNote = "[The user stopped this turn. Work may be incomplete. Follow the latest request and verify uncertain effects before repeating any action.]"
const cardStopNote = "[Any temporary UI changes from this turn were reverted. Earlier render_card receipts do not describe the current cards.]"

func StoppedReply(id, partial string, revertCards bool) Entry {
	if strings.TrimSpace(partial) != "" {
		partial += "\n\n"
	} else {
		partial = ""
	}
	if revertCards {
		partial += cardStopNote + "\n\n"
	}
	return Entry{
		ID: id, TurnStatus: TurnStopped,
		Message: protocoltypes.Message{Role: "assistant", Content: partial + stopNote},
	}
}

func (e Entry) Record() Record {
	if e.ID == "" {
		e.ID = rand.Text()
	}
	r := Record{
		Message: e.Message, ID: e.ID, TurnID: e.TurnID, ModelOnly: e.ModelOnly, ToolState: e.ToolState,
		TurnStatus: e.TurnStatus, CancelledInputIDs: e.CancelledInputIDs, Steered: e.Steered,
		Split: e.Split && e.Role == "assistant" && strings.Contains(e.Content, MessageSplitMarker),
	}
	if e.TurnStatus == TurnFailed {
		// A failed provider call has no assistant reply. Store the outcome
		// as a display-only record without adding a message to the prompt.
		r.Presentation = &genui.Delta{}
	}
	return r
}

func ModelRecord(msg protocoltypes.Message) Record {
	return Entry{Message: msg}.Record()
}

func (r Record) ForModel() (protocoltypes.Message, bool) {
	if r.Presentation != nil {
		return protocoltypes.Message{}, false
	}
	return r.Message, true
}

// ToolDetailsVisible protects card and canvas source code. Their public
// invocation and outcome still belong to the run, like other tools.
func ToolDetailsVisible(name string) bool { return name != "render_card" && name != "render_canvas" }

// Row keeps the stored record position, including invisible records. Thus a
// page cursor or fork position is independent of formatting and client type.
type Row struct {
	protocoltypes.Message
	ID                string
	TurnID            string
	TurnStatus        TurnStatus
	CancelledInputIDs []string
	Index             int
	CardID            string
	Presentation      bool
	Steered           bool
	Split             bool
	ToolState         string
}

// ForTranscript applies visibility before a record leaves session storage.
// A private acknowledgement can carry public attachments. The model's
// acknowledgement text, form input and private reasoning stay internal.
func (r Record) ForTranscript(index int) (Row, bool) {
	return logEntry[genui.Item](r).forTranscript(index)
}

func (r logEntry[T]) forTranscript(index int) (Row, bool) {
	if r.Presentation != nil && r.Presentation.Epoch != "" {
		return Row{}, false
	}
	m := r.Message
	// The private suffix is never display text, even in a damaged record.
	if m.Role == "assistant" && strings.HasSuffix(m.Content, stopNote) {
		m.Content = strings.TrimSuffix(m.Content, stopNote)
		m.Content = strings.TrimSuffix(m.Content, cardStopNote+"\n\n")
		m.Content = strings.TrimSuffix(m.Content, "\n\n")
	}
	if r.ModelOnly {
		// A tool may have delivered the files or card in a separate row.
		// Keep terminal metadata without exposing its private acknowledgement.
		if m.Role != "assistant" || r.TurnStatus == "" && len(m.Attachments) == 0 && len(m.Media) == 0 {
			return Row{}, false
		}
		m = protocoltypes.Message{
			Role: m.Role, ModelName: m.ModelName, CreatedAt: m.CreatedAt,
			Attachments: m.Attachments, Media: m.Media, Usage: m.Usage,
		}
	}
	return Row{
		Message:           m,
		ID:                r.ID,
		TurnID:            r.TurnID,
		TurnStatus:        r.TurnStatus,
		Steered:           r.Steered,
		CancelledInputIDs: r.CancelledInputIDs,
		Index:             index,
		ToolState:         r.ToolState,
		Split:             r.Split,
		Presentation:      r.Presentation != nil,
	}, true
}

// OriginalRow resolves a selection against its source record. A card can
// have a different caption today than it had at the selected fork point.
func (r Record) OriginalRow(index int, id string) (Row, bool) {
	if row, ok := r.ForTranscript(index); ok {
		if row.Split {
			for j, text := range SplitByMarker(row.Content) {
				if SegmentID(row.ID, j) == id {
					row.ID, row.Content = id, text
					return row, true
				}
			}
		}
		return row, row.ID == id
	}
	if r.Presentation != nil {
		for _, card := range r.Presentation.Created {
			if genui.CardMessageID(card.InstanceID) == id {
				return cardRow(index, r.Message, r.TurnID, card.InstanceID, card.Fallback), true
			}
		}
	}
	return Row{}, false
}

func cardRow(index int, msg protocoltypes.Message, turnID, id, fallback string) Row {
	row := Row{ID: genui.CardMessageID(id), TurnID: turnID, CardID: id, Index: index, Message: msg, Presentation: true}
	row.Content = fallback
	return row
}

// Output is the input to one atomic delivery. Empty operations deliver text.
type Output struct {
	CheckUpdate func(genui.Item) error `json:"-"`
	Attachments []protocoltypes.Attachment
	ID          string
	TurnID      string
	Text        string
	CreatedAt   time.Time
	Operations  []genui.Op
}

// Commit binds a published view to the exact delta that produced it.
// A read has no delta.
type Commit struct {
	genui.Snapshot
	Delta *genui.Delta `json:"-"`
}

func (out Output) Apply(previous genui.Snapshot) (genui.Snapshot, Record, error) {
	record := Record{ID: out.ID, TurnID: out.TurnID, Message: protocoltypes.Message{Role: "assistant", CreatedAt: &out.CreatedAt}}
	if record.ID == "" {
		record.ID = rand.Text()
	}
	if len(out.Operations) == 0 {
		record.Content = out.Text
		record.Attachments = out.Attachments
		record.Presentation = &genui.Delta{}
		return previous, record, nil
	}
	next, delta, err := previous.Apply(out.Operations, out.Text, out.CreatedAt)
	if err != nil {
		return previous, Record{}, err
	}
	if out.CheckUpdate != nil {
		for _, item := range delta.Updated {
			if err := out.CheckUpdate(item); err != nil {
				return previous, Record{}, err
			}
		}
	}
	record.Presentation = delta
	return next, record, nil
}

// Rollback records a new cursor without a visible row or any abandoned data.
// The next batch must not reuse a revision that was already sent to clients.
func Rollback(published *genui.Delta) Record {
	return Record{
		ID:           rand.Text(),
		Presentation: &genui.Delta{Epoch: published.Epoch, Sequence: published.Sequence + 1},
		Message:      protocoltypes.Message{Role: "assistant"},
	}
}

// Rekey detaches a private copy of a log prefix from the source conversation.
// Neither a delayed action nor a live-frame cursor can cross a fork.
func Rekey(records []Record) {
	ids := make(map[string]string)
	turns := make(map[string]string)
	epoch := rand.Text()
	remap := func(id string) string {
		if ids[id] == "" {
			ids[id] = rand.Text()
		}
		return ids[id]
	}
	for i := range records {
		r := &records[i]
		r.CancelledInputIDs = nil // local drafts never follow a fork
		// A turn is keyed by its initiating record. Preserve that equality
		// and keep injected inputs distinct, even for a partial prefix.
		root := r.TurnID != "" && r.ID == r.TurnID
		if r.TurnID != "" {
			if turns[r.TurnID] == "" {
				turns[r.TurnID] = rand.Text()
			}
			r.TurnID = turns[r.TurnID]
		}
		if root {
			r.ID = r.TurnID
		} else {
			r.ID = rand.Text()
		}
		d := r.Presentation
		if d == nil || d.Epoch == "" {
			continue
		}
		d.Epoch = epoch
		for _, cards := range [][]genui.Item{d.Created, d.Updated} {
			for j := range cards {
				cards[j].InstanceID = remap(cards[j].InstanceID)
			}
		}
		for _, removed := range [][]string{d.Deleted, d.Evicted} {
			for j, id := range removed {
				removed[j] = remap(id)
			}
		}
	}
}
