package a2ui

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestV1InlineSurfaceAndScopedActions(t *testing.T) {
	msgs := cardMessages(t, `{"version":"1.0","createSurface":{
		"surfaceId":"menu","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
		"metadata":{"extensions":{"example":{"place":"Kyoto"}}},
		"components":[
			{"id":"root","component":"List","children":{"path":"/offers","componentId":"item"}},
			{"id":"item","component":"Row","children":["name","book"]},
			{"id":"name","component":"Text","weight":1,"text":{"@call":"formatString","args":{"value":"${@index(offset: 1)}. ${name} · ${formatCurrency(value:${price}, currency:'USD')}"}}},
			{"id":"book","component":"Button","child":"label","@accessibility":{"label":{"@path":"name"}},"action":{"event":{"name":"book","userMessage":{"@call":"formatString","args":{"value":"Select ${name}"}},"context":{"offer":{"@path":"name"},"index":{"@call":"@index"},"city":{"@path":"/city"},"literal":{"path":"/city"}}}}},
			{"id":"label","component":"Text","text":"Select"}
		],
		"dataModel":{"city":"Kyoto","offers":[{"name":"Tea","price":3},{"name":"Cake","price":7.5}]}
	}}`)
	snap, _, err := (Snapshot{}).Apply(msgs, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	// Exercise the persisted path used after a reconnect, not just the live payload.
	b, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{`"version":"1.0"`, `"@accessibility"`, `"@path"`, `"metadata"`} {
		if !strings.Contains(string(b), key) {
			t.Fatalf("lost %s in %s", key, b)
		}
	}
	restored, err := DecodeSnapshot(b)
	if err != nil {
		t.Fatal(err)
	}
	s := restored.Cards[0].Surface
	var names []string
	err = s.Walk(func(c Component, scope string) {
		if c.ID == "name" {
			names = append(names, s.ResolveString(c.Props["text"], scope))
		}
	})
	if err != nil || !reflect.DeepEqual(names, []string{"1. Tea · $3.00", "2. Cake · $7.50"}) {
		t.Fatalf("templates %q, err %v", names, err)
	}
	act, ok := ParseAction(s.Components["book"].Props["action"])
	if !ok {
		t.Fatal("missing event")
	}
	event := s.BuildAction("book", act.Event, "/offers/1")
	if event.Version != "1.0" || event.Action == nil || event.Action.UserMessage != "Select Cake" ||
		restored.CheckAction(event.Action) != nil {
		t.Fatalf("action %+v", event)
	}
	want := map[string]any{
		"offer":   "Cake",
		"index":   float64(1),
		"city":    "Kyoto",
		"literal": map[string]any{"path": "/city"},
	}
	if !reflect.DeepEqual(event.Action.Context, want) {
		t.Fatalf("context %#v", event.Action.Context)
	}
	if v := s.ResolveValue(map[string]any{"@call": "@index"}, "/"); v != nil {
		t.Fatalf("root index %v", v)
	}
	if got := s.ResolveString(
		map[string]any{"@call": "formatString", "args": map[string]any{"value": `\${city} ${/offers/0/name}`}},
		"/",
	); got != "${city} Tea" {
		t.Fatalf("escaped interpolation %q", got)
	}
}

func TestV1StreamingAndVersionRejection(t *testing.T) {
	now := time.Now()
	s, _, err := (Snapshot{}).Apply(cardMessages(t, `
	{"version":"1.0","createSurface":{"surfaceId":"s","dataModel":{"title":"keep","remove":true}}}
	{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"child","component":"Text","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","text":{"@path":"/title"}}]}}
	`), "", now)
	if err != nil {
		t.Fatal(err)
	}
	if s.Cards[0].Surface.RootID() != "" {
		t.Fatal("rendered an orphan before root arrived")
	}
	next, _, err := s.Apply(cardMessages(t, `
	{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"root","component":"Card","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","child":"child"}]}}
	{"version":"1.0","updateDataModel":{"surfaceId":"s","path":"/remove","value":null}}
	`), "", now)
	if err != nil {
		t.Fatal(err)
	}
	surf := next.Cards[0].Surface
	if _, ok := GetPointer(surf.Data, "/remove"); ok || surf.RootID() != "root" {
		t.Fatal("v1 null must delete")
	}
	if orig, ok := GetPointer(s.Cards[0].Surface.Data, "/remove"); !ok || orig != true {
		t.Fatal("mutated previous publication")
	}
	for _, invalid := range []string{
		`{"version":"1.0","updateDataModel":{"surfaceId":"s","path":"/title"}}`,
		`{"version":"1.0","createSurface":{"surfaceId":"s"}}`,
		`{"version":"v0.9","deleteSurface":{"surfaceId":"s"}}`,
		`{"version":"v0.9","updateDataModel":{"surfaceId":"s","path":"/title","value":"bad"}}`,
		`{"version":"1.0","createSurface":{"surfaceId":"other","theme":{"primaryColor":"#F00"}}}`,
		`{"version":"1.0","createSurface":{"surfaceId":"other","catalogId":"https://a2ui.org/specification/v0_9/catalogs/basic/catalog.json"}}`,
		`{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"missing","component":"Card","child":"child"}]}}`,
		`{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"bad","component":"Text","@catalogId":"https://example.com/unregistered","text":"invalid"}]}}`,
	} {
		ops, parseErr := ParseMessages([]byte(invalid))
		if parseErr != nil {
			continue
		}
		rejected, _, applyErr := next.Apply(ops, "", now)
		if applyErr == nil || rejected.Sequence != next.Sequence || rejected.Cards[0].Surface != surf {
			t.Fatalf("accepted %s: %v", invalid, err)
		}
	}
	if _, err := DecodeSnapshot(
		[]byte(`{"cards":[{"surface":{"surfaceId":"old","instanceId":"old1","data":{},"components":{},"order":[]}}]}`),
	); err == nil {
		t.Fatal("missing version accepted")
	}
}

func TestV1InlineLimits(t *testing.T) {
	msg := cardMessages(
		t,
		`{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"List","children":{"componentId":"txt","path":"/items"}},{"id":"txt","component":"Text","text":"hi"}]}}`,
	)
	for _, value := range []any{make([]any, MaxRenderNodes), make([]any, MaxArrayLength+1), strings.Repeat("a", MaxDataBytes)} {
		msg[0].CreateSurface.DataModel = map[string]any{"items": value}
		if snap, _, err := (Snapshot{}).Apply(msg, "", time.Now()); !errors.Is(err, ErrLimit) || len(snap.Cards) != 0 {
			t.Fatalf("inline limit failure: %v", err)
		}
	}
}

func TestV1CatalogExpressions(t *testing.T) {
	s := NewSurface("s", BasicCatalogID)
	s.Data = map[string]any{
		"at":      "2026-02-02T15:17:00Z",
		"amount":  4.5,
		"invalid": map[string]any{"valid": false, "message": "Already taken"},
	}
	if got := s.ResolveString(
		map[string]any{
			"@call": "formatDate",
			"args":  map[string]any{"value": map[string]any{"@path": "/at"}, "format": "E MMM d, YYYY h:mm a"},
		},
		"/",
	); got != "Mon Feb 2, 2026 3:17 PM" {
		t.Fatalf("date %q", got)
	}
	if got := s.ResolveValue(
		map[string]any{
			"@call":     "formatCurrency",
			"catalogId": "https://example.com/unknown",
			"args":      map[string]any{"value": 4.5, "currency": "USD"},
		},
		"/",
	); got != nil {
		t.Fatalf("unknown catalog produced %v", got)
	}
	for _, v := range []any{map[string]any{"@path": "/invalid"}, map[string]any{"@call": "required", "args": map[string]any{"value": ""}}, []any{true}, "not true", map[string]any{"x": 1}} {
		if s.ResolveBool(v, "/") {
			t.Fatalf("should be false: %#v", v)
		}
	}
	for _, v := range []any{map[string]any{"@call": "numeric", "args": map[string]any{"value": map[string]any{"@path": "/amount"}}}, "TrUE", 1} {
		if !s.ResolveBool(v, "/") {
			t.Fatalf("should be true: %#v", v)
		}
	}
}
