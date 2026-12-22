package surface

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

func optionLabel(x any) string {
	for _, k := range []string{"label", "text", "title", "value"} {
		if v := obj(x)[k]; v != nil {
			return str(v)
		}
	}
	return str(x)
}
func (r renderer) input(c *ui.Context, n *node) {
	w, t := n.w, r.t
	path, label := n.s("path"), n.s("label")
	w.path = path
	v := n.value()
	change := func(x any) { r.change(c, n, path, x) }
	off := yes(n.p["disabled"])
	switch n.Type {
	case "Button":
		off = n.Action != nil && n.Action["event"] != nil && (r.o.Pending || r.o.OnAction == nil)
		button := ui.Button
		if n.s("variant") == "primary" {
			button = ui.PrimaryButton
		}
		b := button(c, n.s("text")).Disabled(off)
		if n.p["icon"] != nil {
			b.Row().AlignItems(ui.Center).Gap(5).Children(func() {
				col := r.accent
				if n.s("variant") == "primary" {
					col = t.AccentText
				}
				basicIcon(c, n.p["icon"], col, n.w)
			})
		}
		if n.s("variant") == "borderless" {
			b.Background(t.Surface.Alpha(0)).Border(0, t.Border)
		}
		scale := float32(1)
		if b.Pressed() {
			scale = .97
		}
		scale = b.AnimateTo("press", scale, ui.Snappy)
		b.Scale(scale, scale)
		if b.Clicked() {
			r.act(c, n, n.Action)
		}
	case "Switch", "CheckBox":
		on := yes(v)
		if n.Type == "Switch" {
			ui.Row(c).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				if ui.Switch(c, &on).Label(label).Disabled(off).Changed() {
					change(on)
				}
				ui.Text(c, label).Shrink(1)
			})
		} else if ui.Checkbox(c, &on, label).Disabled(off).Changed() {
			change(on)
		}
	case "Slider", "Stepper":
		lo, hi, step := num(n.p["min"], 0), num(n.p["max"], 100), num(n.p["step"], 0)
		if steps := num(n.p["steps"], 0); steps > 0 {
			step = (hi - lo) / steps
		}
		if hi <= lo {
			off = true
			hi = lo + 1
		}
		x := min(hi, max(lo, num(v, lo)))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			caption := ui.Text(c, label).MinWidth(0)
			if n.Type == "Slider" {
				caption.Grow(1)
			}
			if step <= 0 && n.Type == "Stepper" {
				step = 1
			}
			if n.Type == "Stepper" && ui.Button(c, "−").MinWidth(44).MinHeight(44).Disabled(off || x <= lo).Clicked() {
				change(max(lo, x-step))
			}
			ui.Text(c, strconv.FormatFloat(math.Round(x*1e8)/1e8, 'f', -1, 64)).FontFeatures("tnum").Bold().ContentTransition(ui.ContentTransition{Numeric: true})
			if n.Type == "Stepper" && ui.Button(c, "+").MinWidth(44).MinHeight(44).Disabled(off || x >= hi).Clicked() {
				change(min(hi, x+step))
			}
		})
		if n.Type == "Slider" {
			var e ui.Element
			if step > 0 {
				e = ui.StepSlider(c, &x, lo, hi, step)
			} else {
				e = ui.Slider(c, &x, lo, hi)
			}
			if e.FillWidth().Label(label).Disabled(off).Changed() {
				change(x)
			}
		}
	case "TextField":
		kind := map[string]string{"longText": "multiline", "obscured": "password", "number": "number"}[n.s("variant")]
		if label != "" {
			ui.Text(c, label)
		}
		if str(v) != w.last {
			w.text = str(v)
			w.last = w.text
			w.invalid = false
		}
		var e ui.Element
		if kind == "multiline" {
			e = ui.TextArea(c, &w.text)
		} else {
			e = ui.TextInput(c, &w.text)
			if kind == "password" {
				e.Password()
			} else if kind == "number" {
				e.Keyboard(ui.KeyboardDecimal)
			}
		}
		if e.Label(label).FillWidth().Placeholder(n.s("placeholder")).Disabled(off).Changed() {
			w.dirty = true
			var value any = w.text
			if kind == "number" {
				x, err := strconv.ParseFloat(w.text, 64)
				w.invalid = err != nil || math.IsInf(x, 0) || math.IsNaN(x)
				if w.invalid {
					return
				}
				value = x
			}
			w.last = str(value)
			change(value)
		}
	case "DateTimeInput":
		kind := "date"
		if yes(n.p["enableTime"]) {
			kind = "time"
			if yes(n.p["enableDate"]) {
				kind = "datetime"
			}
		}
		if label != "" {
			ui.Text(c, label)
		}
		layout := map[string]string{"time": "15:04", "datetime": "2006-01-02T15:04"}[kind]
		if layout == "" {
			layout = "2006-01-02"
		}
		if w.last != str(v) || w.date.IsZero() {
			w.last = str(v)
			w.date, _ = time.Parse(layout, w.last)
			if w.date.IsZero() && kind == "datetime" {
				w.date, _ = time.Parse("2006-01-02T15:04:05", w.last)
			}
			if w.date.IsZero() && kind == "time" {
				w.date, _ = time.Parse("15:04:05", w.last)
			}
			if w.date.IsZero() {
				w.date, _ = time.Parse(time.RFC3339, w.last)
			}
			if w.date.IsZero() {
				// An empty binding should not display year 0001 or write a
				// value to the model before the first edit.
				w.date = c.Now()
			}
		}
		ui.Row(c).Wrap().Gap(6).Children(func() {
			if kind != "time" && ui.DateInput(c, &w.date).Disabled(off).Changed() {
				change(w.date.Format(layout))
			}
			if (kind == "time" || kind == "datetime") && ui.TimeInput(c, &w.date).Disabled(off).Changed() {
				change(w.date.Format(layout))
			}
		})
	case "ChoicePicker":
		if label != "" {
			ui.Text(c, label)
		}
		opts := list(n.p["options"])
		if len(opts) == 0 {
			return
		}
		values := make([]any, len(opts))
		labels := make([]string, len(opts))
		idx := -1
		for j, a := range opts {
			labels[j] = optionLabel(a)
			values[j] = a
			if m := obj(a); m != nil {
				values[j] = m["value"]
				if values[j] == nil {
					values[j] = labels[j]
				}
			}
			if len(list(v)) > 0 && str(values[j]) == str(list(v)[0]) {
				idx = j
			}
		}
		multiple := n.s("variant") == "multipleSelection"
		if yes(n.p["filterable"]) {
			ui.TextInput(c, &w.search).Label(label).Disabled(off).FillWidth()
		}
		show := func(x string) bool {
			return w.search == "" || strings.Contains(strings.ToLower(x), strings.ToLower(w.search))
		}
		if n.s("displayStyle") != "chips" {
			if !multiple {
				ui.RadioGroup(c, func() {
					for j, x := range labels {
						if show(x) && ui.Radio(c.Key(j), &idx, j, x).Disabled(off).Changed() {
							change([]any{values[j]})
						}
					}
				})
			} else {
				for j, x := range labels {
					if !show(x) {
						continue
					}
					selected := list(v)
					pos := slices.IndexFunc(selected, func(a any) bool { return str(a) == str(values[j]) })
					checked := pos >= 0
					if ui.Checkbox(c.Key(j), &checked, x).Disabled(off).Changed() {
						if pos >= 0 {
							change(slices.Delete(slices.Clone(selected), pos, pos+1))
						} else {
							change(append(slices.Clone(selected), values[j]))
						}
					}
				}
			}
			return
		}
		ui.Row(c).Wrap().Gap(6).Children(func() {
			for j, x := range labels {
				if !show(x) {
					continue
				}
				selected := list(v)
				pos := slices.IndexFunc(selected, func(a any) bool { return str(a) == str(values[j]) })
				b := ui.Button(c.Key(j), x).Disabled(off).Radius(40)
				if j == idx || pos >= 0 {
					b.Background(t.Surface.Mix(r.accent, .17)).Border(1, r.accent)
				}
				if b.Clicked() {
					if !multiple {
						change([]any{values[j]})
					} else if pos >= 0 {
						change(slices.Delete(slices.Clone(selected), pos, pos+1))
					} else {
						change(append(slices.Clone(selected), values[j]))
					}
				}
			}
		})
	}
}
