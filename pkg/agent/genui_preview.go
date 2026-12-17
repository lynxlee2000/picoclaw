package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
)

const defaultGenUIPreviewInterval = 80 * time.Millisecond

type genuiPreviewSlot struct {
	index      int
	toolCallID string
	name       string
	previewID  string
	args       []byte
	revision   uint64
	lastEmit   time.Time
	lastHash   [32]byte
	kind       string
	canvasKind string
	emitted    bool
	committed  bool
	cleared    bool
}

// genuiPreviewTracker accumulates streamed tool-call argument deltas for
// GenUI calls during a single LLM streaming pass, compiles throttled
// best-effort previews, and clears any preview that is not committed.
type genuiPreviewTracker struct {
	mu       sync.Mutex
	streamer bus.GenUIPreviewStreamer
	baseID   string
	interval time.Duration
	now      func() time.Time
	slots    map[int]*genuiPreviewSlot
	order    []int
}

func newGenUIPreviewTracker(streamer bus.Streamer, recordID string) *genuiPreviewTracker {
	previewStreamer, ok := streamer.(bus.GenUIPreviewStreamer)
	if !ok || previewStreamer == nil {
		return nil
	}
	baseID := recordID
	if baseID == "" {
		baseID = rand.Text()
	}
	return &genuiPreviewTracker{
		streamer: previewStreamer,
		baseID:   baseID,

		interval: defaultGenUIPreviewInterval,
		now:      time.Now,
		slots:    make(map[int]*genuiPreviewSlot),
	}
}

func (t *genuiPreviewTracker) Observe(ctx context.Context, deltas []providers.ToolCallDelta) {
	if t == nil || len(deltas) == 0 {
		return
	}
	var pending []*genuiPreviewSlot
	t.mu.Lock()
	for _, d := range deltas {
		slot, ok := t.slots[d.Index]
		if !ok {
			slot = &genuiPreviewSlot{
				index:     d.Index,
				previewID: fmt.Sprintf("%s-%d", t.baseID, d.Index),
			}
			t.slots[d.Index] = slot
			t.order = append(t.order, d.Index)
		}
		if d.ID != "" {
			slot.toolCallID = d.ID
		}
		if d.Name != "" {
			slot.name = d.Name
		}
		if d.ArgumentsDelta != "" && len(slot.args) < genui.MaxBatchBytes {
			remain := genui.MaxBatchBytes - len(slot.args)
			chunk := d.ArgumentsDelta
			if len(chunk) > remain {
				chunk = chunk[:remain]
			}
			slot.args = append(slot.args, chunk...)
		}
		if isGenUITool(slot.name) && len(slot.args) > 0 && !slot.cleared {
			pending = append(pending, slot)
		}
	}
	t.mu.Unlock()

	for _, slot := range pending {
		t.maybeEmit(ctx, slot, false)
	}
}

// Flush emits a final preview snapshot for any active render_card call whose
// latest argument bytes were deferred by throttling.
func (t *genuiPreviewTracker) Flush(ctx context.Context) {
	if t == nil {
		return
	}
	t.mu.Lock()
	slots := make([]*genuiPreviewSlot, 0, len(t.order))
	for _, idx := range t.order {
		if slot := t.slots[idx]; slot != nil && isGenUITool(slot.name) && len(slot.args) > 0 && !slot.cleared {
			slots = append(slots, slot)
		}
	}
	t.mu.Unlock()

	for _, slot := range slots {
		t.maybeEmit(ctx, slot, true)
	}
}

func (t *genuiPreviewTracker) maybeEmit(ctx context.Context, slot *genuiPreviewSlot, force bool) {
	t.mu.Lock()
	if slot.cleared || slot.committed || !isGenUITool(slot.name) || len(slot.args) == 0 {
		t.mu.Unlock()
		return
	}
	now := t.now()
	if !force && slot.emitted && t.interval > 0 && now.Sub(slot.lastEmit) < t.interval {
		t.mu.Unlock()
		return
	}
	rawArgs := string(slot.args)
	previewID := slot.previewID
	toolCallID := slot.toolCallID
	name := slot.name
	nextRev := slot.revision + 1
	t.mu.Unlock()

	event := bus.GenUIPreviewEvent{Kind: "card"}
	if name == "render_canvas" {
		title, k, chunk, ok := genui.ExtractCanvasPreview(rawArgs)
		if !ok {
			return
		}
		event.Kind = "canvas"
		event.Title = title
		event.CanvasKind = string(k)
		event.CanvasChunk = chunk
	} else {
		card, ok := genui.CompileCardPreview(rawArgs)
		if !ok {
			return
		}
		event.Card = card
	}
	encoded, err := json.Marshal(event)
	if err != nil {
		return
	}
	hash := sha256.Sum256(encoded)

	t.mu.Lock()
	if slot.cleared || slot.committed {
		t.mu.Unlock()
		return
	}
	if slot.emitted && hash == slot.lastHash {
		t.mu.Unlock()
		return
	}
	slot.revision = nextRev
	slot.lastEmit = now
	slot.lastHash = hash
	slot.kind = event.Kind
	slot.canvasKind = event.CanvasKind
	slot.emitted = true
	t.mu.Unlock()

	event.PreviewID = previewID
	event.ToolCallID = toolCallID
	event.State = "streaming"
	event.Revision = nextRev
	_ = t.streamer.UpdateGenUIPreview(ctx, event)
}

// PreviewIDForCall returns the preview ID previously emitted for a tool call,
// matching by toolCallID first and falling back to call order when IDs were
// assigned after streaming.
func (t *genuiPreviewTracker) PreviewIDForCall(callPos int, toolCallID string) string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if toolCallID != "" {
		for _, idx := range t.order {
			slot := t.slots[idx]
			if slot != nil && slot.emitted && !slot.cleared && !slot.committed && slot.toolCallID == toolCallID {
				return slot.previewID
			}
		}
	}
	if callPos >= 0 && callPos < len(t.order) {
		slot := t.slots[t.order[callPos]]
		if slot != nil && slot.emitted && !slot.cleared && !slot.committed && isGenUITool(slot.name) {
			return slot.previewID
		}
	}
	return ""
}

// MarkCommitted records that a preview was replaced in place by an authoritative
// GenUI delta frame, so ClearRemaining will not send a redundant clear frame.
func (t *genuiPreviewTracker) MarkCommitted(previewID string) {
	if t == nil || previewID == "" {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, slot := range t.slots {
		if slot.previewID == previewID {
			slot.committed = true
			return
		}
	}
}

// Clear dismisses one emitted preview immediately (e.g. when render_card fails
// validation or falls back to plain text).
func (t *genuiPreviewTracker) Clear(ctx context.Context, previewID string) {
	if t == nil || previewID == "" {
		return
	}
	t.mu.Lock()
	var target *genuiPreviewSlot
	for _, slot := range t.slots {
		if slot.previewID == previewID && slot.emitted && !slot.cleared && !slot.committed {
			slot.cleared = true
			slot.revision++
			target = slot
			break
		}
	}
	if target == nil {
		t.mu.Unlock()
		return
	}
	ev := bus.GenUIPreviewEvent{
		PreviewID:  target.previewID,
		ToolCallID: target.toolCallID,
		Kind:       target.kind, CanvasKind: target.canvasKind,
		State:    "clear",
		Revision: target.revision,
	}
	t.mu.Unlock()

	_ = t.streamer.UpdateGenUIPreview(ctx, ev)
}

// ClearRemaining dismisses any emitted preview that was neither committed nor
// explicitly cleared.
func (t *genuiPreviewTracker) ClearRemaining(ctx context.Context) {
	if t == nil {
		return
	}
	t.mu.Lock()
	var events []bus.GenUIPreviewEvent
	for _, idx := range t.order {
		slot := t.slots[idx]
		if slot == nil || !slot.emitted || slot.cleared || slot.committed {
			continue
		}
		slot.cleared = true
		slot.revision++
		events = append(events, bus.GenUIPreviewEvent{
			PreviewID:  slot.previewID,
			ToolCallID: slot.toolCallID,
			Kind:       slot.kind, CanvasKind: slot.canvasKind,
			State:    "clear",
			Revision: slot.revision,
		})
	}
	t.mu.Unlock()

	for _, ev := range events {
		_ = t.streamer.UpdateGenUIPreview(ctx, ev)
	}
}

func isGenUITool(name string) bool { return name == "render_card" || name == "render_canvas" }
