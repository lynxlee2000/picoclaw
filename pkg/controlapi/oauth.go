package controlapi

import (
	"crypto/rand"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/auth"
)

type externalFlows struct {
	mu    sync.Mutex
	items map[string]*externalFlow
}

type externalFlow struct {
	mu                                  sync.Mutex
	FlowID                              string    `json:"flow_id"`
	Provider                            string    `json:"provider"`
	Method                              string    `json:"method"`
	Error                               string    `json:"error,omitempty"`
	Status                              string    `json:"status"`
	AuthURL                             string    `json:"auth_url,omitempty"`
	UserCode                            string    `json:"user_code,omitempty"`
	VerifyURL                           string    `json:"verify_url,omitempty"`
	Interval                            int       `json:"interval,omitempty"`
	ExpiresAt                           time.Time `json:"expires_at"`
	QRDataURI                           string    `json:"qr_data_uri,omitempty"`
	remoteID, state, verifier, redirect string
	nextPoll                            time.Time
}

func (f *externalFlows) add(flow *externalFlow) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.items == nil {
		f.items = make(map[string]*externalFlow)
	}
	for id, item := range f.items {
		if time.Now().After(item.ExpiresAt.Add(5 * time.Minute)) {
			delete(f.items, id)
		}
	}
	if len(f.items) >= 64 {
		return false
	}
	f.items[flow.FlowID] = flow
	return true
}

func (f *externalFlows) find(id string) *externalFlow {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.items[id]
}

var oauthMethods = map[string][]string{
	"openai":             {"device_code", "browser", "token"},
	"anthropic":          {"token"},
	"google-antigravity": {"browser"},
}

func oauthProvider(name string) auth.OAuthProviderConfig {
	if name == "google-antigravity" {
		return auth.GoogleAntigravityOAuthConfig()
	}
	return auth.OpenAIOAuthConfig()
}

func (s *server) mountOAuth(mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/oauth/providers", func(w http.ResponseWriter, r *http.Request) {
		result := make([]map[string]any, 0, 3)
		for _, name := range []string{"openai", "anthropic", "google-antigravity"} {
			cred, err := auth.GetCredential(name)
			result = append(
				result,
				map[string]any{"provider": name, "methods": oauthMethods[name], "connected": err == nil && cred != nil},
			)
		}
		respond(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /v1/oauth/login", s.oauthLogin)
	mux.HandleFunc("GET /v1/oauth/flows/{id}", s.oauthPoll)
	mux.HandleFunc("POST /v1/oauth/flows/{id}/poll", s.oauthPoll)
	mux.HandleFunc("POST /v1/oauth/logout", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Provider string `json:"provider"`
		}
		if !readJSON(w, r, &input) {
			return
		}
		if _, ok := oauthMethods[input.Provider]; !ok {
			s.problemDetail(w, http.StatusBadRequest, "unknown_oauth_provider", "Select a supported OAuth provider.")
			return
		}
		if err := auth.DeleteCredential(input.Provider); err != nil {
			s.problemDetail(
				w,
				http.StatusInternalServerError,
				"credential_delete_failed",
				"Could not remove the credential.",
			)
			return
		}
		_ = s.queueReload()
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("GET /oauth/callback", s.oauthCallback)
}

func (s *server) oauthLogin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Provider string `json:"provider"`
		Method   string `json:"method"`
		Token    string `json:"token"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if !slices.Contains(oauthMethods[input.Provider], input.Method) {
		s.problemDetail(
			w,
			http.StatusBadRequest,
			"invalid_login_method",
			"The provider does not support this login method.",
		)
		return
	}
	if input.Method == "token" {
		if strings.TrimSpace(input.Token) == "" {
			s.problemDetail(w, http.StatusBadRequest, "token_required", "Provide an access token.")
			return
		}
		cred := &auth.AuthCredential{
			AccessToken: strings.TrimSpace(input.Token),
			Provider:    input.Provider,
			AuthMethod:  "token",
		}
		if err := auth.SetCredential(input.Provider, cred); err != nil {
			s.problemDetail(
				w,
				http.StatusInternalServerError,
				"credential_write_failed",
				"Could not store the credential.",
			)
			return
		}
		_ = s.queueReload()
		w.WriteHeader(http.StatusNoContent)
		return
	}
	flow := &externalFlow{
		FlowID: rand.Text(), Provider: input.Provider, Method: input.Method,
		Status: "pending", ExpiresAt: time.Now().Add(10 * time.Minute),
	}
	cp := oauthProvider(input.Provider)
	if input.Method == "device_code" {
		info, err := auth.RequestDeviceCode(cp)
		if err != nil {
			s.problemDetail(w, http.StatusBadGateway, "device_code_request_failed", s.oauthDetail(err))
			return
		}
		flow.remoteID, flow.UserCode, flow.VerifyURL, flow.Interval = info.DeviceAuthID, info.UserCode, info.VerifyURL, max(
			1,
			info.Interval,
		)
	} else {
		pkce, err := auth.GeneratePKCE()
		if err != nil {
			s.problemDetail(w, http.StatusInternalServerError, "pkce_failed", "Could not create the login verifier.")
			return
		}
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
			scheme = "https"
		}
		flow.redirect = (&url.URL{Scheme: scheme, Host: r.Host, Path: "/oauth/callback"}).String()
		flow.state = flow.FlowID + "." + rand.Text()
		flow.verifier = pkce.CodeVerifier
		flow.AuthURL = auth.BuildAuthorizeURL(cp, pkce, flow.state, flow.redirect)
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if !s.flows.add(flow) {
		s.problemDetail(
			w,
			http.StatusTooManyRequests,
			"too_many_login_flows",
			"Wait for an existing login flow to expire.",
		)
		return
	}
	respond(w, http.StatusCreated, flow)
}

func (s *server) oauthPoll(w http.ResponseWriter, r *http.Request) {
	flow := s.flows.find(r.PathValue("id"))
	if flow == nil || !slices.Contains(oauthMethods[flow.Provider], flow.Method) {
		s.problemDetail(w, http.StatusNotFound, "flow_not_found", "The login flow could not be found.")
		return
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if flow.Status == "pending" && time.Now().After(flow.ExpiresAt) {
		flow.Status = "expired"
	}
	if r.Method == http.MethodPost && flow.Method == "device_code" && flow.Status == "pending" &&
		!time.Now().Before(flow.nextPoll) {
		flow.nextPoll = time.Now().Add(time.Duration(flow.Interval) * time.Second)
		cred, err := auth.PollDeviceCodeOnce(oauthProvider(flow.Provider), flow.remoteID, flow.UserCode)
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "pending") {
			flow.Status = "error"
			flow.Error = s.oauthDetail(err)
		}
		if err == nil && cred != nil {
			s.completeOAuth(flow, cred)
		}
	}
	respond(w, http.StatusOK, flow)
}

func (s *server) oauthCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	state := r.URL.Query().Get("state")
	id, _, _ := strings.Cut(state, ".")
	flow := s.flows.find(id)
	if flow == nil {
		s.problemDetail(w, http.StatusBadRequest, "invalid_oauth_state", "The OAuth state is invalid or expired.")
		return
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if flow.Method != "browser" || flow.Status != "pending" || time.Now().After(flow.ExpiresAt) ||
		!equalSecret(state, flow.state) {
		s.problemDetail(w, http.StatusBadRequest, "invalid_oauth_state", "The OAuth state is invalid or expired.")
		return
	}
	flow.state = ""
	code := r.URL.Query().Get("code")
	if code == "" {
		flow.Status = "error"
		s.problemDetail(
			w,
			http.StatusBadRequest,
			"oauth_code_missing",
			"The provider did not return an authorization code.",
		)
		return
	}
	cred, err := auth.ExchangeCodeForTokens(oauthProvider(flow.Provider), code, flow.verifier, flow.redirect)
	flow.verifier = ""
	if err != nil || cred == nil {
		flow.Status = "error"
		flow.Error = s.oauthDetail(err)
		s.problemDetail(w, http.StatusBadGateway, "oauth_exchange_failed", flow.Error)
		return
	}
	s.completeOAuth(flow, cred)
	if flow.Status == "error" {
		s.problemDetail(w, http.StatusInternalServerError, "credential_write_failed", "Could not store the credential.")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("PicoBot sign-in completed. Return to PicoBot."))
}

func (s *server) completeOAuth(flow *externalFlow, cred *auth.AuthCredential) {
	cred.Provider, cred.AuthMethod = flow.Provider, "oauth"
	if err := auth.SetCredential(flow.Provider, cred); err != nil {
		flow.Status = "error"
		flow.Error = s.sanitizeDetail(err.Error(), cred.AccessToken, cred.RefreshToken)
		return
	}
	flow.Status = "success"
	_ = s.queueReload()
}

// Some OAuth helpers embed the complete upstream response in their errors.
func (s *server) oauthDetail(err error) string {
	if err == nil {
		return "The provider did not return a credential."
	}
	detail, _, _ := strings.Cut(err.Error(), ":")
	return s.sanitizeDetail(detail)
}
