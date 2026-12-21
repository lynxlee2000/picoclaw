package protocol

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestRunInputRoundTrip(t *testing.T) {
	want := UserInput{
		ClientMessageID: "u", Content: "Check the files", Stream: new(false),
		Attachments: []Attachment{
			{Type: "image", Filename: "photo.png", URL: "data:image/png;base64,QQ=="},
			{Type: "audio", Filename: "clip.wav", URL: "data:audio/wav;base64,Qg=="},
			{Type: "file", Filename: "report.txt", URL: "data:text/plain;base64,Qw=="},
		},
	}
	input, err := NewRunInput("room", "external-run", want)
	if err != nil {
		t.Fatal(err)
	}
	input.Messages = append(
		[]InputMessage{{ID: "earlier", Role: "system", Content: json.RawMessage(`"old"`)}},
		input.Messages...)
	data, err := json.Marshal(input.Frame())
	if err != nil {
		t.Fatal(err)
	}
	var f StreamFrame
	if err = json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.Type != FrameRun || f.SessionID != "room" || f.ID != "u" || f.Run.RunID != "external-run" ||
		strings.Contains(string(data), `"payload"`) {
		t.Fatal(string(data))
	}
	got, err := f.Run.Input()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("input=%+v, err=%v", got, err)
	}
}

func TestRejectInvalidRunInput(t *testing.T) {
	for _, tc := range []string{
		`{"threadId":"t","runId":"r","messages":[]}`,
		`{"threadId":"t","runId":"r","messages":[{"role":"assistant","id":"m","content":"not a user"}]}`,
		`{"threadId":"t","runId":"r","messages":[{"role":"user","content":"missing identity"}]}`,
		`{"threadId":"t","runId":"r","messages":[{"role":"user","id":"m","content":[{"type":"document","source":{"type":"file","value":"/tmp/test"}}]}]}`,
		`{"threadId":"t","runId":"r","messages":[{"role":"user","id":"m","content":[{"type":"image","source":{"type":"url","value":"https://example.org/img"}}]}]}`,
		`{"threadId":"t","runId":"r","protocolVersion":"0.1","messages":[{"role":"user","id":"m","content":"hello"}]}`,
		`{"threadId":"t","runId":"r","tools":[{}],"messages":[{"role":"user","id":"m","content":"hello"}]}`,
	} {
		var r RunAgentInput
		if err := json.Unmarshal([]byte(tc), &r); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Input(); err == nil {
			t.Errorf("accepted %s", tc)
		}
	}
}

func TestFlatEventsAndSessionControls(t *testing.T) {
	for _, raw := range []string{
		`{"type":"TEXT_MESSAGE_CONTENT","payload":{"messageId":"m","delta":"legacy"}}`,
		`{"type":"session.update","event":{"type":"session.update"}}`,
		`{"type":"session.update","event":{"type":"RUN_STARTED","threadId":"t","runId":"r"}}`,
		`{"type":"run","payload":{}}`,
	} {
		var f StreamFrame
		if json.Unmarshal([]byte(raw), &f) == nil {
			t.Errorf("accepted %s", raw)
		}
	}
	event := MustStreamFrame(EventTextMessageEnd, "room", "q", TextMessageEndPayload{
		MessageID:       "m",
		TextEndMetadata: TextEndMetadata{ModelName: "model", ContextUsage: &ChatContextUsage{UsedTokens: 42}},
	})
	data, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	var decoded StreamFrame
	if err = json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	end, err := DecodePayload[TextMessageEndPayload](decoded)
	if err != nil || decoded.TurnID != "q" || decoded.SessionID != "room" || end.MessageID != "m" ||
		end.ModelName != "model" ||
		end.ContextUsage.UsedTokens != 42 {
		t.Fatalf("lost routing or metadata: %s (%v)", data, err)
	}
	// A client request cannot change which turn owns a standard event.
	if err = json.Unmarshal(
		[]byte(`{"type":"RUN_STARTED","threadId":"t","runId":"r","metadata":{"turnId":"q"}}`),
		&decoded,
	); err != nil || decoded.TurnID != "q" ||
		decoded.SessionID != "t" {
		t.Fatalf("lost run identity: %+v (%v)", decoded, err)
	}
}

func TestActivityPatchUsesJSONPointerAndRoundTrips(t *testing.T) {
	f, err := NewActivityFrame(
		EventActivityDelta,
		"t",
		"q",
		"a",
		ActivityApproval,
		map[string]string{"a/b~": "value", "status": "approved"},
	)
	if err != nil {
		t.Fatal(err)
	}
	d, err := DecodePayload[ActivityDeltaPayload](f)
	if err != nil || len(d.Patch) != 2 || d.Patch[0].Op != "add" || d.Patch[0].Path != "/a~1b~0" {
		t.Fatal(d, err)
	}
	x, err := ActivityUpdate(f)
	if err != nil || string(x.Content) != `{"a/b~":"value","status":"approved"}` {
		t.Fatal(string(x.Content), err)
	}
	d.Patch[0].Path = "/command/private"
	if _, err = ActivityUpdate(MustStreamFrame(EventActivityDelta, "t", "q", d)); err == nil {
		t.Fatal("nested update changed a top-level field")
	}
}
