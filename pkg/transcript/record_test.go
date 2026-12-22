package transcript

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

func TestStoppedReplySeparatesModelContextFromDisplayedText(t *testing.T) {
	for _, partial := range []string{"", "partial answer", "first" + MessageSplitMarker + "part"} {
		e := StoppedReply("reply", partial, false)
		e.TurnID, e.Split = "request", true
		raw, err := json.Marshal(e.Record())
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(`"stopped":`)) || !bytes.Contains(raw, []byte(`"turn_status":"stopped"`)) {
			t.Fatalf("expected a single terminal status: %s", raw)
		}
		var stored Record
		var indexed Record
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &indexed); err != nil {
			t.Fatal(err)
		}
		model, ok := stored.ForModel()
		if !ok || !strings.HasSuffix(model.Content, stopNote) || !strings.HasPrefix(model.Content, partial) {
			t.Fatalf("missing interruption context: %+v", model)
		}
		row, ok := indexed.ForTranscript(2)
		if !ok || row.TurnStatus != TurnStopped || row.TurnID != "request" || row.Content != partial {
			t.Fatalf("wrong public projection: %+v", row)
		}
		if partial == "" && stored.VisibleDelta() != 0 {
			t.Fatal("an empty interruption should not add an assistant bubble")
		}
	}
}

func TestModelOnlyTerminalPreservesOnlyPublicMetadata(t *testing.T) {
	entry := Entry{ID: "last", TurnID: "request", TurnStatus: TurnCompleted, ModelOnly: true,
		Message: protocoltypes.Message{Role: "assistant", Content: "private acknowledgement", ReasoningContent: "private thought",
			Usage: &protocoltypes.UsageInfo{ElapsedMS: 1234}}}
	raw, err := json.Marshal(entry.Record())
	if err != nil {
		t.Fatal(err)
	}
	var full Record
	var indexed Record
	for _, record := range []interface{ ForTranscript(int) (Row, bool) }{&full, &indexed} {
		if err := json.Unmarshal(raw, record); err != nil {
			t.Fatal(err)
		}
		row, ok := record.ForTranscript(4)
		if !ok || row.TurnStatus != TurnCompleted || row.TurnID != "request" || row.Usage == nil || row.Usage.ElapsedMS != 1234 ||
			row.Content != "" || row.ReasoningContent != "" || row.Index != 4 {
			t.Fatalf("unexpected public record: %+v", row)
		}
	}
	if full.VisibleDelta() != 0 {
		t.Fatal("metadata produced an empty bubble")
	}
	if model, ok := full.ForModel(); !ok || model.Content != entry.Content {
		t.Fatal("private context was lost")
	}
}

func TestToolOutcomeRoundTrip(t *testing.T) {
	r := Entry{Message: protocoltypes.Message{Role: "tool", ToolCallID: "read"}, TurnID: "input-1", ToolState: "failed"}.Record()
	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var saved Record
	if err = json.Unmarshal(data, &saved); err != nil {
		t.Fatal(err)
	}
	model, _ := saved.ForModel()
	wire, err := json.Marshal(model)
	if err != nil || bytes.Contains(wire, []byte("failed")) || bytes.Contains(wire, []byte("turn_id")) {
		t.Fatalf("provider: %s %v", wire, err)
	}
	row, ok := saved.ForTranscript(0)
	if !ok || row.ToolState != "failed" || row.TurnID != "input-1" {
		t.Fatalf("state after rewrite: %q", row.ToolState)
	}
}

func TestTerminalRecordsKeepPrivateContextOutOfChat(t *testing.T) {
	stopped := StoppedReply("reply", "partial", true)
	stopped.TurnID = "prompt"
	stopped.CancelledInputIDs = []string{"withdrawn"}
	failure := Entry{
		TurnID: "other", TurnStatus: TurnFailed,
		Message: protocoltypes.Message{Role: "assistant"},
	}
	for _, e := range []Entry{stopped, failure} {
		raw, err := json.Marshal(e.Record())
		if err != nil {
			t.Fatal(err)
		}
		var stored Record
		var indexed Record
		if err := json.Unmarshal(raw, &stored); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &indexed); err != nil {
			t.Fatal(err)
		}
		row, visible := indexed.ForTranscript(1)
		if !visible || row.TurnStatus != e.TurnStatus || row.TurnID != e.TurnID {
			t.Fatalf("missing outcome: %+v", row)
		}
		msg, sent := stored.ForModel()
		if e.TurnStatus == TurnFailed {
			if sent || stored.VisibleDelta() != 0 || row.Content != "" {
				t.Fatal("failure metadata generated a reply")
			}
			continue
		}
		if !sent || !strings.Contains(msg.Content, surfaceStopNote) || strings.Contains(msg.Content, "withdrawn") ||
			row.Content != "partial" || len(row.CancelledInputIDs) != 1 || row.CancelledInputIDs[0] != "withdrawn" {
			t.Fatalf("wrong interruption projection: %+v", row)
		}
		fork := []Record{stored}
		Rekey(fork)
		if len(fork[0].CancelledInputIDs) != 0 {
			t.Fatal("fork retained client cancellation IDs")
		}
	}
}

func TestRekeyPreservesTurnMembership(t *testing.T) {
	records := []Record{
		{ID: "question", TurnID: "question"},
		{ID: "steer", TurnID: "question"},
		{ID: "answer", TurnID: "question"},
		{ID: "next", TurnID: "next"},
		{ID: "legacy"},
	}
	Rekey(records)
	first := records[0].ID
	if first == "" || first == "question" || records[0].TurnID != first ||
		records[1].TurnID != first || records[1].ID == first || records[2].TurnID != first ||
		records[3].ID == first || records[3].ID != records[3].TurnID || records[4].TurnID != "" {
		t.Fatalf("fork lost turn boundaries: %+v", records)
	}
}

func TestRecordVisibilitySurvivesSerialization(t *testing.T) {
	record := ModelRecord(protocoltypes.Message{Role: "user", Content: "submitted input"})
	record.ModelOnly = true
	raw, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	var stored Record
	if err = json.Unmarshal(raw, &stored); err != nil {
		t.Fatal(err)
	}
	msg, ok := stored.ForModel()
	if !ok || msg.Content != "submitted input" || stored.ID == "" || stored.ID != record.ID {
		t.Fatalf("model lost its stored input: %+v", msg)
	}
	wire, err := json.Marshal(msg)
	if err != nil || bytes.Contains(wire, []byte(stored.ID)) || bytes.Contains(wire, []byte("model_only")) {
		t.Fatalf("private metadata in provider JSON: %s %v", wire, err)
	}
	if _, visible := stored.ForTranscript(3); visible {
		t.Fatal("interaction appeared in display history")
	}
	ordinary := ModelRecord(protocoltypes.Message{Role: "user", Content: msg.Content})
	if row, visible := ordinary.ForTranscript(4); !visible || row.Index != 4 || row.Content != msg.Content {
		t.Fatal("a literal user message was hidden")
	}
	out := Output{CreatedAt: time.Now(), Text: "visible fallback"}
	_, delivered, err := out.Apply(a2ui.State{})
	if err != nil {
		t.Fatal(err)
	}
	row, visible := delivered.ForTranscript(5)
	if _, ok = delivered.ForModel(); ok || !visible || row.Content != out.Text {
		t.Fatal("fallback has the wrong audience")
	}
}

func TestRecreatedSurfaceDoesNotRetainDeletedVersions(t *testing.T) {
	create := a2ui.Message(`{"version":"1.0","createSurface":{"surfaceId":"demo"}}`)
	remove := a2ui.Message(`{"version":"1.0","deleteSurface":{"surfaceId":"demo"}}`)
	state, first, err := (Output{Messages: []a2ui.Message{create}}).Apply(a2ui.State{})
	if err != nil {
		t.Fatal(err)
	}
	live, replaced, err := (Output{Messages: []a2ui.Message{remove, create}}).Apply(state)
	if err != nil {
		t.Fatal(err)
	}
	var replay Replay
	for _, record := range []Record{first, replaced} {
		if err := replay.Append(record.Presentation); err != nil {
			t.Fatal(err)
		}
	}
	got, ok := replay.State().Find("demo")
	if !ok || got.Revision != live.Surfaces[0].Revision || len(got.Versions) != 0 {
		t.Fatalf("unexpected replay %+v", got)
	}
}
