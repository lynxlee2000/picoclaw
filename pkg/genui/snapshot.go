package genui

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var ErrStaleAction = errors.New("stale or unauthorized GenUI event")

type Snapshot struct {
	Epoch    string `json:"epoch"`
	Sequence uint64 `json:"sequence"`
	Items    []Item `json:"items"`
}

type Changes[T any] struct {
	Epoch    string   `json:"epoch,omitempty"`
	Sequence uint64   `json:"sequence,omitempty"`
	Created  []T      `json:"created,omitempty"`
	Updated  []T      `json:"updated,omitempty"`
	Deleted  []string `json:"deleted,omitempty"`
	Evicted  []string `json:"evicted,omitempty"`
}

type Delta = Changes[Item]

func CardMessageID(id string) string { return "genui:" + id }

func (s Snapshot) index(id string) int {
	return slices.IndexFunc(s.Items, func(i Item) bool { return i.ID == id })
}

func (s Snapshot) AtRevision(id, instance string, rev uint64) bool {
	n := s.index(id)
	return n >= 0 && s.Items[n].InstanceID == instance && s.Items[n].Revision == rev
}

func (s Snapshot) CheckEvent(e ClientEvent) error {
	b, err := json.Marshal(e.Payload)
	if err != nil || len(b) > MaxActionPayloadBytes || strings.TrimSpace(e.Name) == "" || !s.AtRevision(e.ID, e.InstanceID, e.Revision) {
		return ErrStaleAction
	}
	i := s.Items[s.index(e.ID)]
	if e.Kind == i.Kind && (i.Canvas != nil && i.Canvas.Interactive || i.Card != nil && i.Card.Root.accepts(e.Name, i.Card.Data)) {
		return nil
	}
	return ErrStaleAction
}

func RestoreSnapshot(s Snapshot) (Snapshot, error) {
	ids := map[string]bool{}
	for n, i := range s.Items {
		if len(s.Items) > MaxItems || i.ID == "" || s.index(i.ID) != n || i.InstanceID == "" || ids[i.InstanceID] || i.Revision == 0 || len(i.History) > MaxCanvasHistory {
			return Snapshot{}, errors.New("invalid item identity")
		}
		ids[i.InstanceID] = true
		if err := i.validate(); err != nil {
			return Snapshot{}, err
		}
	}
	return s, nil
}

func (i Item) validate() error {
	if i.Kind == KindCard && i.Card != nil && i.Canvas == nil && len(i.History) == 0 {
		return i.Card.Validate()
	}
	if i.Kind == KindCanvas && i.Canvas != nil && i.Card == nil {
		var prev uint64
		for _, h := range i.History {
			if h.Revision <= prev || h.Revision >= i.Revision || h.Canvas.Validate() != nil {
				return errors.New("invalid canvas history")
			}
			prev = h.Revision
		}
		return i.Canvas.Validate()
	}
	return errors.New("item kind mismatch")
}

var hostLabel = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidAppOrigin accepts only a single origin, never a CSP source expression.
func ValidAppOrigin(s string) bool {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "wss") || s != u.Scheme+"://"+u.Host || strings.HasSuffix(s, ":") {
		return false
	}
	if port := u.Port(); port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return false
		}
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6() && ip.Zone() == ""
	}
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if !hostLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func (c CanvasDoc) Validate() error {
	if c.Placement != "" && !one(string(c.Placement), "auto inline stage") {
		return errors.New("invalid placement")
	}
	if c.Chrome != "" && !one(string(c.Chrome), "compact frameless toolbar") {
		return errors.New("invalid chrome")
	}
	if c.MaxHeight != 0 && (c.MaxHeight < 160 || c.MaxHeight > 680) {
		return errors.New("maxHeight must be 160..680")
	}
	seen := map[string]bool{}
	for _, lib := range c.Libs {
		if !libraryName.MatchString(lib) || seen[lib] {
			return errors.New("invalid or duplicate library name")
		}
		seen[lib] = true
	}
	m := c.MCPApp
	switch c.Origin {
	case OriginModel:
		if m != nil {
			return errors.New("mcpApp requires mcpapp origin")
		}
	case OriginMCPApp:
		if c.Kind != CanvasHTML {
			return errors.New("MCP apps require HTML")
		}
		if m == nil || strings.TrimSpace(m.ServerName) == "" || strings.TrimSpace(m.ToolName) == "" || !strings.HasPrefix(m.ResourceURI, "ui://") || strings.TrimSpace(m.ResourceURI[5:]) == "" {
			return errors.New("mcpapp requires serverName, toolName and ui:// resourceUri")
		}
		for _, origins := range [][]string{m.AllowConnect, m.AllowResources} {
			for _, origin := range origins {
				if !ValidAppOrigin(origin) {
					return errors.New("invalid MCP app origin")
				}
			}
		}
		for _, data := range []map[string]any{m.ToolInput, m.ToolResult} {
			if b, err := json.Marshal(data); err != nil || len(b) > MaxCardDataBytes {
				return errors.New("invalid MCP app tool data")
			}
		}
	default:
		return errors.New("invalid canvas origin")
	}
	if !one(string(c.Kind), "html svg mermaid") || c.AspectHint != "" && !one(c.AspectHint, "auto wide tall square") || strings.TrimSpace(c.Source) == "" || len(c.Source) > MaxCanvasBytes {
		return errors.New("invalid canvas kind, aspect or source")
	}
	return nil
}

// Apply owns incoming documents and only copies changed revisions. The caller
// can publish the result after the journal append succeeds.
func (s Snapshot) Apply(ops []Op, text string, now time.Time) (Snapshot, *Delta, error) {
	raw, err := json.Marshal(ops)
	if err != nil || len(raw) > MaxBatchBytes || len(ops) == 0 || len(ops) > MaxItems {
		return s, nil, errors.New("invalid batch size")
	}
	var owned []Op
	if err = json.Unmarshal(raw, &owned); err != nil {
		return s, nil, err
	}
	next := s
	next.Items = slices.Clone(s.Items)
	next.Sequence++
	if next.Epoch == "" {
		next.Epoch = rand.Text()
	}
	d := &Delta{Epoch: next.Epoch, Sequence: next.Sequence}
	seen := map[string]bool{}
	for _, o := range owned {
		if err := o.Validate(); err != nil {
			return s, nil, err
		}
		if seen[o.ID] {
			return s, nil, errors.New("duplicate item id")
		}
		seen[o.ID] = true
		n := next.index(o.ID)
		i := Item{ID: o.ID, InstanceID: o.InstanceID, CreatedAt: now}
		if n >= 0 {
			i = next.Items[n]
		} else if i.InstanceID == "" {
			i.InstanceID = rand.Text()
		}
		if o.Kind == OpDelete {
			if n < 0 {
				return s, nil, errors.New("unknown item")
			}
			d.Deleted = append(d.Deleted, i.InstanceID)
			next.Items = slices.Delete(next.Items, n, n+1)
			continue
		}
		if i.Canvas != nil && o.Canvas != nil && i.Canvas.Origin != o.Canvas.Origin {
			return s, nil, errors.New("cannot change canvas origin")
		}
		if i.Canvas != nil {
			h := append(slices.Clone(i.History), CanvasRevision{i.Revision, *i.Canvas})
			i.History = h[max(0, len(h)-MaxCanvasHistory):]
		}
		switch o.Kind {
		case OpUpsertCard:
			i.Kind, i.Card = KindCard, o.Card
		case OpUpsertCanvas:
			i.Kind, i.Canvas = KindCanvas, o.Canvas
		case OpPatchCard:
			if i.Card == nil {
				return s, nil, errors.New("missing card or patches")
			}
			card := *i.Card
			for _, p := range o.Patches {
				if p.NodeID != "" {
					if !card.Root.replace(p.NodeID, *p.Node) {
						return s, nil, errors.New("invalid node patch")
					}
				} else if p.Node != nil || NewDataEditor(&card).SetData(p.Path, p.Value) != nil {
					return s, nil, errors.New("invalid data patch")
				}
			}
			i.Card = &card
		case OpPatchCanvas:
			if i.Canvas == nil || i.Canvas.Origin == OriginMCPApp {
				return s, nil, errors.New("missing canvas or invalid edits")
			}
			c, err := PatchCanvas(*i.Canvas, o.Edits)
			if err != nil {
				return s, nil, err
			}
			i.Canvas = &c
		default:
			return s, nil, errors.New("unknown operation")
		}
		i.Revision = next.Sequence
		if err := i.validate(); err != nil {
			return s, nil, err
		}
		if o.Title != "" {
			i.Title = o.Title
		}

		i.UpdatedAt = now
		i.Fallback = text
		if n < 0 {
			next.Items = append(next.Items, i)
			d.Created = append(d.Created, i)
		} else {
			next.Items[n] = i
			d.Updated = append(d.Updated, i)
		}
	}
	for len(next.Items) > MaxItems {
		old := next.Items[0]
		next.Items = next.Items[1:]
		d.Evicted = append(d.Evicted, old.InstanceID)
		d.Updated = slices.DeleteFunc(d.Updated, func(i Item) bool { return i.ID == old.ID })
	}
	return next, d, nil
}

func (n *Node) replace(id string, v Node) bool {
	if n.ID == id {
		*n = v
		return true
	}
	for j, ch := range n.Children {
		if ch.replace(id, v) {
			n.Children = slices.Clone(n.Children)
			n.Children[j] = ch
			return true
		}
	}
	return false
}

// PatchCanvas applies a sequence of unambiguous edits to a private copy.
func PatchCanvas(original CanvasDoc, edits []Edit) (CanvasDoc, error) {
	if len(edits) == 0 || len(edits) > 128 {
		return original, errors.New("invalid edit count")
	}
	c := original

	for j, e := range edits {
		if e.OldText == "" || strings.Count(c.Source, e.OldText) != 1 {
			return original, fmt.Errorf("edit %d: old_text must match exactly once", j)
		}
		c.Source = strings.Replace(c.Source, e.OldText, e.NewText, 1)
		if len(c.Source) > MaxCanvasBytes {
			return original, errors.New("canvas too large")
		}
	}

	if err := c.Validate(); err != nil {
		return original, err
	}
	return c, nil
}

// Validate checks the request before a sender touches session state.
func (o Op) Validate() error {
	if strings.TrimSpace(o.ID) == "" || len(o.ID) > 256 {
		return errors.New("invalid item id")
	}
	if (o.Card != nil) != (o.Kind == OpUpsertCard) || (o.Canvas != nil) != (o.Kind == OpUpsertCanvas) || (len(o.Patches) > 0) != (o.Kind == OpPatchCard) || (len(o.Edits) > 0) != (o.Kind == OpPatchCanvas) {
		return errors.New("operation fields do not match kind")
	}
	switch o.Kind {
	case OpUpsertCard:
		return o.Card.Validate()
	case OpUpsertCanvas:
		return o.Canvas.Validate()
	case OpPatchCard:
		if len(o.Patches) > MaxCardNodes {
			return errors.New("too many patches")
		}
		for _, p := range o.Patches {
			if p.NodeID != "" {
				if p.Node == nil || p.Path != "" || p.Value != nil {
					return errors.New("invalid node replacement")
				}
			} else if p.Node != nil || !strings.HasPrefix(p.Path, "/") {
				return errors.New("invalid data path")
			}
		}
	case OpPatchCanvas:
		if len(o.Edits) > 128 {
			return errors.New("too many edits")
		}
		for _, e := range o.Edits {
			if e.OldText == "" {
				return errors.New("missing old_text")
			}
		}
	case OpDelete:
	default:
		return errors.New("unknown operation")
	}
	return nil
}
