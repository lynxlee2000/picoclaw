package settings

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestProviderBrandEditor(t *testing.T) {
	v, tt := fixtureView(1140, 900, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	a := protocol.AccountView{Configured: true, CanFetch: true, KeyPreviews: []string{"••••••••42AB"}}
	a.ID, a.Name, a.APIBase, a.Protocol, a.AuthType = "p", "SiliconFlow", "https://api.siliconflow.com/v1", "siliconflow", "api_key"
	for _, id := range []string{"tencent/Hy4.1-flash", "deepseek-ai/DeepSeek-V4.1-Flash", "OpenMOSS-Team/MOSS-Image", "XingChenAGI/Xing4.1-Preview", "MiniMaxAI/MiniMax-H3", "moonshotai/Kimi-K3.1-Pro", "Qwen/Qwen3.8-27B", "zai-org/GLM-5.3", "meituan-longcat/LongCat-2.0", "ByteDance-Seed/Seed-OSS-36B-Instruct"} {
		var m protocol.ModelView
		m.ID, m.ProviderID, m.Name, m.UpstreamID = id, a.ID, id, id
		v.data.Models = append(v.data.Models, m)
	}
	a.ModelCount = len(v.data.Models)
	v.data.Accounts = []protocol.AccountView{a}
	for _, id := range []string{"openai", "anthropic", "siliconflow", "gemini", "deepseek", "minimax", "mistral", "zhipu", "moonshot", "ollama", "groq", "qwen-intl", "nvidia"} {
		v.data.Protocols = append(v.data.Protocols, client.ProtocolChoice{ID: id, Name: id, Base: "https://example.com/" + id})
	}
	tt.Frame()
	tt.Advance(time.Second)
	saveView(t, tt, "brand-list")
	v.accountForm(&a)
	tt.Frame()
	tt.Advance(time.Second)
	saveView(t, tt, "brand-key")
	b, ok := tt.AccessByRole(ui.RolePopUpButton, v.t("UpstreamSource"))
	if !ok {
		t.Fatal("missing protocol selector")
	}
	tt.ClickAt(b.Bounds.X+16, b.Bounds.Y+16)
	tt.Frame()
	tt.Advance(time.Second)
	saveView(t, tt, "brand-picker")
	if err := tt.Click("deepseek"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if v.form.protocol != "deepseek" || len(v.keyPreviews()) != 0 {
		t.Fatal("wrong protocol or leaked key preview")
	}
}

func TestProviderProtocolVariants(t *testing.T) {
	for _, size := range [][2]int{{760, 530}, {390, 844}} {
		v, tt := fixtureView(size[0], size[1], false)
		v.page, v.detail, v.loaded = Accounts, true, true
		v.data = fixtureData()
		v.data.Protocols = []client.ProtocolChoice{
			{ID: "openai", Name: "OpenAI"}, {ID: "openai-responses", Name: "OpenAI Responses"},
			{ID: "anthropic", Name: "Anthropic"}, {ID: "anthropic-messages", Name: "Anthropic Messages"},
			{ID: "gemini", Name: "Gemini"},
		}
		tt.Frame()
		v.accountForm(nil)
		v.form.address, v.form.secret = "https://proxy.example/v1", "draft"
		tt.Frame()
		tt.Advance(time.Second)
		if size[0] == 390 {
			tt.UsePointer(ui.PointerTouch, 1)
		}
		open := func(label string) {
			t.Helper()
			b, ok := tt.AccessByRole(ui.RolePopUpButton, v.t(label))
			if !ok {
				t.Fatalf("missing %s: %v", label, tt.Texts())
			}
			tt.ClickAt(b.Bounds.X+16, b.Bounds.Y+16)
			tt.Frame()
			tt.Advance(time.Second)
		}
		if !tt.HasText("OpenAI Compatible") {
			t.Fatal(tt.Texts())
		}
		open("Protocol")
		if !tt.HasText("OpenAI Responses") || tt.HasText("Anthropic Messages") {
			t.Fatal(tt.Texts())
		}
		if size[0] == 390 {
			if err := tt.Click("OpenAI Responses"); err != nil {
				t.Fatal(err)
			}
		} else {
			tt.Key(0, ui.KeyEnd)
			tt.Key(0, ui.KeyEnter)
		}
		tt.Frame()
		tt.Advance(time.Second)
		if v.form.protocol != "openai-responses" || v.form.address != "https://proxy.example/v1" || v.form.secret != "draft" {
			t.Fatalf("switch failed at %v: %s", size, v.form.protocol)
		}
		open("UpstreamSource")
		if tt.HasText("Anthropic Messages") {
			t.Fatal("variant leaked into vendor picker")
		}
		if err := tt.Click("Anthropic"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(time.Second)
		open("Protocol")
		if !tt.HasText("Anthropic Messages") || tt.HasText("OpenAI Responses") {
			t.Fatal(tt.Texts())
		}
	}
}

func TestSavedProtocolSelection(t *testing.T) {
	v, tt := fixtureView(1024, 768, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	v.data.Protocols = []client.ProtocolChoice{
		{ID: "openai", Name: "OpenAI"}, {ID: "openai-responses", Name: "OpenAI Responses"},
		{ID: "gemini", Name: "Gemini"},
	}
	tt.Frame()
	var account protocol.AccountView
	account.ID, account.AuthType, account.Protocol = "p", "api_key", "openai-responses"
	v.accountForm(&account)
	tt.Frame()
	tt.Advance(time.Second)
	if !tt.HasText("OpenAI") || !tt.HasText("OpenAI Responses") {
		t.Fatal(tt.Texts())
	}
	account.Protocol = "gemini"
	v.accountForm(&account)
	tt.Frame()
	tt.Advance(time.Second)
	if !tt.HasText("Gemini") || tt.HasText(v.t("Protocol")) {
		t.Fatal(tt.Texts())
	}
}

func TestDeepSeekProtocolSelection(t *testing.T) {
	for _, size := range [][2]int{{760, 530}, {390, 844}} {
		v, tt := fixtureView(size[0], size[1], false)
		v.page, v.detail, v.loaded = Accounts, true, true
		v.data = fixtureData()
		v.data.Protocols = []client.ProtocolChoice{
			{ID: "deepseek", Name: "DeepSeek", Base: "https://api.deepseek.com/v1"},
			{ID: "openai", Name: "OpenAI"}, {ID: "openai-responses", Name: "OpenAI Responses"},
			{ID: "anthropic", Name: "Anthropic"}, {ID: "anthropic-messages", Name: "Anthropic Messages"},
			{ID: "gemini", Name: "Google Gemini"},
		}
		tt.Frame()
		var a protocol.AccountView
		a.ID, a.Name, a.AuthType, a.Protocol, a.APIBase = "p", "custom", "api_key", "deepseek", "https://proxy.example/v1"
		v.accountForm(&a)
		v.form.secret = "draft"
		tt.Frame()
		tt.Advance(time.Second)
		if size[0] == 390 {
			tt.UsePointer(ui.PointerTouch, 1)
		}
		if !tt.HasText("OpenAI Compatible") {
			t.Fatal(tt.Texts())
		}
		b, ok := tt.AccessByRole(ui.RolePopUpButton, v.t("Protocol"))
		if !ok {
			t.Fatal(tt.Texts())
		}
		tt.ClickAt(b.Bounds.X+16, b.Bounds.Y+16)
		tt.Frame()
		tt.Advance(time.Second)
		for _, label := range []string{"OpenAI Compatible", "OpenAI Responses", "Anthropic Messages", "Google Gemini"} {
			if !tt.HasText(label) {
				t.Fatal(tt.Texts())
			}
		}
		if err := tt.Click("Anthropic Messages"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		tt.Advance(time.Second)
		if v.form.protocol != "deepseek" || v.form.chatFormat != "anthropic-messages" || v.form.secret != "draft" || v.form.address != a.APIBase {
			t.Fatal("format switch changed the connection")
		}
		a.ChatFormat = v.form.chatFormat
		v.accountForm(&a)
		tt.Frame()
		tt.Advance(time.Second)
		if !tt.HasText("DeepSeek") || !tt.HasText("Anthropic Messages") {
			t.Fatal(tt.Texts())
		}
	}
}
