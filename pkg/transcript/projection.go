package transcript

import (
	"errors"
	"maps"
	"slices"

	"github.com/sipeed/picoclaw/pkg/a2ui"
)

// Text clients and search need only these fields, without control trees or private data.
type caption struct {
	Surface struct {
		InstanceID string `json:"instanceId"`
	} `json:"surface"`
	Fallback string `json:"fallback"`
}

// CaptionRecord is the lightweight counterpart of Record.
type CaptionRecord logEntry[caption]

// DeliveryIndex resolves later edits at their original creation positions.
// Ordinary messages can then be streamed without retaining them in memory.
type DeliveryIndex struct {
	Cursor
	Rows    []Row
	anchors map[string]int
}

func (p *DeliveryIndex) Clone() DeliveryIndex {
	return DeliveryIndex{Cursor: p.Cursor, Rows: slices.Clone(p.Rows), anchors: maps.Clone(p.anchors)}
}

// ForTranscript returns plain deliveries and model rows. Card rows use
// the delivery index to resolve later revisions at the original position.
func (r CaptionRecord) ForTranscript(index int) (Row, bool) {
	rec := Record{ID: r.ID, Message: r.Message, ModelOnly: r.ModelOnly, Split: r.Split, ToolState: r.ToolState}
	if r.Delivery != nil {
		if r.Delivery.Epoch != "" {
			return Row{}, false
		}
		rec.Delivery = &a2ui.Delta{}
	}
	return rec.ForTranscript(index)
}

func (p *DeliveryIndex) Append(position int, r CaptionRecord) error {
	d := r.Delivery
	if d == nil {
		return nil
	}
	if d.Epoch == "" {
		p.Rows = append(p.Rows, Row{ID: r.ID, Index: position, Message: r.Message, Delivery: true})
		return nil
	}
	if p.anchors == nil {
		p.anchors = make(map[string]int)
	}
	p.Epoch, p.Sequence = d.Epoch, d.Sequence
	for _, id := range d.Deleted {
		p.retire(id, true)
	}
	for _, id := range d.Evicted {
		p.retire(id, false)
	}
	for _, card := range d.Created {
		id := card.Surface.InstanceID
		if _, exists := p.anchors[id]; id == "" || exists || len(p.anchors) >= a2ui.MaxSurfaces {
			return errors.New("invalid card creation in session")
		}
		p.anchors[id] = len(p.Rows)
		p.Rows = append(p.Rows, cardRow(position, r.Message, id, card.Fallback))
	}
	for _, card := range d.Updated {
		if index, ok := p.anchors[card.Surface.InstanceID]; ok {
			p.Rows[index].Content = card.Fallback
		}
	}
	return nil
}

func (p *DeliveryIndex) retire(id string, deleted bool) {
	if index, ok := p.anchors[id]; ok {
		delete(p.anchors, id)
		row := &p.Rows[index]
		row.CardID = ""
		if deleted {
			row.Content = ""
		}
	}
}

// Cursor identifies the final committed card state independent of page bounds.
type Cursor struct {
	Epoch    string
	Sequence uint64
}
