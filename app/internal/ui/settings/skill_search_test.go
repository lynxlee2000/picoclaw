package settings

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/pkg/config"
)

func TestSkillSearchSourceAndFailure(t *testing.T) {
	for _, w := range []int{760, 375} {
		height := 812
		if w == 760 {
			height = 530
		}
		v, tt := fixtureView(w, height, false)
		v.page, v.detail, v.loaded = Skills, true, true
		v.data = fixtureData()
		v.data.InstallSkills, v.data.FindSkills = true, true
		tt.Frame()
		if err := tt.Click(v.t("SkillsRemoteFilter")); err != nil {
			t.Fatal(err)
		}
		tt.Type("jira")
		tt.Frame()
		if v.filter != "jira" {
			t.Fatal(v.filter)
		}
		v.matches = []client.SkillMatch{{
			URL: "https://clawhub.ai/team/skills/jira", Registry: "clawhub", Slug: "team/jira", Owner: "team", Name: "Jira Cloud",
			Downloads: 692, UpdatedAt: 1790017035736, Description: "Manage issues", Version: "1.4.0",
		}}
		tt.Frame()
		saveView(t, tt, fmt.Sprintf("skill-search-%d", w))
		for _, label := range []string{"Jira Cloud", "ClawHub", "team/jira · 1.4.0", "Manage issues"} {
			if !tt.HasText(label) {
				t.Fatalf("%d missing %q: %q", w, label, tt.Texts())
			}
		}
		if !strings.Contains(strings.Join(tt.Texts(), " "), "692 次下载") {
			t.Fatal(tt.Texts())
		}
		if err := tt.Click("team/jira · 1.4.0"); err != nil {
			t.Fatal(err)
		}
		if got := tt.OpenedURLs(); len(got) != 1 || got[0] != "https://clawhub.ai/team/skills/jira" || v.ask {
			t.Fatal(got)
		}
		if w == 375 {
			b, ok := tt.Find("安装")
			if !ok || b.X+b.W > float32(w) {
				t.Fatalf("install bounds: %+v", b)
			}
			tt.FingerDown(b.X+b.W/2, b.Y+b.H/2)
			tt.FingerUp(b.X+b.W/2, b.Y+b.H/2)
			tt.Frame()
		} else if err := tt.Click("安装"); err != nil {
			t.Fatal(err)
		}
		if !v.ask || v.askMessage != "ClawHub · team/jira · 1.4.0" {
			t.Fatalf("%d: %q %v", w, v.askMessage, tt.Texts())
		}
		v.ask = false
		v.problem = v.statusError(&client.APIError{Code: "invalid_skill_markdown", Status: 400, Message: "SKILL.md: yaml: line 9"})
		tt.Frame()
		if !tt.HasText(v.problem) || !strings.Contains(v.problem, "line 9") {
			t.Fatal(tt.Texts())
		}
		if got := v.statusError(&client.APIError{Code: "skill_registry_flagged_content", Status: 403}); got != v.t("SkillBlocked") {
			t.Fatal(got)
		}
		v.matches = nil
		v.data.Skills = []client.Skill{{Name: "jira", ID: "1", Source: "workspace", Registry: "clawhub", Slug: "team/jira", Version: "1.4.0"}}
		v.filter = "team"
		tt.Frame()
		if !tt.HasText("ClawHub") || len(v.collectionRows()) != 1 {
			t.Fatal(tt.Texts())
		}
	}
}

func TestSkillSearchEnterAndSourceLink(t *testing.T) {
	market := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/search" || r.URL.Query().Get("q") != "jira" {
			t.Errorf("unexpected search %s", r.URL)
		}
		fmt.Fprint(w, `{"results":[{"ownerHandle":"team","slug":"jira","displayName":"Jira","summary":"Manage issues"}]}`)
	}))
	defer market.Close()
	local, _ := startConfiguredSettingsGateway(t, func(c *config.Config) {
		c.Tools.FindSkills.Enabled = true
		c.Tools.Skills.Registries = config.SkillsRegistriesConfig{&config.SkillRegistryConfig{Name: "clawhub", Enabled: true, BaseURL: market.URL}}
	})
	s := store.NewAppStore(t.Context(), nil, local)
	defer s.Close()
	events := make(chan func(), 128)
	s.Dispatch = func(f func()) {
		select {
		case events <- f:
		case <-t.Context().Done():
		}
	}
	if res := <-s.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	v, tt := fixtureView(1024, 939, false)
	v.store, v.gateway = s, s.SettingsState()
	v.page, v.detail, v.loaded = Skills, true, true
	v.data = fixtureData()
	v.data.FindSkills = true
	tt.Frame()
	if err := tt.Click(v.t("SkillsRemoteFilter")); err != nil {
		t.Fatal(err)
	}
	tt.Type("jira")
	tt.Frame()
	if v.busy {
		t.Fatal("typing triggered a remote search")
	}
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	timeout := time.After(5 * time.Second)
	for v.busy {
		select {
		case fn := <-events:
			fn()
		case <-timeout:
			t.Fatal("search timed out")
		}
		tt.Frame()
	}
	if len(v.matches) != 1 {
		t.Fatalf("search failed: %q %v", v.problem, tt.Texts())
	}
	if err := tt.Click("team/jira"); err != nil {
		t.Fatal(err)
	}
	if got := tt.OpenedURLs(); len(got) != 1 || got[0] != market.URL+"/team/skills/jira" {
		t.Fatal(got)
	}
}
