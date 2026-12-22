package store

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestStreamScenarios(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/protocol-fixtures/scenarios.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Name, Answer            string
		Frames, BeforeReconnect []protocol.StreamFrame
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			s := NewAppStore(t.Context(), nil, nil)
			defer s.Close()
			chat := &conversation{ctx: s.ctx, cancel: func() {}, gateway: &gatewayState{ctx: s.ctx}, session: protocol.SessionSummary{ChatID: "room"}}
			s.chat = chat
			if tc.Name == "stop" {
				for _, id := range []string{"follow", "withdrawn", "next"} {
					chat.addMessage(ChatMessage{ID: id, Kind: "user", Queued: true, delivery: deliveryPending})
				}
			}
			for _, frame := range tc.BeforeReconnect {
				s.ApplyStreamFrame(frame)
			}
			if len(tc.BeforeReconnect) > 0 {
				chat.pauseTurn()
			}
			for _, frame := range tc.Frames {
				s.ApplyStreamFrame(frame)
				if tc.Name == "tool" && frame.Type == protocol.EventActivitySnapshot &&
					chat.messages[0].ToolCard.Output != "live" {
					t.Fatal("missing live output")
				}
			}
			snap := s.Snapshot()
			rows := snap.Messages
			if tc.Answer != "" && (len(rows) != 1 || rows[0].Text != tc.Answer || !rows[0].Done) {
				t.Fatal(rows)
			}
			switch tc.Name {
			case "stream", "resume":
				if rows[0].UsageMeta.TotalTokens != 7 {
					t.Fatal("usage")
				}
			case "reasoning":
				if rows[0].Kind != "thought" {
					t.Fatal(rows[0])
				}
			case "tool":
				if c := rows[0].ToolCard; c.Args != `{"x":1}` || c.Output != "finished" || c.State != "done" {
					t.Fatal(c)
				}
			case "approval":
				if rows[0].ApprovalCard.Status != "approved" {
					t.Fatal(rows)
				}
			case "surface":
				if snap.CardError != nil || chat.surfaceChanges != 1 || len(chat.surfaces) != 1 {
					t.Fatal(snap.CardError, chat.surfaces)
				}
			case "stop":
				if snap.Turns["q"].Status != protocol.TurnStopped || !rows[0].Steered || rows[1].delivery != deliveryCancelled || rows[2].delivery != deliveryCancelled {
					t.Fatal(snap.Turns, rows)
				}
			case "media":
				if len(rows[0].Media) != 1 || snap.Usage.Percent != 50 || len(snap.Activity) != 1 {
					t.Fatal(snap)
				}
			case "tool_keyless":
				if len(rows) != 2 || rows[0].ToolCard.Args != `{"path":"a.md"}` || rows[1].ToolCard.Args != `{"path":"b.md"}` {
					t.Fatalf("keyless tool calls: %+v", rows)
				}
			default:
				t.Fatal("unknown scenario")
			}
		})
	}
}
