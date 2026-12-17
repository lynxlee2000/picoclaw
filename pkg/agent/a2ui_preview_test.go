package agent

import (
	"context"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/providers"
)

type recordingA2UIPreviewStreamer struct {
	events []bus.A2UIPreviewEvent
}

func (r *recordingA2UIPreviewStreamer) Update(context.Context, string) error   { return nil }
func (r *recordingA2UIPreviewStreamer) Finalize(context.Context, string) error { return nil }
func (r *recordingA2UIPreviewStreamer) Cancel(context.Context)                 {}
func (r *recordingA2UIPreviewStreamer) UpdateA2UIPreview(_ context.Context, ev bus.A2UIPreviewEvent) error {
	r.events = append(r.events, ev)
	return nil
}

func TestA2UIPreviewTracker_StreamsThrottlesDeduplicatesAndClears(t *testing.T) {
	rec := &recordingA2UIPreviewStreamer{}
	tracker := newA2UIPreviewTracker(rec, "rec1", "")
	if tracker == nil {
		t.Fatal("expected tracker")
	}
	now := time.Unix(1000, 0)
	tracker.now = func() time.Time { return now }
	tracker.interval = 80 * time.Millisecond

	// Non-render_ui tool is ignored.
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 0, ID: "call_other", Name: "exec", ArgumentsDelta: `{"command":"ls"}`,
	}})
	if len(rec.events) != 0 {
		t.Fatalf("expected no preview for non-render_ui tool, got %d", len(rec.events))
	}

	// First render_ui chunk with visible text emits immediately.
	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 1, ID: "call_ui", Name: "render_ui",
		ArgumentsDelta: `{"layout":[{"component":"Text","text":"Hello`,
	}})
	if len(rec.events) != 1 {
		t.Fatalf("events = %d, want 1", len(rec.events))
	}
	if rec.events[0].State != "streaming" || rec.events[0].Revision != 1 {
		t.Fatalf("event[0] = %+v", rec.events[0])
	}
	surf := rec.events[0].Surface.(*a2ui.Surface)
	if surf.RootID() != "root" {
		t.Fatalf("root = %q", surf.RootID())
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
		Index: 1, ArgumentsDelta: `"}]}`,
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

func TestA2UIPreviewTracker_MarkCommittedSkipsClear(t *testing.T) {
	rec := &recordingA2UIPreviewStreamer{}
	tracker := newA2UIPreviewTracker(rec, "rec2", "existing-card")
	tracker.interval = 0

	tracker.Observe(t.Context(), []providers.ToolCallDelta{{
		Index: 0, ID: "call_ui", Name: "render_ui",
		ArgumentsDelta: `{"layout":[{"component":"Text","text":"Updated"}]}`,
	}})
	if len(rec.events) != 1 || rec.events[0].TargetSurfaceID != "existing-card" {
		t.Fatalf("event = %+v", rec.events)
	}
	pid := tracker.PreviewIDForCall(0, "call_ui")
	tracker.MarkCommitted(pid)
	tracker.ClearRemaining(t.Context())
	if len(rec.events) != 1 {
		t.Fatalf("committed preview should not emit clear, got %+v", rec.events)
	}
}
