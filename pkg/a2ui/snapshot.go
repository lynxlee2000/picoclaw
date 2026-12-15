package a2ui

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

var ErrStaleAction = errors.New("a2ui: this card has expired")

// Snapshot is the last committed presentation state of a chat. It is
// independent of model history, so restoring it cannot execute a tool.
type Snapshot struct {
	Epoch    string `json:"epoch,omitempty"`
	Sequence uint64 `json:"sequence"`
	Cards    []Card `json:"cards"`
}

type Card struct {
	encodedBytes int       // reusable while the revision and fallback are unchanged
	Surface      *Surface  `json:"surface"`
	Fallback     string    `json:"fallback,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
	CreatedSeq   uint64    `json:"createdSeq"`
}

func (s Snapshot) index(id string) int {
	return slices.IndexFunc(s.Cards, func(c Card) bool { return c.Surface.ID == id })
}

func (s Snapshot) Has(id string) bool { return s.index(id) >= 0 }

func (s Snapshot) surface(id, instance string) *Surface {
	idx := s.index(id)
	if idx < 0 || instance == "" || s.Cards[idx].Surface.InstanceID != instance {
		return nil
	}
	return s.Cards[idx].Surface
}

func (s Snapshot) Current(id, instance string) bool { return s.surface(id, instance) != nil }

// AtRevision binds an interaction to the exact tree and data the user saw.
func (s Snapshot) AtRevision(id, instance string, revision uint64) bool {
	surface := s.surface(id, instance)
	return surface != nil && revision != 0 && surface.Revision == revision
}

// Changes describes the net effect of a batch. History readers can decode
// just the identifiers and fallback of each revision using the same schema.
type Changes[T any] struct {
	Epoch    string   `json:"epoch"`
	Sequence uint64   `json:"sequence"`
	Created  []T      `json:"created,omitempty"`
	Updated  []T      `json:"updated,omitempty"`
	Deleted  []string `json:"deleted,omitempty"`
	Evicted  []string `json:"evicted,omitempty"`
}

// Delta contains the complete changed cards. Deleted cards lose their
// rows. Evicted cards keep their last text in the same position.
type Delta = Changes[Card]

// CardMessageID is stable across live frames, history and text clients.
func CardMessageID(instance string) string { return "card:" + instance }

// Apply publishes a new snapshot only after the entire batch passes validation.
// Data updates copy the modified pointer path. Component maps and ordering are
// detached once per changed card, and unchanged cards retain their identity.
func (s Snapshot) Apply(msgs []ServerMessage, fallback string, created time.Time) (Snapshot, *Delta, error) {
	if err := ValidateMessages(msgs); err != nil {
		return s, nil, err
	}
	if len(fallback) > MaxDataBytes {
		return s, nil, LimitError("fallback text bytes", len(fallback), MaxDataBytes)
	}
	next := Snapshot{Epoch: s.Epoch, Sequence: s.Sequence + 1, Cards: slices.Clone(s.Cards)}
	if next.Epoch == "" {
		next.Epoch = rand.Text()
	}
	delta := &Delta{Epoch: next.Epoch, Sequence: next.Sequence}
	changed := make(map[string]*Surface)
	// Keep retired IDs reserved for the entire batch. A new card must never
	// acquire an old card's row, draft or already-issued action.
	var instances map[string]bool
	for _, msg := range msgs {
		id := msg.SurfaceID()
		idx := next.index(id)
		if idx >= 0 && msg.CreateSurface != nil {
			return s, nil, fmt.Errorf("a2ui: surface %q already exists, update or delete it first", id)
		}
		switch {
		case msg.DeleteSurface != nil:
			if idx >= 0 {
				if card := next.Cards[idx]; card.CreatedSeq != next.Sequence {
					delta.Deleted = append(delta.Deleted, card.Surface.InstanceID)
				}
				next.Cards = slices.Delete(next.Cards, idx, idx+1)
			}
			delete(changed, id)
			continue
		case msg.CreateSurface != nil:
			if instances == nil {
				instances = make(map[string]bool, len(s.Cards)+1)
				for _, previous := range s.Cards {
					instances[previous.Surface.InstanceID] = true
				}
			}
			card := Card{Surface: &Surface{}, CreatedAt: created, CreatedSeq: next.Sequence}
			idx = len(next.Cards)
			next.Cards = append(next.Cards, card)
			changed[id] = card.Surface
		case idx < 0:
			return s, nil, fmt.Errorf("a2ui: unknown surface %q", id)
		case changed[id] == nil:
			updated := *next.Cards[idx].Surface
			updated.Components = maps.Clone(updated.Components)
			updated.Order = slices.Clone(updated.Order)
			changed[id] = &updated
			next.Cards[idx].Surface = &updated
		}
		if err := changed[id].applyValidated(msg); err != nil {
			return s, nil, err
		}
		if msg.CreateSurface != nil {
			instance := changed[id].InstanceID
			if instances[instance] {
				return s, nil, errors.New("a2ui: duplicate surface instance")
			}
			instances[instance] = true
		}
		next.Cards[idx].encodedBytes = 0
		if fallback != "" {
			next.Cards[idx].Fallback = fallback
		}
	}
	// Report only final revisions, in the same order as the snapshot.
	for _, card := range next.Cards {
		surface := card.Surface
		if changed[surface.ID] == nil {
			continue
		}
		// Controls are published once per batch. Binding the revision to the
		// committed sequence also prevents reuse after a history rollback.
		surface.Revision = next.Sequence
		if card.CreatedSeq == next.Sequence {
			delta.Created = append(delta.Created, card)
		} else {
			delta.Updated = append(delta.Updated, card)
		}
		if err := surface.prepare(); err != nil {
			return s, nil, err
		}
		if err := checkSize("surface", surface, MaxBatchBytes); err != nil {
			return s, nil, err
		}
	}
	if err := trimSnapshot(&next, changed, delta); err != nil {
		return s, nil, err
	}
	return next, delta, nil
}

// Measure each immutable revision only once. Avoid marshaling the whole
// snapshot when computing the limit or restoring a long conversation.
func (s Snapshot) encodedSize() (int, error) {
	header := s
	header.Cards = []Card{}
	raw, err := json.Marshal(header)
	if err != nil {
		return 0, err
	}
	count := len(s.Cards)
	size := len(raw) + max(0, count-1) // array separators
	for i := range s.Cards {
		card := &s.Cards[i]
		if card.encodedBytes == 0 {
			data, err := json.Marshal(card)
			if err != nil {
				return 0, err
			}
			card.encodedBytes = len(data)
		}
		size += card.encodedBytes
	}
	return size, nil
}

// Evict in creation order, never dropping a card written by this batch.
// Both peers run this after applying the same operations, independent of the
// local clock.
func trimSnapshot(s *Snapshot, changed map[string]*Surface, delta *Delta) error {
	if len(changed) > MaxSurfaces {
		return LimitError("cards changed in one batch", len(changed), MaxSurfaces)
	}
	size, err := s.encodedSize()
	if err != nil {
		return err
	}
	count := len(s.Cards)
	if count <= MaxSurfaces && size <= MaxSnapshotBytes {
		return nil
	}
	keep := s.Cards[:0]
	for _, card := range s.Cards {
		if (count > MaxSurfaces || size > MaxSnapshotBytes) && changed[card.Surface.ID] == nil {
			delta.Evicted = append(delta.Evicted, card.Surface.InstanceID)
			count--
			size -= card.encodedBytes + 1
			continue
		}
		keep = append(keep, card)
	}
	if size > MaxSnapshotBytes {
		return LimitError("snapshot bytes for updated cards", size, MaxSnapshotBytes)
	}
	clear(s.Cards[len(keep):])
	s.Cards = keep
	return nil
}

// DecodeSnapshot validates both disk and wire snapshots before publication.
func DecodeSnapshot(data []byte) (Snapshot, error) {
	var s Snapshot
	if len(data) == 0 {
		return s, nil
	}
	if len(data) > MaxSnapshotBytes {
		return s, LimitError("snapshot bytes", len(data), MaxSnapshotBytes)
	}
	if err := json.Unmarshal(data, &s); err != nil {
		return Snapshot{}, err
	}
	return RestoreSnapshot(s)
}

// RestoreSnapshot checks a decoded, privately owned snapshot before publication.
func RestoreSnapshot(s Snapshot) (Snapshot, error) {
	if (s.Epoch == "") != (s.Sequence == 0) {
		return Snapshot{}, errors.New("a2ui: inconsistent snapshot cursor")
	}
	if len(s.Epoch) > MaxIDBytes {
		return Snapshot{}, LimitError("epoch bytes", len(s.Epoch), MaxIDBytes)
	}
	if len(s.Cards) > MaxSurfaces {
		return Snapshot{}, LimitError("snapshot cards", len(s.Cards), MaxSurfaces)
	}
	seen := make(map[string]bool)
	instances := make(map[string]bool)
	for _, card := range s.Cards {
		surface := card.Surface
		if surface == nil || card.CreatedSeq == 0 || surface.Revision < card.CreatedSeq ||
			surface.Revision > s.Sequence {
			return Snapshot{}, errors.New("a2ui: invalid snapshot revision")
		}
		if surface.ID == "" || len(surface.ID) > MaxIDBytes || seen[surface.ID] ||
			surface.InstanceID == "" || len(surface.InstanceID) > MaxIDBytes || instances[surface.InstanceID] {
			return Snapshot{}, errors.New("a2ui: missing or duplicate snapshot identity")
		}
		if len(surface.Order) != len(surface.Components) {
			return Snapshot{}, errors.New("a2ui: invalid snapshot component order")
		}
		if len(surface.Components) > MaxComponents {
			return Snapshot{}, LimitError("components", len(surface.Components), MaxComponents)
		}
		if len(card.Fallback) > MaxDataBytes {
			return Snapshot{}, LimitError("fallback text bytes", len(card.Fallback), MaxDataBytes)
		}
		if surface.Version != Version || surface.CatalogID != "" && !knownCatalog(surface.CatalogID) {
			return Snapshot{}, errors.New("a2ui: invalid snapshot version or catalog")
		}
		if err := checkValue(surface.Metadata, 0); err != nil {
			return Snapshot{}, err
		}
		seen[surface.ID] = true
		instances[surface.InstanceID] = true
		ordered := make(map[string]bool)
		for _, key := range surface.Order {
			component, ok := surface.Components[key]
			if !ok || key == "" || len(key) > MaxIDBytes || ordered[key] || component.ID != key ||
				component.Component == "" {
				return Snapshot{}, errors.New("a2ui: invalid snapshot component")
			}
			ordered[key] = true
			if err := validateCatalogs([]Component{component}, surface.CatalogID); err != nil {
				return Snapshot{}, err
			}
			if err := validateComponents([]Component{component}); err != nil {
				return Snapshot{}, err
			}
		}
		if err := checkValue(surface.Data, 0); err != nil {
			return Snapshot{}, err
		}
		if err := checkSize("data model", surface.Data, MaxDataBytes); err != nil {
			return Snapshot{}, err
		}
		if err := checkSize("surface", surface, MaxBatchBytes); err != nil {
			return Snapshot{}, err
		}
		if err := surface.prepare(); err != nil {
			return Snapshot{}, err
		}
	}
	size, err := s.encodedSize()
	if err != nil {
		return Snapshot{}, err
	}
	if size > MaxSnapshotBytes {
		return Snapshot{}, LimitError("snapshot bytes", size, MaxSnapshotBytes)
	}
	return s, nil
}

// CheckEvent verifies the event envelope and its source instance.
func (s Snapshot) CheckEvent(event ClientMessage) error {
	if event.Action == nil || event.Error != nil || event.Version != Version {
		return ErrStaleAction
	}
	return s.CheckAction(event.Action)
}

// CheckAction also checks reachability. Replacing the root can retire a button
// even when its component definition still exists in the surface's catalog.
func (s Snapshot) CheckAction(action *ClientAction) error {
	if action == nil {
		return ErrStaleAction
	}
	surface := s.surface(action.SurfaceID, action.InstanceID)
	if surface == nil || surface.plan == nil || action.Revision == 0 || surface.Revision != action.Revision {
		return ErrStaleAction
	}
	for _, fields := range surface.plan.actions[eventKey{action.SourceComponentID, action.Name}] {
		matches := true
		for k, want := range fields {
			if got, ok := action.Context[k].(string); !ok || got != want {
				matches = false
				break
			}
		}
		if matches {
			return nil
		}
	}
	return ErrStaleAction
}
