package controlapi

import (
	"archive/zip"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/config"
)

func TestSkillInstallDiagnosticsAndOrigin(t *testing.T) {
	registry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		owner := r.URL.Query().Get("ownerHandle")
		if r.URL.Path != "/api/v1/download" {
			w.Write([]byte(`{"latestVersion":{"version":"1.4.0"}}`))
			return
		}
		if owner == "missing" {
			http.Error(w, "private upstream body", 404)
			return
		}
		md := "---\nname: jira\ndescription: Manage issues\n---\n"
		switch owner {
		case "broken":
			md = "---\nname: jira\nhomepage: a\nhomepage: b\n---\n"
		case "wrong":
			md = strings.Replace(md, "jira", "other", 1)
		case "empty":
			md = "---\nname: jira\n---\n"
		}
		z := zip.NewWriter(w)
		f, _ := z.Create("jira/SKILL.md")
		f.Write([]byte(md))
		z.Close()
	}))
	defer registry.Close()
	opts := controlOptions(t, testProvider{}, func(cfg *config.Config) {
		cfg.Tools.InstallSkill.Enabled = true
		cfg.Tools.Skills.Registries.Set("clawhub", config.SkillRegistryConfig{Enabled: true, BaseURL: registry.URL})
	})
	cp := registerControlTest(t, opts)
	for _, tc := range []struct {
		owner  string
		status int
		detail string
	}{
		{"broken", 400, "homepage"},
		{"wrong", 400, "does not match"},
		{"empty", 400, "missing description"},
		{"missing", 502, "HTTP 404"},
		{"team", 201, "jira"},
		{"team", 409, "already installed"},
	} {
		res := registryRequest(t, cp, "POST", "skills/install", map[string]string{"slug": tc.owner + "/jira", "registry": "clawhub"}, tc.status)
		if body := res.Body.String(); !strings.Contains(body, tc.detail) || strings.Contains(body, "private upstream body") || strings.Contains(body, ".picobot-skill-") {
			t.Fatalf("%s: %s", tc.owner, body)
		}
	}
	list := controlRequest(t, cp, "GET", "/v1/skills", "", localControlHeaders(), 200).Body.String()
	for _, want := range []string{`"registry_name":"clawhub"`, `"slug":"team/jira"`, `"installed_version":"1.4.0"`, `"source":"workspace"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("missing %s: %s", want, list)
		}
	}
}
