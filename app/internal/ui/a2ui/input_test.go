package a2ui

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func formWithField(t *testing.T, field, data string) *proto.Surface {
	t.Helper()
	return buildSurface(t, fmt.Sprintf(`{"version":"1.0","createSurface":{
		"surfaceId":"form","catalogId":%q,
		"components":[
			{"id":"root","component":"Column","children":["input","go"]},
			{"id":"input","value":{"@path":"/value"},%s},
			{"id":"go","component":"Button","text":"Send","action":{"event":{"name":"save","context":{"value":{"@path":"/value"}}}}}
		],"dataModel":%s}}`, proto.PicoClawCatalogID, field, data))
}

func testForm(s *proto.Surface, width int, submit func(proto.ClientMessage)) *ui.Tester {
	st := NewState()
	st.Update(s)
	tt := ui.NewTester(func(c *ui.Context) { View(c, st, Options{OnAction: submit}) }, width, 530)
	if width < 500 {
		tt.UsePointer(ui.PointerTouch, 1)
	}
	tt.Frame()
	return tt
}

func clickControl(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	if err := tt.Click(name); err != nil {
		t.Fatalf("%q: %v, texts=%q", name, err, tt.Texts())
	}
	tt.Frame()
}

func TestChoicePickerRawStrings(t *testing.T) {
	s := formWithField(t, `"component":"ChoicePicker","label":"Color","options":["Red",{"value":"b","label":"Blue"}],"displayStyle":"chips"`, `{"value":[]}`)
	var chosen any
	tt := testForm(s, 390, func(msg proto.ClientMessage) { chosen = msg.Action.Context["value"] })
	for _, tc := range []struct{ name, value string }{{"Red", "Red"}, {"Blue", "b"}} {
		clickControl(t, tt, tc.name)
		clickControl(t, tt, "Send")
		if fmt.Sprint(chosen) != "["+tc.value+"]" {
			t.Fatalf("choice=%v", chosen)
		}
	}
}

func TestTimeInputAndDateTimeWithKeyboardInsets(t *testing.T) {
	clock := formWithField(t, `"component":"DateTimeInput","label":"Time"`, `{"value":"18:30"}`)
	var value any
	tt := testForm(clock, 390, func(m proto.ClientMessage) { value = m.Action.Context["value"] })
	clickControl(t, tt, "Send")
	if value != "18:30" {
		t.Fatalf("time changed: %v", value)
	}
	clickControl(t, tt, "Clear")
	if !tt.HasText("Choose time") {
		t.Fatalf("time picker changed mode: %q", tt.Texts())
	}
	clickControl(t, tt, "Send")
	if value != "" {
		t.Fatalf("time remained set: %v", value)
	}

	both := formWithField(t, `"component":"DateTimeInput","label":"Start","enableDate":true,"enableTime":true`, `{"value":""}`)
	state := NewState()
	state.Update(both)
	tt = ui.NewTester(func(c *ui.Context) {
		View(c, state, Options{OnAction: func(m proto.ClientMessage) { value = m.Action.Context["value"] }})
	}, 390, 780)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.SetInsets(44, 0, 330, 0)
	tt.Frame()
	clickControl(t, tt, "Choose date and time")
	if rect, ok := tt.Find("Apply"); !ok || rect.Y+rect.H > 450 {
		t.Fatalf("button behind keyboard: %v", rect)
	}
	clickControl(t, tt, "Apply")
	clickControl(t, tt, "Send")
	if _, err := time.Parse(time.RFC3339, fmt.Sprint(value)); err != nil {
		t.Fatalf("invalid combined date: %v", value)
	}
}

func TestDateTimeEmptySelectionAndClear(t *testing.T) {
	for _, width := range []int{390, 760} {
		for _, required := range []bool{false, true} {
			field := `"component":"DateTimeInput","label":"Date"`
			if required {
				field += `,"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/value"}}},"message":"Date is required"}]`
			}
			s := formWithField(t, field, `{"value":""}`)
			var values []any
			tt := testForm(s, width, func(msg proto.ClientMessage) { values = append(values, msg.Action.Context["value"]) })
			if !tt.HasText("Choose date") {
				t.Fatalf("empty field: %q", tt.Texts())
			}
			clickControl(t, tt, "Send")
			if required {
				if len(values) != 0 || !tt.HasText("Date is required") {
					t.Fatalf("required: %v %q", values, tt.Texts())
				}
			} else if len(values) != 1 || values[0] != "" {
				t.Fatalf("empty submission: %v", values)
			}
			values = nil
			clickControl(t, tt, "Choose date")
			clickControl(t, tt, "Apply")
			clickControl(t, tt, "Send")
			if len(values) != 1 || values[0] != time.Now().Format("2006-01-02") {
				t.Fatalf("date: %v %q", values, tt.Texts())
			}
			clickControl(t, tt, "Clear")
			if !tt.HasText("Choose date") {
				t.Fatalf("clearing date: %q", tt.Texts())
			}
		}
	}
	now := time.Date(2026, 4, 5, 8, 0, 0, 0, time.Local)
	parsed, ok := parseFieldDate("18:30", false, now)
	if !ok || parsed.Format("2006-01-02 15:04") != "2026-04-05 18:30" {
		t.Fatalf("time parsed as %v", parsed)
	}
	if _, ok := parseFieldDate("18:30", true, now); ok {
		t.Fatal("time supplied as calendar date")
	}
}

func TestFailedEditIsVisibleAndBlocksSubmission(t *testing.T) {
	for _, width := range []int{390, 760} {
		s := formWithField(t, `"component":"TextField","label":"Name"`, `{"value":"","padding":""}`)
		data, _ := json.Marshal(s.Data)
		s.Data.(map[string]any)["padding"] = strings.Repeat("x", proto.MaxDataBytes-len(data))
		var sent []proto.ClientMessage
		tt := testForm(s, width, func(msg proto.ClientMessage) { sent = append(sent, msg) })
		clickControl(t, tt, "Name")
		tt.Type("Ada")
		tt.Frame()
		field, ok := tt.AccessByRole(ui.RoleTextField, "Name")
		if !ok || field.Value != "Ada" || !field.Invalid || !tt.HasText("Restore previous value") {
			t.Fatalf("failed edit: %+v, %q", field, tt.Texts())
		}
		clickControl(t, tt, "Send")
		if len(sent) != 0 {
			t.Fatal("submitted stale data")
		}
		clickControl(t, tt, "Restore previous value")
		field, _ = tt.AccessByRole(ui.RoleTextField, "Name")
		if field.Value != "" || field.Invalid {
			t.Fatalf("restore failed: %+v", field)
		}
		clickControl(t, tt, "Send")
		if len(sent) != 1 || sent[0].Action.Context["value"] != "" {
			t.Fatal("restore did not unblock submission")
		}
	}
}
