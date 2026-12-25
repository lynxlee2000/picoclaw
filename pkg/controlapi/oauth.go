package controlapi

import (
	"crypto/rand"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sipeed/picoclaw/pkg/auth"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/credential"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	oauthprovider "github.com/sipeed/picoclaw/pkg/providers/oauth"
)

var (
	pollDeviceCodeOnce        = auth.PollDeviceCodeOnce
	exchangeCodeForTokens     = auth.ExchangeCodeForTokens
	fetchAntigravityProjectID = oauthprovider.FetchAntigravityProjectID
)

type externalFlows struct {
	mu    sync.Mutex
	items map[string]*externalFlow
}

type externalFlow struct {
	ProviderID                          string `json:"provider_id,omitempty"`
	actor                               string
	generation                          uint64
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
	polling                             bool
}

type externalFlowView struct {
	ProviderID string    `json:"provider_id,omitempty"`
	FlowID     string    `json:"flow_id"`
	Provider   string    `json:"provider"`
	Method     string    `json:"method"`
	Error      string    `json:"error,omitempty"`
	Status     string    `json:"status"`
	AuthURL    string    `json:"auth_url,omitempty"`
	UserCode   string    `json:"user_code,omitempty"`
	VerifyURL  string    `json:"verify_url,omitempty"`
	Interval   int       `json:"interval,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
	QRDataURI  string    `json:"qr_data_uri,omitempty"`
}

func (f *externalFlow) snapshotLocked() externalFlowView {
	return externalFlowView{
		ProviderID: f.ProviderID,
		FlowID:     f.FlowID,
		Provider:   f.Provider,
		Method:     f.Method,
		Error:      f.Error,
		Status:     f.Status,
		AuthURL:    f.AuthURL,
		UserCode:   f.UserCode,
		VerifyURL:  f.VerifyURL,
		Interval:   f.Interval,
		ExpiresAt:  f.ExpiresAt,
		QRDataURI:  f.QRDataURI,
	}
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

func (f *externalFlows) removeForActor(actor string) {
	if actor == "" {
		return
	}
	var removed []*externalFlow
	f.mu.Lock()
	for id, item := range f.items {
		if item.actor == actor {
			delete(f.items, id)
			removed = append(removed, item)
		}
	}
	f.mu.Unlock()
	for _, item := range removed {
		item.mu.Lock()
		if item.Status == "pending" {
			item.Status = "error"
			item.Error = "device_revoked"
			item.state = ""
			item.verifier = ""
		}
		item.mu.Unlock()
	}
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
	mux.HandleFunc("POST /v1/oauth/mcp/{action}", s.mcpOAuth)
	mux.HandleFunc("GET /v1/oauth/providers", func(w http.ResponseWriter, r *http.Request) {
		c := s.readConfig(w)
		if c == nil {
			return
		}
		result := []map[string]any{}
		for _, p := range c.ModelRegistry.Providers {
			if p.AuthType != "oauth" {
				continue
			}
			name := oauthName(p.Protocol)
			result = append(result, map[string]any{"provider_id": p.ID, "provider": name, "methods": oauthMethods[name], "connected": c.ProviderSecrets[p.ID].OAuth != ""})
		}
		respond(w, http.StatusOK, result)
	})
	mux.HandleFunc("POST /v1/oauth/login", s.oauthLogin)
	mux.HandleFunc("POST /v1/oauth/grant", func(w http.ResponseWriter, r *http.Request) {
		actor := principalFrom(r).Device.ID
		if actor != "local-pid" && actor != "local-operator" {
			problem(w, 403, "local_credential_required")
			return
		}
		var in struct {
			ID         string               `json:"provider_id"`
			Generation uint64               `json:"generation"`
			Grant      *auth.AuthCredential `json:"grant"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		if in.Grant == nil {
			problem(w, 400, "grant_required")
			return
		}
		s.applyConfig(w, r, func(c *config.Config) error { return storeAccountGrant(c, in.ID, in.Generation, in.Grant) })
	})
	mux.HandleFunc("GET /v1/oauth/flows/{id}", s.oauthPoll)
	mux.HandleFunc("POST /v1/oauth/flows/{id}/poll", s.oauthPoll)
	mux.HandleFunc("POST /v1/oauth/logout", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			ID string `json:"provider_id"`
		}
		if !readJSON(w, r, &in) {
			return
		}
		s.applyConfig(w, r, func(c *config.Config) error {
			p := c.ModelRegistry.Provider(in.ID)
			if p == nil || p.AuthType != "oauth" {
				return modelregistry.Missing("provider")
			}
			p.Generation++
			delete(c.ProviderSecrets, p.ID)
			return nil
		})
	})
	mux.HandleFunc("GET /oauth/callback", s.oauthCallback)
}

func oauthName(protocol string) string {
	if protocol == "antigravity" {
		return "google-antigravity"
	}
	return protocol
}

func (s *server) oauthLogin(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ProviderID string `json:"provider_id"`
		Provider   string `json:"-"`
		Method     string `json:"method"`
		Token      string `json:"token"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	cfg := s.readConfig(w)
	if cfg == nil {
		return
	}
	p := cfg.ModelRegistry.Provider(input.ProviderID)
	if p == nil || p.AuthType != "oauth" {
		problem(w, 404, "provider_not_found")
		return
	}
	input.Provider = oauthName(p.Protocol)
	match, version := r.Header.Get("If-Match"), r.URL.Query().Get("expected_version")
	if match == "" && version == "" {
		problem(w, 428, "config_revision_required")
		return
	}
	if match != "" && match != w.Header().Get("ETag") || version != "" && version != strconv.FormatUint(cfg.Revision, 10) {
		problem(w, 412, "config_changed")
		return
	}
	if credential.PassphraseProvider() != "" && !credential.CanEncrypt() {
		problem(w, http.StatusConflict, "credential_store_locked")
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
		s.applyConfig(w, r, func(c *config.Config) error {
			return storeAccountGrant(c, p.ID, p.Generation, cred)
		})
		return
	}
	flow := &externalFlow{
		FlowID: rand.Text(), Provider: input.Provider, ProviderID: p.ID, generation: p.Generation, actor: principalFrom(r).Device.ID, Method: input.Method,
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
	if !s.flows.add(flow) {
		s.problemDetail(
			w,
			http.StatusTooManyRequests,
			"too_many_login_flows",
			"Wait for an existing login flow to expire.",
		)
		return
	}
	flow.mu.Lock()
	view := flow.snapshotLocked()
	flow.mu.Unlock()
	respond(w, http.StatusCreated, view)
}

func (s *server) oauthPoll(w http.ResponseWriter, r *http.Request) {
	flow := s.flows.find(r.PathValue("id"))
	if flow == nil || flow.actor != principalFrom(r).Device.ID || !slices.Contains(oauthMethods[flow.Provider], flow.Method) {
		s.problemDetail(w, http.StatusNotFound, "flow_not_found", "The login flow could not be found.")
		return
	}
	flow.mu.Lock()
	if flow.Status == "pending" && time.Now().After(flow.ExpiresAt) {
		flow.Status = "expired"
	}
	shouldPoll := r.Method == http.MethodPost && flow.Method == "device_code" && flow.Status == "pending" &&
		!flow.polling && !time.Now().Before(flow.nextPoll)
	var providerName, remoteID, userCode string
	if shouldPoll {
		flow.polling = true
		flow.nextPoll = time.Now().Add(time.Duration(flow.Interval) * time.Second)
		providerName, remoteID, userCode = flow.Provider, flow.remoteID, flow.UserCode
		flow.mu.Unlock()
	} else {
		view := flow.snapshotLocked()
		flow.mu.Unlock()
		respond(w, http.StatusOK, view)
		return
	}

	cred, err := pollDeviceCodeOnce(oauthProvider(providerName), remoteID, userCode)
	if err == nil && cred != nil && providerName == "google-antigravity" && cred.ProjectID == "" {
		projectID, pErr := fetchAntigravityProjectID(cred.AccessToken)
		if pErr != nil {
			err = pErr
			cred = nil
		} else {
			cred.ProjectID = projectID
		}
	}

	flow.mu.Lock()
	flow.polling = false
	if flow.Status == "pending" {
		if err != nil && !strings.Contains(strings.ToLower(err.Error()), "pending") {
			flow.Status = "error"
			flow.Error = s.oauthDetail(err)
		}
		if err == nil && cred != nil {
			s.completeOAuth(flow, cred)
		}
	}
	view := flow.snapshotLocked()
	flow.mu.Unlock()
	respond(w, http.StatusOK, view)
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
	if flow.Method != "browser" || flow.Status != "pending" || time.Now().After(flow.ExpiresAt) ||
		!equalSecret(state, flow.state) {
		flow.mu.Unlock()
		s.problemDetail(w, http.StatusBadRequest, "invalid_oauth_state", "The OAuth state is invalid or expired.")
		return
	}
	flow.state = ""
	providerName, verifier, redirect := flow.Provider, flow.verifier, flow.redirect
	flow.verifier = ""
	code := r.URL.Query().Get("code")
	if code == "" {
		flow.Status = "error"
		flow.mu.Unlock()
		s.problemDetail(
			w,
			http.StatusBadRequest,
			"oauth_code_missing",
			"The provider did not return an authorization code.",
		)
		return
	}
	flow.mu.Unlock()

	cred, err := exchangeCodeForTokens(oauthProvider(providerName), code, verifier, redirect)
	if err == nil && cred != nil && providerName == "google-antigravity" && cred.ProjectID == "" {
		projectID, pErr := fetchAntigravityProjectID(cred.AccessToken)
		if pErr != nil {
			err = pErr
			cred = nil
		} else {
			cred.ProjectID = projectID
		}
	}

	flow.mu.Lock()
	if err != nil || cred == nil {
		if flow.Status == "pending" {
			flow.Status = "error"
			flow.Error = s.oauthDetail(err)
		}
		errMsg := flow.Error
		flow.mu.Unlock()
		s.problemDetail(w, http.StatusBadGateway, "oauth_exchange_failed", errMsg)
		return
	}
	if flow.Status != "pending" {
		flow.mu.Unlock()
		s.problemDetail(w, http.StatusBadRequest, "invalid_oauth_state", "The OAuth state is invalid or expired.")
		return
	}
	s.completeOAuth(flow, cred)
	failed := flow.Status == "error"
	flow.mu.Unlock()
	if failed {
		s.problemDetail(w, http.StatusInternalServerError, "credential_write_failed", "Could not store the credential.")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte("PicoBot sign-in completed. Return to PicoBot."))
}

func storeAccountGrant(cfg *config.Config, id string, generation uint64, cred *auth.AuthCredential) error {
	p := cfg.ModelRegistry.Provider(id)
	if p == nil || p.Generation != generation || p.AuthType != "oauth" || oauthName(p.Protocol) != cred.Provider {
		return modelregistry.Conflict("authorization_target_changed", nil)
	}
	secret, err := auth.ProtectGrant(cred)
	if err != nil {
		return &modelregistry.Problem{Status: 409, Code: "credential_store_unavailable"}
	}
	if cfg.ProviderSecrets == nil {
		cfg.ProviderSecrets = map[string]config.ProviderSecret{}
	}
	cfg.ProviderSecrets[id] = secret
	p.Generation++
	return nil
}

func (s *server) completeOAuth(flow *externalFlow, cred *auth.AuthCredential) {
	flow.Status = "error"
	flow.Error = "authorization_target_changed"
	if cred == nil || time.Now().After(flow.ExpiresAt) {
		return
	}
	if s.devices != nil {
		for _, d := range s.devices.list() {
			if d.ID == flow.actor && (d.RevokedAt != nil || !hasScope(d, "admin")) {
				return
			}
		}
	}
	cred.Provider, cred.AuthMethod = flow.Provider, "oauth"
	c := &s.config
	c.mu.Lock()
	defer c.mu.Unlock()
	data, sec, err := c.snapshot()
	if err != nil {
		return
	}
	cfg, err := config.ParseControlConfigSnapshot(s.config.path, data, sec)
	if err != nil {
		return
	}
	if err = storeAccountGrant(cfg, flow.ProviderID, flow.generation, cred); err != nil {
		var issue *modelregistry.Problem
		if errors.As(err, &issue) && issue.Code != "" {
			flow.Error = issue.Code
		}
		return
	}
	if err = s.commitCandidate(cfg, config.ConfigSnapshot{Data: data, Security: sec}); err != nil {
		flow.Error = "credential_write_failed"
		return
	}
	flow.Status = "success"
	flow.Error = ""
}

func (s *server) oauthDetail(err error) string {
	return "The authorization request failed. Please try again."
}
