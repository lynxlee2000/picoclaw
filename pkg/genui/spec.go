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

const (
	PackCore      = "core"
	PackCharts    = "genui-charts"
	PackWorkspace = "genui-workspace"
	PackForms     = "genui-forms"
)

type ComponentSpec struct {
	Pack        string
	Name        string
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

var chartAxis = indexProps(props("min:number max:number zeroBaseline:boolean scale:linear|log|symlog unit:string ticks:ticks format:number|percent|compact"))
var chartFields = map[string]map[string]PropSpec{
	"yAxis": chartAxis, "yAxisRight": chartAxis, "xAxis": indexProps(props("ticks:ticks label:string")),
	"series":         indexProps(props("name:string type:line|area|bar|scatter|range axis:left|right curve:linear|smooth|step accent:accent data:array values:array low:array high:array")),
	"referenceLines": indexProps(props("*value:number axis:left|right label:string tone:tone")),
	"bands":          indexProps(props("*from:number *to:number axis:x|y yAxis:left|right label:string tone:tone")),
	"annotations":    indexProps(props("*index:index value:number axis:left|right *label:string tone:tone")),
}

var optionFields = map[string]map[string]PropSpec{
	"Combobox":    indexProps(props("*label:string *value")),
	"ToggleGroup": indexProps(props("*label:string *value icon:string")),
}
var columnFields = indexProps(props("type:text|number|percent|badge|progress|sparkline|link align:start|center|end unit:string precision:index tone:tone width:number"))
var workspaceItems = map[string]map[string]PropSpec{
	"Tree":        indexProps(props("*id:string *label:string subtitle:string badge:string icon:string open:boolean children:array")),
	"Accordion":   indexProps(props("id:string *title:string subtitle:string badge:string text:string")),
	"Breadcrumbs": indexProps(props("*label:string value")),
}

var components = []ComponentSpec{
	{Name: "Stack", Pack: PackCore, AllowsChild: true, Props: props("dir:col|row gap:none|xs|sm|md|lg wrap:boolean align justify padding")},
	{Name: "Grid", Pack: PackCore, AllowsChild: true, Props: props("cols:number minWidth:number gap:none|xs|sm|md|lg")},
	{Name: "Overlay", Pack: PackWorkspace, AllowsChild: true, Props: props("background scrim:dark|accent|surface|bottom|top|none")},
	{Name: "ScrollRow", Pack: PackWorkspace, AllowsChild: true, Props: props("width:number gap:none|xs|sm|md|lg hint arrows:boolean")},
	{Name: "Tabs", Pack: PackWorkspace, AllowsChild: true, Props: props("path:path labels:array tabs:array")},
	{Name: "Collapsible", Pack: PackWorkspace, AllowsChild: true, Props: props("title:string open:boolean path:path")},
	{Name: "Modal", Pack: PackWorkspace, AllowsChild: true, Props: props("title:string open:boolean path:path trigger:string")},
	{Name: "Divider", Pack: PackWorkspace, Props: props("text:string")},
	{Name: "Text", Pack: PackCore, Props: props("*text:string role:display|title|heading|body|caption|mono tabular:boolean markdown:boolean")},
	{Name: "Metric", Pack: PackCore, Props: props("label:string *value unit:string delta icon:string sparkline:array")},
	{Name: "Badge", Pack: PackCore, Props: props("*text:string icon:string style:soft|solid|outline")},
	{Name: "Callout", Pack: PackCore, Props: props("title:string text:string icon:string")},
	{Name: "Timeline", Pack: PackWorkspace, Props: props("*items:array")},
	{Name: "Image", Pack: PackWorkspace, Props: props("*url:url ratio:16:9|4:3|1:1|21:9 fit radius caption:string alt:string")},
	{Name: "Graphic", Pack: PackWorkspace, Props: props("*viewBox *elements:array")},
	{Name: "Progress", Pack: PackCharts, Props: props("*value:number min:number max:number label:string percent:boolean")},
	{Name: "Meter", Pack: PackCharts, Props: props("*value:number min:number max:number label:string thresholds:array")},
	{Name: "Chart", Pack: PackCharts, Props: props("*kind:bar|line|area|scatter|range|pie|donut|sparkline series:array data labels:array stacked:boolean referenceLine yAxis:object yAxisRight:object xAxis:object curve:linear|smooth|step stackMode:none|standard|normalized referenceLines:array bands:array annotations:array autoExtrema:boolean path:path")},
	{Name: "Table", Pack: PackCore, Props: props("*columns:array *rows:array sortable:boolean searchable:boolean path:path rowKey:string compact:boolean")},
	{Name: "Code", Pack: PackWorkspace, Props: props("*code:string language:string editable:boolean path:path")},
	{Name: "Diff", Pack: PackWorkspace, Props: props("before:string after:string mode:unified|split diff:string editable:boolean path:path")},
	{Name: "Media", Pack: PackWorkspace, Props: props("*url:url kind:audio|video poster:url caption:string")},
	{Name: "Button", Pack: PackCore, Props: props("*text:string icon:string variant:primary|secondary|ghost|danger disabled:boolean loading:boolean")},
	{Name: "TextField", Pack: PackForms, Props: props("*path:path label:string placeholder:string multiline:boolean kind:text|number|password|multiline disabled:boolean")},
	{Name: "Choice", Pack: PackForms, Props: props("*path:path label:string *options:array multiple:boolean style:chips|segmented|radio|dropdown disabled:boolean")},
	{Name: "Switch", Pack: PackForms, Props: props("*path:path label:string disabled:boolean")},
	{Name: "CheckBox", Pack: PackForms, Props: props("*path:path label:string disabled:boolean")},
	{Name: "Slider", Pack: PackForms, Props: props("*path:path label:string min:number max:number step:number disabled:boolean")},
	{Name: "Stepper", Pack: PackForms, Props: props("*path:path label:string min:number max:number step:number disabled:boolean")},
	{Name: "DateTime", Pack: PackForms, Props: props("*path:path label:string kind:date|time|datetime disabled:boolean")},
	{Name: "Hero", Pack: PackCore, AllowsChild: true, Props: props("eyebrow:string *title:string subtitle:string value badge icon:string")},
	{Name: "KeyValue", Pack: PackCore, Props: props("*items:array divider:boolean density:compact|loose")},
	{Name: "Comparison", Pack: PackWorkspace, Props: props("*columns:array *rows:array")},
	{Name: "Gauge", Pack: PackCharts, Props: props("*value:number min:number max:number label:string unit:string thresholds:array")},
	{Name: "MediaList", Pack: PackWorkspace, AllowsChild: true, Props: props("items:array image icon:string title:string subtitle:string price meta badge actionLabel:string path:path itemKey:string")},
	{Name: "Split", Pack: PackWorkspace, AllowsChild: true, Props: props("dir:row|col ratio:number height:number minA:number minB:number")},
	{Name: "Tree", Pack: PackWorkspace, Props: props("*items:array path:path searchable:boolean")},
	{Name: "Accordion", Pack: PackWorkspace, AllowsChild: true, Props: props("*items:array multiple:boolean path:path")},
	{Name: "Breadcrumbs", Pack: PackWorkspace, Props: props("*items:array path:path")},
	{Name: "Popover", Pack: PackWorkspace, AllowsChild: true, Props: props("*trigger:string icon:string open:boolean path:path")},
	{Name: "RangeSlider", Pack: PackForms, Props: props("path:path minPath:path maxPath:path min:number max:number step:number unit:string label:string disabled:boolean")},
	{Name: "Combobox", Pack: PackForms, Props: props("*path:path *options:array placeholder:string allowCustom:boolean label:string disabled:boolean")},
	{Name: "TokenField", Pack: PackForms, Props: props("*path:path suggestions:array placeholder:string label:string disabled:boolean")},
	{Name: "Calendar", Pack: PackForms, Props: props("*path:path minDate:string maxDate:string label:string disabled:boolean")},
	{Name: "NumberInput", Pack: PackForms, Props: props("*path:path min:number max:number step:number precision:number decimal:boolean unit:string label:string disabled:boolean")},
	{Name: "Rating", Pack: PackForms, Props: props("path:path value:number max:number readOnly:boolean label:string disabled:boolean")},
	{Name: "ColorPicker", Pack: PackForms, Props: props("*path:path inline:boolean label:string disabled:boolean")},
	{Name: "ToggleGroup", Pack: PackForms, Props: props("*path:path *options:array multiple:boolean label:string disabled:boolean")},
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
