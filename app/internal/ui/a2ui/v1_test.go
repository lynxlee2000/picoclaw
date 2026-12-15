package a2ui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestV1FieldChecksAndStepSlider(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{
		"surfaceId":"form","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
		"components":[
			{"id":"root","component":"Card","child":"form"},
			{"id":"form","component":"Column","children":["heading","email","amount","ok"]},
			{"id":"heading","component":"Text","text":"## Contact details"},
			{"id":"email","component":"TextField","label":"Email","value":{"@path":"/email"},"placeholder":"name@host.com","@checks":[{"condition":{"@path":"/check"},"message":"Fallback"}]},
			{"id":"amount","component":"Slider","label":"Amount","min":10,"max":20,"steps":4,"value":{"@path":"/amount"},"@accessibility":{"label":"Quantity"}},
			{"id":"ok","component":"Button","variant":"primary","child":"send","@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/email"}}}}],"action":{"event":{"name":"send","userMessage":{"@path":"/email"},"context":{"amount":{"@path":"/amount"}}}}},
			{"id":"send","component":"Text","text":"Send"}
		],"dataModel":{"amount":10,"check":{"valid":false,"message":"Email already in use"}}
	}}`)
	st := NewState()
	st.Update(s)
	var sent []proto.ClientMessage
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, st, Options{OnAction: func(msg proto.ClientMessage) { sent = append(sent, msg) }})
	}, 360, 530)
	tt.Frame()
	if heading, ok := tt.Access("Contact details"); !ok || heading.Role != ui.RoleHeading {
		t.Fatalf("heading %+v", heading)
	}
	if button, ok := tt.Access("Send"); !ok || !button.Disabled {
		t.Fatalf("button should require a value: %+v", button)
	}
	if field, ok := tt.AccessByRole(ui.RoleTextField, "Email"); !ok || field.Placeholder != "name@host.com" {
		t.Fatalf("field %+v", field)
	}
	if err := tt.Click("Email"); err != nil {
		t.Fatal(err)
	}
	tt.Type("jane@example.com")
	tt.Frame()
	tt.Key(0, ui.KeyTab)
	tt.Key(0, ui.KeyRight)
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if len(sent) != 0 || !tt.HasText("Email already in use") {
		t.Fatalf("bad validation %q %+v", tt.Texts(), sent)
	}
	s = s.Clone()
	if err := s.Apply(proto.ServerMessage{Version: proto.Version, UpdateDataModel: &proto.UpdateDataModel{SurfaceID: "form", Path: "/check", Value: map[string]any{"valid": true}}}); err != nil {
		t.Fatal(err)
	}
	st.Update(s)
	tt.Frame()
	if err := tt.Click("Send"); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 1 || sent[0].Version != "1.0" || sent[0].Action == nil || sent[0].Action.UserMessage != "jane@example.com" || sent[0].Action.Context["amount"] != 12.5 {
		t.Fatalf("submission %+v texts=%q", sent, tt.Texts())
	}
	tt.Advance(time.Second)
	if tt.FramePending() {
		t.Fatal("form did not settle")
	}
}

func TestV1RepeatedControlsHaveIndependentScopes(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{
		"surfaceId":"people","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
		"components":[
			{"id":"root","component":"List","children":{"path":"/people","componentId":"row"}},
			{"id":"row","component":"Row","align":"end","children":["input","save"]},
			{"id":"input","component":"TextField","label":{"@path":"label"},"weight":1,"value":{"@path":"name"},"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"name"}}},"message":"Name required"}]},
			{"id":"save","component":"Button","child":"saveText","action":{"event":{"name":"save","context":{"name":{"@path":"name"},"n":{"@call":"@index","args":{"offset":1}}}}}},
			{"id":"saveText","component":"Text","text":{"@call":"formatString","args":{"value":"Save ${@index(offset:1)}"}}}
		],"dataModel":{"people":[{"label":"First"},{"label":"Second"}]}
	}}`)
	st := NewState()
	st.Update(s)
	var sent *proto.ClientAction
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, st, Options{OnAction: func(msg proto.ClientMessage) { sent = msg.Action }})
	}, 320, 530)
	tt.UsePointer(ui.PointerTouch, 1)
	if err := tt.Click("Save 2"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	first, _ := tt.AccessByRole(ui.RoleTextField, "First")
	second, _ := tt.AccessByRole(ui.RoleTextField, "Second")
	if first.Invalid || !second.Invalid || sent != nil {
		t.Fatalf("validation crossed list items: first=%v second=%v sent=%v", first.Invalid, second.Invalid, sent)
	}
	if err := tt.Click("Second"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Leo")
	tt.Frame()
	if err := tt.Click("Save 2"); err != nil {
		t.Fatal(err)
	}
	if sent == nil || sent.Context["name"] != "Leo" || sent.Context["n"] != float64(2) {
		t.Fatalf("wrong template submission %+v %q", sent, tt.Texts())
	}
	if _, ok := proto.GetPointer(s.Data, "/people/1/name"); ok {
		t.Fatal("mutated shared data")
	}
}

func TestV1HorizontalListAndRepeatedDecorations(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{
		"surfaceId":"carousel","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json",
		"components":[
			{"id":"root","component":"List","direction":"horizontal","children":{"path":"/places","componentId":"card"}},
			{"id":"card","component":"Card","child":"body"},
			{"id":"body","component":"Column","children":["stars","title","action"]},
			{"id":"stars","component":"Row","children":["star","star","star"]},
			{"id":"star","component":"Icon","name":{"@path":"icon"}},
			{"id":"title","component":"Text","text":{"@path":"name"}},
			{"id":"action","component":"Button","child":"book","action":{"event":{"name":"select","context":{"id":{"@path":"id"}}}}},
			{"id":"book","component":"Text","text":{"@call":"formatString","args":{"value":"Book ${name}"}}}
		],"dataModel":{"places":[{"name":"Alpha","id":"a","icon":"star"},{"name":"Bravo","id":"b","icon":"starHalf"}]}
	}}`)
	state := NewState()
	state.Update(s)
	var id any
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, state, Options{OnAction: func(event proto.ClientMessage) { id = event.Action.Context["id"] }})
	}, 360, 400)
	tt.Frame()
	first, ok := tt.Find("Alpha")
	if !ok || first.W <= 0 || first.W > 300 {
		t.Fatalf("first rect %+v", first)
	}
	second, ok := tt.Find("Bravo")
	if !ok || second.X <= first.X+first.W {
		t.Fatalf("overlapping cards %+v %+v", first, second)
	}
	tt.Scroll(first.X+1, first.Y+1, 330, 0)
	tt.Frame()
	if err := tt.Click("Book Bravo"); err != nil {
		t.Fatal(err)
	}
	if id != "b" {
		t.Fatalf("selected %#v", id)
	}
}

func TestV1CompactComparisonAndUnlabelledPicker(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{
		"surfaceId":"compare","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json",
		"components":[
			{"id":"root","component":"Card","child":"content"},
			{"id":"content","component":"Column","children":["times","label","choice","submit"]},
			{"id":"times","component":"Table","columns":["场次","时间","票价","剩余名额"],"rows":[["早场","周六 10:30","168 元/人","4"],["午场","周日 14:00","138 元/人","6"]]},
			{"id":"label","component":"Text","text":"选择场次"},
			{"id":"choice","component":"ChoicePicker","displayStyle":"chips","options":[{"label":"上午","value":"am"},{"label":"下午","value":"pm"}],"value":{"@path":"/choice"},"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/choice"}}},"message":"请选择场次"}]},
			{"id":"submit","component":"Button","child":"submit-label","action":{"event":{"name":"select","context":{"choice":{"@path":"/choice"}}}}},
			{"id":"submit-label","component":"Text","text":"确定"}
		],"dataModel":{"choice":[]}
	}}`)
	st := NewState()
	st.Update(s)
	var submitted bool
	colors, _ := theme.Build(false)
	var timeWidth float32
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(colors)
		timeWidth, _ = c.MeasureText(0, ui.Span{Text: "周六 10:30", Size: colors.Rem(.88)})
		ui.Column(c).FillWidth().Padding(c.Theme().Space(4)).Children(func() {
			View(c, st, Options{OnAction: func(m proto.ClientMessage) { submitted = m.Action != nil }})
		})
	}, 390, 650)
	tt.Frame()
	label, _ := tt.Find("选择场次")
	option, _ := tt.Find("上午")
	if gap := option.Y - label.Y - label.H; gap > colors.Space(5) || gap < 0 {
		t.Errorf("blank picker label creates %f extra space", gap)
	}
	when, _ := tt.Find("周六 10:30")
	if when.W+1 < timeWidth {
		t.Errorf("time clipped to %v, want at least %f", when, timeWidth)
	}
	tt.UsePointer(ui.PointerTouch, 1)
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("请选择场次") || submitted {
		t.Fatal("missing validation on an unlabelled choice")
	}
	if err := tt.Click("下午"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("确定"); err != nil {
		t.Fatal(err)
	}
	if !submitted || tt.HasText("请选择场次") {
		t.Fatal("failed to submit a corrected choice")
	}
}

func TestV1ReportReflowsMetricsAndKeepsFractionalShares(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{
		"surfaceId":"report","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json",
		"components":[
			{"id":"root","component":"Column","children":["grid","split"]},
			{"id":"grid","component":"Grid","columns":3,"minItemWidth":8,"children":{"path":"/items","componentId":"metric"}},
			{"id":"metric","component":"Metric","label":{"@path":"title"},"value":{"@path":"amount"}},
			{"id":"split","component":"Chart","variant":"donut","labels":["A","B","C"],"values":[117,58,28]}
		],"dataModel":{"items":[{"title":"Total","amount":"4060"},{"title":"Count","amount":203},{"title":"Average","amount":20}]}
	}}`)
	st := NewState()
	st.Update(s)
	colors, _ := theme.Build(false)
	tt := ui.NewTester(func(c *ui.Context) {
		c.SetTheme(colors)
		ui.Column(c).FillWidth().Padding(c.Theme().Space(4)).Children(func() { View(c, st, Options{}) })
	}, 390, 700)
	for _, w := range []int{390, 760, 390} {
		tt.SetSize(w, 700)
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
		first, _ := tt.Find("Total")
		second, _ := tt.Find("Count")
		third, _ := tt.Find("Average")
		if third.Y != second.Y || third.X <= second.X || (w == 390) != (first.Y < second.Y) {
			t.Fatalf("unbalanced metrics at %d: %+v %+v %+v", w, first, second, third)
		}
		for _, want := range []string{"117 (57.6%)", "58 (28.6%)", "28 (13.8%)"} {
			if !tt.HasText(want) {
				t.Fatalf("missing %q in %q", want, tt.Texts())
			}
		}
	}
}
