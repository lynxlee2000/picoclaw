package settings

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func (v *View) capabilityFields(c *ui.Context) {
	t, f := c.Theme(), &v.form
	o := &f.overrides
	base := f.autoMetadata
	md := o.Apply(base)
	canEdit := !v.locked()
	heading := func(key string) {
		ui.Divider(c)
		ui.Text(c, v.t(key)).FontWeight(620).FontSize(t.Rem(.98))
	}
	if !base.HasCapabilities() {
		v.hint(c, v.t("UnmatchedHint"))
	}
	heading("ModelIO")
	group := func(label string, choices, selected []string, override *[]string, labels map[string]string) {
		ui.Text(c, v.t(label)).FontSize(t.Rem(.91)).FontWeight(550)
		ui.Row(c.Key(label)).FillWidth().Wrap().Gap(t.Space(1.5)).Children(func() {
			for _, choice := range choices {
				name := v.t(labels[choice])
				checked := slices.Contains(selected, choice)
				b := ui.ButtonBase(c.Key(choice)).Label(v.t(label)+" "+name).AccessSelected(checked).Disabled(!canEdit).Radius(t.Space(2)).Center().Gap(t.Space(1)).MinHeight(t.Space(8.5)).PaddingX(t.Space(2)).Border(1, v.palette.LineStrong)
				if checked {
					b.Background(v.palette.Brand.Alpha(.1)).BorderColor(v.palette.Brand.Alpha(.65)).TextColor(v.palette.Brand)
				} else if b.Hovered() {
					b.Background(v.palette.Surface2)
				}
				b.Children(func() {
					if checked {
						ui.Icon(c, icons.SVG("check")).Size(t.Space(3.5), t.Space(3.5))
					} else {
						ui.Box(c).Size(t.Space(3.5), t.Space(3.5)).Radius(t.Space(1)).Border(1, v.palette.LineStrong)
					}
					ui.Text(c, name).FontSize(t.Rem(.9))
				})
				if b.Clicked() {
					next := []string{}
					for _, item := range choices {
						if slices.Contains(selected, item) {
							next = append(next, item)
						}
					}
					if checked {
						next = slices.DeleteFunc(next, func(s string) bool { return s == choice })
					} else {
						next = append(next, choice)
					}
					if len(next) == 0 {
						*override = nil
						v.problem = ""
						continue
					}
					original := base.Input
					if label == "MetaOutputModes" {
						original = base.Output
					}
					if label == "Thinking" {
						original = base.ThinkingChoices()
					}
					matches := len(next) == len(original)
					for _, item := range next {
						matches = matches && slices.Contains(original, item)
					}
					if matches {
						*override = nil
					} else {
						*override = next
					}
					v.problem = ""
				}
			}
		})
	}
	group("MetaInputModes", []string{"text", "image", "audio", "video", "pdf"}, md.Input, &o.Input, modeLabels)
	group("MetaOutputModes", []string{"text", "image", "audio", "video"}, md.Output, &o.Output, modeLabels)
	if md.Limits.Input > 0 {
		v.hint(c, v.t("MetaInputLimit")+" · "+strconv.Itoa(md.Limits.Input))
	}
	heading("ModelFeatures")
	flag := func(key string, automatic *bool, ptr **bool) {
		label := v.t(key)
		ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Gap(t.Space(1)).Children(func() {
			ui.Text(c, label).Grow(1).MinWidth(0).FontSize(t.Rem(.9))
			opts := []string{v.t("Auto"), v.t("Supported"), v.t("Rejected")}
			if automatic != nil {
				if *automatic {
					opts[0] += " · " + opts[1]
				} else {
					opts[0] += " · " + opts[2]
				}
			}
			index := 0
			if *ptr != nil {
				index = 2
				if **ptr {
					index = 1
				}
			}
			current := opts[index]
			if ui.Select(c, &current, opts).Label(label).Width(t.Rem(9)).Disabled(!canEdit).Changed() {
				if current == opts[0] {
					*ptr = nil
				} else {
					val := current == opts[1]
					*ptr = &val
				}
			}
		})
	}
	flag("MetaReasoning", base.Reasoning, &o.Reasoning)
	if md.Reasoning != nil && *md.Reasoning {
		group("Thinking", protocol.ParameterChoices("thinking_level"), md.ThinkingChoices(), &o.Efforts, effortLabels)
		for _, opt := range md.ReasoningOptions {
			if opt.Type == "budget_tokens" {
				v.hint(c, v.t("MetaReasoningBudget")+" · "+numberText(opt.Min)+" – "+numberText(opt.Max))
			}
		}
	}
	flag("MetaToolCall", base.ToolCall, &o.ToolCall)
	flag("MetaStructuredOutput", base.StructuredOutput, &o.StructuredOutput)
	flag("Temperature", base.Temperature, &o.Temperature)
	flag("MetaAttachment", base.Attachment, &o.Attachment)
}
