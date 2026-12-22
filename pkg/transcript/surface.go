package transcript

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

// Activity stores only affected surfaces, each with a complete standard
// message stream. A page can recover the latest form without old component
// patches, private inputs or an active client.
type Activity struct {
	Archived []string        `json:"archived,omitempty"`
	Epoch    string          `json:"epoch,omitempty"`
	Sequence uint64          `json:"sequence,omitempty"`
	Surfaces []StoredSurface `json:"surfaces,omitempty"`
	Deleted  []string        `json:"deleted,omitempty"`
}
type StoredSurface struct {
	a2ui.Surface
	Created bool `json:"created,omitempty"`
}

func (out Output) Apply(previous a2ui.State) (a2ui.State, Record, error) {
	record := Record{ID: out.ID, TurnID: out.TurnID, Message: protocoltypes.Message{Role: "assistant", CreatedAt: &out.CreatedAt}, Presentation: &Activity{}}
	if record.ID == "" {
		record.ID = rand.Text()
	}
	if len(out.Messages) == 0 {
		record.Content = out.Text
		record.Attachments = out.Attachments
		return previous, record, nil
	}
	fallback := out.Fallback
	if fallback == "" {
		fallback = out.Text
	}
	// Retain the readable caption of the oldest untouched surface when a
	// newly created one fills the session budget.
	messages := out.Messages
	var archived []string
	created := map[string]bool{}
	needed := len(previous.Surfaces) - a2ui.MaxSurfaces
	touched := map[string]bool{}
	for _, raw := range messages {
		var envelope map[string]json.RawMessage
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return previous, Record{}, err
		}
		for k, v := range envelope {
			if k == "version" {
				continue
			}
			var header struct{ SurfaceID string }
			if err := json.Unmarshal(v, &header); err != nil {
				return previous, Record{}, err
			}
			touched[header.SurfaceID] = true
			switch k {
			case "createSurface":
				created[header.SurfaceID] = true
				needed++
			case "deleteSurface":
				needed--
			}
		}
	}
	if needed > 0 {
		initial := make([]a2ui.Message, 0, needed)
		for _, v := range previous.Surfaces {
			if touched[v.SurfaceID] {
				continue
			}
			raw, _ := json.Marshal(map[string]any{"version": "1.0", "deleteSurface": map[string]string{"surfaceId": v.SurfaceID}})
			initial = append(initial, raw)
			archived = append(archived, v.SurfaceID)
			if len(initial) == needed {
				break
			}
		}
		messages = append(initial, messages...)
	}
	next, err := previous.Apply(messages, fallback, out.MCP)
	// A completed remote task may be observed by both a watcher and a poll.
	// Compare canonical messages under the store lock. Never replay an old
	// create over a changed surface or issue new action credentials on a retry.
	if err != nil && out.MCP == nil && len(previous.Surfaces) > 0 {
		if candidate, e := (a2ui.State{}).Apply(out.Messages, fallback, nil); e == nil && len(candidate.Surfaces) > 0 && unchangedPeerSurfaces(previous, candidate.Surfaces) {
			return previous, Record{}, nil
		}
	}
	if err != nil {
		return previous, Record{}, err
	}
	next.Sequence = previous.Sequence + 1
	next.Epoch = previous.Epoch
	if next.Epoch == "" {
		next.Epoch = rand.Text()
	}
	a := record.Presentation
	a.Archived = archived
	a.Epoch, a.Sequence = next.Epoch, next.Sequence
	for _, v := range previous.Surfaces {
		if _, ok := next.Find(v.SurfaceID); (!ok || created[v.SurfaceID]) && !slices.Contains(archived, v.SurfaceID) {
			a.Deleted = append(a.Deleted, v.SurfaceID)
		}
	}
	for _, v := range next.Surfaces {
		old, exists := previous.Find(v.SurfaceID)
		if !exists || old.Revision != v.Revision {
			a.Surfaces = append(a.Surfaces, StoredSurface{v, !exists || created[v.SurfaceID]})
		}
	}
	if len(a.Deleted)+len(a.Archived) == 0 && len(a.Surfaces) > 0 {
		unchanged := true
		for _, v := range a.Surfaces {
			if !samePeerSurface(previous, v.Surface) {
				unchanged = false
				break
			}
		}
		if unchanged {
			return previous, Record{}, nil
		}
	}
	return next, record, nil
}

// Replay owns the retained journal prefix while compacting or recovering.
type Replay struct{ state a2ui.State }

func (r *Replay) State() a2ui.State        { return r.state }
func (r *Replay) Append(a *Activity) error { return r.Retain(a, true) }
func (r *Replay) Retain(a *Activity, keepCreations bool) error {
	if a == nil || a.Epoch == "" {
		return nil
	}
	s := &r.state
	if s.Epoch != "" && (s.Epoch != a.Epoch || s.Sequence >= a.Sequence) {
		return errors.New("invalid surface journal order")
	}
	s.Sequence, s.Epoch = a.Sequence, a.Epoch
	remove := func(id string) bool {
		i := slices.IndexFunc(s.Surfaces, func(v a2ui.Surface) bool { return v.SurfaceID == id })
		if i < 0 {
			return true
		}
		s.Surfaces = slices.Delete(s.Surfaces, i, i+1)
		return false
	}
	a.Deleted = slices.DeleteFunc(a.Deleted, remove)
	a.Archived = slices.DeleteFunc(a.Archived, remove)
	kept := a.Surfaces[:0]
	for _, v := range a.Surfaces {
		i := slices.IndexFunc(s.Surfaces, func(old a2ui.Surface) bool { return old.SurfaceID == v.SurfaceID })
		if v.Created && !keepCreations || !v.Created && i < 0 {
			continue
		}
		if v.SurfaceID == "" || v.Revision == "" || v.Created && (i >= 0 || len(s.Surfaces) >= a2ui.MaxSurfaces) {
			return errors.New("invalid stored surface")
		}
		if v.Created {
			s.Surfaces = append(s.Surfaces, v.Surface)
		} else {
			v.Remember(s.Surfaces[i])
			s.Surfaces[i] = v.Surface
		}
		kept = append(kept, v)
	}
	a.Surfaces = kept
	return nil
}

func unchangedPeerSurfaces(previous a2ui.State, surfaces []a2ui.Surface) bool {
	for _, s := range surfaces {
		if !samePeerSurface(previous, s) {
			return false
		}
	}
	return true
}
func samePeerSurface(previous a2ui.State, v a2ui.Surface) bool {
	if !strings.HasPrefix(v.SurfaceID, "a2a:") {
		return false
	}
	old, ok := previous.Find(v.SurfaceID)
	return ok && old.Fallback == v.Fallback && slices.EqualFunc(old.Messages, v.Messages, func(a, b a2ui.Message) bool { return bytes.Equal(a, b) })
}
