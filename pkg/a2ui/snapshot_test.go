package a2ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func cardMessages(t *testing.T, raw string) []ServerMessage {
	t.Helper()
	messages, err := ParseMessages([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return messages
}

func TestSnapshotCommitsOneBatchAndInvalidatesRetiredActions(t *testing.T) {
	create := cardMessages(t, `[
        {"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json"}},
        {"version":"1.0","updateComponents":{"surfaceId":"s","components":[
            {"id":"root","component":"Column","children":["btn"]},
            {"id":"btn","component":"Button","action":{"event":{"name":"save"}}}
        ]}},
        {"version":"1.0","updateDataModel":{"surfaceId":"s","path":"/numbers","value":[1]}}
    ]`)
	now := time.Now().UTC()
	original, _, err := (Snapshot{}).Apply(create, "save", now)
	if err != nil {
		t.Fatal(err)
	}
	surface := original.Cards[0].Surface
	action := surface.BuildAction("btn", &EventAction{Name: "save"}, "/")
	if checkErr := original.CheckAction(action.Action); checkErr != nil {
		t.Fatal(checkErr)
	}

	update := cardMessages(t, `[
        {"version":"1.0","updateDataModel":{"surfaceId":"s","path":"/numbers/0","value":2}},
        {"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"root","component":"Text","text":"saved"}]}}
    ]`)
	// Updating just the model can leave the same button and event name
	// reachable. Its old values must not be executed against the new model.
	updated, _, updateErr := original.Apply(update[:1], "", now)
	if updateErr != nil || !errors.Is(updated.CheckEvent(action), ErrStaleAction) {
		t.Fatalf("old revision is actionable after a data update: %v", updateErr)
	}
	fresh := updated.Cards[0].Surface.BuildAction("btn", &EventAction{Name: "save"}, "/")
	if updated.CheckEvent(fresh) != nil {
		t.Fatal("fresh button was rejected")
	}
	next, _, err := original.Apply(update, "saved", now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if next.Sequence != 2 || len(next.Cards) != 1 || !next.Cards[0].CreatedAt.Equal(now) ||
		!next.Current("s", surface.InstanceID) {
		t.Fatalf("update lost identity or position: %+v", next)
	}
	if v, _ := GetPointer(
		surface.Data,
		"/numbers/0",
	); v != float64(1) ||
		surface.Components["root"].Component != "Column" {
		t.Fatal("an update mutated a published snapshot")
	}
	if !errors.Is(next.CheckAction(action.Action), ErrStaleAction) {
		t.Fatal("removed button was still active")
	}

	remove := cardMessages(t, `{"version":"1.0","deleteSurface":{"surfaceId":"s"}}`)
	renewed, _, err := next.Apply(append(remove, create...), "another", now.Add(2*time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if renewed.Current("s", surface.InstanceID) || !errors.Is(renewed.CheckAction(action.Action), ErrStaleAction) {
		t.Fatal("reused surface ID resurrected the original action")
	}
	raw, err := json.Marshal(renewed)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := DecodeSnapshot(raw)
	if err != nil || len(restored.Cards) != 1 || !restored.Current("s", renewed.Cards[0].Surface.InstanceID) ||
		restored.Sequence != renewed.Sequence {
		t.Fatalf("round trip: %+v %v", restored, err)
	}
}

func TestSnapshotRejectsWholeOversizeUpdate(t *testing.T) {
	first, _, err := (Snapshot{}).Apply(cardMessages(t, `[
        {"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json"}},
        {"version":"1.0","updateDataModel":{"surfaceId":"s","path":"/items","value":[1]}}
    ]`), "original", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	update := func(path string, v any) ServerMessage {
		return ServerMessage{Version: Version, UpdateDataModel: &UpdateDataModel{SurfaceID: "s", Path: path, Value: v}}
	}
	for name, bad := range map[string]ServerMessage{
		"index":           update(fmt.Sprintf("/items/%d", MaxArrayLength), "invalid"),
		"length":          update("/list", make([]any, MaxArrayLength+1)),
		"depth":           update(strings.Repeat("/child", maxValueDepth+1), "invalid"),
		"total data":      update("/value", strings.Repeat("a", MaxDataBytes)),
		"component count": {Version: Version, UpdateComponents: &UpdateComponents{SurfaceID: "s", Components: make([]Component, MaxComponents+1)}},
	} {
		t.Run(name, func(t *testing.T) {
			got, _, err := first.Apply([]ServerMessage{update("/items/0", 2), bad}, "changed", time.Now())
			if !errors.Is(err, ErrLimit) || got.Sequence != first.Sequence || got.Cards[0].Fallback != "original" {
				t.Fatalf("partial update: %+v, %v", got, err)
			}
			if val, _ := GetPointer(got.Cards[0].Surface.Data, "/items/0"); val != float64(1) {
				t.Fatalf("overwrote previous data: %v", val)
			}
		})
	}
	if got, _, err := first.Apply(
		[]ServerMessage{update(fmt.Sprintf("/items/%d", MaxArrayLength-1), true)},
		"",
		time.Now(),
	); err != nil ||
		got.Sequence != 2 {
		t.Fatalf("last valid index: %v", err)
	}
}

func TestExpandedCardLimits(t *testing.T) {
	now := time.Now()
	s := Snapshot{}
	for i := 0; i < MaxSurfaces; i++ {
		var err error
		s, _, err = s.Apply(
			[]ServerMessage{
				{
					Version:       Version,
					CreateSurface: &CreateSurface{SurfaceID: fmt.Sprint(i), CatalogID: PicoClawCatalogID},
				},
			},
			"",
			now,
		)
		if err != nil {
			t.Fatal(err)
		}
	}
	next, _, err := s.Apply([]ServerMessage{
		{Version: Version, CreateSurface: &CreateSurface{SurfaceID: "another", CatalogID: PicoClawCatalogID}},
		{
			Version: Version,
			UpdateComponents: &UpdateComponents{
				SurfaceID:  "0",
				Components: []Component{{ID: "root", Component: "Text"}},
			},
		},
	}, "", now)
	if err != nil || len(next.Cards) != MaxSurfaces || next.Has("1") || !next.Has("0") || !next.Has("another") ||
		!s.Has("1") {
		t.Fatalf("expected oldest untouched card to be evicted: %v", err)
	}
	for name, component := range map[string]Component{
		"tree":     {Component: "Column", Props: map[string]any{"children": []any{"root"}}},
		"template": {Component: "List", Props: map[string]any{"children": map[string]any{"path": "/items", "componentId": "row"}}},
		"table":    {Component: "Table", Props: map[string]any{"columns": []any{"n"}, "rows": map[string]any{"@path": "/items"}}},
		"chart":    {Component: "Chart", Props: map[string]any{"values": map[string]any{"@path": "/items"}}},
	} {
		t.Run(name, func(t *testing.T) {
			component.ID = "root"
			msgs := []ServerMessage{
				{
					Version: Version,
					UpdateComponents: &UpdateComponents{
						SurfaceID:  "0",
						Components: []Component{component, {ID: "row", Component: "Text"}},
					},
				},
				{
					Version: Version,
					UpdateDataModel: &UpdateDataModel{
						SurfaceID: "0",
						Path:      "/items",
						Value:     make([]any, MaxRenderNodes),
					},
				},
			}
			if _, _, err := s.Apply(msgs, "", now); !errors.Is(err, ErrLimit) {
				t.Fatalf("unexpected render budget result: %v", err)
			}
		})
	}
}

func TestSnapshotEvictsOldestAndKeepsBatchAtomic(t *testing.T) {
	create := func(i int) ServerMessage {
		return ServerMessage{Version: Version, CreateSurface: &CreateSurface{
			SurfaceID: fmt.Sprint(i), CatalogID: BasicCatalogID,
			Components: []Component{{ID: "root", Component: "Button", Props: map[string]any{
				"action": map[string]any{"event": map[string]any{"name": "go"}},
			}}},
		}}
	}
	now := time.Now().UTC()
	s, _, err := (Snapshot{}).Apply([]ServerMessage{create(0)}, "", now)
	if err != nil {
		t.Fatal(err)
	}
	click := s.Cards[0].Surface.BuildAction("root", &EventAction{Name: "go"}, "/")
	if checkErr := s.CheckEvent(click); checkErr != nil {
		t.Fatal(checkErr)
	}
	for i := 1; i <= MaxSurfaces+2; i++ {
		s, _, err = s.Apply([]ServerMessage{create(i)}, "", now)
		if err != nil {
			t.Fatalf("create %d: %v", i, err)
		}
	}
	data, _ := json.Marshal(s)
	restored, err := DecodeSnapshot(data)
	if err != nil || len(restored.Cards) != MaxSurfaces || restored.Cards[0].Surface.ID != "3" ||
		!errors.Is(restored.CheckEvent(click), ErrStaleAction) {
		t.Fatalf("eviction or stale action after restart: %v", err)
	}
	batch := make([]ServerMessage, MaxSurfaces+1)
	for i := range batch {
		batch[i] = create(i + 100)
	}
	for _, tc := range []struct {
		batch              []ServerMessage
		fallback, resource string
	}{
		{batch, "", "cards"},
		{batch[:8], strings.Repeat("x", MaxDataBytes), "snapshot bytes"},
	} {
		got, _, err := s.Apply(tc.batch, tc.fallback, now)
		if !errors.Is(err, ErrLimit) || !strings.Contains(err.Error(), tc.resource) || got.Sequence != s.Sequence ||
			got.Cards[0].Surface != s.Cards[0].Surface {
			t.Fatalf("oversize batch not rejected atomically: %v", err)
		}
	}
}

func TestDeltaContainsOnlyCommittedInstances(t *testing.T) {
	create := func(id, instance string) ServerMessage {
		return ServerMessage{
			Version:       Version,
			CreateSurface: &CreateSurface{SurfaceID: id, InstanceID: instance, CatalogID: BasicCatalogID},
		}
	}
	update := func(id string, n int) ServerMessage {
		return ServerMessage{
			Version:         Version,
			UpdateDataModel: &UpdateDataModel{SurfaceID: id, Path: "/value", Value: n},
		}
	}
	remove := func(id string) ServerMessage {
		return ServerMessage{Version: Version, DeleteSurface: &DeleteSurface{SurfaceID: id}}
	}
	first, before, err := (Snapshot{}).Apply(
		[]ServerMessage{create("x", "old"), create("y", "steady")},
		"initial",
		time.Now(),
	)
	if err != nil {
		t.Fatal(err)
	}
	next, delta, err := first.Apply([]ServerMessage{
		update("x", 1), remove("x"), create("x", "reused"), update("x", 2),
		create("temp", "temporary"), remove("temp"), update("y", 3), update("y", 4),
	}, "latest", time.Now())
	if err != nil || len(delta.Created) != 1 || delta.Created[0].Surface.InstanceID != "reused" ||
		len(delta.Updated) != 1 || delta.Updated[0].Surface.InstanceID != "steady" ||
		len(delta.Deleted) != 1 || delta.Deleted[0] != "old" || len(delta.Evicted) != 0 {
		t.Fatalf("incorrect net change: %+v %v", delta, err)
	}
	for _, card := range next.Cards {
		if card.Surface.Revision != next.Sequence {
			t.Fatal("published an intermediate revision")
		}
	}
	var replay Replay
	for _, part := range []*Delta{before, delta} {
		raw, cause := json.Marshal(part)
		if cause != nil {
			t.Fatal(cause)
		}
		var decoded Delta
		if cause = json.Unmarshal(raw, &decoded); cause != nil {
			t.Fatal(cause)
		}
		if cause = replay.Append(&decoded); cause != nil {
			t.Fatal(cause)
		}
	}
	restored, err := replay.Snapshot()
	current, _ := json.Marshal(next)
	saved, _ := json.Marshal(restored)
	if err != nil || string(current) != string(saved) {
		t.Fatal("committed changes do not reproduce the live snapshot")
	}
}

func TestSnapshotEvictsByEncodedSize(t *testing.T) {
	var s Snapshot
	fallback := strings.Repeat("x", MaxDataBytes)
	for i := range 10 {
		msg := ServerMessage{
			Version:       Version,
			CreateSurface: &CreateSurface{SurfaceID: fmt.Sprint(i), CatalogID: BasicCatalogID},
		}
		var err error
		s, _, err = s.Apply([]ServerMessage{msg}, fallback, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(s)
	if len(raw) > MaxSnapshotBytes || len(s.Cards) != 7 || s.Has("2") || !s.Has("3") || !s.Has("9") {
		t.Fatalf("wrong snapshot after byte eviction: %d bytes, %d cards", len(raw), len(s.Cards))
	}
}

func TestReplaceTreeIsExplicit(t *testing.T) {
	start := cardMessages(
		t,
		`{"version":"1.0","createSurface":{"surfaceId":"s","catalogId":"`+BasicCatalogID+`","components":[{"id":"root","component":"Text"},{"id":"later","component":"Text"}]}}`,
	)
	s, _, err := (Snapshot{}).Apply(start, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	patch := cardMessages(
		t,
		`{"version":"1.0","updateComponents":{"surfaceId":"s","components":[{"id":"root","component":"Text","text":"new"}]}}`,
	)
	next, _, err := s.Apply(patch, "", time.Now())
	if err != nil || len(next.Cards[0].Surface.Components) != 2 {
		t.Fatalf("regular patch discarded unreferenced component: %v", err)
	}
	patch[0].UpdateComponents.Replace = true
	replaced, _, err := next.Apply(patch, "", time.Now())
	if err != nil || len(replaced.Cards[0].Surface.Order) != 1 || len(replaced.Cards[0].Surface.Components) != 1 ||
		len(next.Cards[0].Surface.Order) != 2 {
		t.Fatalf("failed to replace components and order: %v", err)
	}
}

func TestSnapshotRejectsAmbiguousInstances(t *testing.T) {
	create := func(id string) ServerMessage {
		return ServerMessage{
			Version:       Version,
			CreateSurface: &CreateSurface{SurfaceID: id, InstanceID: "same", CatalogID: BasicCatalogID},
		}
	}
	current, _, err := (Snapshot{}).Apply([]ServerMessage{create("one")}, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	remove := ServerMessage{Version: Version, DeleteSurface: &DeleteSurface{SurfaceID: "one"}}
	for _, ops := range [][]ServerMessage{{create("two")}, {remove, create("one")}} {
		got, _, cause := current.Apply(ops, "", time.Now())
		if cause == nil || got.Sequence != current.Sequence {
			t.Fatalf("accepted conflicting gateway instance: %v", cause)
		}
	}
}
