package genui

import (
	"math"
	"slices"
	"strconv"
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
	path, label, kind := n.s("path"), n.s("label"), n.s("kind")
	w.path = path
	v := n.value()
	change := func(x any) {
		w.dirty = true
		r.set(c, path, x)
		if n.Action != nil {
			r.act(c, n, n.Action)
		}
	}
	off := yes(n.p["disabled"]) || r.o.Streaming
	switch n.Type {
	case "Button":
		off = off || yes(n.p["loading"]) || n.Action != nil && n.Action.Type == "submit" && (r.o.Pending || r.o.OnAction == nil)
		if yes(n.p["loading"]) {
			ui.Spinner(c)
		}
		button := ui.Button
		if n.s("variant") == "primary" || n.s("variant") == "danger" {
			button = ui.PrimaryButton
		}
		b := button(c, n.label("text")).Disabled(off)
		if iconName := n.s("icon"); iconName != "" {
			b.Row().AlignItems(ui.Center).Gap(5).Children(func() {
				col := r.accent
				if n.s("variant") == "primary" || n.s("variant") == "danger" {
					col = t.AccentText
				}
				drawIcon(c, iconName, col)
			})
		}
		switch n.s("variant") {
		case "danger":
			b.Background(t.Danger)
		case "ghost":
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
		if hi <= lo {
			off = true
			hi = lo + 1
		}
		x := min(hi, max(lo, num(v, lo)))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, label).Grow(1).MinWidth(0)
			if step <= 0 && n.Type == "Stepper" {
				step = 1
			}
			if n.Type == "Stepper" && ui.Button(c, "−").Disabled(off || x <= lo).Clicked() {
				change(max(lo, x-step))
			}
			ui.Text(c, strconv.FormatFloat(math.Round(x*1e8)/1e8, 'f', -1, 64)).FontFeatures("tnum").Bold().ContentTransition(ui.ContentTransition{Numeric: true})
			if n.Type == "Stepper" && ui.Button(c, "+").Disabled(off || x >= hi).Clicked() {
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
		if label != "" {
			ui.Text(c, label)
		}
		if str(v) != w.last {
			w.text = str(v)
			w.last = w.text
			w.invalid = false
		}
		var e ui.Element
		if kind == "multiline" || yes(n.p["multiline"]) {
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
	case "DateTime":
		if label != "" {
			ui.Text(c, label)
		}
		layout := map[string]string{"time": "15:04", "datetime": "2006-01-02T15:04"}[kind]
		if layout == "" {
			layout = "2006-01-02"
		}
		if w.last != str(v) {
			w.last = str(v)
			w.date, _ = time.Parse(layout, w.last)
			if w.date.IsZero() {
				w.date, _ = time.Parse(time.RFC3339, w.last)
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
	case "Choice":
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
			if str(values[j]) == str(v) {
				idx = j
			}
		}
		multiple := yes(n.p["multiple"])
		if !multiple {
			switch n.s("style") {
			case "dropdown":
				var x string
				if idx >= 0 {
					x = labels[idx]
				}
				if ui.Select(c, &x, labels).Disabled(off).Changed() {
					if j := slices.Index(labels, x); j >= 0 {
						change(values[j])
					}
				}
				return
			case "segmented":
				ui.ScrollHorizontal(c).FillWidth().Children(func() {
					if ui.Segmented(c, &idx, labels...).Disabled(off).Changed() && idx >= 0 {
						change(values[idx])
					}
				})
				return
			case "radio":
				ui.RadioGroup(c, func() {
					for j, x := range labels {
						if ui.Radio(c.Key(j), &idx, j, x).Disabled(off).Changed() {
							change(values[j])
						}
					}
				})
				return
			}
		}
		ui.Row(c).Wrap().Gap(6).Children(func() {
			for j, x := range labels {
				selected := list(v)
				pos := slices.IndexFunc(selected, func(a any) bool { return str(a) == str(values[j]) })
				b := ui.Button(c.Key(j), x).Disabled(off || yes(obj(opts[j])["disabled"])).Radius(40)
				if j == idx || pos >= 0 {
					b.Background(t.Surface.Mix(r.accent, .17)).Border(1, r.accent)
				}
				if b.Clicked() {
					if !multiple {
						change(values[j])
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
