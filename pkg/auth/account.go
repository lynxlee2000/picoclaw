package auth

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/credential"
)

// Account grants belong to the immutable account ID, never a canonical protocol.
// Keeping them with the other secure bindings makes config rollback atomic.
func ProtectGrant(cred *AuthCredential) (config.ProviderSecret, error) {
	if cred == nil || strings.TrimSpace(cred.AccessToken) == "" {
		return config.ProviderSecret{}, errors.New("empty OAuth grant")
	}
	data, err := json.Marshal(cred)
	if err != nil {
		return config.ProviderSecret{}, err
	}
	pass := credential.PassphraseProvider()
	if pass == "" {
		return config.ProviderSecret{}, errors.New("credential_store_locked")
	}
	enc, err := credential.Encrypt(pass, "", string(data))
	if err != nil {
		return config.ProviderSecret{}, errors.New("credential_store_unavailable")
	}
	return config.ProviderSecret{OAuth: enc}, nil
}

func AccountGrant(a *config.RuntimeAccount) *AuthCredential {
	if a == nil || a.OAuth == nil {
		return nil
	}
	var c AuthCredential
	if json.Unmarshal([]byte(a.OAuth.String()), &c) != nil || strings.TrimSpace(c.AccessToken) == "" {
		return nil
	}
	return &c
}

var accountRefresh sync.Map

// AccountTokenSource refreshes at most once per account and verifies the
// binding immediately before writing a grant returned by the external service.
func AccountTokenSource(a *config.RuntimeAccount, provider string) func() (string, string, error) {
	return func() (string, string, error) {
		if a == nil {
			return "", "", errors.New("missing OAuth account")
		}
		lock, _ := accountRefresh.LoadOrStore(a.ID, &sync.Mutex{})
		mu := lock.(*sync.Mutex)
		mu.Lock()
		defer mu.Unlock()
		grant := AccountGrant(a)
		if grant == nil {
			return "", "", errors.New("account requires authorization")
		}
		if grant.NeedsRefresh() && grant.RefreshToken != "" {
			pair, err := config.ReadConfigSnapshot(a.ConfigPath)
			if err != nil {
				return "", "", errors.New("cannot read authorization")
			}
			cfg, err := config.ParseControlConfigSnapshot(a.ConfigPath, pair.Data, pair.Security)
			if err != nil {
				return "", "", errors.New("cannot read authorization")
			}
			p := cfg.ModelRegistry.Provider(a.ID)
			if p == nil || p.Generation != a.Generation || p.AuthType != "oauth" || p.Protocol != provider {
				return "", "", errors.New("account changed")
			}
			for _, mc := range cfg.ModelList {
				if mc.Account != nil && mc.Account.ID == a.ID {
					grant = AccountGrant(mc.Account)
					break
				}
			}
			if grant == nil {
				return "", "", errors.New("account signed out")
			}
			if grant.NeedsRefresh() {
				o := OpenAIOAuthConfig()
				if provider == "antigravity" {
					o = GoogleAntigravityOAuthConfig()
				} else if provider != "openai" {
					return "", "", errors.New("account requires authorization")
				}
				fresh, err := RefreshAccessToken(grant, o)
				if err != nil {
					return "", "", errors.New("OAuth refresh failed")
				}
				if fresh.RefreshToken == "" {
					fresh.RefreshToken = grant.RefreshToken
				}
				if fresh.AccountID == "" {
					fresh.AccountID = grant.AccountID
				}
				if fresh.ProjectID == "" {
					fresh.ProjectID = grant.ProjectID
				}
				binding, err := ProtectGrant(fresh)
				if err != nil {
					return "", "", err
				}
				cfg.ProviderSecrets[p.ID] = binding
				if _, err = config.CommitConfig(a.ConfigPath, cfg, &pair); err != nil {
					return "", "", errors.New("account changed while refreshing")
				}
				grant = fresh
			}
		}
		if grant.IsExpired() {
			return "", "", errors.New("account authorization expired")
		}
		id := grant.AccountID
		if provider == "antigravity" {
			id = grant.ProjectID
		}
		return grant.AccessToken, id, nil
	}
}
