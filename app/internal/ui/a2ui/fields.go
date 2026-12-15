package a2ui

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

type textFieldState struct {
	val        string
	lastSynced string
	epoch      uint64
}

type boolFieldState struct {
	val        bool
	lastSynced bool
	epoch      uint64
}

type numFieldState struct {
	val        float64
	lastSynced float64
	epoch      uint64
}

// Validate and display errors in the same scope. A root action submits the
// whole form. An item action includes its parent fields and nested controls.
func submittedField(action, field string) bool {
	return action != "" && (action == "/" || field == "/" || field == action ||
		strings.HasPrefix(action, field+"/") || strings.HasPrefix(field, action+"/"))
}

func (p *passContext) validateSurface(scope string) bool {
	for _, field := range p.fields {
		if !submittedField(scope, field.scope) {
			continue
		}
		key := widgetKey{field.component.ID, field.scope, field.component.Component}
		if ds, ok := p.st.widgets[key].(*dateFieldState); ok && !ds.hasValue && ds.lastSynced != "" {
			return false
		}
		if p.componentValidationError(field.component, field.scope) != "" {
			return false
		}
	}
	return true
}

func (p *passContext) componentValidationError(comp proto.Component, scope string) string {
	if checks := proto.ParseChecks(comp.Props["@checks"]); len(checks) > 0 {
		if errs := p.surf.EvaluateChecks(checks, scope); len(errs) > 0 {
			return errs[0]
		}
	}
	return ""
}

func (p *passContext) renderTextField(c *ui.Context, comp proto.Component, scope string) {
	label := p.surf.ResolveString(comp.Props["label"], scope)
	variant, _ := comp.Props["variant"].(string)
	bindPath, hasBind := p.surf.BindingPath(comp.Props["value"], scope)
	key := widgetKey{comp.ID, scope, comp.Component}

	fs, _ := p.st.widgets[key].(*textFieldState)
	if fs == nil || fs.epoch != p.st.dataEpoch {
		initial := p.surf.ResolveString(comp.Props["value"], scope)
		if p.st.failed[bindPath] {
			if value, ok := p.st.draft.fields[bindPath].value.(string); ok {
				initial = value
			}
		}
		fs = &textFieldState{val: initial, lastSynced: initial, epoch: p.st.dataEpoch}
		p.st.widgets[key] = fs
	}

	errMsg := ""
	if submittedField(p.st.validationScope, scope) {
		errMsg = p.componentValidationError(comp, scope)
	}

	field := ui.Field(c.Key(p.key(comp.ID, scope, "field")), label, func() {
		inputCtx := c.Key(p.key(comp.ID, scope, "input"))
		var el ui.Element
		switch variant {
		case "longText":
			el = ui.TextArea(inputCtx, &fs.val).FillWidth()
		case "obscured":
			el = ui.TextInput(inputCtx, &fs.val).Password().FillWidth()
		case "number":
			el = ui.TextInput(inputCtx, &fs.val).Keyboard(ui.KeyboardDecimal).FillWidth()
		default:
			el = ui.TextInput(inputCtx, &fs.val).FillWidth()
		}
		el.Placeholder(p.surf.ResolveString(comp.Props["placeholder"], scope)).MinWidth(0).MinHeight(c.Theme().Rem(2.55))
		p.applyAccessibility(el, comp, scope)
		if el.Changed() && fs.val != fs.lastSynced {
			fs.lastSynced = fs.val
			if hasBind {
				p.st.edit(bindPath, fs.val)
			}
		}
	}).FillWidth()
	if p.st.failed[bindPath] {
		field.Error(locales.In(c.Locale()).CardFieldError())
	} else if errMsg != "" {
		field.Error(errMsg)
	}
	p.applyWeight(field, comp)
}

func (p *passContext) renderCheckBox(c *ui.Context, comp proto.Component, scope string) {
	label := p.surf.ResolveString(comp.Props["label"], scope)
	bindPath, hasBind := p.surf.BindingPath(comp.Props["value"], scope)
	key := widgetKey{comp.ID, scope, comp.Component}

	bs, _ := p.st.widgets[key].(*boolFieldState)
	if bs == nil {
		initial := p.surf.ResolveBool(comp.Props["value"], scope)
		bs = &boolFieldState{val: initial, lastSynced: initial, epoch: p.st.dataEpoch}
		p.st.widgets[key] = bs
	} else if bs.epoch != p.st.dataEpoch {
		initial := p.surf.ResolveBool(comp.Props["value"], scope)
		bs.val, bs.lastSynced, bs.epoch = initial, initial, p.st.dataEpoch
	}

	cb := ui.Checkbox(c.Key(p.key(comp.ID, scope, "cb")), &bs.val, label)
	p.applyWeight(cb, comp)
	p.applyAccessibility(cb, comp, scope)
	if cb.Changed() && bs.val != bs.lastSynced {
		bs.lastSynced = bs.val
		if hasBind {
			p.st.edit(bindPath, bs.val)
		}
	}

	if submittedField(p.st.validationScope, scope) {
		if errMsg := p.componentValidationError(comp, scope); errMsg != "" {
			t := c.Theme()
			ui.Text(c, errMsg).TextColor(t.Danger).FontSize(t.Rem(0.85))
		}
	}
}

func (p *passContext) renderSlider(c *ui.Context, comp proto.Component, scope string) {
	label := p.surf.ResolveString(comp.Props["label"], scope)
	minV, _ := p.surf.ResolveNumber(comp.Props["min"], scope)
	maxV, okMax := p.surf.ResolveNumber(comp.Props["max"], scope)
	if !okMax || maxV <= minV {
		maxV = minV + 100
	}
	bindPath, hasBind := p.surf.BindingPath(comp.Props["value"], scope)
	key := widgetKey{comp.ID, scope, comp.Component}

	ns, _ := p.st.widgets[key].(*numFieldState)
	if ns == nil {
		initial, ok := p.surf.ResolveNumber(comp.Props["value"], scope)
		if !ok {
			initial = minV
		}
		ns = &numFieldState{val: initial, lastSynced: initial, epoch: p.st.dataEpoch}
		p.st.widgets[key] = ns
	} else if ns.epoch != p.st.dataEpoch {
		initial, ok := p.surf.ResolveNumber(comp.Props["value"], scope)
		if !ok {
			initial = minV
		}
		ns.val, ns.lastSynced, ns.epoch = initial, initial, p.st.dataEpoch
	}

	displayLabel := label
	valText := strconv.FormatFloat(math.Round(ns.val*100)/100, 'f', -1, 64)
	if displayLabel != "" {
		displayLabel = fmt.Sprintf("%s (%s)", displayLabel, valText)
	} else {
		displayLabel = valText
	}

	errMsg := ""
	if submittedField(p.st.validationScope, scope) {
		errMsg = p.componentValidationError(comp, scope)
	}

	field := ui.Field(c.Key(p.key(comp.ID, scope, "slider-field")), displayLabel, func() {
		slider := c.Key(p.key(comp.ID, scope, "slider"))
		var el ui.Element
		if n, ok := p.surf.ResolveNumber(comp.Props["steps"], scope); ok && n >= 1 && n == math.Trunc(n) {
			el = ui.StepSlider(slider, &ns.val, minV, maxV, (maxV-minV)/n)
		} else {
			el = ui.Slider(slider, &ns.val, minV, maxV)
		}
		el.FillWidth()
		p.applyAccessibility(el, comp, scope)
		if el.Changed() && ns.val != ns.lastSynced {
			ns.lastSynced = ns.val
			if hasBind {
				p.st.edit(bindPath, ns.val)
			}
		}
	}).FillWidth()
	if errMsg != "" {
		field.Error(errMsg)
	}
	p.applyWeight(field, comp)
}
