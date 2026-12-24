package settings

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type formState struct {
	rules                                 map[string]protocol.ParameterRule
	visibleHeight                         float32
	revealFocused                         bool
	refs                                  []config.ModelReference
	file                                  string
	archive                               []byte
	open, pending                         bool
	kind, id, title                       string
	name, address, protocol, auth, secret string
	input, details, body, choice          string
	override                              []string
	options                               []string
	values                                map[string]*string
	docs                                  map[string]string
	tab                                   int
	lazy                                  bool
	paramDirty, paramFocus                bool
	paramDue                              time.Time
	committed                             map[string]string
}

func (v *View) editor(c *ui.Context) {
	f := &v.form
	t := c.Theme()
	// Modal overlays use the entire window, including the system keyboard.
	// Center in the unobscured rectangle and scroll once when it changes.
	width, height := c.Size()
	top, right, bottom, left := c.SafeArea()
	height = max(0, height-top-bottom)
	width = max(0, width-left-right)
	f.revealFocused = f.visibleHeight != height
	f.visibleHeight = height
	ui.Modal(c.Key("edit-"+f.kind+f.id), &f.open, func() {
		v.editorHeader(c)
		if v.refreshFailed {
			v.refreshWarning(c)
		}
		ui.Scroll(c.Key("fields-" + f.id)).FillWidth().Shrink(1).MinHeight(0).MaxHeight(max(t.Space(8), height-t.Space(45))).Gap(t.Space(3)).Children(func() {
			if v.problem != "" {
				v.warning(c, v.problem)
			}
			switch f.kind {
			case "account":
				v.accountFields(c)
			case "token":
				v.field(c, "Key", &f.secret, "", true)
			case "manual":
				v.field(c, "Upstream", &f.input, "", false)
				v.field(c, "AccountName", &f.name, "", false)
				v.hint(c, v.t("NotEnabled"))
			case "params":
				v.paramFields(c)
			case "declaration":
				v.hint(c, v.t("DeclarationHelp"))
				for i, p := range f.options {
					if i == f.tab {
						f.choice = v.purpose(p)
					}
				}
				items := []string{}
				for _, p := range f.options {
					items = append(items, v.purpose(p))
				}
				if len(items) > 0 {
					if ui.Select(c, &f.choice, items).Label(v.t("Purposes")).FillWidth().Changed() {
						f.tab = slices.Index(items, f.choice)
						f.input = f.docs[f.options[f.tab]]
					}
					v.field(c, "Evidence", &f.input, "", false)
					if f.docs[f.options[f.tab]] != "" && ui.Button(c, v.t("Revoke")).Disabled(v.locked()).Clicked() {
						f.input = ""
						v.submit()
					}
				}
			case "impact":
				v.bindingList(c, f.refs)
			case "server", "serverInfo", "import", "detail":
				v.extensionFields(c)
			}
		})
		if f.kind != "detail" && f.kind != "serverInfo" && f.kind != "impact" {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(t.Space(3)).Children(func() {
				if f.kind == "params" {
					if v.writing {
						v.hint(c, v.t("Applying"))
					} else if v.notice != "" {
						v.hint(c, v.notice)
					}
				}
				if f.kind == "params" && f.id != "" && withIcon(c, ui.Button(c, ""), "undo", v.t("Reset")).Disabled(v.locked()).Clicked() {
					for _, value := range f.values {
						*value = ""
					}
					v.submit()
				}
				if withIcon(c, ui.PrimaryButton(c, ""), "check", v.t("Save")).Disabled(v.locked()).Clicked() {
					v.submit()
				}
			})
		}
	}).Width(min(t.Rem(34), max(0, width-t.Space(6)))).Radius(t.Space(4.25)).Background(v.palette.Surface).
		MaxHeight(max(0, height-t.Space(6))).Translate((left-right)/2, (top-bottom)/2)
	if !f.open {
		v.closeEditor()
	}
}
func (v *View) editorHeader(c *ui.Context) {
	t, f := c.Theme(), &v.form
	var skill *client.Skill
	if f.kind == "detail" {
		for i := range v.data.Skills {
			if v.data.Skills[i].ID == f.id {
				skill = &v.data.Skills[i]
				break
			}
		}
	}
	ui.Row(c).AlignItems(ui.Center).FillWidth().Gap(t.Space(2)).Children(func() {
		size := t.Space(9)
		if v.compact {
			size = t.Space(8)
		}
		switch f.kind {
		case "account":
			v.providerTile(c, cmp.Or(f.address, v.protocolBase(f.protocol)), size)
		case "detail":
			if skill != nil {
				v.tile(c, skillIcon(*skill), size)
			}
		case "import":
			v.tile(c, "sparkle", size)
		case "server", "serverInfo":
			v.tile(c, "plug", size)
		case "params":
			v.tile(c, "sliders", size)
		case "manual":
			v.tile(c, "cube", size)
		case "declaration":
			v.tile(c, "book", size)
		case "impact":
			v.tile(c, "link", size)
		case "token":
			v.tile(c, "lock", size)
		}
		title := ui.Row(c).Grow(1).MinWidth(0).Gap(t.Space(1.5)).AlignItems(ui.Center)
		if v.compact {
			title.Column().AlignItems(ui.Start)
		}
		title.Children(func() {
			text := ui.Text(c, f.title).MinWidth(0).MaxWidthPercent(100).FontWeight(620).FontSize(t.Rem(1.12)).MaxLines(2).Tooltip(f.title)
			if !v.compact {
				text.Shrink(1)
			}
			if skill != nil {
				v.badge(c, v.source(skill.Source))
			}
		})
		if skill != nil {
			v.skillToggle(c, *skill)
		}
		if message.Action(c.Key("close"), "x", v.t("Close"), v.writing) {
			f.open = false
		}
	})
}

func (v *View) field(c *ui.Context, key string, value *string, placeholder string, secret bool) {
	ui.Column(c).FillWidth().Gap(c.Theme().Space(1)).Children(func() {
		ui.Text(c, v.t(key)).FontSize(c.Theme().Rem(.9)).FontWeight(550)
		e := ui.TextInput(c.Key(key), value).Label(v.t(key)).Placeholder(placeholder).Disabled(v.busy && v.form.kind != "params").
			FillWidth().Height(c.Theme().Space(10)).Radius(c.Theme().Space(2.5))
		switch key {
		case "Address", "ServiceURL":
			e.Keyboard(ui.KeyboardURL)
		case "Temperature":
			e.Keyboard(ui.KeyboardDecimal)
		case "Context", "Output", "RPM", "Timeout":
			e.Keyboard(ui.KeyboardNumber)
		}
		v.revealEditor(e)
		if v.form.kind == "params" {
			v.form.paramFocus = v.form.paramFocus || e.Focused() && !e.Submitted()
			if e.Changed() {
				v.paramEdited(c)
			}
		}
		if secret {
			e.Password()
		}
	})
}
func (v *View) revealEditor(e ui.Element) {
	if e.Focused() && (v.form.revealFocused || e.Changed()) {
		e.ScrollIntoView()
	}
}

func (v *View) accountForm(a *protocol.AccountView) {
	v.problem = ""
	f := formState{kind: "account", open: true, title: v.t("AddAccount"), protocol: "openai", auth: "api_key"}
	if a != nil {
		f.title = v.t("EditAccount")
		f.id = a.ID
		f.name = a.Name
		f.address = a.APIBase
		f.protocol = a.Protocol
		f.auth = a.AuthType
	}
	v.form = f
}
func (v *View) protocolBase(id string) string {
	for _, p := range v.data.Protocols {
		if p.ID == id {
			return p.Base
		}
	}
	return ""
}

func (v *View) accountFields(c *ui.Context) {
	f := &v.form
	selected := f.protocol
	choices := make([]string, len(v.data.Protocols))
	for i, p := range v.data.Protocols {
		name := cmp.Or(p.Name, p.ID)
		// Display names can coincide. Always submit the Gateway's protocol ID.
		if slices.Contains(choices[:i], name) {
			name += " · " + p.ID
		}
		choices[i] = name
		if p.ID == f.protocol {
			selected = name
		}
	}
	ui.Text(c, v.t("Protocol")).FontSize(c.Theme().Rem(.9)).FontWeight(550)
	v.selectValue(c, v.t("Protocol"), selected, choices, 0, v.busy, func(i int) {
		p := v.data.Protocols[i]
		f.protocol = p.ID
		f.address = p.Base
		f.secret = ""
		f.override = nil
		if f.name == "" {
			f.name = p.Name
		}
		f.auth = "api_key"
		if slices.Contains([]string{"ollama", "vllm", "lmstudio"}, f.protocol) {
			f.auth = "none"
		}
		if f.protocol == "antigravity" {
			f.auth = "oauth"
		}
	})
	v.field(c, "AccountName", &f.name, "", false)
	base := cmp.Or(v.protocolBase(f.protocol), "https://…/v1")
	previousAddress := f.address
	v.field(c, "Address", &f.address, base, false)
	if f.address != previousAddress {
		f.secret = ""
		f.override = nil
	}
	authTypes := []string{"api_key", "none"}
	labels := []string{v.t("Key"), v.t("NoAuth")}
	if slices.Contains([]string{"openai", "anthropic", "antigravity"}, f.protocol) {
		authTypes = append(authTypes, "oauth")
		labels = append(labels, "OAuth")
	}
	current := labels[max(0, slices.Index(authTypes, f.auth))]
	ui.Text(c, v.t("Auth")).FontSize(c.Theme().Rem(.9)).FontWeight(550)
	v.selectValue(c, v.t("Auth"), current, labels, 0, v.busy, func(i int) {
		f.auth = authTypes[i]
		f.secret = ""
		f.override = nil
	})
	if f.auth != "none" && !v.data.SecureStorage {
		v.hint(c, v.t("Locked"))
	}
	if f.auth == "api_key" {
		if v.data.SecureStorage {
			v.field(c, "Key", &f.secret, "", true)
			for i := range f.override {
				v.field(c.Key(i), "Key", &f.override[i], "", true)
			}
			if withIcon(c, ui.Button(c, ""), "plus", v.t("AddKey")).Clicked() {
				f.override = append(f.override, "")
			}
			v.hint(c, v.t("KeyHelp"))
		}
		if f.id != "" && withIcon(c, ui.Button(c, ""), "trash", v.t("ClearKeys")).Disabled(v.busy).Clicked() {
			id := f.id
			v.confirm(v.t("ClearKeys"), v.t("ClearKeysConfirm"), v.t("Confirm"), func() { v.save("PATCH", "providers/"+id, map[string]string{"key_action": "clear"}, nil) })
		}
	}
	if f.id != "" {
		v.hint(c, v.t("Reauthorize"))
	}
}

var parameterFields = []struct{ key, label string }{
	{"temperature", "Temperature"}, {"max_tokens", "Output"}, {"context_window", "Context"},
	{"rpm", "RPM"}, {"request_timeout", "Timeout"}, {"thinking_level", "Thinking"},
	{"max_tokens_field", "MaxField"}, {"tool_schema_transform", "ToolFormat"}, {"streaming", "Stream"},
}

func formatValue[T any](v *T) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(*v)
}
func paramValues(p config.ModelParams) []string {
	return []string{formatValue(p.Temperature), formatValue(p.MaxTokens), formatValue(p.ContextWindow), formatValue(p.RPM), formatValue(p.RequestTimeout), formatValue(p.ThinkingLevel), formatValue(p.MaxTokensField), formatValue(p.ToolSchemaTransform), formatValue(p.Streaming)}
}
func (v *View) paramsForm(m *protocol.ModelView) {
	v.problem = ""
	v.notice = ""
	f := formState{open: true, kind: "params", title: v.t("Global"), values: map[string]*string{}, options: []string{"temperature", "max_tokens", "context_window"}}
	p := v.data.Global
	if m != nil {
		f.id = m.ID
		f.title = v.t("Params") + " · " + cmp.Or(m.Name, m.UpstreamID)
		f.options = m.Parameters
		f.rules = m.ParameterRules
		p = m.Params
	}
	f.committed = map[string]string{}
	values := paramValues(p)
	for i, field := range parameterFields {
		if slices.Contains(f.options, field.key) {
			f.values[field.key] = &values[i]
			f.committed[field.key] = values[i]
		}
	}
	v.form = f
}
func (v *View) paramFields(c *ui.Context) {
	f := &v.form
	hadFocus := f.paramFocus
	f.paramFocus = false
	v.hint(c, v.t("ParamAuto"))
	global := paramValues(v.data.Global)
	common, advanced := false, false
	for i, field := range parameterFields {
		if _, ok := f.values[field.key]; ok {
			if i < 3 {
				common = true
			} else {
				advanced = true
			}
		}
	}
	showTabs := common && advanced
	if showTabs {
		v.segments(c, f.title, &f.tab, false, v.t("Common"), v.t("Advanced"))
	}
	for i, field := range parameterFields {
		value, ok := f.values[field.key]
		if !ok {
			continue
		}
		if showTabs && (i >= 3) != (f.tab == 1) {
			continue
		}
		if choices := f.rules[field.key].Choices; len(choices) > 0 {
			options := append([]string{v.t("Auto")}, choices...)
			current := *value
			if current == "" {
				current = options[0]
			}
			ui.Text(c, v.t(field.label))
			if ui.Select(c.Key(field.key), &current, options).Label(v.t(field.label)).FillWidth().Changed() {
				*value = current
				v.paramEdited(c)
				if current == options[0] {
					*value = ""
				}
			}
		} else {
			placeholder := v.t("Auto")
			if f.id != "" && global[i] != "" {
				placeholder = v.t("Inherit") + " · " + global[i]
			}
			v.field(c, field.label, value, placeholder, false)
		}
		source := v.t("ParamDefault")
		if *value != "" {
			source = v.t("ParamOverride")
		} else if f.id != "" && global[i] != "" {
			source = v.t("Inherit") + " · " + global[i]
		}
		v.hint(c, source)
	}
	if f.paramDirty && !v.busy {
		remaining := f.paramDue.Sub(c.Now())
		if remaining <= 0 || hadFocus && !f.paramFocus {
			v.saveParams(false)
		} else {
			c.After(remaining)
		}
	}
}

func (v *View) paramEdited(c *ui.Context) {
	v.notice = ""
	v.problem = ""
	v.form.paramDirty = true
	v.form.paramDue = c.Now().Add(550 * time.Millisecond)
}

func (v *View) closeEditor() {
	f := &v.form
	if v.writing {
		f.open = true
		return
	}
	if f.pending && v.busy {
		v.cancelTask()
	}
	if f.kind == "params" && f.paramDirty {
		f.open = true
		v.saveParams(true)
		if v.writing {
			return
		}
	}
	v.form = formState{}
}
func (v *View) declarationForm(m protocol.ModelView) {
	f := formState{open: true, id: m.ID, kind: "declaration", title: v.t("Declare"), docs: map[string]string{}}
	for _, use := range config.ModelPurposes() {
		if _, known := m.Upstream.Merge(m.Gateway)[use]; known || m.Problems[use] == "no_adapter" {
			continue
		}
		f.options = append(f.options, use)
		f.docs[use] = m.Declarations[use].Document
	}
	if len(f.options) == 0 {
		v.problem = v.t("NoAdapter")
		return
	}
	f.input = f.docs[f.options[0]]
	v.form = f
}

func (v *View) submit() {
	f := &v.form
	v.problem = ""
	switch f.kind {
	case "account":
		body := map[string]any{"name": strings.TrimSpace(f.name), "protocol": f.protocol, "auth_type": f.auth, "api_base": strings.TrimSpace(f.address)}
		if f.auth == "api_key" {
			var keys []string
			for _, value := range append([]string{f.secret}, f.override...) {
				if k := strings.TrimSpace(value); k != "" {
					keys = append(keys, k)
				}
			}
			if len(keys) > 0 {
				body["key_action"] = "replace"
				body["api_keys"] = keys
			}
		}
		f.secret = ""
		f.override = nil
		if f.id == "" {
			v.save("POST", "providers", body, nil)
		} else {
			v.save("PATCH", "providers/"+f.id, body, nil)
		}
	case "manual":
		id := f.id
		v.save("POST", "providers/"+id+"/models", map[string]string{"name": f.name, "upstream_id": strings.TrimSpace(f.input)}, func() { v.openProvider = &id; v.filter = "" })
	case "declaration":
		if len(f.options) == 0 {
			return
		}
		key := f.options[f.tab]
		if f.input == "" && f.docs[key] == "" {
			v.problem = v.t("DeclarationHelp")
			return
		}
		docs := map[string]string{}
		for k, doc := range f.docs {
			if k != key && doc != "" {
				docs[k] = doc
			}
		}
		if f.input != "" {
			docs[key] = f.input
		}
		v.save("PUT", "models/by-id/"+f.id+"/declarations", map[string]any{"declarations": docs}, nil)
	case "params":
		v.saveParams(true)
	case "token":
		token := f.secret
		f.secret = ""
		v.save("POST", "oauth/login", map[string]string{"provider_id": f.id, "method": "token", "token": token}, nil)
	case "server", "import":
		v.submitExtension()
	}
}

// A parameter editor remains usable during a write. Only one revision is
// submitted at a time. Edits made while waiting keep their own draft.
func (v *View) saveParams(closeAfter bool) {
	f := &v.form
	if v.locked() || f.kind != "params" {
		return
	}
	sent := make(map[string]string, len(f.values))
	changed := false
	for key, value := range f.values {
		sent[key] = *value
		changed = changed || *value != f.committed[key]
	}
	if !changed {
		f.paramDirty = false
		if closeAfter {
			v.form = formState{}
		}
		return
	}
	values := map[string]any{}
	for k, ptr := range f.values {
		s := strings.TrimSpace(*ptr)
		if s == "" {
			values[k] = nil
			continue
		}
		switch k {
		case "temperature":
			n, err := strconv.ParseFloat(s, 64)
			if err != nil || math.IsNaN(n) || n < 0 || n > 2 {
				v.problem = v.t("BadNumber")
				f.paramDirty = false
				return
			}
			values[k] = n
		case "rpm", "request_timeout", "max_tokens", "context_window":
			n, err := strconv.Atoi(s)
			if err != nil || n <= 0 || n > math.MaxInt32 {
				v.problem = v.t("BadNumber")
				f.paramDirty = false
				return
			}
			values[k] = n
		case "streaming":
			values[k] = s == "true"
		default:
			values[k] = s
		}
	}

	route := "models/params"
	if f.id != "" {
		route = "models/by-id/" + f.id
		values = map[string]any{"params": values}
	}
	tag, section := v.data.ETag, pages[v.page].section
	f.paramDirty = false
	v.notice, v.problem = "", ""
	v.run(true, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		if err := g.ApplySettings(ctx, "PATCH", route, values, tag); err != nil {
			return nil, err
		}
		data, err := g.Settings(ctx, section)
		return func() {
			v.acceptSnapshot(data)
			f.committed = sent
			if !f.paramDirty {
				v.notice = v.t("Saved")
				if closeAfter {
					v.form = formState{}
				}
			}
		}, err
	})
}

func (v *View) login(p protocol.AccountView) {
	if !v.data.SecureStorage {
		v.problem = v.t("Locked")
		return
	}
	if p.Protocol == "anthropic" {
		v.form = formState{open: true, kind: "token", id: p.ID, title: v.t("Login")}
		return
	}
	method := "device_code"
	if p.Protocol == "antigravity" {
		method = "browser"
	}
	v.authFlow("POST", "oauth/login", map[string]string{"provider_id": p.ID, "method": method})
}
func (v *View) authFlow(method, route string, body any) {
	tag := v.data.ETag
	v.run(false, func(ctx context.Context, g *client.GatewayClient) (func(), error) {
		var flow client.OAuthFlow
		_, err := g.Request(ctx, method, "/v1/"+route, body, &flow, tag)
		return func() {
			v.flow = flow
			if flow.Status == "success" {
				v.flow = client.OAuthFlow{}
				v.reload()
			} else if flow.Status == "error" || flow.Status == "expired" {
				v.flow = client.OAuthFlow{}
				v.problem = v.t("Failed")
			}
		}, err
	})
}
func (v *View) oauthPanel(c *ui.Context) {
	flow := v.flow
	target := flow.AuthURL
	if target == "" {
		target = flow.VerifyURL
	}
	v.card(c, "lock", v.t("Login"), func() {
		v.row(c, true, v.t("Code"), flow.UserCode, true, func() {
			if ui.Button(c, v.t("Verify")).Clicked() && v.OpenURL != nil {
				u, err := url.Parse(target)
				if err == nil && u.Scheme == "https" && u.User == nil && u.Hostname() != "" {
					go v.OpenURL(target)
				}
			}
		})
		if ui.Button(c, v.t("Poll")).Disabled(v.busy).MarginBottom(c.Theme().Space(4)).Clicked() {
			v.authFlow("POST", "oauth/flows/"+url.PathEscape(flow.ID)+"/poll", nil)
		}
	})
}
