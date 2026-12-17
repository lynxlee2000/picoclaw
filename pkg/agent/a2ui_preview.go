package agent

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/providers"
)

const defaultA2UIPreviewInterval = 80 * time.Millisecond

type a2uiPreviewSlot struct {
	index           int
	toolCallID      string
	name            string
	previewID       string
	args            []byte
	revision        uint64
	lastEmit        time.Time
	lastHash        [32]byte
	targetSurfaceID string
	emitted         bool
	committed       bool
	cleared         bool
}

// a2uiPreviewTracker accumulates streamed tool-call argument deltas for
// render_ui calls during a single LLM streaming pass, compiles throttled
// best-effort preview surfaces, and clears any preview that is not committed.
type a2uiPreviewTracker struct {
	mu            sync.Mutex
	streamer      bus.A2UIPreviewStreamer
	baseID        string
	defaultTarget string
	interval      time.Duration
	now           func() time.Time
	slots         map[int]*a2uiPreviewSlot
	order         []int
}

func newA2UIPreviewTracker(streamer bus.Streamer, recordID, defaultTarget string) *a2uiPreviewTracker {
	previewStreamer, ok := streamer.(bus.A2UIPreviewStreamer)
	if !ok || previewStreamer == nil {
		return nil
	}
	baseID := recordID
	if baseID == "" {
		baseID = rand.Text()
	}
	return &a2uiPreviewTracker{
		streamer:      previewStreamer,
		baseID:        baseID,
		defaultTarget: defaultTarget,
		interval:      defaultA2UIPreviewInterval,
		now:           time.Now,
		slots:         make(map[int]*a2uiPreviewSlot),
	}
}

func (t *a2uiPreviewTracker) Observe(ctx context.Context, deltas []providers.ToolCallDelta) {
	if t == nil || len(deltas) == 0 {
		return
	}
	var pending []*a2uiPreviewSlot
	t.mu.Lock()
	for _, d := range deltas {
		slot, ok := t.slots[d.Index]
		if !ok {
			slot = &a2uiPreviewSlot{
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
		if d.ArgumentsDelta != "" && len(slot.args) < a2ui.MaxBatchBytes {
			remain := a2ui.MaxBatchBytes - len(slot.args)
			chunk := d.ArgumentsDelta
			if len(chunk) > remain {
				chunk = chunk[:remain]
			}
			slot.args = append(slot.args, chunk...)
		}
		if slot.name == "render_ui" && len(slot.args) > 0 && !slot.cleared {
			pending = append(pending, slot)
		}
	}
	t.mu.Unlock()

	for _, slot := range pending {
		t.maybeEmit(ctx, slot, false)
	}
}

// Flush emits a final preview snapshot for any active render_ui call whose
// latest argument bytes were deferred by throttling.
func (t *a2uiPreviewTracker) Flush(ctx context.Context) {
	if t == nil {
		return
	}
	t.mu.Lock()
	slots := make([]*a2uiPreviewSlot, 0, len(t.order))
	for _, idx := range t.order {
		if slot := t.slots[idx]; slot != nil && slot.name == "render_ui" && len(slot.args) > 0 && !slot.cleared {
			slots = append(slots, slot)
		}
	}
	t.mu.Unlock()

	for _, slot := range slots {
		t.maybeEmit(ctx, slot, true)
	}
}

func (t *a2uiPreviewTracker) maybeEmit(ctx context.Context, slot *a2uiPreviewSlot, force bool) {
	t.mu.Lock()
	if slot.cleared || slot.committed || slot.name != "render_ui" || len(slot.args) == 0 {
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
	nextRev := slot.revision + 1
	t.mu.Unlock()

	res, ok := a2ui.CompilePreview(rawArgs, previewID, t.defaultTarget, nextRev)
	if !ok || res == nil || res.Surface == nil {
		return
	}
	// Hash surface content excluding Revision so identical parses are deduplicated.
	sigCopy := *res.Surface
	sigCopy.Revision = 0
	encoded, err := json.Marshal(&sigCopy)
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
	slot.targetSurfaceID = res.TargetSurfaceID
	slot.emitted = true
	t.mu.Unlock()

	_ = t.streamer.UpdateA2UIPreview(ctx, bus.A2UIPreviewEvent{
		PreviewID:       previewID,
		ToolCallID:      toolCallID,
		TargetSurfaceID: res.TargetSurfaceID,
		State:           "streaming",
		Revision:        nextRev,
		Surface:         res.Surface,
	})
}

// PreviewIDForCall returns the preview ID previously emitted for a tool call,
// matching by toolCallID first and falling back to call order when IDs were
// assigned after streaming.
func (t *a2uiPreviewTracker) PreviewIDForCall(callPos int, toolCallID string) string {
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
		if slot != nil && slot.emitted && !slot.cleared && !slot.committed && slot.name == "render_ui" {
			return slot.previewID
		}
	}
	return ""
}

// MarkCommitted records that a preview was replaced in place by an authoritative
// A2UI delta frame, so ClearRemaining will not send a redundant clear frame.
func (t *a2uiPreviewTracker) MarkCommitted(previewID string) {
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

// Clear dismisses one emitted preview immediately (e.g. when render_ui fails
// validation or falls back to plain text).
func (t *a2uiPreviewTracker) Clear(ctx context.Context, previewID string) {
	if t == nil || previewID == "" {
		return
	}
	t.mu.Lock()
	var target *a2uiPreviewSlot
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
	ev := bus.A2UIPreviewEvent{
		PreviewID:       target.previewID,
		ToolCallID:      target.toolCallID,
		TargetSurfaceID: target.targetSurfaceID,
		State:           "clear",
		Revision:        target.revision,
	}
	t.mu.Unlock()

	_ = t.streamer.UpdateA2UIPreview(ctx, ev)
}

// ClearRemaining dismisses any emitted preview that was neither committed nor
// explicitly cleared.
func (t *a2uiPreviewTracker) ClearRemaining(ctx context.Context) {
	if t == nil {
		return
	}
	t.mu.Lock()
	var events []bus.A2UIPreviewEvent
	for _, idx := range t.order {
		slot := t.slots[idx]
		if slot == nil || !slot.emitted || slot.cleared || slot.committed {
			continue
		}
		slot.cleared = true
		slot.revision++
		events = append(events, bus.A2UIPreviewEvent{
			PreviewID:       slot.previewID,
			ToolCallID:      slot.toolCallID,
			TargetSurfaceID: slot.targetSurfaceID,
			State:           "clear",
			Revision:        slot.revision,
		})
	}
	t.mu.Unlock()

	for _, ev := range events {
		_ = t.streamer.UpdateA2UIPreview(ctx, ev)
	}
}
