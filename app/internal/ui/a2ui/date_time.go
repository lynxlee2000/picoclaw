package a2ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/locales"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

type dateFieldState struct {
	val        time.Time
	hasValue   bool
	open       bool
	lastSynced string
	epoch      uint64
}

// A picker needs a cursor even for an empty value. Keep that cursor separate
// from the submitted field until the user explicitly chooses a value.
func parseFieldDate(raw string, date bool, now time.Time) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return now.Truncate(time.Minute), false
	}
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05", "2006-01-02T15:04", "2006-01-02"} {
		if parsed, err := time.ParseInLocation(layout, raw, now.Location()); err == nil {
			return parsed, true
		}
	}
	if !date {
		for _, layout := range []string{"15:04:05", "15:04"} {
			if tm, err := time.Parse(layout, raw); err == nil {
				return time.Date(now.Year(), now.Month(), now.Day(), tm.Hour(), tm.Minute(), tm.Second(), 0, now.Location()), true
			}
		}
	}
	return now.Truncate(time.Minute), false
}

func (p *passContext) renderDateTimeInput(c *ui.Context, comp proto.Component, scope string) {
	label := p.surf.ResolveString(comp.Props["label"], scope)
	enableDate, _ := comp.Props["enableDate"].(bool)
	enableTime, _ := comp.Props["enableTime"].(bool)
	raw := p.surf.ResolveString(comp.Props["value"], scope)
	bindPath, hasBind := p.surf.BindingPath(comp.Props["value"], scope)
	if !enableDate && !enableTime {
		// Clearing a time-only picker should keep it a time picker.
		sample := raw
		if sample == "" && hasBind {
			initial, _ := proto.GetPointer(p.st.serverData, bindPath)
			sample, _ = initial.(string)
		}
		enableTime = strings.Contains(sample, ":")
		enableDate = !enableTime || strings.Contains(sample, "T")
	}
	key := widgetKey{comp.ID, scope, comp.Component}
	ds, _ := p.st.widgets[key].(*dateFieldState)
	if ds == nil || ds.epoch != p.st.dataEpoch {
		tm, ok := parseFieldDate(raw, enableDate, c.Now())
		ds = &dateFieldState{val: tm, hasValue: ok, lastSynced: raw, epoch: p.st.dataEpoch}
		p.st.widgets[key] = ds
	}

	commit := func(clearValue bool) {
		var value string
		if !clearValue {
			switch {
			case enableDate && enableTime:
				value = ds.val.Format(time.RFC3339)
			case enableTime:
				value = ds.val.Format("15:04")
			default:
				value = ds.val.Format("2006-01-02")
			}
		}
		ds.open, ds.hasValue = false, !clearValue
		if ds.lastSynced != value {
			ds.lastSynced = value
			if hasBind {
				p.st.edit(bindPath, value)
			}
		}
		c.Invalidate()
	}
	t, l := c.Theme(), locales.In(c.Locale())
	field := ui.Field(c.Key(p.key(comp.ID, scope, "dt-field")), label, func() {
		if !ds.hasValue {
			prompt := l.CardChooseDate()
			if enableTime {
				prompt = l.CardChooseTime()
				if enableDate {
					prompt = l.CardChooseDateTime()
				}
			}
			choose := ui.Button(c.Key(p.key(comp.ID, scope, "choose")), prompt)
			if choose.Clicked() {
				ds.open = !ds.open
			}
			ui.Popover(c, choose, &ds.open, func() {
				ui.Column(c).Gap(t.Space(2)).Children(func() {
					if enableDate {
						ui.Calendar(c, &ds.val).Browse()
					}
					if enableTime {
						ui.TimeInput(c, &ds.val).Label(label)
					}
					if ui.PrimaryButton(c, l.CardApply()).AlignSelf(ui.End).Clicked() {
						commit(false)
					}
				})
			})
			return
		}
		ui.Row(c).FillWidth().Wrap().Gap(t.Space(2)).Children(func() {
			if enableDate && ui.DateInput(c.Key(p.key(comp.ID, scope, "date")), &ds.val).Changed() {
				commit(false)
			}
			if enableTime && ui.TimeInput(c.Key(p.key(comp.ID, scope, "time")), &ds.val).Changed() {
				commit(false)
			}
			if ui.Button(c.Key(p.key(comp.ID, scope, "clear")), l.CardClear()).Clicked() {
				commit(true)
			}
		})
	}).FillWidth()
	if !ds.hasValue && ds.lastSynced != "" {
		field.Error(l.CardInvalidDate())
	} else if submittedField(p.st.validationScope, scope) {
		field.Error(p.componentValidationError(comp, scope))
	}
	p.applyWeight(field, comp)
}
