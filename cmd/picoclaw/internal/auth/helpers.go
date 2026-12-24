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
	"github.com/sipeed/picoclaw/pkg/credential"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
	oauthprovider "github.com/sipeed/picoclaw/pkg/providers/oauth"
)

func authLoginCmd(id string, useDeviceCode, useSetupToken, noBrowser bool) error {
	cfg, err := internal.LoadConfig()
	if err != nil {
		return err
	}
	p := cfg.ModelRegistry.Provider(id)
	if p == nil || p.AuthType != "oauth" {
		return errors.New("provide the ID of an OAuth account from picoclaw model")
	}
	if !credential.CanEncrypt() {
		return errors.New("set up the Gateway credential store first")
	}
	ctx := context.Background()
	manager, err := internal.OpenManagement(ctx, internal.GetConfigPath())
	if err != nil {
		return err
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
	_, err = manager.Do(ctx, "POST", "oauth/grant", map[string]any{"provider_id": p.ID, "generation": p.Generation, "grant": grant}, nil)
	if err == nil {
		fmt.Println("Signed in:", p.Name, p.ID)
	}
	return err
}

func authLogoutCmd(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("provider account ID required")
	}
	m, err := internal.OpenManagement(context.Background(), internal.GetConfigPath())
	if err != nil {
		return err
	}
	_, err = m.Do(context.Background(), "POST", "oauth/logout", map[string]string{"provider_id": id}, nil)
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
