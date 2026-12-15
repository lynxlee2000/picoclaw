package a2ui

import (
	"encoding/json"
	"testing"
)

func TestParseAndApplyLifecycle(t *testing.T) {
	jsonl := `
{"version":"1.0","createSurface":{"surfaceId":"booking","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}}
{"version":"1.0","updateComponents":{"surfaceId":"booking","components":[{"id":"root","component":"Column","children":["title","name_field","submit_btn"]},{"id":"title","component":"Text","text":{"@call":"formatString","args":{"value":"Hello ${/user/name}!"}},"variant":"h2"},{"id":"name_field","component":"TextField","label":"Name","value":{"@path":"/user/name"},"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/user/name"}}},"message":"Name is required"}]},{"id":"submit_btn","component":"Button","child":"submit_lbl","variant":"primary","action":{"event":{"name":"submit_booking","context":{"guest":{"@path":"/user/name"},"source":"card"}}}},{"id":"submit_lbl","component":"Text","text":"Confirm"}]}}
{"version":"1.0","updateDataModel":{"surfaceId":"booking","path":"/user","value":{"name":"Alice"}}}
`
	msgs, err := ParseMessages([]byte(jsonl))
	if err != nil {
		t.Fatalf("ParseMessages: %v", err)
	}
	if len(msgs) != 3 {
		t.Fatalf("expected 3 messages, got %d", len(msgs))
	}
	if validationErr := ValidateMessages(msgs); validationErr != nil {
		t.Fatalf("ValidateMessages: %v", validationErr)
	}

	surf := NewSurface("", "")
	for _, m := range msgs {
		if applyErr := surf.Apply(m); applyErr != nil {
			t.Fatalf("Apply(%s): %v", m.Kind(), applyErr)
		}
	}

	if surf.ID != "booking" {
		t.Fatalf("surface ID = %q, want booking", surf.ID)
	}
	if surf.RootID() != "root" {
		t.Fatalf("RootID = %q, want root", surf.RootID())
	}

	title := surf.Components["title"]
	if got := surf.ResolveString(title.Props["text"], "/"); got != "Hello Alice!" {
		t.Fatalf("resolved title = %q, want %q", got, "Hello Alice!")
	}

	// Simulate two-way edit and check validation + action context resolution.
	surf.SetData("/user/name", "")
	nameField := surf.Components["name_field"]
	if errs := surf.EvaluateChecks(
		ParseChecks(nameField.Props["@checks"]),
		"/",
	); len(errs) != 1 ||
		errs[0] != "Name is required" {
		t.Fatalf("checks on empty name = %v, want [Name is required]", errs)
	}

	surf.SetData("/user/name", "Bob")
	if errs := surf.EvaluateChecks(ParseChecks(nameField.Props["@checks"]), "/"); len(errs) != 0 {
		t.Fatalf("checks on Bob = %v, want empty", errs)
	}

	act, ok := ParseAction(surf.Components["submit_btn"].Props["action"])
	if !ok || act.Event == nil {
		t.Fatalf("expected button event action")
	}
	clientMsg := surf.BuildAction("submit_btn", act.Event, "/")
	if clientMsg.Version != Version || clientMsg.Action == nil {
		t.Fatalf("invalid client message: %+v", clientMsg)
	}
	if clientMsg.Action.Name != "submit_booking" || clientMsg.Action.SurfaceID != "booking" ||
		clientMsg.Action.SourceComponentID != "submit_btn" {
		t.Fatalf("unexpected client action metadata: %+v", clientMsg.Action)
	}
	if clientMsg.Action.Context["guest"] != "Bob" || clientMsg.Action.Context["source"] != "card" {
		t.Fatalf("unexpected resolved context: %+v", clientMsg.Action.Context)
	}

	// Explicit null deletes a path.
	delMsg, err := ParseMessages(
		[]byte(`{"version":"1.0","updateDataModel":{"surfaceId":"booking","path":"/user/name","value":null}}`),
	)
	if err != nil {
		t.Fatalf("ParseMessages delete: %v", err)
	}
	if err := surf.Apply(delMsg[0]); err != nil {
		t.Fatalf("Apply delete data: %v", err)
	}
	if _, exists := GetPointer(surf.Data, "/user/name"); exists {
		t.Fatalf("expected /user/name to be deleted")
	}
}

func TestComponentRoundTrip(t *testing.T) {
	raw := `{"id":"btn","component":"Button","weight":2,"child":"lbl","variant":"primary","@accessibility":{"label":"Send"}}`
	var c Component
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if c.ID != "btn" || c.Component != "Button" || c.Weight == nil || *c.Weight != 2 {
		t.Fatalf("unexpected decoded component: %+v", c)
	}
	out, err := json.Marshal(c)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var again Component
	if err := json.Unmarshal(out, &again); err != nil {
		t.Fatalf("re-unmarshal: %v", err)
	}
	if again.Props["child"] != "lbl" || again.Props["variant"] != "primary" {
		t.Fatalf("lost props on round-trip: %+v", again.Props)
	}
}

func TestFunctionsAndRelativePaths(t *testing.T) {
	surf := NewSurface("s1", BasicCatalogID)
	surf.Data = map[string]any{
		"items": []any{
			map[string]any{"name": "Espresso", "price": 4.5, "qty": 2.0, "email": "a@b.com"},
		},
	}
	scope := "/items/0"

	if got := surf.ResolveString(map[string]any{"@path": "name"}, scope); got != "Espresso" {
		t.Fatalf("relative path = %q, want Espresso", got)
	}
	if got := surf.ResolveString(map[string]any{
		"@call": "formatCurrency",
		"args":  map[string]any{"value": map[string]any{"@path": "price"}, "currency": "USD"},
	}, scope); got != "$4.50" {
		t.Fatalf("formatCurrency = %q, want $4.50", got)
	}
	if got := surf.ResolveBool(map[string]any{
		"@call": "email",
		"args":  map[string]any{"value": map[string]any{"@path": "email"}},
	}, scope); !got {
		t.Fatalf("expected valid email")
	}
	if got := surf.ResolveBool(map[string]any{
		"@call": "and",
		"args": map[string]any{
			"values": []any{
				map[string]any{
					"@call": "numeric",
					"args":  map[string]any{"value": map[string]any{"@path": "qty"}, "min": 1, "max": 5},
				},
				map[string]any{"@call": "not", "args": map[string]any{"value": false}},
			},
		},
	}, scope); !got {
		t.Fatalf("expected logical and+numeric+not to be true")
	}
	for _, bad := range []string{"NaN", "Inf", "-Inf"} {
		if got := surf.ResolveBool(map[string]any{
			"@call": "numeric",
			"args":  map[string]any{"value": bad, "min": 0, "max": 10},
		}, scope); got {
			t.Fatalf("numeric(%q) = true, want false", bad)
		}
	}
	if got := surf.ResolveString(map[string]any{
		"@call": "formatDate",
		"args":  map[string]any{"value": "2026-05-03T14:30:00Z", "format": "yyyy-MM-dd 'at' HH:mm"},
	}, scope); got != "2026-05-03 at 14:30" {
		t.Fatalf("formatDate with literal = %q, want %q", got, "2026-05-03 at 14:30")
	}
}
