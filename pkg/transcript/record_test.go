package transcript

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/providers/protocoltypes"
)

func TestToolOutcomeRoundTrip(t *testing.T) {
	r := Entry{Message: protocoltypes.Message{Role: "tool", ToolCallID: "read"}, ToolState: "failed"}.Record()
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
	if err != nil || bytes.Contains(wire, []byte("failed")) {
		t.Fatalf("provider: %s %v", wire, err)
	}
	row, ok := saved.ForTranscript(0)
	if !ok || row.ToolState != "failed" {
		t.Fatalf("state after rewrite: %q", row.ToolState)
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
	_, delivered, err := out.Apply(a2ui.Snapshot{})
	if err != nil {
		t.Fatal(err)
	}
	row, visible := delivered.ForTranscript(5)
	if _, ok = delivered.ForModel(); ok || !visible || row.Content != out.Text {
		t.Fatal("fallback has the wrong audience")
	}
}
