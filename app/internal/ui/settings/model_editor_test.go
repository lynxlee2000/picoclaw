package settings

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestModelSummaryAndEditor(t *testing.T) {
	for _, width := range []int{1280, 1024, 375, 320} {
		t.Run(fmt.Sprint(width), func(t *testing.T) {
			v, tt := fixtureView(width, 880, false)
			v.page, v.detail, v.loaded = Accounts, true, true
			v.data = fixtureData()
			a := protocol.AccountView{Configured: true, ModelCount: 3, EnabledCount: 2, CanFetch: true}
			a.ID, a.Name, a.APIBase = "p", "NewApi", "https://api.example.com/v1"
			v.data.Accounts = []protocol.AccountView{a}
			yes, no := true, false
			for i, id := range []string{"gpt-6.1-terra", "gpt-6.3-astra", "gpt-6.2-sol"} {
				m := protocol.ModelView{
					Metadata: protocol.ModelMetadata{
						Name:             []string{"GPT-6.1 Terra", "GPT-6.3 Astra", "GPT-6.2 Sol"}[i],
						CanonicalID:      "openai/" + id,
						Limits:           protocol.TokenLimits{Context: 1050000, Input: 922000, Output: 128000},
						Modalities:       protocol.Modalities{Input: []string{"text", "image", "pdf"}, Output: []string{"text"}},
						Reasoning:        &yes,
						ReasoningOptions: []protocol.ReasoningOption{{Type: "effort", Values: []string{"none", "low", "medium", "high", "xhigh", "max"}}},
						ToolCall:         &yes, StructuredOutput: &yes, Temperature: &no, Attachment: &yes,
					},
					Parameters: []string{"max_tokens", "context_window", "thinking_level", "rpm", "request_timeout", "max_tokens_field", "tool_schema_transform", "streaming"},
				}
				m.ParameterRules = map[string]protocol.ParameterRule{"thinking_level": {Choices: []string{"off", "low", "medium", "high", "xhigh"}}}
				m.ID, m.UpstreamID, m.Name, m.ProviderID, m.Enabled = id, id, id, "p", i != 2
				m.Discovered = map[string]protocol.ModelMetadata{"models.dev": m.Metadata}
				m.Capabilities = m.Metadata.Evidence()
				if m.Enabled {
					m.Eligible = []string{"chat", "vision"}
				}
				v.data.Models = append(v.data.Models, m)
			}
			v.data.Default = "gpt-6.3-astra"
			tt.Frame()
			tt.Advance(time.Second)
			if !tt.HasText("105万 / 12.8万") {
				t.Fatal(tt.Texts())
			}
			saveView(t, tt, fmt.Sprintf("list-%d", width))
			if width < 500 {
				tt.UsePointer(ui.PointerTouch, 1)
			}
			if err := tt.Click("管理 GPT-6.1 Terra"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(time.Second)
			if !tt.HasText("极高") {
				t.Fatal(tt.Texts())
			}
			refresh, ok := tt.AccessByRole(ui.RoleButton, v.t("RefreshModel"))
			if !ok {
				t.Fatal("missing header refresh")
			}
			saveView(t, tt, fmt.Sprintf("edit-%d", width))
			if tt.HasText(v.t("Upstream")) || tt.HasText(v.t("ModelBrand")) {
				t.Fatal("identity fields in editor body")
			}
			header, found := tt.AccessByRole(ui.RoleButton, "GPT-6.1 Terra")
			if !found {
				t.Fatal("missing interactive title")
			}
			tt.ClickAt(header.Bounds.X+header.Bounds.W/2, header.Bounds.Y+header.Bounds.H/2)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			if !tt.HasText("上游模型 ID · gpt-6.1-terra") || !tt.HasText("模型厂商 · openai") {
				t.Fatal("title did not reveal metadata")
			}
			saveView(t, tt, fmt.Sprintf("info-%d", width))
			tt.ClickAt(2, 2)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			if !v.form.open || v.form.modelInfo {
				t.Fatalf("editor open=%v info=%v", v.form.open, v.form.modelInfo)
			}

			if tt.HasText("上限 1050000") || tt.HasText("上限 128000") {
				t.Fatal("duplicate token limit labels")
			}
			if width == 1024 {
				for _, x := range []struct{ label, key, want string }{{"上下文窗口", "context_window", "1050000"}, {"最大输出", "max_tokens", "128000"}} {
					node, ok := tt.AccessByRole(ui.RoleTextField, x.label)
					if !ok {
						t.Fatal(x.label)
					}
					b := node.Bounds
					tt.ClickAt(b.X+b.W/2, b.Y+b.H/2)
					tt.Type("9999999")
					tt.Frame()
					if got := *v.form.values[x.key]; got != x.want {
						t.Fatalf("%s: %q", x.label, got)
					}
				}
				if err := tt.Click(v.t("Advanced")); err != nil {
					t.Fatal(err)
				}
				tt.Frame()
				tt.Advance(time.Second)
				tt.SetSize(1024, 650)
				tt.Frame()
				tt.Advance(time.Second)
				tt.Scroll(510, 400, 0, 135)
				tt.Frame()
				saveView(t, tt, "advanced-scroll")
			}
			if err := tt.Click("极高"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if *v.form.values["thinking_level"] != "xhigh" || v.model(v.form.id).Params.ThinkingLevel != nil {
				t.Fatal("effort draft lost or committed early")
			}
			if err := tt.Click("模型能力"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			tt.Advance(time.Second)
			if b, ok := tt.AccessByRole(ui.RoleButton, v.t("RefreshModel")); !ok || b.Bounds.X != refresh.Bounds.X {
				t.Fatal("refresh moved across tabs")
			}
			saveView(t, tt, fmt.Sprintf("capabilities-%d", width))
			before, _ := tt.AccessByRole(ui.RoleButton, "输入模态 视频")
			if err := tt.Click("输入模态 图片"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if after, _ := tt.AccessByRole(ui.RoleButton, "输入模态 视频"); after.Bounds != before.Bounds {
				t.Fatalf("options moved: %v to %v", before.Bounds, after.Bounds)
			}
			if !v.form.overrides.Custom() || len(v.form.overrides.Input) != 2 || len(v.data.Models[0].Metadata.Input) != 3 {
				t.Fatal("modality draft did not stay local")
			}
			if err := tt.Click("模型参数"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if *v.form.values["thinking_level"] != "xhigh" {
				t.Fatal("lost draft")
			}
			if err := tt.Click("取消"); err != nil {
				t.Fatal(err)
			}
			tt.Frame()
			if v.form.open || v.data.Models[0].Params.ThinkingLevel != nil {
				t.Fatal("cancel did not discard draft")
			}
			for _, n := range tt.AccessAll() {
				if n.Focusable && n.Bounds.W > 0 && n.Bounds.X+n.Bounds.W > float32(width)+1 {
					t.Errorf("clipped %s: %+v", n.Name, n.Bounds)
				}
			}
		})
	}
}

func TestModelRefreshKeepsEditorDraft(t *testing.T) {
	v, _ := fixtureView(1024, 768, false)
	v.data = fixtureData()
	m := protocol.ModelView{Parameters: []string{"max_tokens", "context_window"}}
	m.ID, m.Name, m.UpstreamID = "m", "example", "example"
	m.Overrides.Input = []string{"text"}
	v.openModelEditor(&m)
	v.form.tab = 1
	v.form.name = "custom name"
	*v.form.values["max_tokens"] = "456"
	m.Discovered = map[string]protocol.ModelMetadata{"models.dev": {Modalities: protocol.Modalities{Input: []string{"text", "image"}}}}
	m.Metadata = m.RegisteredModel.Metadata()
	v.applyModelRefresh(&m)
	if v.form.tab != 1 || v.form.name != "custom name" || *v.form.values["max_tokens"] != "456" || v.form.overrides.Custom() || len(v.form.autoMetadata.Input) != 2 || !m.Overrides.Custom() {
		t.Fatal("refresh discarded draft or wrote through to stored overrides")
	}
}
