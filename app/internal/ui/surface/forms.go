package surface

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/pkg/a2ui"
)

func (r renderer) form(c *ui.Context, n *node) {
	path, label := n.s("path"), n.s("label")
	off := yes(n.p["disabled"])
	change := func(v any) { r.change(c, n, path, v) }
	if n.Type == "RangeSlider" {
		r.rangeSlider(c, n, off)
		return
	}
	if label != "" {
		ui.Text(c, label)
	}
	v := n.value()
	switch n.Type {
	case "Combobox":
		if yes(n.p["multiple"]) {
			selected := list(v)
			for i, opt := range list(n.p["options"]) {
				value := optionValue(opt)
				at := slices.IndexFunc(selected, func(x any) bool { return sameSelection(x, value) })
				on := at >= 0
				if ui.Checkbox(c.Key(i), &on, optionLabel(opt)).Disabled(off).Changed() {
					values := slices.Clone(selected)
					if on {
						values = append(values, value)
					} else if at >= 0 {
						values = slices.Delete(values, at, at+1)
					}
					change(values)
				}
			}
			return
		}
		opts := list(n.p["options"])
		labels := make([]string, len(opts))
		custom := yes(n.p["allowCustom"])
		value := ""
		if custom {
			value = str(v)
		}
		for i, opt := range opts {
			labels[i] = optionLabel(opt)
			if sameSelection(optionValue(opt), v) {
				value = labels[i]
			}
		}
		field := ui.Combobox
		if custom {
			field = ui.Autocomplete
		}
		if field(c, &value, labels).FillWidth().Label(label).Placeholder(n.s("placeholder")).Disabled(off).Changed() {
			if i := slices.Index(labels, value); i >= 0 {
				change(optionValue(opts[i]))
			} else if custom {
				change(value)
			}
		}
	case "TokenField":
		tokens := stringItems(v)
		if ui.TokenField(c, &tokens, stringItems(n.p["suggestions"])).FillWidth().Label(label).Placeholder(n.s("placeholder")).Disabled(off).Changed() {
			out := make([]any, len(tokens))
			for i, tok := range tokens {
				out[i] = tok
			}
			change(out)
		}
	case "Calendar":
		day, err := time.Parse(time.DateOnly, str(v))
		if err != nil {
			day = c.Now()
		}
		bound := func(d time.Time) time.Time {
			if lo, err := time.Parse(time.DateOnly, n.s("minDate")); err == nil && d.Before(lo) {
				return lo
			}
			if hi, err := time.Parse(time.DateOnly, n.s("maxDate")); err == nil && d.After(hi) {
				return hi
			}
			return d
		}
		day = bound(day)
		if ui.Calendar(c, &day).AlignSelf(ui.Start).Label(label).Disabled(off).Changed() {
			change(bound(day).Format(time.DateOnly))
		}
	case "NumberInput":
		ui.Row(c).FillWidth().Gap(r.t.Space(2)).AlignItems(ui.Center).Children(func() {
			precision := min(12, max(0, int(num(n.p["precision"], 0))))
			step := num(n.p["step"], math.Pow10(-precision))
			if step <= 0 {
				step = math.Pow10(-precision)
			}
			text, exact := v.(string)
			if exact || yes(n.p["decimal"]) {
				if !exact {
					text = decimal(v)
				}
				lo, hi := decimal(n.p["min"]), decimal(n.p["max"])
				// DecimalInput requires both bounds to fit the scale of its step.
				for _, s := range []string{lo, hi, decimal(step)} {
					_, fraction, _ := strings.Cut(s, ".")
					precision = max(precision, len(fraction))
				}
				if n.p["precision"] == nil {
					_, fraction, _ := strings.Cut(text, ".")
					precision = max(precision, min(12, len(fraction)))
				}
				unit := strconv.FormatFloat(step, 'f', precision, 64)
				if ui.DecimalInput(c, &text, lo, hi, unit).Label(label).Disabled(off).Changed() {
					change(text)
				}
			} else {
				lo, hi := num(n.p["min"], -math.MaxFloat64), num(n.p["max"], math.MaxFloat64)
				x := num(v, 0)
				if ui.NumberInput(c, &x, lo, hi, step).Label(label).Disabled(off).Changed() {
					change(x)
				}
			}
			if unit := n.s("unit"); unit != "" {
				ui.Text(c, unit).TextColor(r.t.TextMuted).Shrink(1)
			}
		})
	case "Rating":
		top := max(1, min(10, int(num(n.p["max"], 5))))
		if path == "" {
			v = n.p["value"]
		}
		stars := max(0, min(top, int(num(v, 0))))
		if ui.Rating(c, &stars, top).Label(label).Disabled(off || path == "" || yes(n.p["readOnly"])).Changed() {
			change(float64(stars))
		}
	case "ColorPicker":
		color := r.accent
		if hex := str(v); (len(hex) == 7 || len(hex) == 9) && hex[0] == '#' {
			// ui.Hex panics on malformed input.
			if _, err := strconv.ParseUint(hex[1:], 16, 32); err == nil {
				color = ui.Hex(hex)
			}
		}
		formatHex := func(col ui.Color) string {
			h := fmt.Sprintf("#%02X%02X%02X", col.R, col.G, col.B)
			if col.A != 255 {
				h += fmt.Sprintf("%02X", col.A)
			}
			return h
		}
		if yes(n.p["inline"]) {
			if ui.ColorPicker(c, &color).AlignSelf(ui.Start).Label(label).Disabled(off).Changed() {
				change(formatHex(color))
			}
		} else {
			ui.Row(c).AlignItems(ui.Center).Gap(r.t.Space(2)).Children(func() {
				if ui.ColorWell(c, &color).Label(label).Disabled(off).Changed() {
					change(formatHex(color))
				}
				ui.Text(c, formatHex(color)).Font("monospace").FontSize(r.t.Rem(.85)).TextColor(r.t.TextMuted)
			})
		}
	case "ToggleGroup":
		multiple := yes(n.p["multiple"])
		selected := list(v)
		ui.ScrollHorizontal(c).FillWidth().Children(func() {
			ui.ToggleGroup(c, func() {
				for i, opt := range list(n.p["options"]) {
					name, value := optionLabel(opt), optionValue(opt)
					pos := slices.IndexFunc(selected, func(x any) bool { return sameSelection(x, value) })
					on := sameSelection(v, value) || multiple && pos >= 0
					button := ui.Toggle(c.Key(i), &on, "").Label(name).Disabled(off)
					button.Gap(r.t.Space(1)).Children(func() {
						if icon := str(obj(opt)["icon"]); icon != "" {
							drawIcon(c, icon, r.accent)
						}
						ui.Text(c, name).SingleLine()
					})
					if button.Changed() {
						if !multiple {
							if on {
								change(value)
							}
						} else if pos >= 0 {
							change(slices.Delete(slices.Clone(selected), pos, pos+1))
						} else {
							change(append(slices.Clone(selected), value))
						}
					}
				}
			}).Label(label)
		})
	}
}

func decimal(v any) string {
	if v == nil {
		return ""
	}
	return strconv.FormatFloat(num(v, 0), 'f', -1, 64)
}

func stringItems(v any) []string {
	var out []string
	for _, item := range list(v) {
		if s, ok := item.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

func optionValue(v any) any {
	if m := obj(v); m != nil {
		if val := m["value"]; val != nil {
			return val
		}
		return optionLabel(v)
	}
	return v
}

func (r renderer) rangeSlider(c *ui.Context, n *node, off bool) {
	path, label := n.s("path"), n.s("label")
	minVal, maxVal := num(n.p["min"], 0), num(n.p["max"], 100)
	var a, b any
	v := n.value()
	switch {
	case path == "" && n.s("minPath") != "":
		a = a2ui.Resolve(n.scope.data, n.s("minPath"))
		b = a2ui.Resolve(n.scope.data, n.s("maxPath"))
	case len(list(v)) == 2:
		a, b = list(v)[0], list(v)[1]
	default:
		a, b = obj(v)["min"], obj(v)["max"]
	}
	lo, hi := num(a, minVal), num(b, maxVal)
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(r.t.Space(2)).Children(func() {
		ui.Text(c, label).Grow(1).MinWidth(0)
		ui.Text(c, fmt.Sprintf("%.12g – %.12g%s", lo, hi, n.s("unit"))).FontFeatures("tnum").Bold()
	})
	oldLo, oldHi := lo, hi
	if ui.RangeSlider(c, &lo, &hi, minVal, maxVal, num(n.p["step"], 0)).FillWidth().Label(label).Disabled(off || maxVal <= minVal || (path == "" && n.s("minPath") == "")).Changed() {
		switch {
		case path == "" && n.s("minPath") != "":
			if oldLo != lo && oldHi != hi {
				r.set(c, n.s("minPath"), lo)
				r.change(c, n, n.s("maxPath"), hi)
			} else if oldLo != lo {
				r.change(c, n, n.s("minPath"), lo)
			} else {
				r.change(c, n, n.s("maxPath"), hi)
			}
		case list(v) != nil:
			r.change(c, n, path, []any{lo, hi})
		default:
			out := maps.Clone(obj(v))
			if out == nil {
				out = props{}
			}
			out["min"], out["max"] = lo, hi
			r.change(c, n, path, out)
		}
	}
}
