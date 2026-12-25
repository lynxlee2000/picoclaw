package settings

import (
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestMCPOAuthLayout(t *testing.T) {
	for _, width := range []int{1024, 760, 375, 320} {
		height := 760
		if width == 760 {
			height = 530
		}
		v, tt := fixtureView(width, height, false)
		v.data = fixtureData()
		v.loaded, v.detail, v.page, v.toolsTab = true, true, Tools, 1
		v.mcpLogin = "example"
		v.mcpManual = true
		v.mcpFlow = client.OAuthFlow{ID: "flow", AuthURL: "https://example.com/login"}
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		if !tt.HasText(v.t("Verify")) {
			t.Fatalf("missing auth controls at %d: %v", width, tt.Texts())
		}
		if height == 530 {
			tt.Scroll(480, 360, 0, 180)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
		}
		for _, node := range tt.AccessAll() {
			b := node.Bounds
			if node.Focusable && b.W > 0 && (b.X < -1 || b.X+b.W > float32(width)+1) {
				t.Errorf("clipped %q at %d: %v", node.Name, width, b)
			}
			if node.Name == v.t("MCPCallback") && node.Focusable {
				x, y := b.X+b.W/2, b.Y+b.H/2
				if width < 500 {
					tt.TouchDown(1, x, y)
					tt.ClickAt(x, y)
					tt.TouchUp(1, x, y)
				} else {
					tt.ClickAt(x, y)
				}
				tt.Frame()
				tt.Type("example")
				tt.Frame()
			}
		}
		if v.mcpCallback != "example" {
			t.Errorf("callback input at %d: %q", width, v.mcpCallback)
		}
		v.serverForm(&client.MCPServer{Name: "demo", Transport: "http", OAuth: &protocol.MCPOAuthConfig{ClientID: "example", Scopes: []string{"read", "write"}, CallbackPort: 4321}})
		tt.Frame()
		tt.Advance(300 * time.Millisecond)
		if !v.form.mcpOAuth || v.form.scopes != "read write" || v.form.callbackPort != "4321" || !tt.HasText("OAuth") {
			t.Errorf("missing OAuth editor at %d: %v", width, tt.Texts())
		}
	}
}

func TestMCPOAuthSignInVisible(t *testing.T) {
	v, tt := fixtureView(1024, 760, false)
	v.data = fixtureData()
	v.loaded, v.detail, v.page, v.toolsTab = true, true, Tools, 1
	v.data.MCP.Enabled = true
	const diagnostic = `failed to connect: MCP OAuth authorization required; run picoclaw mcp login "t3code"`
	v.data.MCP.Servers = []client.MCPServer{{Name: "t3code", Enabled: true, Transport: "http", Status: "error", Error: diagnostic, OAuth: &protocol.MCPOAuthConfig{}}}
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if !tt.HasText(v.t("Login")) || tt.HasText(diagnostic) {
		t.Fatalf("expected inline sign-in: %v", tt.Texts())
	}
}
