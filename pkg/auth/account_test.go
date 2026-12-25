package auth

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/config"
)

func setupOAuthAccountFixture(t *testing.T, cred *AuthCredential, modelEnabled bool) (string, *config.Config, *config.RuntimeAccount) {
	t.Helper()
	t.Setenv("PICOCLAW_KEY_PASSPHRASE", "")
	path := filepath.Join(t.TempDir(), "config.json")
	cfg := config.DefaultConfig()
	cfg.ModelRegistry.Providers = []config.ProviderAccount{
		{
			ID:         "p_oauth",
			Name:       "OpenAI OAuth",
			Protocol:   "openai",
			APIBase:    "https://api.openai.com/v1",
			AuthType:   "oauth",
			Generation: 1,
		},
	}
	cfg.ModelRegistry.Models = []config.RegisteredModel{
		{
			ID:         "m_oauth",
			ProviderID: "p_oauth",
			UpstreamID: "gpt-5.3-codex",
			Name:       "Codex",
			Enabled:    modelEnabled,
			Upstream:   config.PurposeEvidence{config.PurposeChat: true},
		},
	}
	binding, err := ProtectGrant(cred)
	if err != nil {
		t.Fatalf("ProtectGrant: %v", err)
	}
	cfg.ProviderSecrets = map[string]config.ProviderSecret{"p_oauth": binding}
	if err := config.SaveConfig(path, cfg); err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	loaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	var acct *config.RuntimeAccount
	if modelEnabled {
		mc, err := loaded.GetModelConfig("m_oauth")
		if err != nil {
			t.Fatalf("GetModelConfig: %v", err)
		}
		acct = mc.Account
	} else {
		raw, _ := json.Marshal(cred)
		acct = &config.RuntimeAccount{
			ID:         "p_oauth",
			Generation: 1,
			ConfigPath: path,
			Revision:   loaded.Revision,
			OAuth:      config.NewSecureString(string(raw)),
		}
	}
	return path, loaded, acct
}

func stubAccountRefresh(t *testing.T, fn func(*AuthCredential, OAuthProviderConfig) (*AuthCredential, error)) {
	t.Helper()
	prev := accountRefreshToken
	accountRefreshToken = fn
	t.Cleanup(func() { accountRefreshToken = prev })
}

func TestAccountTokenSourceConcurrentRefreshUpdatesMemoryCache(t *testing.T) {
	expired := &AuthCredential{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		AccountID:    "acct-1",
		ExpiresAt:    time.Now().Add(-time.Minute),
		Provider:     "openai",
		AuthMethod:   "oauth",
	}
	path, _, acct := setupOAuthAccountFixture(t, expired, true)

	var refreshCalls atomic.Int32
	stubAccountRefresh(t, func(cred *AuthCredential, _ OAuthProviderConfig) (*AuthCredential, error) {
		refreshCalls.Add(1)
		time.Sleep(20 * time.Millisecond)
		return &AuthCredential{
			AccessToken:  "fresh-access",
			RefreshToken: "rotated-refresh",
			AccountID:    cred.AccountID,
			ExpiresAt:    time.Now().Add(time.Hour),
			Provider:     "openai",
			AuthMethod:   "oauth",
		}, nil
	})

	source := AccountTokenSource(acct, "openai")
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for range workers {
		wg.Go(func() {
			tok, id, err := source()
			if err != nil {
				errs <- err
				return
			}
			if tok != "fresh-access" || id != "acct-1" {
				t.Errorf("got (%q, %q), want (fresh-access, acct-1)", tok, id)
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent refresh failed: %v", err)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("refresh calls = %d, want 1", refreshCalls.Load())
	}

	// Verify memory cache was updated: deleting config file must not prevent
	// subsequent token reads from using the cached non-expired grant.
	if got := AccountGrant(acct); got == nil || got.AccessToken != "fresh-access" || got.RefreshToken != "rotated-refresh" {
		t.Fatalf("in-memory account grant not updated: %+v", got)
	}
	reloaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig after refresh: %v", err)
	}
	if !strings.Contains(reloaded.RegistryOAuth("p_oauth").String(), "rotated-refresh") {
		t.Fatal("refreshed grant not persisted on disk")
	}
	// Remove config file to prove subsequent call hits memory cache without disk I/O.
	acct.ConfigPath = filepath.Join(t.TempDir(), "missing.json")
	tok, id, err := source()
	if err != nil || tok != "fresh-access" || id != "acct-1" {
		t.Fatalf("cached token read failed: tok=%q id=%q err=%v", tok, id, err)
	}
	if refreshCalls.Load() != 1 {
		t.Fatalf("unexpected extra refresh: %d", refreshCalls.Load())
	}
}

func TestAccountTokenSourceCASConflictRetriesAndPreservesRotatedToken(t *testing.T) {
	expired := &AuthCredential{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		AccountID:    "acct-cas",
		ExpiresAt:    time.Now().Add(-time.Minute),
		Provider:     "openai",
		AuthMethod:   "oauth",
	}
	path, _, acct := setupOAuthAccountFixture(t, expired, true)

	stubAccountRefresh(t, func(cred *AuthCredential, _ OAuthProviderConfig) (*AuthCredential, error) {
		// Commit an unrelated config change while refresh is in flight to trigger ErrConfigChanged.
		snap, err := config.ReadConfigSnapshot(path)
		if err != nil {
			t.Errorf("ReadConfigSnapshot: %v", err)
			return nil, err
		}
		other, err := config.ParseControlConfigSnapshot(path, snap.Data, snap.Security)
		if err != nil {
			t.Errorf("ParseControlConfigSnapshot: %v", err)
			return nil, err
		}
		other.Gateway.Port = 19999
		if _, err := config.CommitConfig(path, other, &snap); err != nil {
			t.Errorf("concurrent CommitConfig: %v", err)
			return nil, err
		}
		return &AuthCredential{
			AccessToken:  "cas-fresh-access",
			RefreshToken: "cas-rotated-refresh",
			AccountID:    cred.AccountID,
			ExpiresAt:    time.Now().Add(time.Hour),
			Provider:     "openai",
			AuthMethod:   "oauth",
		}, nil
	})

	tok, id, err := AccountTokenSource(acct, "openai")()
	if err != nil {
		t.Fatalf("AccountTokenSource() error = %v", err)
	}
	if tok != "cas-fresh-access" || id != "acct-cas" {
		t.Fatalf("got (%q, %q), want (cas-fresh-access, acct-cas)", tok, id)
	}

	reloaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if reloaded.Gateway.Port != 19999 {
		t.Fatalf("unrelated concurrent edit lost: port = %d, want 19999", reloaded.Gateway.Port)
	}
	if !strings.Contains(reloaded.RegistryOAuth("p_oauth").String(), "cas-rotated-refresh") {
		t.Fatal("rotated refresh token lost after CAS retry")
	}
}

func TestAccountTokenSourceCASConflictAbortsOnLogout(t *testing.T) {
	expired := &AuthCredential{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		AccountID:    "acct-logout",
		ExpiresAt:    time.Now().Add(-time.Minute),
		Provider:     "openai",
		AuthMethod:   "oauth",
	}
	path, _, acct := setupOAuthAccountFixture(t, expired, true)

	stubAccountRefresh(t, func(cred *AuthCredential, _ OAuthProviderConfig) (*AuthCredential, error) {
		snap, err := config.ReadConfigSnapshot(path)
		if err != nil {
			return nil, err
		}
		other, err := config.ParseControlConfigSnapshot(path, snap.Data, snap.Security)
		if err != nil {
			return nil, err
		}
		delete(other.ProviderSecrets, "p_oauth")
		if _, err := config.CommitConfig(path, other, &snap); err != nil {
			return nil, err
		}
		return &AuthCredential{
			AccessToken:  "should-not-commit",
			RefreshToken: "should-not-commit-refresh",
			AccountID:    cred.AccountID,
			ExpiresAt:    time.Now().Add(time.Hour),
			Provider:     "openai",
			AuthMethod:   "oauth",
		}, nil
	})

	if _, _, err := AccountTokenSource(acct, "openai")(); err == nil {
		t.Fatal("expected error when account signed out during refresh")
	}
	reloaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if reloaded.RegistryOAuth("p_oauth") != nil {
		t.Fatal("refresh resurrected a signed-out OAuth grant")
	}
}

func TestAccountTokenSourceWorksWhenAllModelsDisabled(t *testing.T) {
	expired := &AuthCredential{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		AccountID:    "acct-disabled",
		ExpiresAt:    time.Now().Add(-time.Minute),
		Provider:     "openai",
		AuthMethod:   "oauth",
	}
	path, loaded, acct := setupOAuthAccountFixture(t, expired, false)
	if len(loaded.ModelList) != 0 {
		t.Fatalf("expected empty ModelList when all models disabled, got %d", len(loaded.ModelList))
	}

	stubAccountRefresh(t, func(cred *AuthCredential, _ OAuthProviderConfig) (*AuthCredential, error) {
		return &AuthCredential{
			AccessToken:  "disabled-fresh-access",
			RefreshToken: "disabled-rotated-refresh",
			AccountID:    cred.AccountID,
			ExpiresAt:    time.Now().Add(time.Hour),
			Provider:     "openai",
			AuthMethod:   "oauth",
		}, nil
	})

	tok, id, err := AccountTokenSource(acct, "openai")()
	if err != nil {
		t.Fatalf("AccountTokenSource with all models disabled failed: %v", err)
	}
	if tok != "disabled-fresh-access" || id != "acct-disabled" {
		t.Fatalf("got (%q, %q), want (disabled-fresh-access, acct-disabled)", tok, id)
	}
	reloaded, err := config.LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if !strings.Contains(reloaded.RegistryOAuth("p_oauth").String(), "disabled-rotated-refresh") {
		t.Fatal("refreshed grant not persisted when all models disabled")
	}
}

func TestAccountTokenSourceRejectsEmptyConfigPath(t *testing.T) {
	expired := &AuthCredential{
		AccessToken:  "old-access",
		RefreshToken: "old-refresh",
		AccountID:    "acct-empty-path",
		ExpiresAt:    time.Now().Add(-time.Minute),
		Provider:     "openai",
		AuthMethod:   "oauth",
	}
	raw, _ := json.Marshal(expired)
	acct := &config.RuntimeAccount{
		ID:         "p_empty_path",
		Generation: 1,
		ConfigPath: "",
		OAuth:      config.NewSecureString(string(raw)),
	}

	var called atomic.Bool
	stubAccountRefresh(t, func(cred *AuthCredential, _ OAuthProviderConfig) (*AuthCredential, error) {
		called.Store(true)
		return cred, nil
	})

	if _, _, err := AccountTokenSource(acct, "openai")(); err == nil {
		t.Fatal("expected error for empty ConfigPath during refresh")
	}
	if called.Load() {
		t.Fatal("refresh should not run when ConfigPath is empty")
	}
}
