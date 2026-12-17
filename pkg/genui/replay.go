package genui

import (
	"errors"
	"slices"
)

// Replay builds a private view from committed revisions. Only the final
// active set needs full validation before publication.
type Replay struct {
	view Snapshot
}

func (r *Replay) Append(d *Delta) error {
	if d == nil || d.Epoch == "" {
		return nil
	}
	next := r.view
	if next.Epoch != "" && (d.Epoch != next.Epoch || d.Sequence <= next.Sequence) {
		return errors.New("genui: invalid replay cursor")
	}
	next.Items = slices.Clone(next.Items)
	s := &next
	s.Epoch, s.Sequence = d.Epoch, d.Sequence
	if len(d.Deleted)+len(d.Evicted) != 0 {
		s.Items = slices.DeleteFunc(s.Items, func(c Item) bool {
			id := c.InstanceID
			return slices.Contains(d.Deleted, id) || slices.Contains(d.Evicted, id)
		})
	}
	for _, card := range d.Created {
		if card.InstanceID == "" || len(s.Items) >= MaxItems {
			return errors.New("genui: invalid saved card")
		}
		s.Items = append(s.Items, card)
	}
	for _, card := range d.Updated {
		if card.InstanceID == "" {
			return errors.New("genui: missing card revision")
		}
		// A truncated log may start with an update. It cannot recreate a
		// missing card or attach a retired instance to a reused logical ID.
		if i := s.index(card.ID); i >= 0 && s.Items[i].InstanceID == card.InstanceID {
			s.Items[i] = card
		}
	}
	r.view = next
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
		return !slices.ContainsFunc(r.view.Items, func(card Item) bool { return card.InstanceID == id })
	}
	if !keepCreations {
		d.Created = nil
	}
	d.Deleted = slices.DeleteFunc(d.Deleted, missing)
	d.Evicted = slices.DeleteFunc(d.Evicted, missing)
	d.Updated = slices.DeleteFunc(d.Updated, func(card Item) bool {
		return missing(card.InstanceID)
	})
	return r.Append(d)
}
