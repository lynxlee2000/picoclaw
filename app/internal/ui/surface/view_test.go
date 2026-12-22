package surface

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	model "github.com/sipeed/picoclaw/pkg/a2ui"
)

func fixture(t *testing.T, raw string) *model.Surface {
	t.Helper()
	item, err := model.DecodeSurface([]model.Message{json.RawMessage(raw)})
	if err != nil {
		t.Fatal(err)
	}
	return &item
}
func click(t *testing.T, tt *ui.Tester, x string) {
	t.Helper()
	if e := tt.Click(x); e != nil {
		t.Fatalf("%s: %v %v", x, e, tt.Texts())
	}
}
func TestPrimitives(t *testing.T) {
	i := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Column","children":["c1","c3","c5","c8","c9","c10","c11","c12","c13","c14","c15","c16","c17","c18","c19","c20","c21","c22","c23"]},{"id":"c1","component":"ScrollRow","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","hint":"More","children":["c2"]},{"id":"c2","component":"Text","text":"**Scroll**"},{"id":"c3","component":"Collapsible","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","title":"Details","open":true,"children":["c4"]},{"id":"c4","component":"Text","text":"Nested"},{"id":"c5","component":"Modal","content":"c6","trigger":"c7"},{"id":"c6","component":"Text","text":"Inside"},{"id":"c7","component":"Text","text":"Show"},{"id":"c8","component":"Text","text":"Examples"},{"id":"c9","component":"Image","url":"https://example.org/test","description":"Preview"},{"id":"c10","component":"Progress","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","value":20,"percent":true},{"id":"c11","component":"Meter","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","value":45,"thresholds":[{"value":40,"tone":"warning"}]},{"id":"c12","component":"Code","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","language":"go","code":"var a = 1"},{"id":"c13","component":"Diff","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","mode":"split","before":"foo","after":"bar"},{"id":"c14","component":"AudioPlayer","url":"https://example.org/a.mp3"},{"id":"c15","component":"CheckBox","label":"Accept","value":{"@path":"/ok"}},{"id":"c16","component":"DateTimeInput","value":{"@path":"/date"},"enableDate":true,"enableTime":true},{"id":"c17","component":"ChoicePicker","options":[{"label":"Red","value":"Red"},{"label":"Green","value":"Green"}],"value":{"@path":"/color"},"label":"Options"},{"id":"c18","component":"ChoicePicker","options":[{"label":"Low","value":"Low"},{"label":"High","value":"High"}],"value":{"@path":"/priority"},"label":"Options"},{"id":"c19","component":"TextField","value":{"@path":"/secret"},"variant":"obscured","label":"Secret"},{"id":"c20","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"donut","data":[1,2,3]},{"id":"c21","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"pie","data":[1,3]},{"id":"c22","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"line","series":[{"data":[0,1,0]}]},{"id":"c23","component":"Chart","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","kind":"bar","stacked":true,"series":[[1,2],[3,4]]}],"dataModel":{}}}`)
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
	i := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"Table","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","searchable":true,"sortable":true,"columns":[{"key":"name","label":"Name"},{"key":"score","label":"Score"},{"key":"badge","label":"Rank","type":"badge"}],"rows":[{"name":"North","score":12,"badge":"High"},{"name":"South","score":4,"badge":"Low"}],"action":{"event":{"name":"pick","context":{"region":{"@path":"name"},"index":{"@call":"@index","args":{}}}}}}],"dataModel":{}}}`)
	var s State
	var event client.Action
	tt := ui.NewTester(func(c *ui.Context) { View(c, &s, Options{Item: i, OnAction: func(e client.Action) { event = e }}) }, 375, 680)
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
	if event.Context["region"] != "South" || event.Context["index"] != 1 {
		t.Fatal(event)
	}
}

func TestScrollRowMediaList(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","catalogId":"https://a2ui.org/specification/v1_0/catalogs/basic/catalog.json","components":[{"id":"root","component":"ScrollRow","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","width":{"@path":"/width"},"gap":"none","hint":"More","children":["c1"]},{"id":"c1","component":"MediaList","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","items":[{"title":"Song","badge":"New","actionLabel":"Play"}],"action":{"event":{"name":"play","context":{}}}}],"dataModel":{"width":0}}}`)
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

func TestSubmit(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"form","dataModel":{"name":""},"components":[
 {"id":"root","component":"Column","children":["name","send","open"]},
 {"id":"name","component":"TextField","label":"Name","value":{"@path":"/name"},"@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/name"}}},"message":"Name needed"}]},
 {"id":"send","component":"Button","child":"save","@checks":[{"condition":{"@call":"required","args":{"value":{"@path":"/name"}}},"message":"Name needed"}],"action":{"event":{"name":"save","userMessage":{"@call":"formatString","args":{"value":"Hi ${/name}"}},"context":{"name":{"@path":"/name"}}}}},
 {"id":"save","component":"Text","text":"Send"},
 {"id":"open","component":"Button","child":"url","action":{"functionCall":{"@call":"openUrl","args":{"url":"https://example.org"}}}},
 {"id":"url","component":"Text","text":"Open"}
 ]}}`)
	for _, width := range []int{375, 760} {
		var state State
		var events []client.Action
		var url string
		var stage bool
		o := Options{Item: item, OnAction: func(e client.Action) { events = append(events, e) }, OnOpenStage: func() { stage = true }, OnOpenURL: func(u string) { url = u }}
		tt := ui.NewTester(func(c *ui.Context) { View(c, &state, o) }, width, 660)
		if width == 375 {
			tt.UsePointer(ui.PointerTouch, 1)
			tt.SetInsets(22, 0, 180, 0)
		}
		tt.Advance(time.Second)
		click(t, tt, "Send")
		if len(events) != 0 || !tt.HasText("Name needed") {
			t.Fatal(events, tt.Texts())
		}
		field := formBounds(t, tt, ui.RoleTextField, "Name")
		tt.ClickAt(field.X+10, field.Y+field.H/2)
		tt.Type("Lin")
		click(t, tt, "Send")
		if len(events) != 1 || events[0].UserMessage != "Hi Lin" || events[0].Context["name"] != "Lin" || events[0].Source != "send" || events[0].Revision != item.Revision {
			t.Fatal(events, tt.Texts())
		}
		click(t, tt, "Open")
		click(t, tt, "Open in Stage")
		if !stage || url != "https://example.org" {
			t.Fatal(stage, url)
		}
		o.Pending = true
		tt.Frame()
		tt.Click("Send")
		if len(events) != 1 || item.DataModel()["name"] != "" {
			t.Fatal("pending action or shared data")
		}
		item.Revision += "x"
		tt.Frame()
		if state.data["name"] != "" {
			t.Fatal("draft leaked")
		}
	}
}

type fakeWebHost struct {
	update func(string, any)
	values props
	calls  int
}

func (f *fakeWebHost) RenderWeb(c *ui.Context, _ *model.Surface, component model.Component, _ bool, write func(string, any)) {
	f.calls++
	f.update = write
	f.values = obj(component["boundData"])
	ui.Text(c, "MCP application")
}
func TestNativeAndMCPData(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","dataModel":{"qty":1},"components":[
 {"id":"root","component":"Column","children":["step","text","app"]},
 {"id":"step","component":"Stepper","@catalogId":"https://picoclaw.io/a2ui/v2/catalog.json","min":0,"max":10,"value":{"@path":"/qty"}},
 {"id":"text","component":"Text","text":{"@call":"formatString","args":{"value":"Total ${/qty}"}}},
 {"id":"app","component":"McpApp","@catalogId":"https://a2ui.org/specification/v1_0/catalogs/mcp/catalog.json","htmlContent":"<b>Order</b>","data":{"paths":{"quantity":"/qty"}}}
 ]}}`)
	var s State
	host := &fakeWebHost{}
	tt := ui.NewTester(func(c *ui.Context) { View(c, &s, Options{Item: item, Web: host}) }, 390, 680)
	tt.Frame()
	before, _ := tt.Find("MCP application")
	click(t, tt, "+")
	if !tt.HasText("Total 2") || host.values["quantity"] != float64(2) {
		t.Fatal(tt.Texts(), host.values)
	}
	host.update("/qty", float64(8))
	tt.Frame()
	if !tt.HasText("Total 8") || host.values["quantity"] != float64(8) {
		t.Fatal(tt.Texts(), host.values)
	}
	for range 4 {
		item.Revision += "x"
		tt.Frame()
		after, ok := tt.Find("MCP application")
		if !ok || after.Y != before.Y || !tt.HasText("Total 1") {
			t.Fatal(after, before, tt.Texts())
		}
	}
}

func TestMediaSourcePolicy(t *testing.T) {
	for _, u := range []string{"http://localhost/x", "https://127.0.0.1/private", "file:///secret", "https://user@host/image", "http://169.254.169.254/x", "http://[::1]/x", "javascript:alert(1)"} {
		if assetURL(u) != "" {
			t.Errorf("accepted %q", u)
		}
	}
	if assetURL("https://example.org/image.png") == "" {
		t.Fatal("rejected public asset")
	}
}

func TestGraphicOnlyAllowsGeometry(t *testing.T) {
	const bounds = "0 0 300 112"
	if svg, _ := graphic(bounds, []any{props{"tag": "circle", "cx": 8, "cy": 8, "r": 2}}); svg == nil {
		t.Fatal("valid graphic rejected")
	}
	for _, item := range []props{
		{"tag": "script", "text": "alert(1)"}, {"tag": "g", "children": []any{props{"tag": "foreignObject"}}},
		{"tag": "path", "onload": "click()"}, {"tag": "rect", "fill": "url(https://outside.invalid/)"},
		{"tag": "circle onclick='x'"}, {"tag": "circle", "x\" foo": "x"}, {"tag": "path", "d": "<image/>"},
	} {
		if svg, _ := graphic(bounds, []any{item}); svg != nil {
			t.Fatal(item)
		}
	}
	for _, v := range []string{"0 0 NaN 12", "0 0 12 0", "0 0 1 1\"/>", "0 0 1 +Inf"} {
		if svg, _ := graphic(v, nil); svg != nil {
			t.Fatal(v)
		}
	}
}
func TestOpenURLPolicy(t *testing.T) {
	if safeURL("mailto:someone@example.org") == "" {
		t.Fatal("email blocked")
	}
	for _, u := range []string{"mailto:user@example.com?bcc=other@example.com", "mailto:user@example.com%0d%0abcc:other", "tel:+12345678", "file:///tmp/private", "javascript:alert(1)"} {
		if safeURL(u) != "" {
			t.Fatal(u)
		}
	}
}

func TestExpandSharesCardHeading(t *testing.T) {
	item := fixture(t, `{"version":"1.0","createSurface":{"surfaceId":"demo","components":[
 {"id":"root","component":"Card","child":"form"},
 {"id":"form","component":"Column","children":["title","input","button"]},
 {"id":"title","component":"Text","text":"**A2UI 交互测试**"},
 {"id":"input","component":"TextField","label":"测试文字","placeholder":"例如：你好 A2UI","value":{"@path":"/text"}},
 {"id":"button","component":"Button","child":"label","variant":"primary","action":{"event":{"name":"send"}}},
 {"id":"label","component":"Text","text":"发送测试"}]}}`)
	for _, width := range []int{375, 880} {
		var state State
		opened, submitted := 0, 0
		opts := Options{Item: item, OnOpenStage: func() { opened++ }, OnAction: func(client.Action) { submitted++ }}
		tt := ui.NewTester(func(c *ui.Context) { View(c, &state, opts) }, width, 242)
		tt.SetDark(width > 500)
		tt.Advance(time.Second)
		b := formBounds(t, tt, ui.RoleButton, "Open in Stage")
		field := formBounds(t, tt, ui.RoleTextField, "测试文字")
		if b.W > 44 || b.X < float32(width)-65 || b.Y+b.H > field.Y || b.X+b.W > float32(width) {
			t.Fatalf("expand %v, field %v", b, field)
		}
		click(t, tt, "Open in Stage")
		if opened != 1 || submitted != 0 {
			t.Fatalf("opened %d, submitted %d", opened, submitted)
		}
	}
}
