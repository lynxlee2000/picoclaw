package agent

import (
	"context"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type recordingGenUIPreviewStreamer struct {
	events []bus.GenUIPreviewEvent
}

func (r *recordingGenUIPreviewStreamer) Update(context.Context, string) error   { return nil }
func (r *recordingGenUIPreviewStreamer) Finalize(context.Context, string) error { return nil }
func (r *recordingGenUIPreviewStreamer) Cancel(context.Context)                 {}
func (r *recordingGenUIPreviewStreamer) UpdateGenUIPreview(_ context.Context, ev bus.GenUIPreviewEvent) error {
	r.events = append(r.events, ev)
	return nil
}

func TestGenUIPreviewTracker_StreamsThrottlesDeduplicatesAndClears(t *testing.T) {
	rec := &recordingGenUIPreviewStreamer{}
	tracker := newGenUIPreviewTracker(rec, "rec1")
	if tracker == nil {
		t.Fatal("expected tracker")
	}
	now := time.Unix(1000, 0)
	tracker.now = func() time.Time { return now }
	tracker.interval = 80 * time.Millisecond

	// Non-render_card tool is ignored.
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 0, ID: "call_other", Name: "exec", ArgumentsDelta: `{"command":"ls"}`,
	}})
	if len(rec.events) != 0 {
		t.Fatalf("expected no preview for non-render_card tool, got %d", len(rec.events))
	}

	// First render_card chunk with visible text emits immediately.
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 1, ID: "call_ui", Name: "render_card",
		ArgumentsDelta: `{"card":{"root":{"type":"Text","props":{"text":"Hello`,
	}})
	if len(rec.events) != 1 {
		t.Fatalf("events = %d, want 1", len(rec.events))
	}
	if rec.events[0].State != "streaming" || rec.events[0].Revision != 1 {
		t.Fatalf("event[0] = %+v", rec.events[0])
	}
	if rec.events[0].Card.(*genui.CardDoc).Root.Type != "Text" {
		t.Fatal("missing text")
	}

	// Within throttle interval -> deferred.
	now = now.Add(20 * time.Millisecond)
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 1, ArgumentsDelta: ` world`,
	}})
	if len(rec.events) != 1 {
		t.Fatalf("expected throttled emit, got %d events", len(rec.events))
	}

	// Past throttle interval with whitespace-only addition that yields no new
	// surface change -> deduplicated.
	now = now.Add(100 * time.Millisecond)
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 1, ArgumentsDelta: `"}}}}`,
	}})
	if len(rec.events) != 2 {
		t.Fatalf("expected second emit after text growth, got %d", len(rec.events))
	}
	now = now.Add(100 * time.Millisecond)
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 1, ArgumentsDelta: `   `,
	}})
	if len(rec.events) != 2 {
		t.Fatalf("expected identical surface to be deduplicated, got %d", len(rec.events))
	}

	previewID := tracker.PreviewIDForCall(1, "call_ui")
	if previewID != "rec1-1" {
		t.Fatalf("PreviewIDForCall = %q, want rec1-1", previewID)
	}

	// Clearing emits state="clear" once; subsequent ClearRemaining is a no-op.
	tracker.Clear(t.Context(), previewID)
	tracker.ClearRemaining(t.Context())
	if len(rec.events) != 3 || rec.events[2].State != "clear" {
		t.Fatalf("events after clear = %+v", rec.events)
	}
}

func TestGenUIPreviewTracker_MarkCommittedSkipsClear(t *testing.T) {
	rec := &recordingGenUIPreviewStreamer{}
	tracker := newGenUIPreviewTracker(rec, "rec2")
	tracker.interval = 0

	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 0, ID: "call_ui", Name: "render_canvas",
		ArgumentsDelta: `{"title":"Demo","kind":"html","source":"<h1>`,
	}})
	if len(rec.events) != 1 || rec.events[0].CanvasChunk != "<h1>" {
		t.Fatalf("event = %+v", rec.events)
	}
	pid := tracker.PreviewIDForCall(0, "call_ui")
	tracker.MarkCommitted(pid)
	tracker.ClearRemaining(t.Context())
	if len(rec.events) != 1 {
		t.Fatalf("committed preview should not emit clear, got %+v", rec.events)
	}
}
