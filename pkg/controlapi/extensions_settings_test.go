package controlapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/skills"
)

func TestSkillSettingsIdentityAndEffect(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	workspace := opts.Agent.GetConfig().WorkspacePath()
	for _, dir := range []string{filepath.Join(workspace, "skills", "actual-dir"), filepath.Join(opts.Home, "skills", "sample")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: sample\ndescription: User guide\n---\nBody.\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(workspace, "skills", "actual-dir", "SKILL.md")
	cp := registerControlTest(t, opts)
	list := func() managedSkill {
		t.Helper()
		var result []managedSkill
		res := controlRequest(t, cp, "GET", "/v1/skills", "", localControlHeaders(), 200)
		if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		for _, item := range result {
			if item.Name == "sample" && item.Source == "workspace" {
				return item
			}
		}
		t.Fatal("workspace item missing from management list")
		return managedSkill{}
	}
	item := list()
	if !item.Enabled || !item.CanDelete || item.Path != "" || item.ID == "" {
		t.Fatal("wrong initial metadata")
	}
	query := func(i managedSkill) string {
		return "?" + url.Values{"id": {i.ID}, "source": {i.Source}, "revision": {i.Revision}}.Encode()
	}
	route := "/v1/skills/sample"
	controlRequest(t, cp, "PATCH", route+"/enabled"+query(item), `{"enabled":false}`, editHeaders(t, cp), 200)
	if list().Enabled {
		t.Fatal("disabled skill remained enabled")
	}
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil {
		t.Fatal(err)
	}
	loader := skills.NewSkillsLoader(workspace, filepath.Join(opts.Home, "skills"), "").WithDisabled(cfg.DisabledSkills)
	if _, ok := loader.LoadSkill("sample"); ok || strings.Contains(loader.BuildSkillsSummary(), "sample") || strings.Contains(loader.LoadSkillsForContext([]string{"sample"}), "Body.") {
		t.Fatal("disabled or shadowed skill leaked into execution")
	}
	detail := controlRequest(t, cp, "GET", route+query(item), "", localControlHeaders(), 200)
	if !strings.Contains(detail.Body.String(), "Body.") {
		t.Fatal("disabled skill missing from management detail")
	}
	if err = os.WriteFile(path, []byte("---\nname: sample\ndescription: New version\n---\nUpdated body.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	controlRequest(t, cp, "DELETE", route+query(item), "", editHeaders(t, cp), 409)
	updated := list()
	if item.ID != updated.ID || item.Revision == updated.Revision {
		t.Fatal("invalid installed version")
	}
	controlRequest(t, cp, "PATCH", route+"/enabled"+query(updated), `{"enabled":true}`, editHeaders(t, cp), 200)
	controlRequest(t, cp, "DELETE", route+query(updated), "", editHeaders(t, cp), 204)
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("deleted by display name, not actual installation path")
	}
	if _, err = os.Stat(filepath.Join(opts.Home, "skills", "sample", "SKILL.md")); err != nil {
		t.Fatal("deleted a different source")
	}
}

func TestSkillLogoEndpoint(t *testing.T) {
	opts := controlOptions(t, testProvider{}, nil)
	workspace := opts.Agent.GetConfig().WorkspacePath()
	withLogoDir := filepath.Join(workspace, "skills", "branded")
	noLogoDir := filepath.Join(workspace, "skills", "plain")
	for _, dir := range []string{withLogoDir, noLogoDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(withLogoDir, "SKILL.md"), []byte("---\nname: branded\ndescription: Branded skill\n---\nBody.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24"/></svg>`
	if err := os.WriteFile(filepath.Join(withLogoDir, "logo.svg"), []byte(svg), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(noLogoDir, "SKILL.md"), []byte("---\nname: plain\ndescription: Plain skill\n---\nBody.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cp := registerControlTest(t, opts)

	listByName := func(name string) managedSkill {
		t.Helper()
		var items []managedSkill
		res := controlRequest(t, cp, "GET", "/v1/skills", "", localControlHeaders(), 200)
		if err := json.Unmarshal(res.Body.Bytes(), &items); err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item.Name == name {
				return item
			}
		}
		t.Fatalf("skill %q not found", name)
		return managedSkill{}
	}

	branded := listByName("branded")
	plain := listByName("plain")
	if !branded.HasLogo || plain.HasLogo {
		t.Fatalf("unexpected has_logo flags: branded=%v plain=%v", branded.HasLogo, plain.HasLogo)
	}

	query := "?" + url.Values{"id": {branded.ID}, "source": {branded.Source}, "revision": {branded.Revision}}.Encode()
	res := controlRequest(t, cp, "GET", "/v1/skills/branded/logo"+query, "", localControlHeaders(), 200)
	if res.Header().Get("Content-Type") != "image/svg+xml" || res.Header().Get("X-Content-Type-Options") != "nosniff" || res.Header().Get("Content-Security-Policy") == "" {
		t.Fatalf("unexpected logo headers: %v", res.Header())
	}
	if res.Body.String() != svg {
		t.Fatalf("unexpected logo body: %q", res.Body.String())
	}

	controlRequest(t, cp, "GET", "/v1/skills/plain/logo", "", localControlHeaders(), 404)

	// Updating the logo file must advance the skill revision.
	updatedSVG := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`
	if err := os.WriteFile(filepath.Join(withLogoDir, "logo.svg"), []byte(updatedSVG), 0o600); err != nil {
		t.Fatal(err)
	}
	if refreshed := listByName("branded"); refreshed.Revision == branded.Revision {
		t.Fatal("logo modification did not advance skill revision")
	}
}
func TestScopedRegistryAndMCPSettings(t *testing.T) {
	const secret = "test-private-header"
	opts := controlOptions(t, testProvider{}, func(c *config.Config) {
		c.Tools.MCP.Servers = map[string]config.MCPServerConfig{"demo": {Type: "http", URL: "https://test.invalid/mcp", Headers: map[string]string{"Authorization": secret}}}
	})
	_, token := issueReadOnlyDevice(t, opts.Home)
	cp := registerControlTest(t, opts)
	h := http.Header{"Authorization": {"Bearer " + token}}
	for _, tc := range []struct {
		header http.Header
		admin  bool
	}{{h, false}, {localControlHeaders(), true}} {
		var info struct {
			Read   bool `json:"can_read_settings"`
			Manage bool `json:"can_manage_settings"`
		}
		res := controlRequest(t, cp, "GET", "/v1/info", "", tc.header, 200)
		if err := json.Unmarshal(res.Body.Bytes(), &info); err != nil || !info.Read || info.Manage != tc.admin {
			t.Fatalf("wrong per-device setting permissions: %+v %v", info, err)
		}
	}
	for _, path := range []string{"/v1/config", "/v1/mcp/status", "/v1/providers", "/v1/models"} {
		if r := controlRequest(t, cp, "GET", path, "", h, 200); strings.Contains(r.Body.String(), secret) {
			t.Fatal("management response leaked a credential")
		}
	}
	for _, p := range []string{"/v1/providers/p/impact", "/v1/oauth/providers", "/v1/oauth/flows/flow"} {
		controlRequest(t, cp, "GET", p, "", h, 401)
	}
	for _, path := range []string{"/v1/providers", "/v1/providers/p/refresh", "/v1/providers/p/keys/0/reveal", "/v1/models/by-id/m/test", "/v1/oauth/login"} {
		controlRequest(t, cp, "POST", path, "{}", h, 401)
	}
	controlRequest(t, cp, "POST", "/v1/models/by-id/m/discover", "{}", h, 401)
	patch := func(fields string, status int) {
		body := fmt.Sprintf(`{"tools":{"mcp":{"servers":{"demo":%s}}}}`, fields)
		controlRequest(t, cp, "PATCH", "/v1/config", body, editHeaders(t, cp), status)
	}
	patch(`{"enabled":true}`, 200)
	cfg, err := config.LoadConfig(opts.ConfigPath)
	if err != nil || cfg.Tools.MCP.Servers["demo"].Headers["Authorization"] != secret {
		t.Fatal("unrelated patch wiped protected field")
	}
	patch(`{"url":"https://another.invalid/mcp"}`, 409)
	patch(`{"headers":{"Authorization":"********"}}`, 200)
	cfg, err = config.LoadConfig(opts.ConfigPath)
	if err != nil || cfg.Tools.MCP.Servers["demo"].Headers["Authorization"] != secret {
		t.Fatal("placeholder replaced protected field")
	}
}
