package a2ui

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// GraphicSVG accepts geometry only. No href, URL paint server, CSS, foreign
// content, animation, event handler or arbitrary XML can reach the parser.
func GraphicSVG(viewBox string, shapes []any) ([]byte, float32) {
	fields := strings.Fields(viewBox)
	if len(fields) != 4 {
		return nil, 0
	}
	var dim [4]float64
	for i, x := range fields {
		n, e := strconv.ParseFloat(x, 64)
		if e != nil || math.IsNaN(n) || math.Abs(n) > 1e6 || i >= 2 && n <= 0 {
			return nil, 0
		}
		dim[i] = n
	}
	ratio := dim[2] / dim[3]
	if ratio < 0.001 || ratio > 1000 {
		return nil, 0
	}
	var buf bytes.Buffer
	out := xml.NewEncoder(&buf)
	root := xml.StartElement{Name: xml.Name{Local: "svg"}, Attr: []xml.Attr{{Name: xml.Name{Local: "xmlns"}, Value: "http://www.w3.org/2000/svg"}, {Name: xml.Name{Local: "viewBox"}, Value: viewBox}}}
	if out.EncodeToken(root) != nil {
		return nil, 0
	}
	budget := 512
	var emit func([]any, int) bool
	emit = func(items []any, depth int) bool {
		if depth > 16 {
			return false
		}
		for _, raw := range items {
			budget--
			if budget < 0 {
				return false
			}
			m := obj(raw)
			tag := str(m["tag"])
			switch tag {
			case "g", "path", "line", "circle", "ellipse", "rect", "polyline", "polygon", "text":
			default:
				return false
			}
			start := xml.StartElement{Name: xml.Name{Local: tag}}
			for k, v := range m {
				switch k {
				case "tag", "text", "children":
					continue
				case "x", "y", "width", "height", "x1", "x2", "y1", "y2", "rx", "ry", "cx", "cy", "r", "points", "d", "fill", "stroke", "opacity", "stroke-width", "stroke-opacity", "fill-opacity", "stroke-linecap", "stroke-linejoin", "stroke-dasharray", "transform", "font-size", "font-weight", "text-anchor", "fill-rule":
				default:
					return false
				}
				value := fmt.Sprint(v)
				if strings.ContainsAny(value, "<>\\'\";") || strings.Contains(strings.ToLower(value), "url") || len(value) > 64<<10 {
					return false
				}
				start.Attr = append(start.Attr, xml.Attr{Name: xml.Name{Local: k}, Value: value})
			}
			if out.EncodeToken(start) != nil {
				return false
			}
			if text, ok := m["text"]; ok {
				if tag != "text" || out.EncodeToken(xml.CharData(fmt.Sprint(text))) != nil {
					return false
				}
			}
			if children, ok := m["children"]; ok {
				nested, ok := children.([]any)
				if tag != "g" || !ok || !emit(nested, depth+1) {
					return false
				}
			}
			if out.EncodeToken(start.End()) != nil {
				return false
			}
		}
		return true
	}
	if !emit(shapes, 0) || out.EncodeToken(root.End()) != nil || out.Flush() != nil {
		return nil, 0
	}
	return buf.Bytes(), float32(ratio)
}
