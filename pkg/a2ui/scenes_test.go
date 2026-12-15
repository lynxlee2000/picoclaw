package a2ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func sceneBatch(t *testing.T, component string) []ServerMessage {
	t.Helper()
	return cardMessages(
		t,
		fmt.Sprintf(
			`{"version":"1.0","createSurface":{"surfaceId":"scene","catalogId":%q,"components":[%s]}}`,
			PicoClawCatalogID,
			component,
		),
	)
}

func TestSceneBindsAndChecksCurrentSelection(t *testing.T) {
	msg := sceneBatch(
		t,
		`{"id":"root","component":"ProductComparison","title":"Plans","items":{"@path":"/plans"},"action":{"event":{"name":"pick","context":{"region":{"@path":"/region"}}}}}`,
	)
	update := cardMessages(
		t,
		`{"version":"1.0","updateDataModel":{"surfaceId":"scene","value":{"region":"west","plans":[{"id":"a","name":"Alpha"},{"id":"b","name":"Bravo","recommended":true,"specs":[{"label":"Hours","value":15}]}]}}}`,
	)
	snap, _, err := (Snapshot{}).Apply(append(msg, update...), "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Cards[0].Surface
	c := s.Components["root"]
	scene, err := s.ResolveScene(c, "/")
	if err != nil || len(scene.Products) != 2 || !scene.Products[1].Recommended ||
		scene.Products[1].Specs[0].Value != "15" {
		t.Fatalf("bound products %+v %v", scene, err)
	}
	action, _ := ParseAction(c.Props["action"])
	ev := s.BuildAction(c.ID, scene.Products[1].Selection(action.Event), "/")
	if checkErr := snap.CheckEvent(ev); checkErr != nil {
		t.Fatal(checkErr)
	}
	if ev.Action.Context["selectedId"] != "b" || ev.Action.Context["selectedName"] != "Bravo" ||
		ev.Action.Context["region"] != "west" ||
		len(action.Event.Context) != 1 {
		t.Fatal("invalid selected context or modified original")
	}
	ev.Action.Context["selectedName"] = "Alpha"
	if !errors.Is(snap.CheckEvent(ev), ErrStaleAction) {
		t.Fatal("accepted mismatched selection")
	}
	ev.Action.Context["selectedName"] = "Bravo"
	next, _, err := snap.Apply(
		cardMessages(t, `{"version":"1.0","updateDataModel":{"surfaceId":"scene","path":"/plans/1","value":null}}`),
		"",
		time.Now(),
	)
	if err != nil || !errors.Is(next.CheckEvent(ev), ErrStaleAction) {
		t.Fatalf("removed item kept working: %v", err)
	}
	raw, _ := json.Marshal(snap)
	reloaded, err := DecodeSnapshot(raw)
	if err != nil || reloaded.CheckEvent(ev) != nil {
		t.Fatal("valid selection did not survive restore")
	}
}

func TestSceneValidationBeforeDelivery(t *testing.T) {
	for name, props := range map[string]string{
		"missing field":    `"component":"Weather","forecast":[{"temperature":"19°C"}]`,
		"empty selection":  `"component":"ProductComparison","items":[]`,
		"empty days":       `"component":"TravelPlan","days":[{"label":"Mon","stops":[]}]`,
		"empty dashboard":  `"component":"DataDashboard","metrics":[],"charts":[]`,
		"empty chart":      `"component":"DataDashboard","charts":[{"title":"Trend","series":[]}]`,
		"wrong shape":      `"component":"ProductComparison","items":["one","two"]`,
		"duplicate choice": `"component":"ProductComparison","items":[{"id":"p","name":"A"},{"id":"p","name":"B"}],"action":{"event":{"name":"select"}}`,
		"malformed day":    `"component":"TravelPlan","days":[{"label":"Mon","stops":[{"cost":5}]}]`,
		"invalid goal":     `"component":"DataDashboard","metrics":[{"label":"A","value":1}],"goal":{"value":6,"max":0}`,
		"mismatched axis":  `"component":"DataDashboard","charts":[{"title":"Orders","labels":["A","B"],"values":[1]}]`,
		"invalid points":   `"component":"DataDashboard","charts":[{"title":"Orders","values":[12,"many"]}]`,
	} {
		t.Run(name, func(t *testing.T) {
			msg := sceneBatch(t, `{"id":"root","title":"Info",`+props+`}`)
			if err := ValidateMessages(msg); err == nil {
				t.Fatalf("accepted %s", props)
			}
		})
	}
	msg := sceneBatch(t, `{"id":"root","component":"Weather","title":"Town","temperature":"12°C"}`)
	msg[0].CreateSurface.CatalogID = BasicCatalogID
	if err := ValidateMessages(msg); err == nil {
		t.Fatal("scene accepted in Basic catalog")
	}
}

func TestSceneBoundLimitsAreAtomic(t *testing.T) {
	for name, tc := range map[string]struct {
		component string
		value     any
	}{
		"weather":        {`{"component":"Weather","id":"root","title":"Local","forecast":{"@path":"/items"}}`, make([]any, 25)},
		"products":       {`{"component":"ProductComparison","id":"root","title":"Plans","items":{"@path":"/items"}}`, make([]any, 13)},
		"unopened day":   {`{"component":"TravelPlan","id":"root","title":"Trip","days":[{"label":"One","stops":[{"title":"Cafe"}]},{"label":"Two","stops":{"@path":"/items"}}]}`, make([]any, 25)},
		"unopened chart": {`{"component":"DataDashboard","id":"root","title":"Visitors","charts":[{"title":"A","values":[3]},{"title":"B","values":{"@path":"/items"}}]}`, make([]any, MaxRenderNodes+1)},
		"all series":     {`{"component":"DataDashboard","id":"root","title":"Trend","charts":[{"title":"Daily","series":[{"values":{"@path":"/items"}},{"values":{"@path":"/items"}}]}]}`, make([]float64, MaxRenderNodes/2)},
	} {
		t.Run(name, func(t *testing.T) {
			old, _, err := (Snapshot{}).Apply(sceneBatch(t, tc.component), "", time.Now())
			if err != nil {
				t.Fatal(err)
			}
			update := ServerMessage{
				Version:         Version,
				UpdateDataModel: &UpdateDataModel{SurfaceID: "scene", Path: "/items", Value: tc.value},
			}
			next, _, err := old.Apply([]ServerMessage{update}, "", time.Now())
			if !errors.Is(err, ErrLimit) || next.Sequence != old.Sequence ||
				next.Cards[0].Surface != old.Cards[0].Surface {
				t.Fatalf("partially committed %s %v", name, err)
			}
		})
	}
}

func TestSceneNestedScope(t *testing.T) {
	msg := sceneBatch(
		t,
		`{"id":"root","component":"List","children":{"componentId":"day","path":"/cities"}},{"id":"day","component":"Weather","title":{"@path":"name"},"temperature":{"@call":"formatString","args":{"value":"${temp}°C"}},"forecast":{"@path":"periods"}}`,
	)
	msg[0].CreateSurface.DataModel = map[string]any{
		"cities": []any{map[string]any{"name": "North", "temp": 10}, map[string]any{"name": "South", "temp": 18}},
	}
	snap, _, err := (Snapshot{}).Apply(msg, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Cards[0].Surface
	var results []string
	if err := s.Walk(func(c Component, scope string) {
		if c.Component != Weather {
			return
		}
		scene, err := s.ResolveScene(c, scope)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, scene.Title+" "+scene.Current.Temperature)
	}); err != nil || strings.Join(results, ",") != "North 10°C,South 18°C" {
		t.Fatalf("scope %v %v", results, err)
	}
}

func TestSceneDashboardBoundSeries(t *testing.T) {
	msg := sceneBatch(
		t,
		`{"id":"root","component":"DataDashboard","title":"Mileage","goal":{"value":"20","max":"25"},"charts":[{"title":"Daily","labels":["Mon","Tue"],"series":{"@path":"/lines"}}]}`,
	)
	msg[0].CreateSurface.DataModel = map[string]any{
		"lines": []any{map[string]any{"name": "km", "values": []any{"4.5", 2}}},
	}
	snap, _, err := (Snapshot{}).Apply(msg, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Cards[0].Surface
	scene, err := s.ResolveScene(s.Components["root"], "/")
	if err != nil {
		t.Fatal(err)
	}
	lines := ParseChartSeries(scene.Charts[0]["series"])
	if len(lines) != 1 || scene.Goal["value"] != float64(20) || scene.Goal["max"] != float64(25) {
		t.Fatal("missing series or goal")
	}
	if v := s.ResolveNumberList(lines[0].Values, "/"); len(v) != 2 || v[0] != 4.5 || v[1] != 2 {
		t.Fatalf("invalid points %v", v)
	}
	if original, _ := GetPointer(s.Data, "/lines/0/values/0"); original != "4.5" {
		t.Fatal("modified the data model")
	}
	for _, value := range []string{"NaN", "Inf", "5%", ""} {
		if _, ok := sceneNumber(value); ok {
			t.Fatalf("accepted %q", value)
		}
	}
}

func TestStandaloneChartValidationAndNormalization(t *testing.T) {
	good := sceneBatch(t, `{"id":"root","component":"Chart","labels":["A","B","C"],"values":[1,"2",3]}`)
	snap, _, err := (Snapshot{}).Apply(good, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := snap.Cards[0].Surface
	props, err := s.ResolveChart(s.Components["root"], "/")
	if err != nil || props["values"].([]float64)[1] != 2 || s.Components["root"].Props["values"].([]any)[1] != "2" {
		t.Fatalf("normalization: %v %v", props, err)
	}
	for _, bad := range []string{
		`"values":[1,null,3]`, `"values":[1,"NaN",3]`, `"variant":"blob","values":[1]`,
		`"labels":["A","B"],"values":[1]`, `"variant":"pie","series":[{"values":[1,2]}]`,
	} {
		input := sceneBatch(t, `{"id":"root","component":"Chart",`+bad+`}`)
		if cause := ValidateMessages(input); cause == nil || !strings.Contains(cause.Error(), "Chart") {
			t.Errorf("expected chart diagnostic for %s: %v", bad, cause)
		}
	}
	// The snapshot and the live chart path use the same validation rules.
	s.Components["root"].Props["variant"] = "unknown"
	raw, _ := json.Marshal(snap)
	if _, cause := DecodeSnapshot(raw); cause == nil {
		t.Fatal("invalid stored chart accepted")
	}
}

func TestStandaloneChartValidatesBoundValues(t *testing.T) {
	create := sceneBatch(t, `{"id":"root","component":"Chart","labels":["A","B"],"series":{"@path":"/lines"}}`)
	snap, _, err := (Snapshot{}).Apply(create, "", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	update := ServerMessage{
		Version: Version,
		UpdateDataModel: &UpdateDataModel{
			SurfaceID: create[0].SurfaceID(),
			Path:      "/lines",
			Value:     []any{map[string]any{"values": []any{1, nil}}},
		},
	}
	next, _, err := snap.Apply([]ServerMessage{update}, "", time.Now())
	if err == nil || !strings.Contains(err.Error(), "values[1]") || next.Sequence != snap.Sequence {
		t.Fatalf("bad dynamic chart: %v", err)
	}
}

func TestTableSelectionIsLiteral(t *testing.T) {
	s := NewSurface("table", PicoClawCatalogID)
	s.Data = map[string]any{"private": "not a row"}
	ev := EventAction{Name: "pick", Context: map[string]any{"mode": "preview"}}
	row := map[string]any{"@path": "/private"}
	msg := s.BuildAction("root", ev.WithTableRow(3, row), "/")
	got, ok := msg.Action.Context["row"].(map[string]any)
	if !ok || got["@path"] != "/private" || msg.Action.Context["rowIndex"] != 3 || len(ev.Context) != 1 {
		t.Fatalf("row mutated or interpreted as a binding: %v", msg)
	}
}
