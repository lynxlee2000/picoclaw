package a2ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

func TestStandaloneMarkdownAndLinks(t *testing.T) {
	for _, source := range []string{"[Help](https://example.org/)", "*italic*", "_italic_", "1. One\n2. Two", "> Quote", "| Name |\n| --- |\n| Ada |", "~~removed~~"} {
		if !parseCardText(source).rich {
			t.Errorf("plain source: %q", source)
		}
	}
	if parseCardText("SKU_17.2").rich || !parseCardText("**$25**").strong {
		t.Fatal("lost intrinsic label styling")
	}
	s := buildSurface(t, `{"version":"1.0","createSurface":{"surfaceId":"links","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json","components":[
		{"id":"root","component":"Column","children":["docs","em","ol","email","tel","unsafe"]},
		{"id":"docs","component":"Text","text":"[Docs](https://example.org/docs)"},
		{"id":"em","component":"Text","text":"*emphasis*"},
		{"id":"ol","component":"Text","text":"1. One\n2. Two"},
		{"id":"email","component":"Button","text":"Contact","action":{"functionCall":{"@call":"openUrl","args":{"url":"mailto:hello@example.org"}}}},
		{"id":"tel","component":"Button","text":"Call","action":{"functionCall":{"@call":"openUrl","args":{"url":"tel:+15550100"}}}},
		{"id":"unsafe","component":"Button","text":"Unsafe","action":{"functionCall":{"@call":"openUrl","args":{"url":"file:///tmp/example"}}}}
	]}}`)
	tt := testForm(s, 390, nil)
	if !tt.HasText("emphasis") || !tt.HasText("One") || tt.HasText("*emphasis*") {
		t.Fatalf("raw source: %q", tt.Texts())
	}
	// The enclosing paragraph has the same name, but is wider than the link.
	link, ok := tt.AccessByRole(ui.RoleLink, "Docs")
	if !ok || link.Offscreen {
		t.Fatal("missing standalone link")
	}
	r := link.Bounds
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	for _, name := range []string{"Contact", "Call", "Unsafe"} {
		clickControl(t, tt, name)
	}
	if got := strings.Join(tt.OpenedURLs(), ","); got != "https://example.org/docs,mailto:hello@example.org,tel:+15550100" {
		t.Fatalf("opened %s", got)
	}
}

func TestMeterThresholdColors(t *testing.T) {
	for _, tc := range []struct {
		levels string
		value  int
		want   string
	}{
		{`"warning":70`, 20, "normal"}, {`"warning":70`, 90, "warn"},
		{`"critical":85`, 20, "normal"}, {`"critical":85`, 90, "danger"},
		{`"warning":20,"critical":10`, 15, "warn"}, {`"warning":20,"critical":10`, 8, "danger"},
	} {
		s := buildSurface(t, fmt.Sprintf(`{"version":"1.0","createSurface":{"surfaceId":"meter","catalogId":%q,"components":[{"id":"root","component":"Meter","label":"Usage","value":%d,%s}]}}`, proto.PicoClawCatalogID, tc.value, tc.levels))
		st := NewState()
		st.Update(s)
		var want ui.Color
		tt := ui.NewTester(func(c *ui.Context) {
			theme := c.Theme()
			want = map[string]ui.Color{"normal": theme.Success, "warn": theme.Warning, "danger": theme.Danger}[tc.want]
			View(c, st, Options{})
		}, 390, 400)
		tt.Frame()
		m, ok := tt.AccessByRole(ui.RoleMeter, "Usage")
		if !ok {
			t.Fatal("missing meter")
		}
		r := m.Bounds
		got := tt.Image().RGBAAt(int(r.X+r.W*.04), int(r.Y+r.H/2))
		if got.R != want.R || got.G != want.G || got.B != want.B {
			t.Errorf("%v: got %v want %v", tc, got, want)
		}
	}
}

func TestTableSelectedRowAfterSorting(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{"surfaceId":"t","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json","components":[
		{"id":"root","component":"Table","columns":["Name","Note"],"rows":[{"Name":"Zoe","Note":"short"},{"Name":"Ada","Note":"This is a long note with many words that cannot fit into a narrow table cell."}],"action":{"event":{"name":"choose","context":{"mode":"preview"}}}}
	]}}`)
	for _, width := range []int{390, 760} {
		var event *proto.ClientAction
		tt := testForm(s, width, func(msg proto.ClientMessage) { event = msg.Action })
		clickControl(t, tt, "Name")
		tt.Advance(time.Second)
		clickControl(t, tt, "Ada")
		if width < 500 {
			clickControl(t, tt, "Row details")
			tt.Advance(time.Second)
			if !tt.HasText("This is a long note with many words that cannot fit into a narrow table cell.") {
				t.Fatalf("missing full contents: %q", tt.Texts())
			}
			clickControl(t, tt, "Choose")
		} else {
			tt.Key(0, ui.KeyEnter)
			tt.Frame()
		}
		if event == nil || event.Context["rowIndex"] != 1 || event.Context["mode"] != "preview" || event.Context["row"].(map[string]any)["Name"] != "Ada" {
			t.Fatalf("wrong row: %+v %q", event, tt.Texts())
		}
	}
}

func TestWeatherCoverAndTravelStopImage(t *testing.T) {
	s := buildSurface(t, `{"version":"1.0","createSurface":{"surfaceId":"trip","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json","components":[
		{"id":"root","component":"Column","children":["weather","plan"]},
		{"id":"weather","component":"Weather","title":"Town","condition":"Sunny","cover":"https://example.org/sky"},
		{"id":"plan","component":"TravelPlan","title":"Visit","stops":[{"day":"Mon","title":"Park","image":"https://example.org/park"}]}
	]}}`)
	st := NewState()
	st.Update(s)
	seen := map[string]bool{}
	tt := ui.NewTester(func(c *ui.Context) {
		View(c, st, Options{ImageSource: func(raw string) ui.ImageSource { seen[raw] = true; return nil }})
	}, 390, 700)
	tt.Frame()
	if !seen["https://example.org/sky"] || !seen["https://example.org/park"] {
		t.Fatalf("missing image: %v", seen)
	}
}
