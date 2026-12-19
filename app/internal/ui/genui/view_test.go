package genui

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

func fixture(t *testing.T, raw string) *model.Item {
	t.Helper()
	i := &model.Item{InstanceID: "demo", ID: "id", Kind: model.KindCard, Revision: 1, Card: &model.CardDoc{}}
	if err := json.Unmarshal([]byte(raw), i.Card); err != nil {
		t.Fatal(err)
	}
	if err := i.Card.Validate(); err != nil {
		t.Fatal(err)
	}
	return i
}
func click(t *testing.T, tt *ui.Tester, x string) {
	t.Helper()
	if e := tt.Click(x); e != nil {
		t.Fatalf("%s: %v %v", x, e, tt.Texts())
	}
}
func TestReactivity(t *testing.T) {
	i := fixture(t, `{"data":{"n":2,"on":false,"filter":"A","items":["A","B"]},"root":{"type":"Stack","children":[
{"type":"Slider","props":{"path":"/n","min":0,"max":10,"step":1,"label":"Amount"}},
{"type":"Stepper","props":{"path":"/n","max":10}},
{"type":"Text","props":{"text":"Total {{/n * 2}}"}},
{"type":"Switch","props":{"path":"/on","label":"Details"}},
{"type":"Text","visible":{"@":"/on"},"props":{"text":"Shown"}},
{"type":"Choice","props":{"path":"/filter","options":["A","B"]}},
{"type":"Text","each":"/items","filter":{"$":"@item == /filter"},"props":{"text":"{{@index}}: {{@item}}"}},
{"type":"Button","props":{"text":"Run"},"action":{"type":"batch","actions":[{"type":"inc","path":"/n","by":20,"max":9},{"type":"toggle","path":"/on"},{"type":"set","path":"/filter","value":"A"}]}},
{"type":"Button","props":{"text":"Restore"},"action":{"type":"reset","path":"/n"}}]}}`)
	var s State
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: i, OnAction: func(model.ClientEvent) { t.Fatal("network action") }})
	}, 375, 680)
	tt.Advance(time.Second)
	click(t, tt, "+")
	if !tt.HasText("Total 6") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "Details")
	if !tt.HasText("Shown") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "B")
	if tt.HasText("0: A") || !tt.HasText("1: B") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "Run")
	if !tt.HasText("Total 18") || tt.HasText("Shown") || !tt.HasText("0: A") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "Restore")
	if !tt.HasText("Total 4") {
		t.Fatal(tt.Texts())
	}
	a, _ := tt.Find("Amount")
	y := a.Y + a.H + 6 + 12
	tt.UsePointer(ui.PointerTouch, 1)
	tt.FingerDown(84, y)
	tt.FingerMove(288, y)
	tt.FingerUp(288, y)
	if num(s.doc.Data["n"], 0) < 7 || tt.HasText("Total 4") {
		t.Fatal(a, tt.Texts())
	}
	if i.Card.Data["n"] != 2. {
		t.Fatal("mutated source")
	}
	i.Revision++
	tt.Frame()
	if !tt.HasText("Total 4") {
		t.Fatal(tt.Texts())
	}
}
func TestSubmit(t *testing.T) {
	i := fixture(t, `{"data":{"name":"","skip":false},"root":{"type":"Stack","children":[
{"type":"TextField","visible":{"@":"/skip"},"props":{"path":"/hidden"},"checks":["required"]},
{"type":"TextField","props":{"label":"Name","placeholder":"Your name","path":"/name"},"checks":[{"condition":{"$":"required(/name)"},"message":"Name needed"}]},
{"type":"Button","props":{"text":"Send"},"action":{"type":"submit","event":"save","validate":true,"payload":{"nested":[{"@":"/name"}]},"userMessage":"Hi {{/name}}"}},
{"type":"Button","props":{"text":"Open"},"action":{"type":"openUrl","url":"https://example.org"}},
{"type":"Button","props":{"text":"Expand"},"action":{"type":"openStage"}}]}}`)
	var s State
	var events []model.ClientEvent
	var url string
	stage := false
	o := Options{Item: i, OnAction: func(e model.ClientEvent) { events = append(events, e) }, OnOpenStage: func() { stage = true }, OnOpenURL: func(x string) { url = x }}
	tt := ui.NewTester(func(c *ui.Context) { View(c, &s, o) }, 760, 680)
	tt.Advance(time.Second)
	click(t, tt, "Send")
	if len(events) > 0 || !tt.HasText("Name needed") {
		t.Fatal(tt.Texts(), events)
	}
	a, _ := tt.Find("Name")
	tt.ClickAt(a.X+20, a.Y+a.H+20)
	tt.Type("Lin")
	click(t, tt, "Send")
	if len(events) != 1 || events[0].UserMessage != "Hi Lin" || str(events[0].Payload["nested"]) != "[Lin]" {
		t.Fatal(tt.Texts(), events)
	}
	click(t, tt, "Open")
	click(t, tt, "Expand")
	if !stage || url != "https://example.org" {
		t.Fatal(stage, url)
	}
	o.Pending = true
	tt.Frame()
	tt.Click("Send")
	o.Pending = false
	o.Streaming = true
	tt.Frame()
	tt.Click("Send")
	if len(events) != 1 {
		t.Fatal(events)
	}
	i.Revision++
	tt.Frame()
	if tt.HasText("Lin") {
		t.Fatal("draft leaked")
	}
}
func TestPrimitives(t *testing.T) {
	i := fixture(t, `{"root":{"type":"Stack","children":[
{"type":"ScrollRow","props":{"hint":"More"},"children":[{"type":"Text","props":{"markdown":true,"text":"**Scroll**"}}]},
{"type":"Collapsible","props":{"title":"Details","open":true},"children":[{"type":"Text","props":{"text":"Nested"}}]},
{"type":"Modal","props":{"trigger":"Show","title":"Dialog"},"children":[{"type":"Text","props":{"text":"Inside"}}]},
{"type":"Divider","props":{"text":"Examples"}},
{"type":"Image","props":{"url":"https://example.org/test","alt":"Preview"}},
{"type":"Progress","props":{"value":20,"percent":true}},
{"type":"Meter","props":{"value":45,"thresholds":[{"value":40,"tone":"warning"}]}},
{"type":"Code","props":{"language":"go","code":"var a = 1"}},
{"type":"Diff","props":{"mode":"split","before":"foo","after":"bar"}},
{"type":"Media","props":{"kind":"audio","url":"https://example.org/a.mp3"}},
{"type":"CheckBox","props":{"path":"/ok","label":"Accept"}},
{"type":"DateTime","props":{"kind":"datetime","path":"/date"}},
{"type":"Choice","props":{"style":"radio","options":["Red","Green"],"path":"/color"}},
{"type":"Choice","props":{"style":"dropdown","options":["Low","High"],"path":"/priority"}},
{"type":"TextField","props":{"kind":"password","path":"/secret"}},
{"type":"Chart","props":{"kind":"donut","data":[1,2,3]}},
{"type":"Chart","props":{"kind":"pie","data":[1,3]}},
{"type":"Chart","props":{"kind":"line","series":[{"data":[0,1,0]}]}},
{"type":"Chart","props":{"kind":"bar","stacked":true,"series":[[1,2],[3,4]]}}
]}}`)
	for _, width := range []int{375, 760} {
		for _, dark := range []bool{false, true} {
			var s State
			tt := ui.NewTester(func(c *ui.Context) {
				if dark {
					c.SetTheme(ui.DarkTheme())
				}
				ui.Scroll(c).Fill().Children(func() { View(c, &s, Options{Item: i, ImageSource: func(string) ui.ImageSource { return nil }}) })
			}, width, 530)
			tt.Advance(time.Second)
			if !tt.HasText("Examples") {
				t.Fatal(tt.Texts())
			}
			click(t, tt, "Show")
			if !tt.HasText("Inside") {
				t.Fatal(tt.Texts())
			}
		}
	}
}

func TestTableScope(t *testing.T) {
	i := fixture(t, `{"root":{"type":"Table","props":{"searchable":true,"sortable":true,"columns":[{"key":"name","label":"Name"},{"key":"score","label":"Score"},{"key":"badge","label":"Rank","type":"badge"}],"rows":[{"name":"North","score":12,"badge":"High"},{"name":"South","score":4,"badge":"Low"}]},"action":{"type":"submit","event":"pick","payload":{"region":{"@":"@item/name"},"index":{"@":"@index"}}}}}`)
	var s State
	var event model.ClientEvent
	tt := ui.NewTester(func(c *ui.Context) { View(c, &s, Options{Item: i, OnAction: func(e model.ClientEvent) { event = e }}) }, 375, 680)
	tt.Advance(time.Second)
	click(t, tt, "Score")
	a, _ := tt.Find("North")
	b, _ := tt.Find("South")
	if a.Y <= b.Y {
		t.Fatal(tt.Texts(), a, b)
	}
	tt.ClickAt(45, 28)
	tt.Type("south")
	if tt.HasText("North") || !tt.HasText("South") {
		t.Fatal(tt.Texts())
	}
	click(t, tt, "South")
	if event.Payload["region"] != "South" || event.Payload["index"] != float64(1) {
		t.Fatal(event)
	}
}

type fakeCanvasHost struct {
	calls     int
	lastSrc   string
	streaming bool
}

func (f *fakeCanvasHost) RenderInline(c *ui.Context, item model.Item, streaming bool, _ func()) {
	f.calls++
	f.lastSrc = item.Canvas.Source
	f.streaming = streaming
	ui.Text(c, "INLINE:"+item.Title)
}

func TestStreamingNoFlickerAndInlineCanvasHost(t *testing.T) {
	item := &model.Item{
		InstanceID: "genui-preview-1",
		Title:      "海边观测站",
		Revision:   1,
		Kind:       model.KindCanvas,
		Canvas:     &model.CanvasDoc{Kind: model.CanvasHTML, Source: "<div>v1"},
	}
	host := &fakeCanvasHost{}
	var s State
	streaming := true
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, &s, Options{Item: item, Streaming: streaming, Canvas: host})
	}, 600, 400)
	tt.Frame()
	if !tt.HasText("INLINE:海边观测站") || !host.streaming || host.lastSrc != "<div>v1" {
		t.Fatalf("expected inline canvas host render, texts=%v host=%+v", tt.Texts(), host)
	}
	firstBox, ok := tt.Find("INLINE:海边观测站")
	if !ok {
		t.Fatal("missing inline canvas text")
	}
	for rev := uint64(2); rev <= 5; rev++ {
		item = &model.Item{
			InstanceID: "genui-preview-1",
			Title:      "海边观测站",
			Revision:   rev,
			Kind:       model.KindCanvas,
			Canvas:     &model.CanvasDoc{Kind: model.CanvasHTML, Source: "<div>chunk"},
		}
		tt.Frame()
		box, ok := tt.Find("INLINE:海边观测站")
		if !ok || box.Y != firstBox.Y {
			t.Fatalf("rev %d flickered/shifted Y: got %.2f want %.2f", rev, box.Y, firstBox.Y)
		}
	}
}

func TestScrollRowMediaList(t *testing.T) {
	item := fixture(t, `{"data":{"width":0},"root":{"type":"ScrollRow","props":{"width":{"@":"/width"},"gap":"none","hint":"More"},"children":[{"type":"MediaList","props":{"title":"Song","badge":"New","actionLabel":"Play"},"action":{"type":"set","path":"/play","value":true}}]}}`)
	for _, width := range []int{375, 760} {
		var state State
		tt := ui.NewTester(func(c *ui.Context) { View(c, &state, Options{Item: item}) }, width, 530)
		tt.Frame()
		for _, label := range []string{"New", "Play", "1 / 1"} {
			if !tt.HasText(label) {
				t.Fatal(tt.Texts())
			}
		}
	}
}
