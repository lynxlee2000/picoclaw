package store

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
)

func TestLoadCatalogFetchesSkillLogos(t *testing.T) {
	svgLogo := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><circle cx="12" cy="12" r="10"/></svg>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/info":
			_ = json.NewEncoder(w).Encode(map[string]any{"gateway_id": "gw-1", "can_read_settings": true})
		case "/v1/sessions":
			_ = json.NewEncoder(w).Encode([]any{})
		case "/v1/approvals":
			_ = json.NewEncoder(w).Encode([]any{})
		case "/v1/feed":
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{}})
		case "/v1/workspace/files":
			_ = json.NewEncoder(w).Encode([]string{})
		case "/v1/commands":
			_ = json.NewEncoder(w).Encode([]any{})
		case "/v1/skills":
			_ = json.NewEncoder(w).Encode([]client.Skill{
				{ID: "s1", Revision: "r1", Name: "picobot", Source: "workspace", Enabled: true, HasLogo: true, Description: "PicoBot skill"},
				{ID: "s2", Revision: "r2", Name: "plain", Source: "workspace", Enabled: true, HasLogo: false, Description: "Plain skill"},
			})
		case "/v1/skills/picobot/logo":
			w.Header().Set("Content-Type", "image/svg+xml")
			_, _ = w.Write([]byte(svgLogo))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	s := NewAppStore(t.Context(), nil, testgateway.Local{URL: srv.URL, Token: "tok"})
	defer s.Close()
	if res := <-s.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}

	updates := make(chan CatalogUpdate, 8)
	cancel := s.LoadCatalog(t.Context(), s.Snapshot().ActiveConnection, func(u CatalogUpdate) {
		if u.Kind == "skill" {
			updates <- u
		}
	})
	defer cancel()

	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case u := <-updates:
			if u.Err != nil {
				t.Fatal(u.Err)
			}
			for _, item := range u.Items {
				if item.ID == "picobot" && string(item.Logo) == svgLogo {
					return
				}
			}
		case <-timer.C:
			t.Fatal("timed out waiting for skill logo in catalog update")
		}
	}
}
