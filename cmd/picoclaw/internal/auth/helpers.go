package auth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	"github.com/sipeed/picoclaw/pkg/auth"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	oauthprovider "github.com/sipeed/picoclaw/pkg/providers/oauth"
)

func authLoginCmd(ctx context.Context, id string, useDeviceCode, useSetupToken, noBrowser bool) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cfg, err := internal.LoadConfig()
	if err != nil {
		return err
	}
	p := cfg.ModelRegistry.Provider(id)
	if p == nil || p.AuthType != "oauth" {
		return errors.New("provide the ID of an OAuth account from picoclaw model")
	}
	var grant *auth.AuthCredential
	switch p.Protocol {
	case "openai":
		if useDeviceCode {
			grant, err = auth.LoginDeviceCode(auth.OpenAIOAuthConfig())
		} else {
			grant, err = auth.LoginBrowserWithOptions(auth.OpenAIOAuthConfig(), auth.LoginBrowserOptions{NoBrowser: noBrowser})
		}
	case "anthropic":
		if useSetupToken {
			grant, err = auth.LoginSetupToken(os.Stdin)
		} else {
			grant, err = auth.LoginPasteToken("anthropic", os.Stdin)
		}
	case "antigravity":
		grant, err = auth.LoginBrowserWithOptions(auth.GoogleAntigravityOAuthConfig(), auth.LoginBrowserOptions{NoBrowser: noBrowser})
		if err == nil && grant != nil {
			grant.ProjectID, err = oauthprovider.FetchAntigravityProjectID(grant.AccessToken)
		}
	default:
		return errors.New("unsupported OAuth protocol")
	}
	if err != nil || grant == nil {
		return errors.New("authorization failed")
	}
	grant.Provider = p.Protocol
	if p.Protocol == "antigravity" {
		grant.Provider = "google-antigravity"
	}
	// Open management after interactive login completes so the ETag reflects any
	// unrelated configuration changes made while waiting for consent.
	manager, err := internal.OpenManagement(ctx, internal.GetConfigPath())
	if err != nil {
		return err
	}
	defer manager.Close()
	_, err = manager.Do(ctx, "POST", "oauth/grant", map[string]any{"provider_id": p.ID, "generation": p.Generation, "grant": grant}, nil)
	if err == nil {
		fmt.Println("Signed in:", p.Name, p.ID)
	}
	return err
}

func authLogoutCmd(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if strings.TrimSpace(id) == "" {
		return errors.New("provider account ID required")
	}
	m, err := internal.OpenManagement(ctx, internal.GetConfigPath())
	if err != nil {
		return err
	}
	defer m.Close()
	_, err = m.Do(ctx, "POST", "oauth/logout", map[string]string{"provider_id": id}, nil)
	return err
}

func authStatusCmd() error {
	c, err := internal.LoadConfig()
	if err != nil {
		return err
	}
	accounts := modelregistry.Accounts(c)
	if len(accounts) == 0 {
		fmt.Println("No provider accounts configured.")
	}
	for _, p := range accounts {
		status := "not configured"
		if p.Configured {
			status = "configured"
		}
		fmt.Printf("%s  %s (%s)  %s  %s\n", p.ID, p.Name, p.Protocol, p.AuthType, status)
	}
	return nil
}
func authModelsCmd() error {
	c, err := config.LoadConfig(internal.GetConfigPath())
	if err != nil {
		return err
	}
	for _, m := range modelregistry.Models(c, "", "") {
		fmt.Printf("%s  %s / %s  %s\n", m.ID, m.ProviderName, m.UpstreamID, strings.Join(m.Eligible, ", "))
	}
	return nil
}
