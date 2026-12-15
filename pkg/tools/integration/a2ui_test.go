package integrationtools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

func TestRenderUIToolValidateAndSend(t *testing.T) {
	tool := NewRenderUITool()
	var delivered a2ui.Batch
	var caption string
	tool.SetSendCallback(func(ctx context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		if toolshared.ToolChannel(ctx) != "pico" || toolshared.ToolChatID(ctx) != "pico:sess-1" {
			t.Fatal("wrong conversation")
		}
		delivered, caption = *out, text
		return nil
	})
	ctx := toolshared.WithToolContext(context.Background(), "pico", "pico:sess-1")

	// Invalid payload returns error for LLM self-correction.
	bad := tool.Execute(ctx, map[string]any{
		"messages": []any{map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": ""}}},
	})
	if !bad.IsError || !strings.Contains(bad.ForLLM, "surfaceId") {
		t.Fatalf("expected validation error, got %+v", bad)
	}

	// Valid A2UI 1.0 batch succeeds and invokes sendCallback.
	res := tool.Execute(ctx, map[string]any{
		"fallback_text": "Please confirm your RSVP",
		"messages": []any{
			map[string]any{
				"version": "1.0",
				"createSurface": map[string]any{
					"surfaceId": "rsvp-1",
					"catalogId": a2ui.BasicCatalogID,
				},
			},
			map[string]any{
				"version": "1.0",
				"updateComponents": map[string]any{
					"surfaceId": "rsvp-1",
					"components": []any{
						map[string]any{"id": "root", "component": "Text", "text": "Hello"},
					},
				},
			},
		},
	})
	if res.IsError {
		t.Fatalf("unexpected error: %s", res.ForLLM)
	}
	if caption != "Please confirm your RSVP" || len(delivered.Operations) != 2 ||
		delivered.Operations[0].SurfaceID() != "rsvp-1" {
		t.Fatalf("unexpected delivery: %+v", delivered)
	}
	for _, key := range []string{"channel", "chat_id"} {
		if _, advertised := tool.Parameters()["properties"].(map[string]any)[key]; advertised {
			t.Fatalf("advertised target override %s", key)
		}
		if r := tool.Execute(
			ctx,
			map[string]any{"layout": []any{map[string]any{"component": "Text", "text": "Hi"}}, key: "other"},
		); !r.IsError {
			t.Fatal("redirect accepted")
		}
	}
}

func TestRenderUIToolLimitsFallBackOnlyForNewCards(t *testing.T) {
	tool := NewRenderUITool()
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:main")
	deliveries := 0
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		deliveries++
		if text != "Summary" || len(out.Operations) != 0 {
			t.Errorf("unexpected fallback: %+v", out)
		}
		return nil
	})
	update := map[string]any{"version": a2ui.Version, "updateDataModel": map[string]any{
		"surfaceId": "card", "path": "/items", "value": make([]any, a2ui.MaxArrayLength+1),
	}}
	args := map[string]any{"messages": []any{
		map[string]any{
			"version": a2ui.Version,
			"createSurface": map[string]any{
				"surfaceId": "card",
				"catalogId": "https://picoclaw.dev/a2ui/v1_0/catalog.json",
			},
		},
		update,
	}, "fallback_text": "Summary"}
	result := tool.Execute(ctx, args)
	if !result.IsError || !errors.Is(result.Err, a2ui.ErrLimit) || !strings.Contains(result.ForLLM, "4096") ||
		deliveries != 0 {
		t.Fatalf("must allow retry before fallback: %+v", result)
	}
	args["fallback_on_limit"] = true
	result = tool.Execute(ctx, args)
	if result.IsError || !result.Silent || !result.ResponseHandled || deliveries != 1 {
		t.Fatalf("initial fallback: %+v, sends=%d", result, deliveries)
	}
	result = tool.Execute(
		ctx,
		map[string]any{"messages": []any{update}, "fallback_text": "Summary", "fallback_on_limit": true},
	)
	if !result.IsError || deliveries != 1 {
		t.Fatalf("oversized update replaced existing UI: %+v", result)
	}
	mixed := []any{
		map[string]any{
			"version":       a2ui.Version,
			"createSurface": map[string]any{"surfaceId": "different", "catalogId": a2ui.BasicCatalogID},
		},
		update,
	}
	result = tool.Execute(ctx, map[string]any{"messages": mixed, "fallback_text": "Summary", "fallback_on_limit": true})
	if !errors.Is(result.Err, a2ui.ErrLimit) || deliveries != 1 {
		t.Fatal("mixed update sent fallback text")
	}
}

func TestRenderUIDescriptionExampleIsExecutable(t *testing.T) {
	tool := NewRenderUITool()
	_, example, ok := strings.Cut(tool.Description(), "Example messages:\n")
	if !ok {
		t.Fatal("missing example")
	}
	raw, _, ok := strings.Cut(example, "\n\n")
	if !ok {
		t.Fatal("missing end of messages")
	}
	var messages []a2ui.ServerMessage
	tool.SetSendCallback(
		func(_ context.Context, payload bus.Presentation, text string) error {
			out := payload.(*a2ui.Batch)
			messages = out.Operations
			return nil
		},
	)
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:main")
	var input []any
	if err := json.Unmarshal([]byte(raw), &input); err != nil {
		t.Fatal(err)
	}
	if result := tool.Execute(ctx, map[string]any{"messages": input}); result.IsError {
		t.Fatal(result.ForLLM)
	}
	snap, _, err := (a2ui.Snapshot{}).Apply(messages, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Cards[0].Surface
	if s.Version != "1.0" || s.RootID() != "root" {
		t.Fatalf("unexpected surface %v", s)
	}
	var ids []string
	err = s.Walk(func(c a2ui.Component, scope string) {
		if c.Component != "Button" {
			return
		}
		action, ok := a2ui.ParseAction(c.Props["action"])
		if !ok || action.Event == nil {
			t.Fatalf("no event: %+v", c)
		}
		msg := s.BuildAction(c.ID, action.Event, scope)
		if checkErr := snap.CheckEvent(msg); checkErr != nil {
			t.Fatal(checkErr)
		}
		ids = append(ids, msg.Action.Context["id"].(string))
	})
	if err != nil || strings.Join(ids, ",") != "a,b" {
		t.Fatalf("template actions %v: %v", ids, err)
	}
}

func TestRenderUICompactScenes(t *testing.T) {
	tool := NewRenderUITool()
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:main")
	var delivered [][]a2ui.ServerMessage
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		if text != "Summary" {
			t.Fatal("lost summary")
		}
		delivered = append(delivered, out.Operations)
		return nil
	})
	seen := map[string]bool{}
	for _, scene := range []map[string]any{
		{"component": "Weather", "title": "Town", "temperature": "19°C"},
		{"component": "ProductComparison", "title": "Options", "items": []any{map[string]any{"id": "a", "name": "Small"}}},
		{"component": "TravelPlan", "title": "Trip", "days": []any{map[string]any{"label": "Today", "stops": []any{map[string]any{"title": "Park"}}}}},
		{"component": "DataDashboard", "title": "Sales", "metrics": []any{map[string]any{"label": "Today", "value": 45}}},
	} {
		res := tool.Execute(ctx, map[string]any{"layout": []any{scene}, "fallback_text": "Summary"})
		if res.IsError {
			t.Fatal(res.ForLLM)
		}
		if scene["id"] != nil {
			t.Fatal("mutated model input")
		}
		msgs := delivered[len(delivered)-1]
		if len(msgs) != 1 || msgs[0].Version != a2ui.Version {
			t.Fatal(msgs)
		}
		cs := msgs[0].CreateSurface
		if cs == nil || cs.SurfaceID == "" || seen[cs.SurfaceID] || cs.CatalogID != a2ui.PicoClawCatalogID ||
			len(cs.Components) != 1 ||
			cs.Components[0].ID != "root" ||
			cs.Components[0].Component != scene["component"] {
			t.Fatalf("wrong card %+v", cs)
		}
		seen[cs.SurfaceID] = true
	}
	for _, bad := range []map[string]any{
		{},
		{"layout": true},
		{"layout": []any{map[string]any{"component": "Button"}}},
		{"layout": []any{map[string]any{"component": "TravelPlan", "title": "Trip"}}},
		{"layout": []any{map[string]any{"component": "Weather", "title": "Town", "temperature": "18°C"}}, "messages": []any{}},
	} {
		if res := tool.Execute(ctx, bad); !res.IsError {
			t.Fatal("invalid scene accepted")
		}
	}
	if len(delivered) != 4 {
		t.Fatal("invalid input reached channel")
	}
}

func TestRenderUISceneReply(t *testing.T) {
	tool := NewRenderUITool()
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:room")
	var snapshot a2ui.Snapshot
	sends := 0
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		sends++
		var err error
		snapshot, _, err = snapshot.Apply(out.Operations, text, time.Now())
		return err
	})
	scene := map[string]any{
		"component":   "ProductComparison",
		"title":       "Choose",
		"selectLabel": "Pick",
		"items":       []any{map[string]any{"id": "a", "name": "Air"}},
	}
	if res := tool.Execute(ctx, map[string]any{"layout": []any{scene}}); res.IsError {
		t.Fatal(res.ForLLM)
	}
	original := snapshot.Cards[0].Surface
	root := original.Components["root"]
	action, ok := a2ui.ParseAction(root.Props["action"])
	if !ok || action.Event == nil || action.Event.Name != "select_option" || scene["action"] != nil {
		t.Fatal("missing selection event or mutated input")
	}
	reply := toolshared.WithInteraction(ctx, bus.Interaction{TargetID: original.ID})
	for _, tc := range []struct {
		ctx  context.Context
		args map[string]any
	}{
		{ctx, map[string]any{"result_text": "Chosen"}},
		{reply, map[string]any{"result_text": " "}},
		{reply, map[string]any{"result_text": "Chosen", "layout": []any{scene}}},
		{reply, map[string]any{"result_text": "Chosen", "chat_id": "elsewhere"}},
		{reply, map[string]any{"layout": []any{scene}, "channel": "elsewhere"}},
	} {
		if res := tool.Execute(tc.ctx, tc.args); !res.IsError {
			t.Errorf("accepted invalid reply %+v", tc.args)
		}
	}
	if sends != 1 {
		t.Fatal("invalid replies reached the channel")
	}
	for _, node := range []map[string]any{scene, {"component": "Text", "text": "Picked Air"}} {
		if res := tool.Execute(reply, map[string]any{"layout": []any{node}}); res.IsError {
			t.Fatal(res.ForLLM)
		}
		if len(snapshot.Cards) != 1 || !snapshot.Current(original.ID, original.InstanceID) {
			t.Fatal("lost original card")
		}
	}
	found := false
	if err := snapshot.Cards[0].Surface.Walk(
		func(c a2ui.Component, _ string) { found = found || c.Props["text"] == "Picked Air" },
	); err != nil ||
		!found {
		t.Fatal("missing text reply")
	}
}

func TestRenderUICommitLimitAndFallback(t *testing.T) {
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:room")
	tool := NewRenderUITool()
	var deliveries int
	var fail bool
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		if len(out.Operations) != 0 {
			return a2ui.LimitError("table cells", 2100, 2048)
		}
		if fail {
			return errors.New("disconnected")
		}
		if text != "Summary" {
			t.Fatalf("wrong text %q", text)
		}
		deliveries++
		return nil
	})
	args := map[string]any{
		"layout":        []any{map[string]any{"component": "Text", "text": "Content"}},
		"fallback_text": "Summary",
	}
	if result := tool.Execute(
		ctx,
		args,
	); !result.IsError || !strings.Contains(result.ForLLM, "table cells") ||
		deliveries != 0 {
		t.Fatalf("first attempt: %+v", result)
	}
	args["fallback_on_limit"] = true
	if result := tool.Execute(
		ctx,
		args,
	); result.IsError || !result.Silent || !result.ResponseHandled ||
		deliveries != 1 {
		t.Fatalf("fallback: %+v", result)
	}
	if result := tool.Execute(
		toolshared.WithInteraction(ctx, bus.Interaction{TargetID: "sheet"}),
		args,
	); !result.IsError ||
		deliveries != 1 {
		t.Fatal("incorrect fallback on update")
	}
	fail = true
	if result := tool.Execute(ctx, args); !result.IsError || !strings.Contains(result.ForLLM, "disconnected") {
		t.Fatalf("lost delivery error: %+v", result)
	}
}
