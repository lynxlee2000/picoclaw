package transcript

import (
	"errors"
	"maps"
	"slices"

	"github.com/sipeed/picoclaw/pkg/a2ui"
)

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

func (p *DeliveryIndex) Append(position int, r Record) error {
	d := r.Presentation
	if d == nil {
		return nil
	}
	if d.Epoch == "" {
		if row, visible := r.ForTranscript(position); visible {
			p.Rows = append(p.Rows, row)
		}
		return nil
	}
	if p.anchors == nil {
		p.anchors = make(map[string]int)
	}
	p.Epoch, p.Sequence = d.Epoch, d.Sequence
	for _, id := range d.Deleted {
		p.retire(id, true)
	}
	for _, id := range d.Archived {
		p.retire(id, false)
	}
	for _, surface := range d.Surfaces {
		id := surface.SurfaceID
		if !surface.Created {
			if i, ok := p.anchors[id]; ok {
				p.Rows[i].Content = surface.Fallback
				if old := p.Rows[i].Surface; old != nil {
					surface.Remember(*old)
				}
				p.Rows[i].Surface = &surface.Surface
			}
			continue
		}
		if _, exists := p.anchors[id]; id == "" || exists || len(p.anchors) >= a2ui.MaxSurfaces {
			return errors.New("invalid surface creation in session")
		}
		p.anchors[id] = len(p.Rows)
		p.Rows = append(p.Rows, surfaceRow(position, r.Message, r.TurnID, surface.Surface))
	}
	return nil
}

func (p *DeliveryIndex) retire(id string, deleted bool) {
	if index, ok := p.anchors[id]; ok {
		delete(p.anchors, id)
		row := &p.Rows[index]
		row.SurfaceID = ""
		row.Surface = nil
		if deleted {
			row.Content = ""
		}
	}
}

// Cursor identifies the final committed surface state independent of page bounds.
type Cursor struct {
	Epoch    string
	Sequence uint64
}
