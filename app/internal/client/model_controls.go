package client

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sync"

	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

// ChatModelSnapshot holds the accounts, models, default model, global security
// policy, and current session overrides needed by the chat model picker.
type ChatModelSnapshot struct {
	Accounts       []protocol.AccountView
	Models         []protocol.ModelView
	DefaultModel   string
	HasDefault     bool
	SecurityPolicy protocol.SecurityPolicyState
	PolicyETag     string
	HasPolicy      bool
	Session        protocol.SessionSettings
	HasSession     bool
	Warnings       []error
}

func isExpectedAuxiliaryError(err error) bool {
	apiErr, ok := errors.AsType[*APIError](err)
	return ok && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusForbidden)
}

func (c *GatewayClient) ChatModelState(ctx context.Context, chatID string) (ChatModelSnapshot, error) {
	reqCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)

	var snap ChatModelSnapshot
	var mu sync.Mutex
	recordWarning := func(endpoint string, err error) {
		if err == nil || reqCtx.Err() != nil {
			return
		}
		wrapped := fmt.Errorf("chat model state %s: %w", endpoint, err)
		if !isExpectedAuxiliaryError(err) {
			log.Printf("PicoBot %v", wrapped)
		}
		mu.Lock()
		snap.Warnings = append(snap.Warnings, wrapped)
		mu.Unlock()
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		var accounts []protocol.AccountView
		if _, err := c.Request(reqCtx, http.MethodGet, "/v1/providers", nil, &accounts, ""); err != nil {
			cancel(err)
			return
		}
		mu.Lock()
		snap.Accounts = accounts
		mu.Unlock()
	})
	wg.Go(func() {
		var models []protocol.ModelView
		if _, err := c.Request(reqCtx, http.MethodGet, "/v1/models", nil, &models, ""); err != nil {
			cancel(err)
			return
		}
		mu.Lock()
		snap.Models = models
		mu.Unlock()
	})
	wg.Go(func() {
		var chain struct {
			DefaultModel string `json:"default_model"`
		}
		if _, err := c.Request(reqCtx, http.MethodGet, "/v1/models/default-chain", nil, &chain, ""); err != nil {
			recordWarning("/v1/models/default-chain", err)
			return
		}
		mu.Lock()
		snap.DefaultModel = chain.DefaultModel
		snap.HasDefault = true
		mu.Unlock()
	})
	wg.Go(func() {
		var policy protocol.SecurityPolicyState
		tag, err := c.Request(reqCtx, http.MethodGet, protocol.SecurityPolicyRoute, nil, &policy, "")
		if err != nil {
			recordWarning(protocol.SecurityPolicyRoute, err)
			return
		}
		mu.Lock()
		snap.SecurityPolicy = policy
		snap.PolicyETag = tag
		snap.HasPolicy = true
		mu.Unlock()
	})
	if chatID != "" {
		wg.Go(func() {
			route := withQuery(protocol.ChatSettingsRoute, url.Values{protocol.ChatIDQuery: {chatID}})
			var session protocol.SessionSettings
			if _, err := c.Request(reqCtx, http.MethodGet, route, nil, &session, ""); err != nil {
				recordWarning(protocol.ChatSettingsRoute, err)
				return
			}
			mu.Lock()
			snap.Session = session
			snap.HasSession = true
			mu.Unlock()
		})
	}
	wg.Wait()
	if err := context.Cause(reqCtx); err != nil {
		return ChatModelSnapshot{}, err
	}
	return snap, nil
}

func (c *GatewayClient) SessionSettings(ctx context.Context, chatID string) (protocol.SessionSettings, error) {
	var out protocol.SessionSettings
	route := withQuery(protocol.ChatSettingsRoute, url.Values{protocol.ChatIDQuery: {chatID}})
	_, err := c.Request(ctx, http.MethodGet, route, nil, &out, "")
	return out, err
}

func (c *GatewayClient) UpdateSessionSettings(ctx context.Context, chatID string, patch protocol.SessionSettingsPatch) (protocol.SessionSettings, error) {
	var out protocol.SessionSettings
	route := withQuery(protocol.ChatSettingsRoute, url.Values{protocol.ChatIDQuery: {chatID}})
	_, err := c.Request(ctx, http.MethodPatch, route, patch, &out, "")
	return out, err
}

func (c *GatewayClient) UpdateSecurityPolicy(ctx context.Context, policy, etag string) error {
	if etag == "" {
		var cur protocol.SecurityPolicyState
		var err error
		etag, err = c.Request(ctx, http.MethodGet, protocol.SecurityPolicyRoute, nil, &cur, "")
		if err != nil {
			return err
		}
	}
	return c.ApplySettings(ctx, http.MethodPut, "security/policy", protocol.SecurityPolicyInput{Policy: policy}, etag)
}
