package model

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
)

const defaultAliasName = "Custom"

func newAddCommand() *cobra.Command {
	var opt addOptions
	cmd := &cobra.Command{Use: "add", Short: "Add a disabled model to a provider account", Args: cobra.NoArgs,
		Long: `Add a model by upstream ID. Supply --provider-id to use an existing account.
For a new account provide --api-base. Read keys from PICOCLAW_MODEL_API_KEY
or explicitly select --no-auth for a keyless custom endpoint.
Without --model, refresh the new account and pick a registered ID from the catalog.
New models start disabled. Review discovered capabilities, enable the model and select its ID separately.`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			opt.ctx = cmd.Context()
			opt.stdin = cmd.InOrStdin()
			opt.stdout = cmd.OutOrStdout()
			if opt.providerID == "" && !opt.noAuth {
				opt.apiKey = os.Getenv("PICOCLAW_MODEL_API_KEY")
			}
			return runAdd(opt)
		}}
	cmd.Flags().StringVar(&opt.providerID, "provider-id", "", "Existing provider account ID")
	cmd.Flags().StringVarP(&opt.apiBase, "api-base", "b", "", "Base URL for a new OpenAI-compatible account")
	cmd.Flags().StringVarP(&opt.modelID, "model", "m", "", "Case-sensitive upstream model ID")
	cmd.Flags().StringVarP(&opt.alias, "name", "n", defaultAliasName, "Display name")
	cmd.Flags().BoolVar(&opt.noAuth, "no-auth", false, "Use a provider explicitly supporting no authentication")
	return cmd
}

type addOptions struct {
	ctx        context.Context
	providerID string
	noAuth     bool
	apiBase    string
	apiKey     string
	modelID    string
	alias      string
	stdin      io.Reader
	stdout     io.Writer
}

func runAdd(opt addOptions) error {
	if opt.alias == "" {
		opt.alias = defaultAliasName
	}

	ctx := opt.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	manager, err := internal.OpenManagement(ctx, internal.GetConfigPath())
	if err != nil {
		return err
	}
	defer manager.Close()
	if opt.providerID != "" && (opt.noAuth || opt.apiBase != "" || opt.apiKey != "") {
		return fmt.Errorf("edit credentials and endpoints on the provider account separately")
	}
	if opt.providerID != "" && opt.modelID == "" {
		return fmt.Errorf("--model is required with --provider-id")
	}
	if opt.providerID == "" {
		u, err := url.Parse(opt.apiBase)
		if err != nil || u.User != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.Scheme != "https" && u.Scheme != "http" {
			return fmt.Errorf("provide a valid --api-base without credentials or query")
		}
		if opt.noAuth && opt.apiKey != "" {
			return fmt.Errorf("cannot combine --no-auth with an API key")
		}
		if !opt.noAuth && opt.apiKey == "" {
			return fmt.Errorf("set PICOCLAW_MODEL_API_KEY or choose --no-auth")
		}
	}
	selected := strings.TrimSpace(opt.modelID)
	pid := opt.providerID
	if pid == "" {
		account := map[string]any{"name": opt.alias, "api_base": opt.apiBase, "protocol": "openai"}
		if opt.noAuth {
			account["auth_type"] = "none"
		} else {
			account["key_action"] = "replace"
			account["api_keys"] = []string{opt.apiKey}
		}
		pid, err = manager.Do(ctx, "POST", "providers", account, nil)
		if err != nil {
			return err
		}
	}
	if selected == "" {
		fmt.Fprintln(opt.stdout, "Created provider", pid)
		if _, err := manager.Do(ctx, "POST", "providers/"+url.PathEscape(pid)+"/refresh", nil, nil); err != nil {
			return err
		}
		var models []modelregistry.ModelView
		if _, err := manager.Do(ctx, "GET", "models/catalog?provider_id="+url.QueryEscape(pid), nil, &models); err != nil {
			return err
		}
		if len(models) == 0 {
			return fmt.Errorf("no models returned for account %s", pid)
		}
		entries := make([]modelEntry, 0, len(models))
		for _, m := range models {
			entries = append(entries, modelEntry{ID: m.ID, Name: m.UpstreamID})
		}
		mid, err := pickModel(opt.stdin, opt.stdout, entries)
		if err != nil {
			return err
		}
		fmt.Fprintf(opt.stdout, "Selected model ID %s. New catalog models are disabled.\n", mid)
		return nil
	}
	mid, err := manager.Do(ctx, "POST", "providers/"+url.PathEscape(pid)+"/models", map[string]string{"name": opt.alias, "upstream_id": strings.TrimSpace(selected)}, nil)
	if err != nil {
		return err
	}
	fmt.Fprintf(opt.stdout, "Added disabled model %s (%s) under %s\n", mid, selected, pid)
	return nil
}

type modelEntry struct{ ID, Name string }

func pickModel(stdin io.Reader, stdout io.Writer, entries []modelEntry) (string, error) {
	fmt.Fprintf(stdout, "\n%d model(s) available:\n", len(entries))
	for i, m := range entries {
		line := m.ID
		if m.Name != "" && m.Name != m.ID {
			line = fmt.Sprintf("%s (%s)", m.ID, m.Name)
		}
		fmt.Fprintf(stdout, "  %3d) %s\n", i+1, line)
	}

	scanner := bufio.NewScanner(stdin)
	for {
		fmt.Fprint(stdout, "Pick a model (number or id): ")
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return "", fmt.Errorf("read input: %w", err)
			}
			return "", fmt.Errorf("no selection provided")
		}
		text := strings.TrimSpace(scanner.Text())
		if text == "" {
			continue
		}
		if idx, err := strconv.Atoi(text); err == nil {
			if idx < 1 || idx > len(entries) {
				fmt.Fprintf(stdout, "Out of range. Enter 1-%d.\n", len(entries))
				continue
			}
			return entries[idx-1].ID, nil
		}
		for _, m := range entries {
			if m.ID == text {
				return m.ID, nil
			}
		}
		fmt.Fprintln(stdout, "Not a valid number or model id; try again.")
	}
}
