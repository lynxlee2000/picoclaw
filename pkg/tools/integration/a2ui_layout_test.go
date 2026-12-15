package integrationtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	"github.com/sipeed/picoclaw/pkg/bus"
	toolshared "github.com/sipeed/picoclaw/pkg/tools/shared"
)

func TestRenderUILayoutRoundTrip(t *testing.T) {
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:room")
	tool := NewRenderUITool()
	var snap a2ui.Snapshot
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		var err error
		snap, _, err = snap.Apply(out.Operations, text, time.Now())
		return err
	})
	var args map[string]any
	if err := json.Unmarshal([]byte(`{"layout":[
		{"component":"Text","text":"## Library"},
		{"component":"Grid","columns":2,"children":[{"component":"Weather","title":"Town","temperature":"22°C"},{"component":"Metric","label":"Available","value":2}]},
		{"component":"TextField","field":"a/b~c","label":"Name","required":"Please enter a name"},
		{"component":"ChoicePicker","label":"Time","options":["Morning","Evening"],"value":"Morning"},
		{"component":"CheckBox","label":"Seat"},
		{"component":"Button","text":"Reserve"}
	],"fallback_text":"Library"}`), &args); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(args)
	if res := tool.Execute(ctx, args); res.IsError {
		t.Fatal(res.ForLLM)
	}
	after, _ := json.Marshal(args)
	if string(before) != string(after) {
		t.Fatal("mutated tool arguments")
	}
	s := snap.Cards[0].Surface
	var btn, field a2ui.Component
	seen := map[string]bool{}
	if err := s.Walk(func(c a2ui.Component, _ string) {
		if seen[c.ID] {
			t.Errorf("duplicate %q", c.ID)
		}
		seen[c.ID] = true
		switch c.Component {
		case "Button":
			btn = c
		case "TextField":
			field = c
		}
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(s.Components) || s.Components["root"].Component != "Card" ||
		s.CatalogID != a2ui.PicoClawCatalogID {
		t.Fatal("unreachable layout nodes or missing root")
	}
	path, ok := s.BindingPath(field.Props["value"], "/")
	if !ok || !strings.HasSuffix(path, "/a~1b~0c") {
		t.Fatalf("wrong binding %s", path)
	}
	draft := s.Clone()
	if err := draft.SetData(path, "June"); err != nil {
		t.Fatal(err)
	}
	action, ok := a2ui.ParseAction(btn.Props["action"])
	if !ok || action.Event == nil {
		t.Fatal("missing submit event")
	}
	event := draft.BuildAction(btn.ID, action.Event, "/")
	if err := snap.CheckEvent(event); err != nil {
		t.Fatal(err)
	}
	fields := event.Action.Context["fields"].(map[string]any)
	if event.Action.Name != a2ui.SubmitLayout || event.Action.Context["button"] != "Reserve" ||
		fields["a/b~c"] != "June" ||
		fields["Seat"] != false ||
		fields["Time"].([]any)[0] != "Morning" {
		t.Fatalf("wrong payload %v", event)
	}
	reply := toolshared.WithInteraction(ctx, bus.Interaction{TargetID: s.ID})
	if res := tool.Execute(reply, args); res.IsError {
		t.Fatal(res.ForLLM)
	}
	next := snap.Cards[0].Surface
	if len(snap.Cards) != 1 || next.InstanceID != s.InstanceID || next.Revision <= s.Revision ||
		!errors.Is(snap.CheckEvent(event), a2ui.ErrStaleAction) {
		t.Fatal("failed to replace layout or retire controls")
	}
	if _, ok := a2ui.GetPointer(next.Data, path); ok {
		t.Fatal("reused old draft binding")
	}
}

func TestRenderUILayoutLimits(t *testing.T) {
	tool := NewRenderUITool()
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:chat")
	calls := 0
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		calls++
		if text != "Summary" || len(out.Operations) != 0 {
			t.Fatal("invalid card delivered")
		}
		return nil
	})
	field := map[string]any{"component": "TextField", "label": "A"}
	for _, bad := range []map[string]any{
		{"layout": []any{}},
		{"layout": []any{field, field}},
		{"layout": []any{"node-id"}},
		{"layout": []any{map[string]any{"component": "Tabs", "tabs": []any{map[string]any{"title": "Missing"}}}}},
		{"layout": []any{map[string]any{"component": "Row", "children": []any{"root"}}}},
		{"layout": []any{map[string]any{"component": "Script"}}},
		{"layout": []any{map[string]any{"component": "Button", "label": "undeclared alias"}}},
		{"layout": []any{map[string]any{"component": "Button", "label": "A", "text": "B"}}},
		{"layout": []any{map[string]any{"component": "TextField", "label": "Name", "required": true}}},
		{"layout": []any{map[string]any{"component": "TextField", "label": "Name", "required": "Missing", "@checks": []any{}}}},
		{"layout": []any{map[string]any{"component": "Text"}}},
		{"layout": []any{map[string]any{"component": "CheckBox", "label": "A", "value": "true"}}},
		{"layout": []any{map[string]any{"component": "ChoicePicker", "label": "A", "options": []any{"red", "blue"}, "value": "unknown"}}},
		{"layout": []any{map[string]any{"component": "Button", "text": "Run", "action": map[string]any{"event": map[string]any{"name": ""}}}}},
		{"layout": []any{field}, "messages": []any{}},
		{"layout": []any{field}, "scene": field},
		{"layout": []any{field}, "result_text": "no"},
	} {
		if !tool.Execute(ctx, bad).IsError {
			t.Errorf("accepted %v", bad)
		}
	}
	var deep any = field
	for range a2ui.MaxRenderDepth {
		deep = map[string]any{"component": "Column", "children": []any{deep}}
	}
	for _, items := range [][]any{{deep}, make([]any, a2ui.MaxComponents)} {
		args := map[string]any{"layout": items, "fallback_text": "Summary"}
		if res := tool.Execute(
			ctx,
			args,
		); !errors.Is(res.Err, a2ui.ErrLimit) ||
			!strings.Contains(res.ForLLM, "layout") {
			t.Fatalf("missing actionable limit: %+v", res)
		}
		args["fallback_on_limit"] = true
		if res := tool.Execute(ctx, args); res.IsError || !res.Silent {
			t.Fatal(res.ForLLM)
		}
		if res := tool.Execute(
			toolshared.WithInteraction(ctx, bus.Interaction{TargetID: "x"}),
			args,
		); !res.IsError ||
			!errors.Is(res.Err, a2ui.ErrLimit) {
			t.Fatal("oversize update not rejected")
		}
	}
	for _, args := range []map[string]any{{"layout": []any{field}, "chat_id": "elsewhere"}, {"messages": []any{}, "channel": "elsewhere"}} {
		if _, err := prepareRender(
			toolshared.WithInteraction(ctx, bus.Interaction{TargetID: "x"}),
			args,
		); err == nil {
			t.Fatal("redirected a card reply")
		}
	}
	if calls != 2 {
		t.Fatalf("fallback calls %d", calls)
	}
}

func TestInlineExamples(t *testing.T) {
	count := 0
	for _, line := range strings.Split(NewRenderUITool().Description(), "\n") {
		if !strings.HasPrefix(line, `{"layout":`) {
			continue
		}
		count++
		var args map[string]any
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		req, err := prepareRender(t.Context(), args)
		msgs := req.batch.Operations
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := (a2ui.Snapshot{}).Apply(msgs, "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if count < 2 {
		t.Fatal("missing layout examples")
	}
}

func TestLayoutModalStaysLocal(t *testing.T) {
	layout := []any{
		map[string]any{
			"component": "Modal",
			"trigger":   "Details",
			"content":   map[string]any{"component": "Text", "text": "More info"},
		},
	}
	msgs, err := a2ui.CompileLayout(layout, "")
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := (a2ui.Snapshot{}).Apply(msgs, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	err = snap.Cards[0].Surface.Walk(func(c a2ui.Component, _ string) {
		kinds = append(kinds, c.Component)
		if c.Props["action"] != nil {
			t.Fatalf("modal sends a form: %v", c)
		}
	})
	if err != nil || strings.Join(kinds, ",") != "Card,Column,Modal,Button,Text,Text" {
		t.Fatalf("modal tree %v %v", kinds, err)
	}
}

func TestLayoutTabGroups(t *testing.T) {
	var items []any
	if err := json.Unmarshal(
		[]byte(
			`[{"component":"Divider"},{"component":"Tabs","tabs":[{"title":"B","children":[{"component":"Text","text":"first"},{"component":"Text","text":"third"}]},{"title":"A","text":"second"}]},{"component":"Divider"},{"component":"Tabs","tabs":[{"title":"C","text":"fourth"}]}]`,
		),
		&items,
	); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(items)
	msgs, err := a2ui.CompileLayout(items, "")
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(items)
	if string(before) != string(after) {
		t.Fatal("modified caller's nodes")
	}
	snap, _, err := (a2ui.Snapshot{}).Apply(msgs, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	var labels, content []string
	s := snap.Cards[0].Surface
	err = s.Walk(func(c a2ui.Component, scope string) {
		if _, ok := c.Props["tab"]; ok {
			t.Error("shorthand reached renderer")
		}
		switch c.Component {
		case "Tabs":
			labels = append(labels, "|")
			for _, tab := range a2ui.ParseTabs(c.Props["tabs"]) {
				labels = append(labels, s.ResolveString(tab.Title, scope))
			}
		case "Divider":
			content = append(content, "-")
		case "Text":
			content = append(content, s.ResolveString(c.Props["text"], scope))
		}
	})
	if err != nil || strings.Join(labels, "") != "|BA|C" ||
		strings.Join(content, " ") != "- first third second - fourth" {
		t.Fatalf("groups %v %v %v", labels, content, err)
	}
}

func TestLayoutInitialValue(t *testing.T) {
	for _, tc := range []struct {
		input string
		want  string
	}{
		{`{"component":"ChoicePicker","label":"Time","options":["18:30","19:30"],"value":"18:30"}`, `["18:30"]`},
		{`{"component":"ChoicePicker","label":"Time","options":["18:30","19:30"],"value":["19:30"]}`, `["19:30"]`},
		{`{"component":"CheckBox","label":"Join","value":false}`, "false"},
		{`{"component":"ChoicePicker","label":"Time","options":["18:30"],"value":"unknown"}`, ""},
	} {
		var m map[string]any
		if err := json.Unmarshal([]byte(tc.input), &m); err != nil {
			t.Fatal(err)
		}
		msgs, err := a2ui.CompileLayout([]any{m}, "")
		if tc.want == "" {
			if err == nil {
				t.Fatal("accepted invalid option")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		snap, _, err := (a2ui.Snapshot{}).Apply(msgs, "", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		s := snap.Cards[0].Surface
		comp := s.Components[s.Order[len(s.Order)-1]]
		v, err := json.Marshal(s.ResolveValue(comp.Props["value"], "/"))
		if err != nil || string(v) != tc.want {
			t.Fatalf("initial value got %s, want %s", v, tc.want)
		}
	}
}

func TestLayoutFullReplacementAndTargeting(t *testing.T) {
	ctx := toolshared.WithToolContext(t.Context(), "pico", "pico:room")
	tool := NewRenderUITool()
	var snap a2ui.Snapshot
	tool.SetSendCallback(func(_ context.Context, payload bus.Presentation, text string) error {
		out := payload.(*a2ui.Batch)
		var err error
		snap, _, err = snap.Apply(out.Operations, text, time.Now())
		return err
	})
	rows := make([]any, 0, 61)
	for i := range 60 {
		rows = append(rows, map[string]any{"component": "TextField", "label": fmt.Sprintf("Field %d", i)})
	}
	rows = append(rows, map[string]any{"component": "Button", "text": "Search", "event": "search_trains"})
	args := map[string]any{"layout": rows}
	if res := tool.Execute(ctx, args); res.IsError {
		t.Fatal(res.ForLLM)
	}
	orig := snap.Cards[0].Surface
	reply := toolshared.WithInteraction(ctx, bus.Interaction{TargetID: orig.ID})
	for i := range 12 {
		s := snap.Cards[0].Surface
		var event a2ui.ClientMessage
		n := 0
		if err := s.Walk(func(c a2ui.Component, scope string) {
			n++
			if c.Component == "Button" {
				act, _ := a2ui.ParseAction(c.Props["action"])
				event = s.BuildAction(c.ID, act.Event, scope)
			}
		}); err != nil {
			t.Fatal(err)
		}
		if n != 64 || len(s.Components) != n || len(s.Order) != n || !snap.Current(orig.ID, orig.InstanceID) {
			t.Fatalf("step %d: %d live, %d stored, %d ordered", i, n, len(s.Components), len(s.Order))
		}
		if err := snap.CheckEvent(
			event,
		); err != nil || event.Action.Name != "search_trains" || event.Action.Context["button"] != "Search" ||
			len(event.Action.Context["fields"].(map[string]any)) != 60 {
			t.Fatalf("event: %+v %v", event, err)
		}
		if res := tool.Execute(reply, args); res.IsError {
			t.Fatal(res.ForLLM)
		}
		if !errors.Is(snap.CheckEvent(event), a2ui.ErrStaleAction) {
			t.Fatal("old control still accepted")
		}
	}
	scene := map[string]any{"component": "Weather", "title": "Today", "temperature": "24°C"}
	if result := tool.Execute(
		ctx,
		map[string]any{"surface_id": orig.ID, "layout": []any{scene}},
	); result.IsError || len(snap.Cards) != 1 ||
		len(snap.Cards[0].Surface.Components) != 1 {
		t.Fatal(result.ForLLM)
	}
	if result := tool.Execute(
		ctx,
		map[string]any{"surface_id": orig.ID, "layout": rows},
	); result.IsError || len(snap.Cards) != 1 ||
		!snap.Current(orig.ID, orig.InstanceID) {
		t.Fatal(result.ForLLM)
	}
	if result := tool.Execute(
		reply,
		map[string]any{"new_card": true, "layout": []any{scene}},
	); result.IsError || len(snap.Cards) != 2 ||
		len(snap.Cards[0].Surface.Components) != 64 {
		t.Fatal(result.ForLLM)
	}
	other := snap.Cards[1].Surface
	if result := tool.Execute(reply, map[string]any{
		"surface_id": other.ID,
		"layout":     []any{map[string]any{"component": "Text", "text": "updated"}},
	}); result.IsError || snap.Cards[1].Surface.Revision <= other.Revision || len(snap.Cards[0].Surface.Components) != 64 {
		t.Fatal("explicit target did not update the other card in this conversation")
	}
	for _, bad := range []map[string]any{
		{"surface_id": orig.ID, "layout": rows, "chat_id": "pico:other"},
		{"surface_id": "another", "layout": []any{scene}},
		{"surface_id": orig.ID, "result_text": "no"},
		{"surface_id": orig.ID, "layout": []any{scene}, "new_card": true},
		{"surface_id": "", "layout": rows},
		{"new_card": true, "layout": rows, "channel": "elsewhere"},
	} {
		if res := tool.Execute(reply, bad); !res.IsError {
			t.Fatal("accepted invalid target")
		}
	}
}

func TestLayoutCustomEventAndLocalLink(t *testing.T) {
	var args map[string]any
	if err := json.Unmarshal(
		[]byte(
			`{"layout":[{"component":"TextField","label":"City","value":"Xi'an"},{"component":"Button","text":"Look up","action":{"event":{"name":"lookup","context":{"mode":"train"}}}},{"component":"Button","text":"Details","url":"https://example.org/"}]}`,
		),
		&args,
	); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(args)
	req, err := prepareRender(t.Context(), args)
	msgs := req.batch.Operations
	if err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(args)
	if string(before) != string(after) {
		t.Fatal("modified input")
	}
	snap, _, err := (a2ui.Snapshot{}).Apply(msgs, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Cards[0].Surface
	var foundEvent, foundLink bool
	for _, c := range s.Components {
		if c.Component != "Button" {
			continue
		}
		act, ok := a2ui.ParseAction(c.Props["action"])
		if !ok {
			t.Fatal("missing action")
		}
		if act.FunctionCall != nil {
			foundLink = act.FunctionCall.Call == "openUrl" &&
				s.EvalFunction(act.FunctionCall, "/") == "https://example.org/"
		} else {
			event := s.BuildAction(c.ID, act.Event, "/").Action
			foundEvent = event.Name == "lookup" && event.Context["mode"] == "train" &&
				event.Context["fields"].(map[string]any)["City"] == "Xi'an"
		}
	}
	if !foundEvent || !foundLink {
		t.Fatal("lost custom event or link")
	}
}
