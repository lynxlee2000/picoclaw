package settings

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type webSearchDraft struct {
	provider         string
	multiConcurrency float64
	preferNative     bool
	proxy            string
	settings         map[string]*webSearchProviderDraft
	openProvider     string
}

type webSearchProviderDraft struct {
	enabled    bool
	maxResults float64
	baseURL    string
	model      string
	apiKey     string
	apiKeySet  bool
}

type execDraft struct {
	defaultDeny     bool
	riskClassifier  bool
	riskThreshold   string
	unknownPolicy   int
	timeoutSeconds  float64
	approvalTimeout float64
	maxOutputChars  float64
	testCommand     string
	testing         bool
	testErr         string
	testResult      *client.CommandAssessment
}

type toolSecurityDraft struct {
	filterSensitive bool
	filterMinLength float64
	allowRead       string
	allowWrite      string
}

func (v *View) tools(c *ui.Context) {
	t := c.Theme()
	tab := v.toolsTab
	v.segments(c, v.t("ToolsPage"), &tab, false, v.t("BuiltinTools"), v.t("MCP"))
	if tab != v.toolsTab {
		nextTab := tab
		apply := func() {
			v.toolsTab = nextTab
			v.filter = ""
			v.lists[Tools].ScrollTo(0, ui.Start)
		}
		if v.inCollectionList {
			v.deferListAction(c, apply)
		} else {
			apply()
		}
	}
	if v.toolsTab == 1 {
		v.mcp(c)
		return
	}
	v.filterBar(c, v.t("SearchTools"), func() {
		if message.Action(c, "refresh", v.t("Refresh"), v.busy) {
			v.reload()
		}
		if withIcon(c, ui.Button(c, ""), "shield", v.t("ToolSecurity")).Height(t.Space(10.5)).Disabled(v.busy).Clicked() {
			v.toolSecurityForm()
		}
	})
	statuses := []string{v.t("All"), v.t("Enabled"), v.t("Disabled"), v.t("Blocked")}
	setStatus := func(i int) {
		if i == v.toolStatus {
			return
		}
		apply := func() {
			v.toolStatus = i
			v.lists[Tools].ScrollTo(0, ui.Start)
		}
		if v.inCollectionList {
			v.deferListAction(c, apply)
		} else {
			apply()
		}
	}
	if v.compact {
		current := statuses[min(max(v.toolStatus, 0), len(statuses)-1)]
		v.selectValue(c, v.t("ToolStatusFilter"), current, statuses, 0, false, setStatus)
	} else {
		status := v.toolStatus
		v.segments(c, v.t("ToolStatusFilter"), &status, false, statuses...)
		if status != v.toolStatus {
			setStatus(status)
		}
	}
}

func (v *View) builtinToolRows(query string) []collectionRow {
	type group struct {
		category string
		enabled  int
		total    int
		indices  []int
	}
	var groups []group
	byCat := make(map[string]int)
	for i := range v.data.Tools {
		tool := &v.data.Tools[i]
		idx, ok := byCat[tool.Category]
		if !ok {
			idx = len(groups)
			byCat[tool.Category] = idx
			groups = append(groups, group{category: tool.Category})
		}
		g := &groups[idx]
		g.total++
		if tool.Status == "enabled" {
			g.enabled++
		}
		if !v.matchesToolStatus(tool.Status) {
			continue
		}
		if query != "" && !v.matchesBuiltinTool(*tool, query) {
			continue
		}
		g.indices = append(g.indices, i)
	}
	rows := make([]collectionRow, 0, len(groups)+len(v.data.Tools))
	for _, g := range groups {
		if len(g.indices) == 0 {
			continue
		}
		open := !v.closedToolCats[g.category] || query != "" || v.toolStatus != 0
		rows = append(rows, collectionRow{
			key:          "cat:" + g.category,
			category:     g.category,
			enabledCount: g.enabled,
			totalCount:   g.total,
			first:        true,
			expanded:     open,
		})
		if open {
			for _, idx := range g.indices {
				rows = append(rows, collectionRow{
					key:   "tool:" + v.data.Tools[idx].Name,
					index: idx,
				})
			}
		}
		rows[len(rows)-1].last = true
	}
	return rows
}

func (v *View) matchesToolStatus(status string) bool {
	switch v.toolStatus {
	case 1:
		return status == "enabled"
	case 2:
		return status == "disabled"
	case 3:
		return status == "blocked"
	default:
		return true
	}
}

func (v *View) matchesBuiltinTool(tool client.BuiltinTool, query string) bool {
	haystack := strings.ToLower(tool.Name + " " + tool.Description + " " + tool.Category + " " + v.toolCategoryLabel(tool.Category) + " " + v.toolReason(tool.ReasonCode))
	if strings.Contains(haystack, query) {
		return true
	}
	for _, param := range tool.Parameters {
		if strings.Contains(strings.ToLower(param.Name+" "+param.Type+" "+param.Description), query) {
			return true
		}
	}
	return false
}

func (v *View) toolCategoryHeader(c *ui.Context, row collectionRow) {
	t := c.Theme()
	size := t.Space(10.25)
	if v.compact {
		size = t.Space(8.5)
	}
	open := row.expanded
	label := v.toolCategoryLabel(row.category)
	ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingY(t.Space(4)).Children(func() {
		disclosure := ui.CollapsibleBase(c.Key("cat-toggle"), &open)
		lead := disclosure.Trigger.Grow(1).MinWidth(0).Label(label).AlignItems(ui.Center).Gap(t.Space(3)).Radius(t.Radius)
		lead.Children(func() {
			v.tile(c, toolCategoryIcon(row.category), size)
			ui.Row(c).Grow(1).MinWidth(0).AlignItems(ui.Center).Wrap().Gap(t.Space(2)).Children(func() {
				ui.Text(c, label).MaxWidthPercent(100).FontSize(t.Rem(1.04)).FontWeight(620)
				v.badge(c, fmt.Sprintf("%d / %d %s", row.enabledCount, row.totalCount, v.t("Enabled")))
			})
			ink := t.TextMuted
			if lead.Hovered() {
				ink = t.Text
			}
			icons.Draw(c, "chev-down", t.Space(4.5), ink).Rotate(180 * disclosure.Progress())
		})
		if lead.Changed() && strings.TrimSpace(v.filter) == "" && v.toolStatus == 0 {
			if v.closedToolCats == nil {
				v.closedToolCats = make(map[string]bool)
			}
			v.closedToolCats[row.category] = !open
		}
	})
}

func (v *View) builtinToolRow(c *ui.Context, tool client.BuiltinTool) {
	t := c.Theme()
	tag := ""
	switch {
	case tool.Status == "blocked":
		tag = v.t("Blocked")
	case tool.Name == "web_search" && v.data.WebSearch.CurrentService != "":
		tag = v.webSearchProviderLabel(v.data.WebSearch.CurrentService)
	case tool.Name == "self" && tool.WriteEnabled != nil && *tool.WriteEnabled:
		tag = v.t("SelfWriteOn")
	}
	actionLabel, actionText := v.t("Review"), ""
	if isConfigurableBuiltinTool(tool.Name) {
		actionLabel, actionText = v.t("Configure"), v.t("Configure")
	}
	v.line(c, false, false).Gap(t.Space(2)).Children(func() {
		if v.extensionLink(c, func(size float32) { v.tile(c, toolIcon(tool), size) }, tool.Name, tag, tool.Description, actionLabel, actionText) {
			v.openBuiltinTool(tool)
		}
		if tool.ReadOnly {
			v.badge(c, v.t("ToolAutomatic"))
		} else {
			on := tool.Status != "disabled"
			if settingSwitch(c, v.t("Enable")+" "+tool.Name, &on, v.locked()).Changed() {
				v.toggleBuiltinTool(tool.Name, on, nil)
			}
		}
	})
	if reason := v.toolReason(tool.ReasonCode); reason != "" {
		v.toolNotice(c, reason)
		ui.Spacer(c).Grow(0).Height(t.Space(3))
	}
}

func (v *View) toolNotice(c *ui.Context, text string) {
	t := c.Theme()
	ui.Text(c, text).FillWidth().TextColor(t.Warning).FontSize(t.Rem(.86)).
		Background(t.Warning.Alpha(.10)).Radius(t.Radius).Padding(t.Space(2.5), t.Space(3))
}

func isConfigurableBuiltinTool(name string) bool {
	switch name {
	case "web_search", "exec", "self", "image_generate", "find_skills", "install_skill", "tool_search":
		return true
	default:
		return false
	}
}

func (v *View) openBuiltinTool(tool client.BuiltinTool) {
	v.problem = ""
	switch tool.Name {
	case "web_search":
		v.webSearchForm()
	case "exec":
		v.execForm()
	default:
		v.form = formState{open: true, id: tool.Name, title: tool.Name, kind: "toolInfo"}
	}
}

func (v *View) toggleBuiltinTool(name string, enabled bool, write *bool) {
	body := map[string]any{"enabled": enabled}
	if write != nil {
		body["write"] = *write
	}
	depNotice := ""
	if enabled {
		switch name {
		case "spawn", "spawn_status":
			if t := v.builtinTool("subagent"); t != nil && t.Status == "disabled" {
				depNotice = v.t("AutoEnabledSubagent")
			}
		case "find_skills", "install_skill":
			if t := v.builtinTool(name); t != nil && t.ReasonCode == "requires_skills" {
				depNotice = v.t("AutoEnabledSkills")
			}
		case "tool_search":
			if !v.data.MCP.Enabled {
				depNotice = v.t("AutoEnabledMCP")
			}
		}
	}
	v.save("PUT", "tools/"+url.PathEscape(name)+"/state", body, func() {
		if depNotice != "" {
			v.notice = depNotice
		}
	})
}

func (v *View) builtinTool(name string) *client.BuiltinTool {
	for i := range v.data.Tools {
		if v.data.Tools[i].Name == name {
			return &v.data.Tools[i]
		}
	}
	return nil
}

func (v *View) webSearchForm() {
	ws := v.data.WebSearch
	provider := ws.Provider
	if provider == "" {
		provider = "auto"
	}
	multi := ws.MultiConcurrency
	if multi <= 0 {
		multi = 2
	}
	settings := make(map[string]*webSearchProviderDraft, len(protocol.WebSearchProviderNames()))
	for _, name := range protocol.WebSearchProviderNames() {
		src := ws.Settings[name]
		maxRes := src.MaxResults
		if maxRes <= 0 {
			maxRes = 5
		}
		settings[name] = &webSearchProviderDraft{
			enabled:    src.Enabled,
			maxResults: float64(maxRes),
			baseURL:    src.BaseURL,
			model:      src.Model,
			apiKeySet:  src.APIKeySet,
		}
	}
	v.form = formState{
		open:  true,
		id:    "web_search",
		title: v.t("WebSearch"),
		kind:  "webSearch",
		webSearch: &webSearchDraft{
			provider:         provider,
			multiConcurrency: float64(multi),
			preferNative:     ws.PreferNative,
			proxy:            ws.Proxy,
			settings:         settings,
		},
	}
}

func (v *View) execForm() {
	ex := v.data.Exec
	timeout := ex.TimeoutSeconds
	if timeout <= 0 {
		timeout = protocol.DefaultExecTimeoutSeconds
	}
	approvalTimeout := ex.ApprovalTimeoutSeconds
	if approvalTimeout <= 0 {
		approvalTimeout = protocol.DefaultExecApprovalTimeoutSeconds
	}
	maxOutput := ex.MaxOutputChars
	if maxOutput <= 0 {
		maxOutput = protocol.DefaultExecMaxOutputChars
	}
	threshold := strings.ToLower(strings.TrimSpace(ex.RiskThreshold))
	if threshold == "" {
		threshold = "medium"
	}
	policyIdx := 0
	switch strings.ToLower(strings.TrimSpace(ex.UnknownCommandPolicy)) {
	case protocol.ExecUnknownCommandAllow:
		policyIdx = 1
	case protocol.ExecUnknownCommandBlock:
		policyIdx = 2
	}
	v.form = formState{
		open:  true,
		id:    "exec",
		title: v.t("ExecGuard"),
		kind:  "execConfig",
		exec: &execDraft{
			defaultDeny:     ex.EffectiveDefaultDeny(),
			riskClassifier:  ex.EffectiveRiskClassifier(),
			riskThreshold:   threshold,
			unknownPolicy:   policyIdx,
			timeoutSeconds:  float64(timeout),
			approvalTimeout: float64(approvalTimeout),
			maxOutputChars:  float64(maxOutput),
		},
	}
}

func (v *View) toolSecurityForm() {
	sec := v.data.ToolSecurity
	minLen := sec.FilterMinLength
	if minLen <= 0 {
		minLen = 8
	}
	v.form = formState{
		open:  true,
		id:    "security",
		title: v.t("ToolSecurity"),
		kind:  "toolSecurity",
		security: &toolSecurityDraft{
			filterSensitive: sec.FilterSensitiveData,
			filterMinLength: float64(minLen),
			allowRead:       strings.Join(sec.AllowReadPaths, "\n"),
			allowWrite:      strings.Join(sec.AllowWritePaths, "\n"),
		},
	}
}

func (v *View) toolModalFields(c *ui.Context) {
	f := &v.form
	switch f.kind {
	case "toolInfo":
		tool := v.builtinTool(f.id)
		if tool == nil {
			v.hint(c, v.t("NoTools"))
			return
		}
		v.builtinToolDetailFields(c, *tool)
	case "webSearch":
		v.webSearchFields(c)
	case "execConfig":
		v.execFields(c)
	case "toolSecurity":
		v.toolSecurityFields(c)
	}
}

func (v *View) modalToggle(c *ui.Context, label, hint string, val, disabled bool, fn func(bool)) {
	t, p := c.Theme(), v.palette
	ui.Row(c.Key("mt-"+label)).FillWidth().AlignItems(ui.Center).Gap(t.Space(4)).PaddingY(t.Space(1.5)).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(t.Space(.75)).Children(func() {
			ui.Text(c, label).FontSize(t.Rem(.94)).LineHeight(1.45).FontWeight(550).TextColor(p.Text).FillWidth()
			v.hint(c, hint)
		})
		if settingSwitch(c.Key(label), label, &val, disabled).Changed() {
			fn(val)
		}
	})
}

func (v *View) builtinToolDetailFields(c *ui.Context, tool client.BuiltinTool) {
	t := c.Theme()
	ui.Row(c).FillWidth().AlignItems(ui.Center).Wrap().Gap(t.Space(2)).Children(func() {
		v.badge(c, v.toolCategoryLabel(tool.Category))
		switch tool.Status {
		case "enabled":
			v.badge(c, v.t("Enabled"))
		case "blocked":
			v.badge(c, v.t("Blocked"))
		default:
			v.badge(c, v.t("Disabled"))
		}
		if tool.ReadOnly {
			v.badge(c, v.t("ToolAutomatic"))
		}
	})
	v.hint(c, tool.Description)
	if reason := v.toolReason(tool.ReasonCode); reason != "" {
		v.toolNotice(c, reason)
		switch tool.ReasonCode {
		case "requires_subagent":
			if withIcon(c, ui.PrimaryButton(c, ""), "bolt", v.t("Enable")+" subagent").Disabled(v.locked()).AlignSelf(ui.Start).Clicked() {
				v.toggleBuiltinTool("subagent", true, nil)
			}
		case "requires_skills":
			if withIcon(c, ui.PrimaryButton(c, ""), "sparkle", v.t("Enable")+" skills").Disabled(v.locked()).AlignSelf(ui.Start).Clicked() {
				v.toggleBuiltinTool("skills", true, nil)
			}
		case "requires_spawn":
			if withIcon(c, ui.PrimaryButton(c, ""), "bolt", v.t("Enable")+" spawn").Disabled(v.locked()).AlignSelf(ui.Start).Clicked() {
				v.toggleBuiltinTool("spawn", true, nil)
			}
		}
	}
	if tool.Name == "self" {
		writeOn := tool.WriteEnabled != nil && *tool.WriteEnabled
		v.modalToggle(c, v.t("SelfWriteLabel"), v.t("SelfWriteHint"), writeOn, v.locked(), func(on bool) {
			enabled := tool.Status != "disabled"
			v.toggleBuiltinTool("self", enabled, &on)
		})
	}
	switch tool.Name {
	case "image_generate":
		if withIcon(c, ui.Button(c, ""), "cube", v.t("GoModels")).AlignSelf(ui.Start).Clicked() {
			v.form = formState{}
			v.show(Models)
		}
	case "find_skills", "install_skill":
		if withIcon(c, ui.Button(c, ""), "sparkle", v.t("GoSkills")).AlignSelf(ui.Start).Clicked() {
			v.form = formState{}
			v.show(Skills)
		}
	case "tool_search":
		if withIcon(c, ui.Button(c, ""), "plug", v.t("GoMCP")).AlignSelf(ui.Start).Clicked() {
			v.form = formState{}
			v.toolsTab = 1
			v.filter = ""
		}
	}
	v.toolParameters(c, tool.Parameters)
}

func (v *View) webSearchFields(c *ui.Context) {
	d := v.form.webSearch
	if d == nil {
		return
	}
	t := c.Theme()
	if v.form.tab == 0 {
		if cur := v.data.WebSearch.CurrentService; cur != "" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				ui.Text(c, v.t("CurrentSearchService")).FontSize(t.Rem(.88)).TextColor(t.TextMuted)
				v.badge(c, v.webSearchProviderLabel(cur))
			})
		}
		opts := v.webSearchOptions()
		labels := make([]string, len(opts))
		ids := make([]string, len(opts))
		currentLabel := opts[0].Label
		for i, opt := range opts {
			lbl := opt.Label
			if opt.ID != "auto" && opt.ID != "multi" && opt.Configured {
				lbl += " · " + v.t("Configured")
			}
			labels[i] = lbl
			ids[i] = opt.ID
			if opt.ID == d.provider {
				currentLabel = lbl
			}
		}
		ui.Text(c, v.t("DefaultSearchEngine")).FontSize(t.Rem(.9)).FontWeight(550)
		v.selectValue(c, v.t("DefaultSearchEngine"), currentLabel, labels, 0, v.locked(), func(i int) {
			d.provider = ids[i]
		})
		v.modalToggle(c, v.t("PreferNativeSearch"), v.t("PreferNativeSearchHint"), d.preferNative, v.locked(), func(on bool) {
			d.preferNative = on
		})
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			ui.Text(c, v.t("MultiConcurrency")).FontSize(t.Rem(.9)).FontWeight(550)
			ui.NumberInput(c.Key("multi-concurrency"), &d.multiConcurrency, 1, 16, 1).
				Label(v.t("MultiConcurrency")).Disabled(v.locked()).FillWidth().Height(t.Space(10))
		})
		v.field(c, "ProxyURL", &d.proxy, "http://127.0.0.1:7890", false)
		return
	}

	acc := ui.AccordionBase(c)
	acc.Root.FillWidth().Gap(t.Space(2)).Children(func() {
		for _, name := range protocol.WebSearchProviderNames() {
			ps := d.settings[name]
			if ps == nil {
				continue
			}
			meta := v.webSearchOptionMeta(name)
			ui.Column(c.Key(name)).FillWidth().Border(1, v.palette.Line).Radius(t.Radius).Children(func() {
				open := d.openProvider == name
				item := acc.Item(&open)
				item.Trigger.Label(meta.Label).FillWidth().Padding(t.Space(3)).AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
					ui.Text(c, meta.Label).FontWeight(580).Grow(1).MinWidth(0)
					if ps.enabled {
						v.badge(c, v.t("Enabled"))
					}
					if ps.apiKeySet {
						v.badge(c, v.t("Configured"))
					} else if meta.RequiresAuth {
						v.badge(c, v.t("NeedsKey"))
					}
					icons.Draw(c, "chev-down", t.Space(4), t.TextMuted).Rotate(180 * item.Progress())
				})
				if item.Trigger.Changed() {
					if open {
						d.openProvider = name
					} else {
						d.openProvider = ""
					}
				}
				item.Panel(func() {
					ui.Column(c).FillWidth().Padding(t.Space(3)).Gap(t.Space(2.5)).
						BorderWidth(1, 0, 0, 0).BorderColor(v.palette.Line).Children(func() {
						v.modalToggle(c, v.t("Enable"), "", ps.enabled, v.locked(), func(on bool) {
							ps.enabled = on
						})
						ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
							ui.Text(c, v.t("MaxResults")).FontSize(t.Rem(.88)).FontWeight(550)
							ui.NumberInput(c.Key("max-"+name), &ps.maxResults, 1, 50, 1).
								Label(v.t("MaxResults")).Disabled(v.locked()).FillWidth().Height(t.Space(10))
						})
						if providerHasBaseURL(name) {
							ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
								ui.Text(c, v.t("BaseURL")).FontSize(t.Rem(.88)).FontWeight(550)
								v.revealEditor(ui.TextInput(c.Key("url-"+name), &ps.baseURL).Label(v.t("BaseURL")).Placeholder("https://…").Disabled(v.locked()).FillWidth().Height(t.Space(10)).Radius(t.Space(2.5)))
							})
						}
						if name == "gemini" {
							ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
								ui.Text(c, v.t("SearchModel")).FontSize(t.Rem(.88)).FontWeight(550)
								v.revealEditor(ui.TextInput(c.Key("model-"+name), &ps.model).Label(v.t("SearchModel")).Placeholder("gemini-2.5-flash").Disabled(v.locked()).FillWidth().Height(t.Space(10)).Radius(t.Space(2.5)))
							})
						}
						if providerHasAPIKey(name) {
							placeholder := v.t("Key")
							if ps.apiKeySet {
								placeholder = v.t("KeySavedKeep")
							}
							ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
								ui.Text(c, v.t("Key")).FontSize(t.Rem(.88)).FontWeight(550)
								v.revealEditor(ui.TextInput(c.Key("key-"+name), &ps.apiKey).Label(v.t("Key")).Placeholder(placeholder).Password().Disabled(v.locked()).FillWidth().Height(t.Space(10)).Radius(t.Space(2.5)))
							})
						}
					})
				})
			})
		}
	})
}

func (v *View) execFields(c *ui.Context) {
	d := v.form.exec
	if d == nil {
		return
	}
	t := c.Theme()
	if v.form.tab == 0 {
		v.modalToggle(c, v.t("ExecDefaultDeny"), v.t("ExecDefaultDenyHint"), d.defaultDeny, v.locked(), func(on bool) {
			d.defaultDeny = on
		})
		v.modalToggle(c, v.t("ExecRiskClassifier"), v.t("ExecRiskClassifierHint"), d.riskClassifier, v.locked(), func(on bool) {
			d.riskClassifier = on
		})
		levels := []string{"low", "medium", "high", "critical"}
		levelLabels := []string{v.t("EffortLow"), v.t("EffortMedium"), v.t("EffortHigh"), v.t("RiskCritical")}
		idx := max(0, slices.Index(levels, d.riskThreshold))
		ui.Text(c, v.t("ExecRiskThreshold")).FontSize(t.Rem(.9)).FontWeight(550)
		v.selectValue(c, v.t("ExecRiskThreshold"), levelLabels[idx], levelLabels, 0, v.locked() || !d.riskClassifier, func(i int) {
			d.riskThreshold = levels[i]
		})
		ui.Text(c, v.t("ExecUnknownPolicy")).FontSize(t.Rem(.9)).FontWeight(550)
		v.segments(c, v.t("ExecUnknownPolicy"), &d.unknownPolicy, v.locked() || !d.riskClassifier, v.t("PolicyAsk"), v.t("PolicyAllow"), v.t("PolicyBlock"))
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			ui.Text(c, v.t("ExecTimeout")).FontSize(t.Rem(.9)).FontWeight(550)
			ui.NumberInput(c.Key("exec-timeout"), &d.timeoutSeconds, 1, 600, 10).
				Label(v.t("ExecTimeout")).Disabled(v.locked()).FillWidth().Height(t.Space(10))
		})
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			ui.Text(c, v.t("ExecApprovalTimeout")).FontSize(t.Rem(.9)).FontWeight(550)
			ui.NumberInput(c.Key("exec-approval-timeout"), &d.approvalTimeout, 10, 3600, 30).
				Label(v.t("ExecApprovalTimeout")).Disabled(v.locked()).FillWidth().Height(t.Space(10))
		})
		ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
			ui.Text(c, v.t("ExecMaxOutput")).FontSize(t.Rem(.9)).FontWeight(550)
			ui.NumberInput(c.Key("exec-max-output"), &d.maxOutputChars, 1000, 500000, 5000).
				Label(v.t("ExecMaxOutput")).Disabled(v.locked()).FillWidth().Height(t.Space(10))
		})
		return
	}

	v.hint(c, v.t("ExecTestHint"))
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
		input := ui.TextInput(c.Key("exec-test-cmd"), &d.testCommand).Label(v.t("ExecTestCommand")).
			Placeholder("rm -rf /tmp/demo").Disabled(v.busy || !v.data.Admin).
			Grow(1).MinWidth(0).Height(t.Space(10)).Radius(t.Space(2.5))
		v.revealEditor(input)
		trigger := withIcon(c, ui.PrimaryButton(c, ""), "play", v.t("ExecTestRun")).
			Height(t.Space(10)).Disabled(v.busy || d.testing || !v.data.Admin || strings.TrimSpace(d.testCommand) == "").Clicked() ||
			(input.Submitted() && !v.busy && !d.testing && v.data.Admin && strings.TrimSpace(d.testCommand) != "")
		if trigger && !v.busy && !d.testing && v.store != nil && v.gateway.Connection.Available() {
			cmd := strings.TrimSpace(d.testCommand)
			d.testErr = ""
			d.testing = true
			if !v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
				res, err := g.TestCommandPattern(ctx, cmd)
				if err != nil {
					if api, ok := errors.AsType[*client.APIError](err); ok && (api.Status == 401 || api.Status == 403) {
						return nil, err
					}
					return func() {
						if v.form.exec != d {
							return
						}
						d.testing = false
						d.testResult = nil
						d.testErr = v.statusError(err)
					}, nil
				}
				return func() {
					if v.form.exec != d {
						return
					}
					d.testing = false
					d.testErr = ""
					d.testResult = &res
				}, nil
			}) {
				d.testing = false
			}
		}
	})
	if d.testErr != "" {
		v.warning(c, d.testErr)
	}
	if d.testResult != nil {
		res := d.testResult
		ui.Column(c).FillWidth().Border(1, v.palette.Line).Radius(t.Radius).Padding(t.Space(3.5)).Gap(t.Space(2)).Children(func() {
			switch {
			case !res.Active:
				v.badge(c, v.t("ExecTestInactive"))
				v.hint(c, v.t("ExecTestInactiveHint"))
			case res.Assessment.Reject || res.Assessment.Denied:
				ui.Text(c, v.t("ExecTestBlocked")).FontWeight(620).TextColor(t.Danger)
			case res.Assessment.Unknown:
				ui.Text(c, v.t("ExecTestUnknown")).FontWeight(620).TextColor(t.Warning)
			default:
				ui.Text(c, v.t("ExecTestAllowed")).FontWeight(620).TextColor(t.Success)
			}
			if reason := strings.TrimSpace(res.Assessment.Reason); reason != "" {
				v.hint(c, reason)
			}
		})
	}
}

func (v *View) toolSecurityFields(c *ui.Context) {
	d := v.form.security
	if d == nil {
		return
	}
	t := c.Theme()
	v.modalToggle(c, v.t("FilterSensitive"), v.t("FilterSensitiveHint"), d.filterSensitive, v.locked(), func(on bool) {
		d.filterSensitive = on
	})
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Text(c, v.t("FilterMinLength")).FontSize(t.Rem(.9)).FontWeight(550)
		ui.NumberInput(c.Key("filter-min-len"), &d.filterMinLength, 1, 128, 1).
			Label(v.t("FilterMinLength")).Disabled(v.locked() || !d.filterSensitive).FillWidth().Height(t.Space(10))
	})
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Text(c, v.t("AllowReadPaths")).FontSize(t.Rem(.9)).FontWeight(550)
		v.hint(c, v.t("PathsPerLineHint"))
		v.revealEditor(ui.TextArea(c.Key("allow-read-paths"), &d.allowRead).Label(v.t("AllowReadPaths")).Placeholder("/path/to/docs").Disabled(v.locked()).FillWidth().Height(t.Space(22)))
	})
	ui.Column(c).FillWidth().Gap(t.Space(1)).Children(func() {
		ui.Text(c, v.t("AllowWritePaths")).FontSize(t.Rem(.9)).FontWeight(550)
		v.revealEditor(ui.TextArea(c.Key("allow-write-paths"), &d.allowWrite).Label(v.t("AllowWritePaths")).Placeholder("/path/to/output").Disabled(v.locked()).FillWidth().Height(t.Space(22)))
	})
}

func (v *View) submitToolForm() {
	f := &v.form
	switch f.kind {
	case "webSearch":
		d := f.webSearch
		if d == nil {
			return
		}
		settings := make(map[string]protocol.WebSearchProviderSettings, len(d.settings))
		for name, ps := range d.settings {
			settings[name] = protocol.WebSearchProviderSettings{
				Enabled:    ps.enabled,
				MaxResults: int(ps.maxResults),
				BaseURL:    strings.TrimSpace(ps.baseURL),
				Model:      strings.TrimSpace(ps.model),
				APIKey:     strings.TrimSpace(ps.apiKey),
			}
		}
		body := map[string]any{
			"provider":          d.provider,
			"multi_concurrency": int(d.multiConcurrency),
			"prefer_native":     d.preferNative,
			"proxy":             strings.TrimSpace(d.proxy),
			"settings":          settings,
		}
		v.save("PUT", "tools/web-search", body, nil)
	case "execConfig":
		d := f.exec
		if d == nil {
			return
		}
		policies := []string{protocol.ExecUnknownCommandAsk, protocol.ExecUnknownCommandAllow, protocol.ExecUnknownCommandBlock}
		policy := policies[min(max(d.unknownPolicy, 0), len(policies)-1)]
		v.changeTools(map[string]any{
			"exec": map[string]any{
				"default_deny_enabled":     d.defaultDeny,
				"risk_classifier_enabled":  d.riskClassifier,
				"risk_threshold":           d.riskThreshold,
				"unknown_command_policy":   policy,
				"timeout_seconds":          int(d.timeoutSeconds),
				"approval_timeout_seconds": int(d.approvalTimeout),
				"max_output_chars":         int(d.maxOutputChars),
			},
		})
	case "toolSecurity":
		d := f.security
		if d == nil {
			return
		}
		v.changeTools(map[string]any{
			"filter_sensitive_data": d.filterSensitive,
			"filter_min_length":     int(d.filterMinLength),
			"allow_read_paths":      splitPathLines(d.allowRead),
			"allow_write_paths":     splitPathLines(d.allowWrite),
		})
	}
}

func splitPathLines(raw string) []string {
	lines := strings.Split(raw, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

func (v *View) webSearchOptions() []client.WebSearchProviderOption {
	if len(v.data.WebSearch.Providers) > 0 {
		return v.data.WebSearch.Providers
	}
	return []client.WebSearchProviderOption{
		{ID: "auto", Label: "Auto"},
		{ID: "multi", Label: "Multi"},
		{ID: "sogou", Label: "Sogou"},
		{ID: "duckduckgo", Label: "DuckDuckGo"},
	}
}

func (v *View) webSearchOptionMeta(id string) client.WebSearchProviderOption {
	for _, opt := range v.webSearchOptions() {
		if opt.ID == id {
			return opt
		}
	}
	return client.WebSearchProviderOption{ID: id, Label: id}
}

func (v *View) webSearchProviderLabel(id string) string {
	return v.webSearchOptionMeta(id).Label
}

func providerHasBaseURL(name string) bool {
	switch name {
	case "tavily", "kagi", "keenable", "searxng", "glm_search", "baidu_search":
		return true
	default:
		return false
	}
}

func providerHasAPIKey(name string) bool {
	switch name {
	case "sogou", "duckduckgo", "searxng":
		return false
	default:
		return true
	}
}

func (v *View) toolCategoryLabel(cat string) string {
	key := map[string]string{
		"filesystem":    "ToolCatFilesystem",
		"web":           "ToolCatWeb",
		"communication": "ToolCatCommunication",
		"media":         "ToolCatMedia",
		"skills":        "ToolCatSkills",
		"agents":        "ToolCatAgents",
		"introspection": "ToolCatIntrospection",
		"memory":        "ToolCatMemory",
		"automation":    "ToolCatAutomation",
		"hardware":      "ToolCatHardware",
		"discovery":     "ToolCatDiscovery",
	}[cat]
	if key == "" {
		return cat
	}
	return v.t(key)
}

func (v *View) toolReason(code string) string {
	if code == "" {
		return ""
	}
	key := map[string]string{
		"requires_skills":          "ToolReasonSkills",
		"requires_subagent":        "ToolReasonSubagent",
		"requires_spawn":           "ToolReasonSpawn",
		"requires_linux":           "ToolReasonLinux",
		"requires_serial_platform": "ToolReasonSerial",
	}[code]
	if key == "" {
		return code
	}
	return v.t(key)
}

func toolCategoryIcon(cat string) string {
	switch cat {
	case "filesystem":
		return "folder"
	case "web":
		return "globe"
	case "communication":
		return "messages"
	case "media":
		return "image"
	case "skills":
		return "sparkle"
	case "agents":
		return "bolt"
	case "introspection":
		return "sliders"
	case "memory":
		return "brain"
	case "automation":
		return "clock"
	case "hardware":
		return "monitor"
	case "discovery":
		return "search"
	default:
		return "wrench"
	}
}

func toolIcon(tool client.BuiltinTool) string {
	if tool.Name == "exec" {
		return "terminal"
	}
	return toolCategoryIcon(tool.Category)
}
