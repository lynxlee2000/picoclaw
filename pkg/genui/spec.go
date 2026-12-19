package genui

import (
	"maps"
	"strings"
)

type PropSpec struct {
	Name     string
	Type     string
	Required bool
	Enum     []string
}

type ComponentSpec struct {
	Name        string
	MinVersion  int
	AllowsChild bool
	Props       []PropSpec
}

// A leading * marks required props. Pipe-separated values define literal enums.
func props(fields string) []PropSpec {
	var out []PropSpec
	for _, f := range strings.Fields(fields) {
		name, kind, _ := strings.Cut(f, ":")
		p := PropSpec{Name: strings.TrimPrefix(name, "*"), Required: strings.HasPrefix(name, "*"), Type: kind}
		if strings.Contains(kind, "|") {
			p.Enum = strings.Split(kind, "|")
			p.Type = "string"
		}
		if kind == "" {
			p.Type = "expr"
		}
		out = append(out, p)
	}
	return out
}

var commonProps = props("surface:default|tinted|hero|outlined|plain accent:brand|blue|emerald|amber|rose|violet|slate tone:default|muted|accent|success|warning|danger span:number slot")
var commonFields = indexProps(commonProps)

func indexProps(fields []PropSpec) map[string]PropSpec {
	out := make(map[string]PropSpec, len(fields))
	for _, p := range fields {
		out[p.Name] = p
	}
	return out
}

var components = []ComponentSpec{
	{Name: "Stack", AllowsChild: true, Props: props("dir:col|row gap:none|xs|sm|md|lg wrap:boolean align justify padding")},
	{Name: "Grid", AllowsChild: true, Props: props("cols:number minWidth:number gap:none|xs|sm|md|lg")},
	{Name: "Overlay", AllowsChild: true, Props: props("background scrim:dark|accent|surface|bottom|top|none")},
	{Name: "ScrollRow", AllowsChild: true, Props: props("width:number gap:none|xs|sm|md|lg hint arrows:boolean")},
	{Name: "Tabs", AllowsChild: true, Props: props("path:path labels:array tabs:array")},
	{Name: "Collapsible", AllowsChild: true, Props: props("title:string open:boolean path:path")},
	{Name: "Modal", AllowsChild: true, Props: props("title:string open:boolean path:path trigger:string")},
	{Name: "Divider", Props: props("text:string")},
	{Name: "Text", Props: props("*text:string role:display|title|heading|body|caption|mono tabular:boolean markdown:boolean")},
	{Name: "Metric", Props: props("label:string *value unit:string delta icon:string sparkline:array")},
	{Name: "Badge", Props: props("*text:string icon:string style:soft|solid|outline")},
	{Name: "Callout", Props: props("title:string text:string icon:string")},
	{Name: "Timeline", Props: props("*items:array")},
	{Name: "Image", Props: props("*url:url ratio:16:9|4:3|1:1|21:9 fit radius caption:string alt:string")},
	{Name: "Graphic", Props: props("*viewBox *elements:array")},
	{Name: "Progress", Props: props("*value:number min:number max:number label:string percent:boolean")},
	{Name: "Meter", Props: props("*value:number min:number max:number label:string thresholds:array")},
	{Name: "Chart", Props: props("*kind:bar|line|area|pie|donut|sparkline series:array data labels:array stacked:boolean referenceLine")},
	{Name: "Table", Props: props("*columns:array *rows:array sortable:boolean searchable:boolean")},
	{Name: "Code", Props: props("*code:string language:string")},
	{Name: "Diff", Props: props("before:string after:string mode:unified|split diff:string")},
	{Name: "Media", Props: props("*url:url kind:audio|video poster:url caption:string")},
	{Name: "Button", Props: props("*text:string icon:string variant:primary|secondary|ghost|danger disabled:boolean loading:boolean")},
	{Name: "TextField", Props: props("*path:path label:string placeholder:string multiline:boolean kind:text|number|password|multiline disabled:boolean")},
	{Name: "Choice", Props: props("*path:path label:string *options:array multiple:boolean style:chips|segmented|radio|dropdown disabled:boolean")},
	{Name: "Switch", Props: props("*path:path label:string disabled:boolean")},
	{Name: "CheckBox", Props: props("*path:path label:string disabled:boolean")},
	{Name: "Slider", Props: props("*path:path label:string min:number max:number step:number disabled:boolean")},
	{Name: "Stepper", Props: props("*path:path label:string min:number max:number step:number disabled:boolean")},
	{Name: "DateTime", Props: props("*path:path label:string kind:date|time|datetime disabled:boolean")},
	{Name: "Hero", MinVersion: 2, AllowsChild: true, Props: props("eyebrow:string *title:string subtitle:string value badge icon:string")},
	{Name: "KeyValue", MinVersion: 2, Props: props("*items:array divider:boolean density:compact|loose")},
	{Name: "Comparison", MinVersion: 2, Props: props("*columns:array *rows:array")},
	{Name: "Gauge", MinVersion: 2, Props: props("*value:number min:number max:number label:string unit:string thresholds:array")},
	{Name: "MediaList", MinVersion: 2, AllowsChild: true, Props: props("items:array image icon:string title:string subtitle:string price meta badge actionLabel:string")},
}

// RequiresV2 reports whether the card uses components introduced in genui/2.
func (c *CardDoc) RequiresV2() bool {
	if c == nil {
		return false
	}
	var walk func(Node) bool
	walk = func(n Node) bool {
		if rule, ok := catalog[n.Type]; ok && rule.MinVersion >= 2 {
			return true
		}
		for _, ch := range n.Children {
			if walk(ch) {
				return true
			}
		}
		return false
	}
	return walk(c.Root)
}

type componentRules struct {
	ComponentSpec
	fields map[string]PropSpec
}

var catalog = func() map[string]componentRules {
	out := map[string]componentRules{}
	for _, c := range components {
		fields := indexProps(c.Props)
		maps.Copy(fields, commonFields)
		out[c.Name] = componentRules{c, fields}
	}
	return out
}()
