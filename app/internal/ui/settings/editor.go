package settings

import (
	"cmp"
	"context"
	"errors"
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
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type formState struct {
	mcpOAuth                               bool
	clientID, issuer, scopes, callbackPort string
	keyView                                keyViewState
	overrides                              protocol.ModelOverrides
	committedOverrides                     protocol.ModelOverrides
	autoMetadata                           protocol.ModelMetadata
	rules                                  map[string]protocol.ParameterRule
	refs                                   []protocol.ModelReference
	file                                   string
	archive                                []byte
	open, pending, modelInfo               bool
	kind, id, title                        string
	name, address, protocol, auth, secret  string
	chatFormat                             string
	input, details, body, choice           string
	override                               []string
	options                                []string
	values                                 map[string]*string
	tab                                    int
	lazy                                   bool
	paramDirty, paramFocus                 bool
	paramDue                               time.Time
	committed                              map[string]string
	webSearch                              *webSearchDraft
	exec                                   *execDraft
	security                               *toolSecurityDraft
}

func cloneBoolPtr(p *bool) *bool {
	if p == nil {
		return nil
	}
	val := *p
	return &val
}

func cloneModelOverrides(o protocol.ModelOverrides) protocol.ModelOverrides {
	return protocol.ModelOverrides{
		Input:            slices.Clone(o.Input),
		Output:           slices.Clone(o.Output),
		Reasoning:        cloneBoolPtr(o.Reasoning),
		Efforts:          slices.Clone(o.Efforts),
		ToolCall:         cloneBoolPtr(o.ToolCall),
		StructuredOutput: cloneBoolPtr(o.StructuredOutput),
		Temperature:      cloneBoolPtr(o.Temperature),
		Attachment:       cloneBoolPtr(o.Attachment),
	}
}

func (v *View) editor(c *ui.Context) {
	f := &v.form
	t := c.Theme()
	gap := t.Space(3)
	if f.kind == "model" {
		gap = t.Space(2.25)
	}
	infoWasOpen := f.modelInfo
	var footer func()
	if f.kind == "model" {
		footer = func() { v.modelFooter(c) }
	} else if f.kind != "detail" && f.kind != "serverInfo" && f.kind != "impact" && f.kind != "toolInfo" && !(f.kind == "execConfig" && f.tab == 1) {
		footer = func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Justify(ui.End).Gap(t.Space(3)).Children(func() {
				if f.kind == "params" {
					if v.writing {
						v.hint(c, v.t("Applying"))
					} else if v.notice != "" {
						v.hint(c, v.notice)
					}
				}
				if withIcon(c, ui.PrimaryButton(c, ""), "check", v.t("Save")).Disabled(v.locked()).Clicked() {
					v.submit()
				}
			})
		}
	}
	v.modalShell(c, modalShellOptions{
		key:            "edit-" + f.kind + f.id,
		open:           &f.open,
		maxWidthRem:    34,
		scrollKey:      "fields-" + f.id + strconv.Itoa(f.tab),
		scrollGap:      gap,
		hideScrollbars: f.kind == "model" || f.kind == "detail",
		blockDismiss:   v.writing,
		beforeHeader: func() {
			if f.kind == "model" && !f.modelInfo && !v.ask && !v.writing && c.Shortcut(0, ui.KeyEscape) {
				f.open = false
			}
		},
		header: func() {
			v.editorHeader(c)
			if v.refreshFailed {
				v.refreshWarning(c)
			}
			if f.kind == "model" && v.data.Admin {
				v.segments(c, f.title, &f.tab, v.busy, v.t("Params"), v.t("Capabilities"))
			} else if f.kind == "webSearch" {
				v.segments(c, f.title, &f.tab, v.busy, v.t("SearchGeneral"), v.t("SearchProviders"))
			} else if f.kind == "execConfig" {
				v.segments(c, f.title, &f.tab, v.busy, v.t("ExecGuardTab"), v.t("ExecTestTab"))
			}
		},
		body: func() {
			if v.problem != "" {
				v.warning(c, v.problem)
			}
			switch f.kind {
			case "model":
				v.modelFields(c)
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
			case "impact":
				v.bindingList(c, f.refs)
			case "server", "serverInfo", "import", "detail":
				v.extensionFields(c)
			case "toolInfo", "webSearch", "execConfig", "toolSecurity":
				v.toolModalFields(c)
			}
		},
		footer: footer,
		onDismissed: func(ui.Element) {
			if infoWasOpen {
				f.open = true
				f.modelInfo = false
				return
			}
			if !v.writing {
				f.open = false
			}
		},
	})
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
		case "model":
			if m := v.model(f.id); m != nil {
				v.modelMark(c, *m, size*.8)
			}
		case "account":
			v.providerTile(c, cmp.Or(f.address, v.protocolBase(f.protocol)), f.protocol, size)
		case "detail":
			if skill != nil {
				v.skillTile(c, *skill, size)
			}
		case "import":
			v.tile(c, "sparkle", size)
		case "server", "serverInfo":
			v.tile(c, "plug", size)
		case "toolInfo":
			glyph := "wrench"
			if tool := v.builtinTool(f.id); tool != nil {
				glyph = toolIcon(*tool)
			}
			v.tile(c, glyph, size)
		case "webSearch":
			v.tile(c, "globe", size)
		case "execConfig":
			v.tile(c, "terminal", size)
		case "toolSecurity":
			v.tile(c, "shield", size)
		case "params":
			v.tile(c, "sliders", size)
		case "manual":
			v.tile(c, "cube", size)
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
			if f.kind == "model" {
				if m := v.model(f.id); m != nil {
					v.modelInfoTitle(c, m)
					return
				}
			}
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
		if f.kind == "model" && v.data.Admin {
			if v.writing {
				ui.Progress(c, -1).Label(v.t("Applying")).Width(t.Space(7))
			} else if message.Action(c.Key("refresh-model"), "refresh", v.t("RefreshModel"), v.locked()) {
				v.refreshModel()
			}
		}
		if message.Action(c.Key("close"), "x", v.t("Close"), v.writing) {
			f.open = false
		}
	})
}

func (v *View) field(c *ui.Context, key string, value *string, placeholder string, secret bool) {
	v.inputField(c, key, value, placeholder, secret, 0)
}

func (v *View) inputField(c *ui.Context, key string, value *string, placeholder string, secret bool, limit int) {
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
		if e.Changed() && limit > 0 && *value != "" {
			n, err := strconv.ParseUint(strings.TrimSpace(*value), 10, 64)
			if n > uint64(limit) && (err == nil || errors.Is(err, strconv.ErrRange)) {
				*value = strconv.Itoa(limit)
			}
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
	if e.Focused() && (v.modalRevealFocused || e.Changed()) {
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
		f.chatFormat = a.ChatFormat
		f.auth = a.AuthType
		if len(a.KeyPreviews) > 1 {
			f.override = make([]string, len(a.KeyPreviews)-1)
		}
	}
	v.form = f
	v.loadAccountKeys()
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
	family := protocol.ProtocolFamily(f.protocol)
	var vendors []client.ProtocolChoice
	var choices []string
	selected := family
	for _, p := range v.data.Protocols {
		if protocol.ProtocolFamily(p.ID) != p.ID {
			continue
		}
		name := cmp.Or(p.Name, p.ID)
		if slices.Contains(choices, name) {
			name += " · " + p.ID
		}
		choices = append(choices, name)
		vendors = append(vendors, p)
		if p.ID == family {
			selected = name
		}
	}
	ui.Text(c, v.t("UpstreamSource")).FontSize(c.Theme().Rem(.9)).FontWeight(550)
	v.protocolPicker(c, selected, vendors, choices, func(i int) {
		p := vendors[i]
		f.protocol = p.ID
		f.chatFormat = ""
		f.address = p.Base
		f.keyView = keyViewState{}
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
	v.protocolVariant(c)
	v.field(c, "AccountName", &f.name, "", false)
	base := cmp.Or(v.protocolBase(f.protocol), "https://…/v1")
	previousAddress := f.address
	v.field(c, "Address", &f.address, base, false)
	if f.id != "" && f.address != previousAddress {
		f.keyView = keyViewState{}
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
		f.keyView = keyViewState{}
		f.secret = ""
		f.override = nil
	})
	if f.auth == "api_key" {
		previews := v.keyPreviews()
		for len(f.override)+1 < len(previews) {
			f.override = append(f.override, "")
		}
		for i := 0; i <= len(f.override); i++ {
			value := &f.secret
			if i > 0 {
				value = &f.override[i-1]
			}
			hint := ""
			if i < len(previews) && len(f.keyView.originals) == 0 {
				hint = previews[i]
			}
			v.keyField(c.Key(i), i, value, hint)
		}
		ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(c.Theme().Space(2)).Children(func() {
			if withIcon(c, ui.Button(c, ""), "plus", v.t("AddKey")).Disabled(v.busy).Clicked() {
				f.override = append(f.override, "")
			}

		})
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
func paramValues(p protocol.ModelParams) []string {
	return []string{formatValue(p.Temperature), formatValue(p.MaxTokens), formatValue(p.ContextWindow), formatValue(p.RPM), formatValue(p.RequestTimeout), formatValue(p.ThinkingLevel), formatValue(p.MaxTokensField), formatValue(p.ToolSchemaTransform), formatValue(p.Streaming)}
}
func (v *View) paramsForm(m *protocol.ModelView) {
	v.problem = ""
	v.notice = ""
	f := formState{open: true, kind: "params", title: v.t("Global"), values: map[string]*string{}, options: []string{"temperature", "max_tokens", "context_window"}}
	p := v.data.Global
	if m != nil {
		f.id = m.ID
		f.kind = "model"
		f.overrides = cloneModelOverrides(m.Overrides)
		f.committedOverrides = cloneModelOverrides(m.Overrides)
		f.autoMetadata = m.CatalogMetadata()
		if len(m.Discovered) == 0 {
			f.autoMetadata = m.Metadata
		}
		if !m.Metadata.HasCapabilities() || !v.data.Admin {
			f.tab = 1
		}
		f.title = modelTitle(*m)
		f.name = f.title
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

	for _, field := range parameterFields[:3] {
		v.field(c, field.label, f.values[field.key], v.t("Auto"), false)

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
	if v.busy && !v.readingPage {
		v.cancelTask()
	}
	if f.kind == "params" && f.paramDirty {
		f.open = true
		v.saveParams(true)
		if v.writing || v.problem != "" {
			return
		}
	}
	v.problem = ""
	v.form = formState{}
}
func (v *View) submit() {
	f := &v.form
	v.problem = ""
	switch f.kind {
	case "account":
		body := map[string]any{"name": strings.TrimSpace(f.name), "protocol": f.protocol, "auth_type": f.auth, "api_base": strings.TrimSpace(f.address)}
		if f.chatFormat != "" {
			body["chat_format"] = f.chatFormat
		}
		if f.auth == "api_key" {
			v.keyChanges(body)
		}
		f.keyView.visible = 0
		if f.id == "" {
			v.save("POST", "providers", body, nil)
		} else {
			v.save("PATCH", "providers/"+f.id, body, nil)
		}
	case "manual":
		id := f.id
		v.save("POST", "providers/"+id+"/models", map[string]string{"name": f.name, "upstream_id": strings.TrimSpace(f.input)}, func() { v.openProvider = &id; v.filter = "" })
	case "params":
		v.saveParams(true)
	case "token":
		token := f.secret
		f.secret = ""
		v.save("POST", "oauth/login", map[string]string{"provider_id": f.id, "method": "token", "token": token}, nil)
	case "server", "import":
		v.submitExtension()
	case "webSearch", "execConfig", "toolSecurity":
		v.submitToolForm()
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
	values := v.changedParams()
	if values == nil {
		return
	}
	route := "models/params"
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
			if ui.Button(c, v.t("Verify")).Clicked() {
				v.openExternalURL(target, false)
			}
		})
		if ui.Button(c, v.t("Poll")).Disabled(v.busy).MarginBottom(c.Theme().Space(4)).Clicked() {
			v.authFlow("POST", "oauth/flows/"+url.PathEscape(flow.ID)+"/poll", nil)
		}
	})
}

func (v *View) changedParams() map[string]any {
	f := &v.form
	values := map[string]any{}
	for k, ptr := range f.values {
		if *ptr == f.committed[k] {
			continue
		}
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
				return nil
			}
			values[k] = n
		case "rpm", "request_timeout", "max_tokens", "context_window":
			n, err := strconv.Atoi(s)
			if err != nil || n <= 0 || n > math.MaxInt32 {
				v.problem = v.t("BadNumber")
				f.paramDirty = false
				return nil
			}
			if max := f.rules[k].Maximum; max != nil && n > *max {
				v.problem = fmt.Sprintf("%s %d", v.t("Limit"), *max)
				f.paramDirty = false
				return nil
			}
			values[k] = n
		case "streaming":
			values[k] = s == "true"
		default:
			values[k] = s
		}
	}

	return values
}
