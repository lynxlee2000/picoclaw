package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSettingsReadResourcesTogether(t *testing.T) {
	// Hold the config response until the other reads have started. No timing
	// threshold is needed to distinguish the concurrent and serial paths.
	started := make(chan string, 4)
	allow := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/auth/me" {
			fmt.Fprint(w, `{"scopes":["admin"]}`)
			return
		}
		started <- r.URL.Path
		select {
		case <-allow:
		case <-r.Context().Done():
			return
		}
		w.Header().Set("ETag", "rev1")
		switch r.URL.Path {
		case "/v1/config":
			fmt.Fprint(w, `{"config":{"model_registry":{"global_params":{"temperature":0}},"agents":{"defaults":{"model_name":"m"}}}}`)
		case "/v1/models":
			fmt.Fprint(w, `[{"model_id":"m"}]`)
		case "/v1/providers":
			fmt.Fprint(w, `[{"provider_id":"p"}]`)
		case "/v1/model-protocols":
			fmt.Fprint(w, `{"protocols":[{"id":"openai"}],"secure_storage":true}`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	g := newClient(t, srv.URL)
	done := make(chan error, 1)
	var snapshot SettingsSnapshot
	go func() { var err error; snapshot, err = g.Settings(ctx, "accounts"); done <- err }()
	seen := map[string]bool{}
	for len(seen) < 4 {
		select {
		case path := <-started:
			seen[path] = true
		case <-ctx.Done():
			t.Fatalf("only %v started before config finished", seen)
		}
	}
	close(allow)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Accounts) != 1 || len(snapshot.Models) != 1 || !snapshot.Admin || !snapshot.SecureStorage || len(snapshot.Protocols) != 1 || snapshot.Global.Temperature == nil || snapshot.Default != "m" || snapshot.ETag != "rev1" {
		t.Fatalf("incomplete page data")
	}
}

func TestSettingsRejectMixedVersions(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/me":
			fmt.Fprint(w, `{"scopes":["read"]}`)
		case "/v1/config":
			w.Header().Set("ETag", "rev1")
			fmt.Fprint(w, `{"config":{"model_registry":{}}}`)
		case "/v1/skills":
			w.Header().Set("ETag", "rev2")
			fmt.Fprint(w, `[{"name":"newer"}]`)
		default:
			t.Errorf("unexpected route %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	_, err := newClient(t, srv.URL).Settings(t.Context(), "skills")
	var api *APIError
	if !errors.As(err, &api) || api.Status != 412 {
		t.Fatalf("mixed revisions accepted: %v", err)
	}
}

func TestSettingsChatScopeOnlyRequestsAudio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/auth/me":
			fmt.Fprint(w, `{"scopes":["chat"]}`)
		case "/v1/audio/status":
			fmt.Fprint(w, `{"provider":"local"}`)
		default:
			t.Errorf("chat-only device requested %q", r.URL.Path)
		}
	}))
	defer srv.Close()
	g := newClient(t, srv.URL)
	data, err := g.Settings(t.Context(), "voice")
	if err != nil || data.CanRead || data.Admin || data.Audio.Provider != "local" {
		t.Fatalf("wrong chat-only projection: %v", err)
	}
	if _, err = g.Settings(t.Context(), "models"); err == nil {
		t.Fatal("chat-only device gained read access")
	}
}
