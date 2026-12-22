package testgateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/events"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

// Only inference is scripted. Each trace crosses the real agent, channel
// manager, WebSocket, journal and authenticated HTTP history endpoint.
type traceModel struct {
	scenario   string
	invocation int
	resume     chan struct{}
}

func (*traceModel) GetDefaultModel() string { return "test-agui" }

func (p *traceModel) Chat(
	ctx context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
) (*providers.LLMResponse, error) {
	return p.respond(ctx, nil)
}

func (p *traceModel) ChatStream(
	ctx context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
	chunk func(string),
) (*providers.LLMResponse, error) {
	return p.respond(ctx, func(c providers.StreamChunk) { chunk(c.Content) })
}

func (p *traceModel) ChatStreamEvents(
	ctx context.Context,
	_ []providers.Message,
	_ []providers.ToolDefinition,
	_ string,
	_ map[string]any,
	chunk func(providers.StreamChunk),
) (*providers.LLMResponse, error) {
	return p.respond(ctx, chunk)
}

func (p *traceModel) respond(ctx context.Context, emit func(providers.StreamChunk)) (*providers.LLMResponse, error) {
	p.invocation++
	switch p.scenario {
	case "resume", "split-resume", "split-steer":
		if p.invocation > 1 {
			emit(providers.StreamChunk{Content: "Revised"})
			return &providers.LLMResponse{Content: "Revised"}, nil
		}
		prefix := ""
		if strings.HasPrefix(p.scenario, "split") {
			prefix = "First" + transcript.MessageSplitMarker
		}
		emit(providers.StreamChunk{ReasoningContent: "Checking", Content: prefix + "par"})
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-p.resume:
		}
		emit(providers.StreamChunk{Content: prefix + "partial"})
		return &providers.LLMResponse{Content: prefix + "partial", ReasoningContent: "Checking"}, nil
	case "cancel":
		if emit == nil {
			return nil, errors.New("expected streaming")
		}
		emit(providers.StreamChunk{Content: "partial"})
		<-ctx.Done()
		return nil, ctx.Err()
	case "error":
		return nil, errors.New("bad request: scripted failure")
	}
	r := &providers.LLMResponse{Usage: &providers.UsageInfo{PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15}}
	toolIterations := 2
	switch p.scenario {
	case "send-file", "limit":
		toolIterations = 1
	case "loop":
		toolIterations = 3
	}
	if p.invocation <= toolIterations {
		// Providers can restart their call IDs on every model invocation.
		r.Content = fmt.Sprintf("Checking file %d.", p.invocation)
		if strings.HasPrefix(p.scenario, "split") && p.invocation == 1 {
			r.Content = "Opening" + transcript.MessageSplitMarker + r.Content
		}
		r.ReasoningContent = fmt.Sprintf("Step %d", p.invocation)
		r.ToolCalls = []providers.ToolCall{{
			ID: "reused", Name: "read_file", Type: "function",
			Function:  &providers.FunctionCall{Name: "read_file", Arguments: `{"path":"guide.txt"}`},
			Arguments: map[string]any{"path": "guide.txt"},
		}}
	} else {
		r.Content = "Answer"
		if strings.HasPrefix(p.scenario, "split") {
			r.Content += transcript.MessageSplitMarker + "Part two"
		}
	}
	if p.scenario == "a2ui" && p.invocation <= 2 {
		message := `{"version":"1.0","createSurface":{"surfaceId":"report","components":[{"id":"root","component":"Text","text":{"@path":"/title"}}],"dataModel":{"title":"Draft"}}}`
		if p.invocation == 2 {
			message = `{"version":"1.0","updateDataModel":{"surfaceId":"report","path":"/title","value":"Confirmed"}}`
		}
		args := map[string]any{"text": "Report", "messages": []any{json.RawMessage(message)}}
		raw, _ := json.Marshal(args)
		var input map[string]any
		if err := json.Unmarshal(raw, &input); err != nil {
			return nil, err
		}
		r.ToolCalls[0].Name = "render_a2ui"
		r.ToolCalls[0].Function = &providers.FunctionCall{Name: "render_a2ui", Arguments: string(raw)}
		r.ToolCalls[0].Arguments = input
	}
	if p.scenario == "send-file" && p.invocation == 1 {
		r.ToolCalls[0].Name = "send_file"
		r.ToolCalls[0].Function.Name = "send_file"
	}
	if p.scenario == "parallel" && p.invocation == 1 {
		r.ToolCalls = append(r.ToolCalls, providers.ToolCall{
			ID: "other", Name: "read_file", Type: "function",
			Arguments: map[string]any{"path": "other.txt"},
			Function:  &providers.FunctionCall{Name: "read_file", Arguments: `{"path":"other.txt"}`},
		})
	}
	if p.scenario == "keyless" && p.invocation <= 2 {
		r.ToolCalls[0].ID = ""
	}
	if p.scenario == "stream-only" {
		if p.invocation == 3 {
			r.ReasoningContent = "Checking final result"
		}
		emit(providers.StreamChunk{ReasoningContent: r.ReasoningContent, Content: r.Content})
		r.Content, r.ReasoningContent = "", ""
		return r, nil
	}
	if p.scenario == "tool-only" && p.invocation <= 2 {
		r.Content = ""
		r.ReasoningContent = ""
	}
	if emit != nil && r.Content != "" {
		emit(providers.StreamChunk{ReasoningContent: r.ReasoningContent, Content: r.Content[:3]})
		emit(providers.StreamChunk{Content: r.Content})
	}
	return r, nil
}

type trace struct {
	Input    protocol.RunAgentInput  `json:"input"`
	Frames   []json.RawMessage       `json:"frames"`
	FollowUp *protocol.RunAgentInput `json:"followUp,omitempty"`
	History  []protocol.Message      `json:"history"`
}

func startTraceGateway(t *testing.T, model *traceModel) (testgateway.Local, *agent.AgentLoop) {
	t.Helper()
	local, al := testgateway.Start(t, model, func(c *config.Config) {
		c.Agents.Defaults.SplitOnMarker = strings.HasPrefix(model.scenario, "split")
		c.Agents.Defaults.MaxParallelToolCalls = 2
		switch model.scenario {
		case "limit":
			c.Agents.Defaults.MaxToolIterations = 1
		case "loop":
			c.Agents.Defaults.LoopDetection = config.LoopDetectionConfig{
				Enabled: true, FailureRepeatThreshold: 2, FailureCriticalThreshold: 3,
			}
		}
	}, nil)
	dir := al.GetConfig().WorkspacePath()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Repeated reads of a missing file trigger the tool-failure guard.
	if model.scenario != "loop" {
		if err := os.WriteFile(filepath.Join(dir, "guide.txt"), []byte("example text"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if model.scenario == "parallel" {
		if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("second file"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return local, al
}

func TestAGUIRun(t *testing.T) {
	for _, scenario := range []string{
		"stream", "nonstream", "split", "split-nonstream", "parallel", "keyless",
		"stream-only", "tool-only", "resume", "split-resume", "split-steer",
		"limit", "send-file", "loop", "error", "cancel", "a2ui",
	} {
		t.Run(scenario, func(t *testing.T) {
			model := &traceModel{scenario: scenario, resume: make(chan struct{})}
			local, al := startTraceGateway(t, model)
			gw, err := local.ConnectLocal(t.Context(), "")
			if err != nil {
				t.Fatal(err)
			}
			const thread = "main"
			const external = "sdk-run"
			const user = "msg-request"
			connect := func() *websocket.Conn {
				t.Helper()
				ws, _, err := websocket.DefaultDialer.Dial(
					"ws"+strings.TrimPrefix(local.URL, "http")+"/pico/ws?session_id="+thread,
					http.Header{"Authorization": {"Bearer " + local.Token}},
				)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = ws.Close() })
				if err := ws.WriteJSON(
					protocol.MustStreamFrame(protocol.FrameClientHello, thread, "", protocol.ClientHelloPayload{
						ProtocolVersion: protocol.StreamProtocolVersion,
						Capabilities:    protocol.NativeClientCapabilities(),
					}),
				); err != nil {
					t.Fatal(err)
				}
				return ws
			}
			ws := connect()
			streaming := !strings.HasSuffix(scenario, "nonstream") && scenario != "error"
			input, err := protocol.NewRunInput(
				thread,
				external,
				protocol.UserInput{ClientMessageID: user, Content: "Read the guide", Stream: &streaming},
			)
			if err != nil {
				t.Fatal(err)
			}
			result := trace{Input: input}
			steer := func() {
				sub, ready, err := al.RuntimeEventBus().Channel().OfKind(events.KindAgentInterruptReceived).SubscribeChan(t.Context(), events.SubscribeOptions{Name: "trace-steer-ready", Buffer: 1})
				if err != nil {
					t.Fatal(err)
				}
				defer sub.Close()
				follow, err := protocol.NewRunInput(thread, "steer-run", protocol.UserInput{ClientMessageID: "msg-steer", Content: "Change direction"})
				if err != nil {
					t.Fatal(err)
				}
				result.FollowUp = &follow
				if err = ws.WriteJSON(follow); err != nil {
					t.Fatal(err)
				}
				select {
				case <-ready:
					close(model.resume)
				case <-time.After(5 * time.Second):
					t.Fatal("steering not admitted")
				}
			}
			var step string
			modelSteps, toolSteps := 0, 0
			retracted := map[string]bool{}
			var lastTextID string
			reasoningOpen := false
			started, stopped, ended, resumed := false, false, false, false
			var bodies []string
			var calls []string
			var body strings.Builder
			for {
				_ = ws.SetReadDeadline(time.Now().Add(15 * time.Second))
				_, data, err := ws.ReadMessage()
				if err != nil {
					t.Fatalf("read: %v (events %d)", err, len(result.Frames))
				}
				result.Frames = append(result.Frames, json.RawMessage(data))
				var f protocol.StreamFrame
				if err = json.Unmarshal(data, &f); err != nil {
					t.Fatal(err)
				}
				if f.Type == protocol.FrameServerHello {
					if resumed {
						continue
					}
					if err := ws.WriteJSON(input); err != nil {
						t.Fatal(err)
					}
					continue
				}
				if f.Type == protocol.FrameInputRejected {
					t.Fatal(string(data))
				}
				if f.Type == protocol.FramePong {
					break
				}
				if !f.IsEvent() {
					continue
				}
				if f.SessionOnly && f.Type == protocol.EventActivitySnapshot && !started {
					continue
				}
				if f.SessionOnly || ended || !started && f.Type != protocol.EventRunStarted {
					t.Fatalf("out-of-run event %s", data)
				}
				if f.TurnID != user {
					t.Fatalf("wrong journal owner %q for %s", f.TurnID, data)
				}
				switch f.Type {
				case protocol.EventRunStarted:
					v, _ := protocol.DecodePayload[protocol.RunStartedPayload](f)
					if started || v.ThreadID != thread || v.RunID != external || v.Resumed != resumed {
						t.Fatalf("bad run start: %s", data)
					}
					started = true
				case protocol.EventStepStarted:
					v, _ := protocol.DecodePayload[protocol.StepPayload](f)
					if step != "" {
						t.Fatalf("step %s still open at %s", step, data)
					}
					step = v.StepName
					switch step {
					case "model":
						modelSteps++
					case "tools":
						toolSteps++
					default:
						t.Fatalf("unexpected step: %s", data)
					}
				case protocol.EventStepFinished:
					v, _ := protocol.DecodePayload[protocol.StepPayload](f)
					if v.StepName != step || step == "" {
						t.Fatalf("mismatched step end for %q: %s", step, data)
					}
					step = ""
					if scenario == "stream-only" && reasoningOpen {
						t.Fatal("open reasoning at end of model step")
					}
				case protocol.EventReasoningStart:
					reasoningOpen = true
				case protocol.EventReasoningEnd:
					reasoningOpen = false
				case protocol.EventTextMessageStart:
					v, _ := protocol.DecodePayload[protocol.TextMessageStartPayload](f)
					lastTextID = v.MessageID
					if retracted[lastTextID] {
						t.Fatalf("reused withdrawn text identity %q", lastTextID)
					}
					body.Reset()
				case protocol.EventTextMessageContent:
					v, _ := protocol.DecodePayload[protocol.TextMessageContentPayload](f)
					body.WriteString(v.Delta)
					if scenario == "split-steer" && v.Delta == "par" {
						steer()
					}
					if strings.HasSuffix(scenario, "resume") && v.Delta == "par" {
						if !resumed {
							_ = ws.Close()
							ws = connect()
							started, resumed = false, true
							result.Frames = nil
							bodies = nil
							step, modelSteps, toolSteps = "", 0, 0
						} else {
							close(model.resume)
						}
					}
					if scenario == "cancel" && !stopped {
						stopped = true
						if err := gw.StopTurn(t.Context(), protocol.SessionSummary{ChatID: thread}, user); err != nil {
							t.Fatal(err)
						}
					}
				case protocol.EventTextMessageEnd:
					bodies = append(bodies, body.String())
				case protocol.EventToolCallResult:
					if step != "tools" {
						t.Fatalf("tool result outside tools step: %s", data)
					}
				case protocol.EventToolCallStart:
					if step != "model" {
						t.Fatalf("tool request outside model step: %s", data)
					}
					v, _ := protocol.DecodePayload[protocol.ToolCallStartPayload](f)
					if v.ParentMessageID == "" {
						t.Fatal("missing parent")
					}
					calls = append(calls, v.ToolCallID)
				case protocol.EventCustom:
					v, _ := protocol.DecodePayload[protocol.CustomEventPayload](f)
					if v.Name == protocol.CustomMessageRetract {
						var r protocol.MessageRetractEventValue
						_ = json.Unmarshal(v.Value, &r)
						retracted[r.MessageID] = true
						if scenario != "split-steer" && strings.HasPrefix(r.MessageID, "reply:") {
							t.Fatalf("assistant text was retracted: %s", data)
						}
					}
				case protocol.EventRunFinished, protocol.EventRunError:
					if (scenario == "error") != (f.Type == protocol.EventRunError) {
						t.Fatalf("wrong outcome: %s", data)
					}
					if f.Type == protocol.EventRunFinished {
						v, _ := protocol.DecodePayload[protocol.RunFinishedPayload](f)
						if v.RunID != external || v.ThreadID != thread ||
							(scenario == "cancel") != (v.Outcome.Type == "cancelled") {
							t.Fatal(string(data))
						}
					}
					ended = true
					// A transport barrier checks that the terminal event is last.
					if err := ws.WriteJSON(protocol.StreamFrame{Type: protocol.FramePing}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if !started || !ended || step != "" {
				t.Fatal("missing run boundaries")
			}
			if scenario != "error" && scenario != "cancel" {
				want := "Checking file 1.|Checking file 2.|Answer"
				if strings.HasPrefix(scenario, "split") {
					want = "Opening|" + want + "|Part two"
				}
				count := 2
				switch scenario {
				case "send-file":
					count = 1
					want = "Checking file 1."
					if modelSteps != 1 || toolSteps != 1 {
						t.Fatalf("unexpected file steps: %d model, %d tools", modelSteps, toolSteps)
					}
				case "loop":
					count = 3
					if len(bodies) != 4 || !strings.HasPrefix(bodies[3], "I stopped because the same tool kept failing") ||
						modelSteps != 3 || toolSteps != 3 {
						t.Fatalf("loop guard did not end the tool step: %q (%d model, %d tools)", bodies, modelSteps, toolSteps)
					}
					want = "Checking file 1.|Checking file 2.|Checking file 3.|" + bodies[3]
				case "limit":
					count = 1
					want = "Checking file 1.|Answer"
					if modelSteps != 2 || toolSteps != 1 {
						t.Fatalf("wrap-up steps: %d model, %d tools", modelSteps, toolSteps)
					}
				case "split-steer":
					count = 0
					if len(retracted) != 3 || retracted[lastTextID] {
						t.Fatalf("withdrawn segments: %v, final ID %s", retracted, lastTextID)
					}
					want = "First|partial|Revised"
				case "split-resume":
					count = 0
					want = "First|partial"
				case "parallel":
					count = 3
				case "tool-only":
					want = "Answer"
				case "resume":
					count = 0
					want = "partial"
				}
				seen := make(map[string]bool)
				for _, id := range calls {
					if id == "" || seen[id] {
						t.Fatalf("invalid tool ID %q", id)
					}
					seen[id] = true
				}
				if strings.Join(bodies, "|") != want || len(calls) != count {
					t.Fatalf("unexpected bodies or calls: %q %q", bodies, calls)
				}
			}
			key, _, err := al.SessionFor(pico.SessionMessage(thread, user))
			if err != nil {
				t.Fatal(err)
			}
			detail, err := gw.GetSession(t.Context(), key, 100, nil)
			if err != nil {
				t.Fatal(err)
			}
			result.History = detail.Messages
			if scenario == "a2ui" {
				n := 0
				for _, m := range result.History {
					if m.A2UI == nil {
						continue
					}
					n++
					if m.SurfaceID != "report" || len(m.A2UI.Versions) != 1 || !strings.Contains(string(m.A2UI.Operations[0]), "Confirmed") {
						t.Fatalf("wrong restored activity: %v", m.A2UI)
					}
				}
				if n != 1 {
					t.Fatalf("wanted one updated surface, got %d", n)
				}
			}
			if scenario == "loop" {
				thoughts := 0
				for _, m := range result.History {
					if m.Role == "reasoning" {
						thoughts++
					}
				}
				if thoughts != 3 {
					t.Fatalf("expected reasoning only for the three model steps, got %d messages", thoughts)
				}
			}
			if scenario == "stream-only" {
				n := len(result.History)
				if n < 2 || result.History[n-2].Role != "reasoning" || result.History[n-2].Content != "Checking final result" || result.History[n-1].Content != "Answer" {
					t.Fatalf("missing stream-only final: %+v", result.History)
				}
			}
			if folder := os.Getenv("PICOBOT_AGUI_TRACES"); folder != "" {
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(folder, scenario+".json"), raw, 0o600); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

// A text-only Pico peer does not receive TOOL_CALL_* frames. Verify what
// actually reaches its input bus when the tool loop ends without another
// model call, including when the Gateway itself supplies the last message.
func TestBridgeTerminalToolStep(t *testing.T) {
	for _, scenario := range []string{"send-file", "loop"} {
		t.Run(scenario, func(t *testing.T) {
			local, _ := startTraceGateway(t, &traceModel{scenario: scenario})
			mb := bus.NewMessageBus()
			defer mb.Close()
			peer, err := pico.NewPicoClientChannel(&config.Channel{Type: config.ChannelPicoClient, Enabled: true}, &config.PicoClientSettings{
				URL:       "ws" + strings.TrimPrefix(local.URL, "http") + "/pico/ws",
				SessionID: "bridge", Token: *config.NewSecureString(local.Token),
			}, mb)
			if err != nil {
				t.Fatal(err)
			}
			if err = peer.Start(t.Context()); err != nil {
				t.Fatal(err)
			}
			defer peer.Stop(t.Context())
			if _, err = peer.Send(t.Context(), bus.OutboundMessage{ChatID: "pico_client:bridge", Content: "Send the guide"}); err != nil {
				t.Fatal(err)
			}
			select {
			case reply := <-mb.InboundChan():
				want := "[guide.txt] /pico/media/"
				if scenario == "loop" {
					want = "I stopped because the same tool kept failing"
				}
				if !strings.HasPrefix(reply.Content, want) || strings.Contains(reply.Content, "Checking file") {
					t.Fatalf("unexpected bridged reply %q", reply.Content)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no bridge delivery")
			}
		})
	}
}
