package controlapi

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestChatSessionSettingsAndGlobalSecurityPolicyAPI(t *testing.T) {
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		secondary := &config.ModelConfig{
			ModelName: "secondary",
			Model:     "openai/gpt-4o-mini",
		}
		secondary.SetAPIKey("k2")
		c.ModelList = append(c.ModelList, secondary)
	})
	_, readToken := issueReadOnlyDevice(t, opts.Home)
	cp := registerControlTest(t, opts)
	readHeaders := http.Header{"Authorization": {"Bearer " + readToken}}
	adminHeaders := editHeaders(t, cp)

	// Read-only device can inspect security policy, cannot modify it.
	polRes := controlRequest(t, cp, "GET", protocol.SecurityPolicyRoute, "", readHeaders, 200)
	var pol protocol.SecurityPolicyState
	if err := json.Unmarshal(polRes.Body.Bytes(), &pol); err != nil {
		t.Fatal(err)
	}
	if pol.Policy != config.SecurityPolicyDefault || !pol.RestrictToWorkspace || pol.CanManage {
		t.Fatalf("unexpected initial policy state: %+v", pol)
	}
	controlRequest(t, cp, "PUT", protocol.SecurityPolicyRoute, `{"policy":"full_access"}`, readHeaders, 401)

	// Admin updates global security policy to read_only, then full_access.
	controlRequest(t, cp, "PUT", protocol.SecurityPolicyRoute, `{"policy":"read_only"}`, editHeaders(t, cp), 200)
	polRes = controlRequest(t, cp, "GET", protocol.SecurityPolicyRoute, "", adminHeaders, 200)
	if err := json.Unmarshal(polRes.Body.Bytes(), &pol); err != nil {
		t.Fatal(err)
	}
	if pol.Policy != config.SecurityPolicyReadOnly || !pol.CanManage {
		t.Fatalf("expected read_only policy with CanManage=true, got %+v", pol)
	}

	controlRequest(t, cp, "PUT", protocol.SecurityPolicyRoute, `{"policy":"full_access"}`, editHeaders(t, cp), 200)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.EffectiveSecurityPolicy() != config.SecurityPolicyFullAccess || cfg.Agents.Defaults.RestrictToWorkspace {
		t.Fatalf("expected full_access persisted, got policy=%q restrict=%v", cfg.EffectiveSecurityPolicy(), cfg.Agents.Defaults.RestrictToWorkspace)
	}

	// Session/chat settings work even before the chat has written any history.
	chatHeaders := http.Header{"Authorization": {"Bearer " + opts.PIDToken}}
	getRes := controlRequest(t, cp, "GET", protocol.ChatSettingsRoute+"?"+protocol.ChatIDQuery+"=brand-new", "", chatHeaders, 200)
	var settings protocol.SessionSettings
	if err := json.Unmarshal(getRes.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.ModelID != "" || settings.ThinkingLevel != "" {
		t.Fatalf("expected empty initial session settings, got %+v", settings)
	}

	patchRes := controlRequest(t, cp, "PATCH", protocol.ChatSettingsRoute+"?"+protocol.ChatIDQuery+"=brand-new", `{"model_id":"secondary","thinking_level":"high"}`, chatHeaders, 200)
	if err := json.Unmarshal(patchRes.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.ModelID != "secondary" || settings.ThinkingLevel != "high" {
		t.Fatalf("unexpected patched session settings: %+v", settings)
	}

	// A different chat remains unaffected.
	otherRes := controlRequest(t, cp, "GET", protocol.ChatSettingsRoute+"?"+protocol.ChatIDQuery+"=other-chat", "", chatHeaders, 200)
	if err := json.Unmarshal(otherRes.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.ModelID != "" || settings.ThinkingLevel != "" {
		t.Fatalf("other chat should not inherit overrides: %+v", settings)
	}
}
