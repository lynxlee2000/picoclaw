// Package transcript defines the two projections of a session log. Model
// messages and client deliveries share one order but have different audiences.
package transcript

import (
	"crypto/rand"
	"strings"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

func PartID(recordID, part string) string {
	if recordID == "" {
		return ""
	}
	return recordID + ":" + part
}

// Both full replay and transcript indexing decode the same record shape.
type logEntry[T any] struct {
	Generation string           `json:"journal_generation,omitempty"`
	Delivery   *a2ui.Changes[T] `json:"delivery,omitempty"`
	ID         string           `json:"record_id,omitempty"`
	ModelOnly  bool             `json:"model_only,omitempty"`
	Split      bool             `json:"split_on_marker,omitempty"`
	ToolState  string           `json:"tool_state,omitempty"`
	protocoltypes.Message
}

// Record is one JSONL entry with full card revisions.
type Record logEntry[a2ui.Card]

// HistoryEdit describes a compaction in source message coordinates.
// Messages contains the retained history after dropping [Start, End).
// SourceCount rejects a concurrent append, including during a summary call.
// Start == End describes an in-place prune of tool results.
type HistoryEdit struct {
	// Replace installs a checkpoint instead of selecting a source range.
	// A non-nil Summary is committed with the same journal generation.
	Replace     bool
	Summary     *string
	SourceCount int
	Start, End  int
	Messages    []protocoltypes.Message
}

// Entry is a stored model message. Only Message crosses the provider
// boundary. Identity, visibility and execution status belong to the journal.
type Entry struct {
	protocoltypes.Message
	ID        string
	ToolState string
	ModelOnly bool
	Split     bool
}

func (e Entry) Record() Record {
	if e.ID == "" {
		e.ID = rand.Text()
	}
	return Record{
		Message: e.Message, ID: e.ID, ModelOnly: e.ModelOnly, ToolState: e.ToolState,
		Split: e.Split && e.Role == "assistant" && strings.Contains(e.Content, MessageSplitMarker),
	}
}

func ModelRecord(msg protocoltypes.Message) Record {
	return Entry{Message: msg}.Record()
}

func (r Record) ForModel() (protocoltypes.Message, bool) {
	if r.Delivery != nil {
		return protocoltypes.Message{}, false
	}
	return r.Message, true
}

// ToolVisible reports whether the call has its own row in addition to its delivery.
func ToolVisible(name string) bool { return name != "render_ui" }

// Row keeps the stored record position, including invisible records. Thus a
// page cursor or fork position is independent of formatting and client type.
type Row struct {
	protocoltypes.Message
	ID        string
	Index     int
	CardID    string
	Delivery  bool
	Split     bool
	ToolState string
}

// ForTranscript applies visibility before a record leaves session storage.
// A private acknowledgement can carry public attachments. The model's
// acknowledgement text, form input and private reasoning stay internal.
func (r Record) ForTranscript(index int) (Row, bool) {
	if r.Delivery != nil && r.Delivery.Epoch != "" {
		return Row{}, false
	}
	m := r.Message
	if r.ModelOnly {
		if m.Role != "assistant" || len(m.Attachments) == 0 && len(m.Media) == 0 {
			return Row{}, false
		}
		m = protocoltypes.Message{
			Role: m.Role, ModelName: m.ModelName, CreatedAt: m.CreatedAt,
			Attachments: m.Attachments, Media: m.Media, Usage: m.Usage,
		}
	}
	return Row{
		Message:   m,
		ID:        r.ID,
		Index:     index,
		ToolState: r.ToolState,
		Split:     r.Split,
		Delivery:  r.Delivery != nil,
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
	if r.Delivery != nil {
		for _, card := range r.Delivery.Created {
			if card.Surface != nil && a2ui.CardMessageID(card.Surface.InstanceID) == id {
				return cardRow(index, r.Message, card.Surface.InstanceID, card.Fallback), true
			}
		}
	}
	return Row{}, false
}

func cardRow(index int, msg protocoltypes.Message, id, fallback string) Row {
	row := Row{ID: a2ui.CardMessageID(id), CardID: id, Index: index, Message: msg, Delivery: true}
	row.Content = fallback
	return row
}

// Output is the input to one atomic delivery. Empty operations deliver text.
type Output struct {
	Attachments []protocoltypes.Attachment
	ID          string
	Text        string
	CreatedAt   time.Time
	Operations  []a2ui.ServerMessage
}

// Commit binds a published view to the exact delta that produced it.
// A read has no delta.
type Commit struct {
	a2ui.Snapshot
	Delta *a2ui.Delta `json:"-"`
}

func (out Output) Apply(previous a2ui.Snapshot) (a2ui.Snapshot, Record, error) {
	record := Record{ID: out.ID, Message: protocoltypes.Message{Role: "assistant", CreatedAt: &out.CreatedAt}}
	if record.ID == "" {
		record.ID = rand.Text()
	}
	if len(out.Operations) == 0 {
		record.Content = out.Text
		record.Attachments = out.Attachments
		record.Delivery = &a2ui.Delta{}
		return previous, record, nil
	}
	next, delta, err := previous.Apply(out.Operations, out.Text, out.CreatedAt)
	if err != nil {
		return previous, Record{}, err
	}
	record.Delivery = delta
	return next, record, nil
}

// Rollback records a new cursor without a visible row or any abandoned data.
// The next batch must not reuse a revision that was already sent to clients.
func Rollback(published *a2ui.Delta) Record {
	return Record{
		ID:       rand.Text(),
		Delivery: &a2ui.Delta{Epoch: published.Epoch, Sequence: published.Sequence + 1},
		Message:  protocoltypes.Message{Role: "assistant"},
	}
}

// Rekey detaches a private copy of a log prefix from the source conversation.
// Neither a delayed action nor a live-frame cursor can cross a fork.
func Rekey(records []Record) {
	ids := make(map[string]string)
	epoch := rand.Text()
	remap := func(id string) string {
		if ids[id] == "" {
			ids[id] = rand.Text()
		}
		return ids[id]
	}
	for i := range records {
		r := &records[i]
		r.ID = rand.Text()
		d := r.Delivery
		if d == nil || d.Epoch == "" {
			continue
		}
		d.Epoch = epoch
		for _, cards := range [][]a2ui.Card{d.Created, d.Updated} {
			for _, c := range cards {
				if c.Surface != nil {
					c.Surface.InstanceID = remap(c.Surface.InstanceID)
				}
			}
		}
		for _, removed := range [][]string{d.Deleted, d.Evicted} {
			for j, id := range removed {
				removed[j] = remap(id)
			}
		}
	}
}
