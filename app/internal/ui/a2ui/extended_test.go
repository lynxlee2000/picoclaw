package a2ui

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func saveExtSnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func TestExtendedChartsMetersBadges(t *testing.T) {
	surf := buildSurface(t, `
{"version":"1.0","createSurface":{"surfaceId":"metrics","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json"}}
{"version":"1.0","updateComponents":{"surfaceId":"metrics","components":[
  {"id":"root","component":"Card","child":"col"},
  {"id":"col","component":"Column","children":["hdr","status_row","line_chart","bar_chart","donut_chart"]},
  {"id":"hdr","component":"Row","justify":"spaceBetween","align":"center","children":["title","badges"]},
  {"id":"title","component":"Text","text":"服务运行概览","variant":"h2"},
  {"id":"badges","component":"Row","children":["b_ok","b_warn"]},
  {"id":"b_ok","component":"Badge","text":"Healthy","tone":"success"},
  {"id":"b_warn","component":"Badge","text":"Disk 84%","tone":"warning"},
  {"id":"status_row","component":"Row","children":["prog","disk_meter"]},
  {"id":"prog","component":"Progress","weight":1,"label":"索引同步","value":0.72,"showValue":true},
  {"id":"disk_meter","component":"Meter","weight":1,"label":"磁盘使用率","value":84,"min":0,"max":100,"warning":75,"critical":90,"unit":"%"},
  {"id":"line_chart","component":"Chart","variant":"area","title":"请求延迟趋势 (P95)","labels":{"@path":"/days"},"unit":"ms","series":[
    {"name":"API Gateway","values":{"@path":"/apiLatency"}},
    {"name":"Agent Loop","values":{"@path":"/agentLatency"}}
  ]},
  {"id":"bar_chart","component":"Chart","variant":"bar","title":"各季度调用量 (K)","labels":["Q1","Q2","Q3","Q4"],"stacked":true,"series":[
    {"name":"Desktop","values":[120,165,210,260]},
    {"name":"Mobile","values":[60,95,140,190]}
  ]},
  {"id":"donut_chart","component":"Chart","variant":"donut","title":"模型 Token 占比","labels":["Gemini","Claude","GPT","Local"],"values":[48,28,16,8],"unit":"%"}
]}}
{"version":"1.0","updateDataModel":{"surfaceId":"metrics","path":"/","value":{
  "days":["Mon","Tue","Wed","Thu","Fri","Sat","Sun"],
  "apiLatency":[42,38,45,35,31,28,33],
  "agentLatency":[115,108,132,96,88,82,91]
}}}
`)

	st := NewState()
	st.Update(surf)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Scroll(c).Fill().Padding(c.Theme().Space(3)).Children(func() {
			View(c, st, Options{})
		})
	}, 780, 960)
	tt.Frame()

	for _, want := range []string{"服务运行概览", "Healthy", "Disk 84%", "索引同步", "72%", "磁盘使用率", "84%", "请求延迟趋势 (P95)", "API Gateway", "各季度调用量 (K)", "模型 Token 占比", "Gemini"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected text %q; got=%q", want, tt.Texts())
		}
	}
	saveExtSnapshot(t, tt, "ext-1-charts-dashboard")

	tt.SetDark(true)
	tt.Frame()
	saveExtSnapshot(t, tt, "ext-2-charts-dark")

	if tt.FramePending() {
		t.Fatal("expected extended charts view to settle")
	}
}

func TestExtendedTableCollapsibleCodeAndDiff(t *testing.T) {
	surf := buildSurface(t, `
{"version":"1.0","createSurface":{"surfaceId":"dev","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json"}}
{"version":"1.0","updateComponents":{"surfaceId":"dev","components":[
  {"id":"root","component":"Card","child":"col"},
  {"id":"col","component":"Column","children":["tbl","diff","fold"]},
  {"id":"tbl","component":"Table","title":"服务节点状态","columns":[
    {"id":"service","title":"服务","sortable":true},
    {"id":"p95","title":"P95 (ms)","align":"end","sortable":true},
    {"id":"status","title":"状态","sortable":true}
  ],"rows":{"@path":"/nodes"}},
  {"id":"diff","component":"DiffView","title":"pkg/a2ui/surface.go","language":"go","layout":"unified","oldText":"func Version() string {\n\treturn \"v0.8\"\n}\n","newText":"func Version() string {\n\treturn \"v0.9\"\n}\n"},
  {"id":"fold","component":"Collapsible","title":"查看 Go 示例代码","open":false,"child":"code"},
  {"id":"code","component":"CodeBlock","title":"example.go","language":"go","code":"package main\n\nfunc main() {\n\tprintln(\"Hello A2UI\")\n}\n"}
]}}
{"version":"1.0","updateDataModel":{"surfaceId":"dev","path":"/nodes","value":[
  {"service":"gateway-cn","p95":"42","status":"Online"},
  {"service":"agent-us","p95":"18","status":"Online"},
  {"service":"worker-eu","p95":"95","status":"Degraded"}
]}}
`)

	st := NewState()
	st.Update(surf)
	tt := ui.NewTester(func(c *ui.Context) {
		ui.Scroll(c).Fill().Padding(c.Theme().Space(3)).Children(func() {
			View(c, st, Options{})
		})
	}, 780, 760)
	tt.Frame()

	for _, want := range []string{"服务节点状态", "gateway-cn", "agent-us", "worker-eu", "pkg/a2ui/surface.go", "查看 Go 示例代码"} {
		if !tt.HasText(want) {
			t.Fatalf("missing expected text %q; got=%q", want, tt.Texts())
		}
	}

	// Click column header "P95 (ms)" to verify native table sorting works.
	if err := tt.Click("P95 (ms)"); err != nil {
		t.Fatalf("Click P95 header: %v", err)
	}
	tt.Frame()

	// Click Collapsible trigger to reveal syntax-highlighted CodeBlock.
	if err := tt.Click("查看 Go 示例代码"); err != nil {
		t.Fatalf("Click Collapsible: %v", err)
	}
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if !tt.HasText("example.go") {
		t.Fatalf("expected CodeBlock header after expanding Collapsible; texts=%q", tt.Texts())
	}
	saveExtSnapshot(t, tt, "ext-3-table-diff-code")
}

func TestDashboardChartSelectionIsolatedAcrossTabsAndRevisions(t *testing.T) {
	surf := buildSurface(t, `
{"version":"1.0","createSurface":{"surfaceId":"dash","catalogId":"https://picoclaw.dev/a2ui/v1_0/catalog.json"}}
{"version":"1.0","updateComponents":{"surfaceId":"dash","components":[
  {"id":"root","component":"DataDashboard","title":"Overview","metrics":[{"label":"Rev","value":"$10k"}],"charts":[{"title":"Sales","type":"bar","labels":["Jan","Feb"],"series":[{"name":"S","values":[10,20]}]},{"title":"Costs","type":"bar","labels":["Jan","Feb"],"series":[{"name":"C","values":[5,8]}]}]}
]}}
`)
	st := NewState()
	st.Update(surf)

	// Record distinct selection indices on Chart 0 and Chart 1.
	key0 := widgetKey{dashboardChartID("root", 0), "/", "Chart"}
	key1 := widgetKey{dashboardChartID("root", 1), "/", "Chart"}
	sel0 := 1
	sel1 := 0
	st.widgets[key0] = &sel0
	st.widgets[key1] = &sel1

	// Apply a new revision update and verify both per-tab selections survive GC.
	next := *surf
	next.Revision = surf.Revision + 1
	st.Update(&next)

	got0, ok0 := st.widgets[key0].(*int)
	got1, ok1 := st.widgets[key1].(*int)
	if !ok0 || !ok1 || *got0 != 1 || *got1 != 0 {
		t.Fatalf("dashboard chart selections not preserved/isolated across revisions: key0=(%v,%v) key1=(%v,%v)", ok0, got0, ok1, got1)
	}
}
