package a2ui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

type choiceFieldState struct {
	selected   string
	lastSingle string
	multi      map[string]*bool
	lastMulti  []string
	epoch      uint64
}

func (p *passContext) renderChoicePicker(c *ui.Context, comp proto.Component, scope string) {
	label := p.surf.ResolveString(comp.Props["label"], scope)
	variant, _ := comp.Props["variant"].(string)
	displayStyle, _ := comp.Props["displayStyle"].(string)
	filterable, _ := comp.Props["filterable"].(bool)
	options := proto.ParseChoiceOptions(comp.Props["options"])
	if len(options) == 0 {
		return
	}
	bindPath, hasBind := p.surf.BindingPath(comp.Props["value"], scope)
	key := widgetKey{comp.ID, scope, comp.Component}

	labels := make([]string, len(options))
	labelByVal := make(map[string]string, len(options))
	valByLabel := make(map[string]string, len(options))
	for i, opt := range options {
		lbl := p.surf.ResolveString(opt.Label, scope)
		if lbl == "" {
			lbl = opt.Value
		}
		labels[i] = lbl
		labelByVal[opt.Value] = lbl
		valByLabel[lbl] = opt.Value
	}

	cs, _ := p.st.widgets[key].(*choiceFieldState)
	initFromModel := func(target *choiceFieldState) {
		current := p.surf.ResolveStringList(comp.Props["value"], scope)
		target.selected = ""
		if len(current) > 0 {
			if lbl, ok := labelByVal[current[0]]; ok && displayStyle != "chips" {
				target.selected = lbl
			} else {
				target.selected = current[0]
			}
		}
		target.lastSingle = target.selected
		target.multi = make(map[string]*bool, len(options))
		selectedSet := make(map[string]bool, len(current))
		for _, v := range current {
			selectedSet[v] = true
		}
		for _, opt := range options {
			v := selectedSet[opt.Value]
			target.multi[opt.Value] = &v
		}
		target.lastMulti = slices.Clone(current)
		target.epoch = p.st.dataEpoch
	}

	if cs == nil {
		cs = &choiceFieldState{}
		initFromModel(cs)
		p.st.widgets[key] = cs
	} else if cs.epoch != p.st.dataEpoch {
		initFromModel(cs)
	}

	multiple := variant == "multipleSelection"
	syncSingle := func() {
		if cs.selected != cs.lastSingle {
			cs.lastSingle = cs.selected
			if hasBind {
				val := cs.selected
				if mapped, ok := valByLabel[cs.selected]; ok && displayStyle != "chips" {
					val = mapped
				}
				if val == "" {
					p.st.edit(bindPath, []any{})
				} else {
					p.st.edit(bindPath, []any{val})
				}
			}
		}
	}
	syncMulti := func() {
		var next []string
		for _, opt := range options {
			if b := cs.multi[opt.Value]; b != nil && *b {
				next = append(next, opt.Value)
			}
		}
		if !slices.Equal(next, cs.lastMulti) {
			cs.lastMulti = next
			if hasBind {
				arr := make([]any, len(next))
				for i, v := range next {
					arr[i] = v
				}
				p.st.edit(bindPath, arr)
			}
		}
	}

	errMsg := ""
	if submittedField(p.st.validationScope, scope) {
		errMsg = p.componentValidationError(comp, scope)
	}

	t := c.Theme()
	choices := func() {
		if multiple {
			if displayStyle == "chips" {
				ui.Row(c).FillWidth().Wrap().Gap(t.Space(1.5)).Children(func() {
					for i, opt := range options {
						b := cs.multi[opt.Value]
						if b == nil {
							v := false
							b = &v
							cs.multi[opt.Value] = b
						}
						toggle := ui.ToggleBase(c.Key(p.key(comp.ID, scope, "chip:"+opt.Value)), b)
						choiceChip(c, toggle, labels[i], *b)
						if toggle.Changed() {
							syncMulti()
						}
					}
				})
				return
			}
			ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
				for i, opt := range options {
					b := cs.multi[opt.Value]
					if b == nil {
						v := false
						b = &v
						cs.multi[opt.Value] = b
					}
					if ui.Checkbox(c.Key(p.key(comp.ID, scope, "opt:"+opt.Value)), b, labels[i]).Changed() {
						syncMulti()
					}
				}
			})
			return
		}

		// Mutually exclusive selection
		switch {
		case filterable && displayStyle != "chips":
			if ui.Combobox(c.Key(p.key(comp.ID, scope, "combo")), &cs.selected, labels).FillWidth().Changed() {
				syncSingle()
			}
		case displayStyle == "chips":
			ui.RadioGroup(c.Key(p.key(comp.ID, scope, "chips")), func() {
				for i, opt := range options {
					radio := ui.RadioBase(c.Key(p.key(comp.ID, scope, "chip:"+opt.Value)), &cs.selected, opt.Value)
					choiceChip(c, radio, labels[i], cs.selected == opt.Value)
					if radio.Changed() {
						syncSingle()
					}
				}
			}).Label(label).Row().Wrap().Gap(t.Space(1.5)).FillWidth()
		case len(options) <= 5:
			ui.RadioGroup(c.Key(p.key(comp.ID, scope, "radio-group")), func() {
				for i, opt := range options {
					if ui.Radio(c.Key(p.key(comp.ID, scope, "radio:"+opt.Value)), &cs.selected, labels[i], labels[i]).Changed() {
						syncSingle()
					}
				}
			}).Label(label)
		default:
			if ui.Select(c.Key(p.key(comp.ID, scope, "select")), &cs.selected, labels).FillWidth().Changed() {
				syncSingle()
			}
		}
	}
	keyed := c.Key(p.key(comp.ID, scope, "choice-field"))
	var field ui.Element
	if strings.TrimSpace(label) != "" {
		field = ui.Field(keyed, label, choices).Error(errMsg)
	} else {
		// Agents can provide their own caption as a sibling. Field would
		// insert a second, empty line for the optional ChoicePicker label.
		field = ui.Column(keyed).Gap(t.Space(1.5)).Children(func() {
			choices()
			if errMsg != "" {
				ui.Text(c, errMsg).Role(ui.RoleAlert).FontSize(t.Rem(.85)).TextColor(t.Danger)
			}
		}).Error(errMsg)
	}
	p.applyAccessibility(field, comp, scope)
	p.applyWeight(field.FillWidth(), comp)
}

func choiceChip(c *ui.Context, el ui.Element, label string, selected bool) {
	t := c.Theme()
	el.Center().Label(label).MinHeight(t.Rem(2.4)).Padding(t.Space(1.5), t.Space(2.5)).
		Radius(t.Rem(2)).MaxWidthPercent(100).Border(1, t.Border)
	switch {
	case selected:
		el.BorderColor(t.Accent.Alpha(.6)).Background(t.Accent.Alpha(.11)).TextColor(t.Accent).FontWeight(600)
	case el.Hovered():
		el.Background(t.SurfaceHover)
	}
	el.Children(func() { ui.Text(c, label).FontSize(t.Rem(.92)) })
}
