package a2ui

import (
	"errors"
	"slices"
)

// Replay builds a private view from committed revisions. Only the final
// active set needs a render plan and validation before publication.
type Replay struct {
	view Snapshot
}

func (r *Replay) Append(d *Delta) error {
	if d == nil || d.Epoch == "" {
		return nil
	}
	s := &r.view
	s.Epoch, s.Sequence = d.Epoch, d.Sequence
	if len(d.Deleted)+len(d.Evicted) != 0 {
		s.Cards = slices.DeleteFunc(s.Cards, func(c Card) bool {
			id := c.Surface.InstanceID
			return slices.Contains(d.Deleted, id) || slices.Contains(d.Evicted, id)
		})
	}
	for _, card := range d.Created {
		if card.Surface == nil || card.Surface.InstanceID == "" || len(s.Cards) >= MaxSurfaces {
			return errors.New("a2ui: invalid saved card")
		}
		s.Cards = append(s.Cards, card)
	}
	for _, card := range d.Updated {
		if card.Surface == nil {
			return errors.New("a2ui: missing card revision")
		}
		// A truncated log may start with an update. It cannot recreate a
		// missing card or attach a retired instance to a reused surface ID.
		if i := s.index(card.Surface.ID); i >= 0 && s.Cards[i].Surface.InstanceID == card.Surface.InstanceID {
			s.Cards[i] = card
		}
	}
	return nil
}

// Snapshot consumes the privately owned revisions once.
func (r *Replay) Snapshot() (Snapshot, error) {
	s := r.view
	r.view = Snapshot{}
	return RestoreSnapshot(s)
}

// Retain projects an edit of the conversation onto its card stream. The
// creating message owns a card's position. Later edits and retirements
// belong to that instance even if their surrounding messages were compacted.
// The caller owns d (it was just decoded from the journal).
func (r *Replay) Retain(d *Delta, keepCreations bool) error {
	if d == nil || d.Epoch == "" {
		return nil
	}
	missing := func(id string) bool {
		return !slices.ContainsFunc(r.view.Cards, func(card Card) bool { return card.Surface.InstanceID == id })
	}
	if !keepCreations {
		d.Created = nil
	}
	d.Deleted = slices.DeleteFunc(d.Deleted, missing)
	d.Evicted = slices.DeleteFunc(d.Evicted, missing)
	d.Updated = slices.DeleteFunc(d.Updated, func(card Card) bool {
		return card.Surface != nil && missing(card.Surface.InstanceID)
	})
	return r.Append(d)
}
