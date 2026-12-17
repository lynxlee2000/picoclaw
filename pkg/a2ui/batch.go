package a2ui

import (
	"crypto/rand"
	"slices"
)

// Batch is an indivisible presentation. A sender supplies the text alongside
// the batch so it follows the same redaction path as any other chat text.
// An empty batch requests delivery of only that text.
type Batch struct {
	Operations []ServerMessage
	// PreviewID links this committed batch to an ephemeral streaming preview so
	// clients can replace the preview row in place without visual flicker.
	PreviewID string
}

const PresentationType = "a2ui"

func (*Batch) PresentationType() string { return PresentationType }

// WithFreshInstances assigns trusted identities at the gateway boundary.
// Never mutate tool arguments or accept a model-supplied instance ID.
func (b *Batch) WithFreshInstances() Batch {
	fresh := Batch{Operations: slices.Clone(b.Operations), PreviewID: b.PreviewID}
	for i, op := range b.Operations {
		if op.CreateSurface != nil {
			create := *op.CreateSurface
			create.InstanceID = rand.Text()
			fresh.Operations[i].CreateSurface = &create
		}
	}
	return fresh
}

// CreatesOnly reports whether every operation is part of a new card.
// A mixed batch touching an existing card must keep it intact on failure.
func (b *Batch) CreatesOnly() bool {
	created := make(map[string]bool)
	for _, op := range b.Operations {
		id := op.SurfaceID()
		if op.CreateSurface != nil {
			created[id] = true
		}
		if !created[id] || op.DeleteSurface != nil {
			return false
		}
	}
	return len(created) > 0
}
