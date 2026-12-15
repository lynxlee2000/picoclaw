package a2ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func buildSurface(t *testing.T, jsonl string) *proto.Surface {
	t.Helper()
	msgs, err := proto.ParseMessages([]byte(jsonl))
	if err != nil {
		t.Fatalf("ParseMessages: %v", err)
	}
	surf := proto.NewSurface("", "")
	for _, m := range msgs {
		if err := surf.Apply(m); err != nil {
			t.Fatalf("Apply(%s): %v", m.Kind(), err)
		}
	}
	return surf
}

func TestRendererInteractiveFormAndAction(t *testing.T) {
	surf := buildSurface(t, `
{"version":"1.0","createSurface":{"surfaceId":"rsvp","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}}
{"version":"1.0","updateComponents":{"surfaceId":"rsvp","components":[
  {"id":"root","component":"Card","child":"form_col"},
  {"id":"form_col","component":"Column","children":["heading","guest_input","vip_check","meal_choice","actions_row"]},
  {"id":"heading","component":"Text","text":{"@call":"formatString","args":{"value":"Guest: ${/guest/name}"}},"variant":"h2"},
  {"id":"guest_input","component":"TextField","label":"Guest Name","value":{"@path":"/guest/name"},"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/guest/name"}}},"message":"Please enter a name"}]},
  {"id":"vip_check","component":"CheckBox","label":"VIP Seating","value":{"@path":"/guest/vip"}},
  {"id":"meal_choice","component":"ChoicePicker","label":"Meal","variant":"mutuallyExclusive","value":{"@path":"/guest/meal"},"options":[{"label":"Vegetarian","value":"veg"},{"label":"Standard","value":"std"}]},
  {"id":"actions_row","component":"Row","justify":"end","children":["docs_btn","submit_btn"]},
  {"id":"docs_btn","component":"Button","child":"docs_lbl","action":{"functionCall":{"@call":"openUrl","args":{"url":"https://a2ui.org"}}}},
  {"id":"docs_lbl","component":"Text","text":"Menu"},
  {"id":"submit_btn","component":"Button","child":"submit_lbl","variant":"primary","action":{"event":{"name":"confirm_rsvp","context":{"name":{"@path":"/guest/name"},"vip":{"@path":"/guest/vip"},"meal":{"@path":"/guest/meal"}}}}},
  {"id":"submit_lbl","component":"Text","text":"Confirm"}
]}}
{"version":"1.0","updateDataModel":{"surfaceId":"rsvp","path":"/guest","value":{"name":"","vip":false,"meal":["std"]}}}
`)

	st := NewState()
	st.Update(surf)
	var actions []proto.ClientMessage

	tt := ui.NewTester(func(c *ui.Context) {
		View(c, st, Options{
			OnAction: func(msg proto.ClientMessage) {
				actions = append(actions, msg)
			},
		})
	}, 480, 640)
	tt.Frame()

	// 1. Clicking Confirm while Guest Name is empty triggers validation and blocks submit.
	if err := tt.Click("Confirm"); err != nil {
		t.Fatalf("Click Confirm: %v", err)
	}
	tt.Frame()
	if len(actions) != 0 {
		t.Fatalf("expected validation to block submit, got %+v", actions)
	}
	if _, ok := tt.Find("Please enter a name"); !ok {
		t.Fatalf("expected validation error message on screen")
	}

	// 2. Focus Guest Name input by clicking its label and type "Alice".
	if err := tt.Click("Guest Name"); err != nil {
		t.Fatalf("Click Guest Name: %v", err)
	}
	tt.Type("Alice")
	tt.Frame()
	tt.Frame()

	// 3. Toggle VIP Seating and pick Vegetarian.
	if err := tt.Click("VIP Seating"); err != nil {
		t.Fatalf("Click VIP Seating: %v", err)
	}
	tt.Frame()
	if err := tt.Click("Vegetarian"); err != nil {
		t.Fatalf("Click Vegetarian: %v", err)
	}
	tt.Frame()

	// Heading should reflect live formatString interpolation.
	if _, ok := tt.Find("Guest: Alice"); !ok {
		t.Fatalf("expected heading to update to 'Guest: Alice', texts=%v", tt.Texts())
	}

	// A server change to another field must not erase the pending form.
	if got, _ := proto.GetPointer(surf.Data, "/guest/name"); got != "" {
		t.Fatal("form edit escaped into the published snapshot")
	}
	next := surf.Clone()
	if err := next.Apply(proto.ServerMessage{Version: proto.Version, UpdateDataModel: &proto.UpdateDataModel{
		SurfaceID: "rsvp", Path: "/status", Value: "open",
	}}); err != nil {
		t.Fatal(err)
	}
	surf = next
	st.Update(surf)
	tt.Frame()
	if !tt.HasText("Guest: Alice") {
		t.Fatalf("unrelated update lost input: %q", tt.Texts())
	}

	// 4. Click Menu to test openUrl client function.
	if err := tt.Click("Menu"); err != nil {
		t.Fatalf("Click Menu: %v", err)
	}
	tt.Frame()
	if urls := tt.OpenedURLs(); len(urls) != 1 || urls[0] != "https://a2ui.org" {
		t.Fatalf("OpenedURLs = %v, want [https://a2ui.org]", urls)
	}

	// 5. Submit should now pass validation and emit A2UI 1.0 ClientMessage.
	if err := tt.Click("Confirm"); err != nil {
		t.Fatalf("Click Confirm: %v", err)
	}
	tt.Frame()
	if len(actions) != 1 {
		t.Fatalf("expected 1 action, got %d", len(actions))
	}
	act := actions[0]
	if act.Version != proto.Version || act.Action == nil {
		t.Fatalf("invalid action envelope: %+v", act)
	}
	if act.Action.InstanceID != surf.InstanceID || act.Action.Name != "confirm_rsvp" || act.Action.SurfaceID != "rsvp" || act.Action.SourceComponentID != "submit_btn" {
		t.Fatalf("unexpected action fields: %+v", act.Action)
	}
	if act.Action.Context["name"] != "Alice" {
		t.Fatalf("context.name = %v, want Alice", act.Action.Context["name"])
	}
	if act.Action.Context["vip"] != true {
		t.Fatalf("context.vip = %v, want true", act.Action.Context["vip"])
	}
	meal, _ := act.Action.Context["meal"].([]any)
	if len(meal) != 1 || meal[0] != "veg" {
		t.Fatalf("context.meal = %#v, want [veg]", act.Action.Context["meal"])
	}
	if tt.FramePending() {
		t.Fatalf("expected renderer to settle with no pending frames")
	}
}

func TestRendererTemplateListTabsAndModal(t *testing.T) {
	surf := buildSurface(t, `
{"version":"1.0","createSurface":{"surfaceId":"dash","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json"}}
{"version":"1.0","updateComponents":{"surfaceId":"dash","components":[
  {"id":"root","component":"Tabs","tabs":[{"title":"Items","child":"items_list"},{"title":"Details","child":"details_modal"}]},
  {"id":"items_list","component":"List","listStyle":"unordered","children":{"componentId":"item_row","path":"/items"}},
  {"id":"item_row","component":"Text","text":{"@path":"title"}},
  {"id":"details_modal","component":"Modal","trigger":"open_btn","content":"modal_body"},
  {"id":"open_btn","component":"Button","child":"open_lbl"},
  {"id":"open_lbl","component":"Text","text":"Open Info"},
  {"id":"modal_body","component":"Text","text":"Modal Secret Text"}
]}}
{"version":"1.0","updateDataModel":{"surfaceId":"dash","path":"/items","value":[{"title":"Alpha"},{"title":"Beta"}]}}
`)

	st := NewState()
	st.Update(surf)
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, st, Options{})
	}, 480, 400)
	tt.Frame()

	if _, ok := tt.Find("Alpha"); !ok {
		t.Fatalf("expected template list item Alpha")
	}
	if _, ok := tt.Find("Beta"); !ok {
		t.Fatalf("expected template list item Beta")
	}

	// Switch to Details tab and open the Modal.
	if err := tt.Click("Details"); err != nil {
		t.Fatalf("Click Details: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Open Info"); !ok {
		t.Fatalf("expected Details tab content 'Open Info'")
	}
	if err := tt.Click("Open Info"); err != nil {
		t.Fatalf("Click Open Info: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Modal Secret Text"); !ok {
		t.Fatalf("expected modal body after clicking trigger")
	}
}
