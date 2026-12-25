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
	enc, err := config.ProtectProviderCredential(pass, string(data))
	if err != nil {
		return config.ProviderSecret{}, errors.New("credential_store_unavailable")
	}
	return config.ProviderSecret{OAuth: enc}, nil
}

func parseOAuthGrant(s *config.SecureString) *AuthCredential {
	if s == nil {
		return nil
	}
	var c AuthCredential
	if json.Unmarshal([]byte(s.String()), &c) != nil || strings.TrimSpace(c.AccessToken) == "" {
		return nil
	}
	return &c
}

func AccountGrant(a *config.RuntimeAccount) *AuthCredential {
	if a == nil {
		return nil
	}
	return parseOAuthGrant(a.GetOAuth())
}

var (
	accountRefresh      sync.Map
	accountRefreshToken = RefreshAccessToken
)

const accountCommitCASRetries = 3

// AccountTokenSource refreshes at most once per account and verifies the
// binding immediately before writing a grant returned by the external service.
func AccountTokenSource(a *config.RuntimeAccount, provider string) func() (string, string, error) {
	return func() (string, string, error) {
		if a == nil {
			return "", "", errors.New("missing OAuth account")
		}
		if grant := AccountGrant(a); grant != nil && !grant.NeedsRefresh() && !grant.IsExpired() {
			return accountTokenResult(grant, provider)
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
			if strings.TrimSpace(a.ConfigPath) == "" {
				return "", "", errors.New("missing config path for OAuth refresh")
			}
			pair, cfg, p, diskOAuth, diskGrant, err := readVerifiedAccountOAuth(a, provider)
			if err != nil {
				return "", "", err
			}
			grant = diskGrant
			if !grant.NeedsRefresh() {
				a.SetOAuth(diskOAuth)
			} else {
				o := OpenAIOAuthConfig()
				if provider == "antigravity" {
					o = GoogleAntigravityOAuthConfig()
				} else if provider != "openai" {
					return "", "", errors.New("account requires authorization")
				}
				fresh, err := accountRefreshToken(grant, o)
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
				if fresh.Email == "" {
					fresh.Email = grant.Email
				}
				binding, err := ProtectGrant(fresh)
				if err != nil {
					return "", "", err
				}
				freshJSON, err := json.Marshal(fresh)
				if err != nil {
					return "", "", err
				}
				committed := false
				for attempt := 0; attempt <= accountCommitCASRetries; attempt++ {
					if attempt > 0 {
						pair, cfg, p, _, _, err = readVerifiedAccountOAuth(a, provider)
						if err != nil {
							return "", "", err
						}
					}
					if cfg.ProviderSecrets == nil {
						cfg.ProviderSecrets = map[string]config.ProviderSecret{}
					}
					cfg.ProviderSecrets[p.ID] = binding
					if _, err = config.CommitConfig(a.ConfigPath, cfg, &pair); err == nil {
						committed = true
						break
					}
					if !errors.Is(err, config.ErrConfigChanged) {
						return "", "", errors.New("account changed while refreshing")
					}
				}
				if !committed {
					return "", "", errors.New("account changed while refreshing")
				}
				a.SetOAuth(config.NewSecureString(string(freshJSON)))
				grant = fresh
			}
		}
		if grant.IsExpired() {
			return "", "", errors.New("account authorization expired")
		}
		return accountTokenResult(grant, provider)
	}
}

func readVerifiedAccountOAuth(
	a *config.RuntimeAccount,
	provider string,
) (config.ConfigSnapshot, *config.Config, *config.ProviderAccount, *config.SecureString, *AuthCredential, error) {
	pair, err := config.ReadConfigSnapshot(a.ConfigPath)
	if err != nil {
		return config.ConfigSnapshot{}, nil, nil, nil, nil, errors.New("cannot read authorization")
	}
	cfg, err := config.ParseControlConfigSnapshot(a.ConfigPath, pair.Data, pair.Security)
	if err != nil {
		return config.ConfigSnapshot{}, nil, nil, nil, nil, errors.New("cannot read authorization")
	}
	p := cfg.ModelRegistry.Provider(a.ID)
	if p == nil || p.Generation != a.Generation || p.AuthType != "oauth" || p.Protocol != provider {
		return config.ConfigSnapshot{}, nil, nil, nil, nil, errors.New("account changed")
	}
	diskOAuth := cfg.RegistryOAuth(p.ID)
	diskGrant := parseOAuthGrant(diskOAuth)
	if diskGrant == nil {
		return config.ConfigSnapshot{}, nil, nil, nil, nil, errors.New("account signed out")
	}
	return pair, cfg, p, diskOAuth, diskGrant, nil
}

func accountTokenResult(grant *AuthCredential, provider string) (string, string, error) {
	id := grant.AccountID
	if provider == "antigravity" {
		id = grant.ProjectID
	}
	return grant.AccessToken, id, nil
}
