package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/modelregistry"
)

func NewModelCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "model [model-id]",
		Short: "Show or change the default model",
		Long:  "List account-scoped model IDs or select an enabled chat model. Use clear to remove the default and its fallback chain.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			configPath := internal.GetConfigPath()

			// Load current config
			cfg, err := config.LoadConfig(configPath)
			if err != nil {
				return fmt.Errorf("failed to load config: %w", err)
			}

			if len(args) == 0 {
				// Show current default model
				showCurrentModel(cfg)
				return nil
			}

			// Set new default model
			modelName := args[0]
			return setDefaultModelWithContext(cmd.Context(), configPath, cfg, modelName)
		},
	}

	cmd.AddCommand(newAddCommand(), newProviderCommand(), newKeysCommand())
	cmd.AddCommand(&cobra.Command{
		Use:         "info model-id",
		Annotations: map[string]string{"output": "json"},
		Short:       "Show discovered metadata, capability sources and effective parameters", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := config.LoadConfig(internal.GetConfigPath())
			if err != nil {
				return err
			}
			for _, view := range modelregistry.Models(cfg, "", "") {
				if view.ID == args[0] {
					enc := json.NewEncoder(cmd.OutOrStdout())
					enc.SetIndent("", "  ")
					return enc.Encode(view)
				}
			}
			return modelregistry.Missing("model")
		},
	})
	cmd.AddCommand(&cobra.Command{
		Use: "refresh provider-id", Short: "Refresh one provider catalog, keeping new models disabled", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := internal.OpenManagement(cmd.Context(), internal.GetConfigPath())
			if err != nil {
				return err
			}
			_, err = m.Do(cmd.Context(), "POST", "providers/"+url.PathEscape(args[0])+"/refresh", nil, nil)
			return err
		},
	})
	for _, action := range []string{"enable", "disable", "discover", "clear"} {
		args := cobra.ExactArgs(1)
		use := action + " model-id"
		if action == "clear" {
			args = cobra.NoArgs
			use = "clear"
		}
		cmd.AddCommand(&cobra.Command{Use: use, Args: args, RunE: func(cmd *cobra.Command, a []string) error {
			m, err := internal.OpenManagement(cmd.Context(), internal.GetConfigPath())
			if err != nil {
				return err
			}
			switch action {
			case "clear":
				_, err = m.Do(cmd.Context(), "PUT", "models/default-chain", map[string]any{"default_model": "", "fallback_chain": []string{}}, nil)
			case "discover":
				_, err = m.Do(cmd.Context(), "POST", "models/by-id/"+url.PathEscape(a[0])+"/discover", nil, nil)
			default:
				_, err = m.Do(cmd.Context(), "PATCH", "models/by-id/"+url.PathEscape(a[0]), map[string]bool{"enabled": action == "enable"}, nil)
			}
			return err
		}})
	}

	return cmd
}

func showCurrentModel(cfg *config.Config) {
	defaultModel := cfg.Agents.Defaults.ModelName

	if defaultModel == "" {
		fmt.Println("No default model is currently set.")
		fmt.Println("\nAvailable models in your config:")
		listAvailableModels(cfg)
	} else {
		fmt.Printf("Current default model: %s\n", defaultModel)
		fmt.Println("\nAvailable models in your config:")
		listAvailableModels(cfg)
	}

}

func listAvailableModels(cfg *config.Config) {
	models := modelregistry.Models(cfg, "", "")
	if len(models) == 0 {
		fmt.Println("  No models configured")
	}
	for _, m := range models {
		marker := "  "
		if cfg.Agents.Defaults.ModelName == m.ID {
			marker = "> "
		}
		state := "disabled"
		if m.Enabled {
			state = strings.Join(m.Eligible, ",")
			if state == "" {
				state = "no eligible purposes"
			}
		}
		fmt.Printf("%s- %s (%s / %s, %s)\n", marker, m.ID, m.ProviderName, m.UpstreamID, state)
	}
	for _, p := range modelregistry.Accounts(cfg) {
		fmt.Printf("  %s   %s (%s)\n", p.ID, p.Name, p.Protocol)
	}
}

func setDefaultModel(path string, cfg *config.Config, id string) error {
	return setDefaultModelWithContext(context.Background(), path, cfg, id)
}

func setDefaultModelWithContext(ctx context.Context, path string, cfg *config.Config, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	manager, err := internal.OpenManagement(ctx, path)
	if err != nil {
		return err
	}
	defer manager.Close()
	if _, err = manager.Do(ctx, "POST", "models/default", map[string]string{"model_id": id}, nil); err != nil {
		return err
	}
	fmt.Printf("Default model changed from '%s' to '%s'\n", formatModelName(cfg.Agents.Defaults.ModelName), id)
	return nil
}

func newKeysCommand() *cobra.Command {
	var clear bool
	cmd := &cobra.Command{
		Use: "keys provider-id", Short: "Replace account keys from PICOCLAW_MODEL_API_KEY or clear the group", Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			in := map[string]any{"key_action": "clear"}
			if !clear {
				key := strings.TrimSpace(os.Getenv("PICOCLAW_MODEL_API_KEY"))
				if key == "" {
					return fmt.Errorf("set PICOCLAW_MODEL_API_KEY or use --clear")
				}
				in = map[string]any{"key_action": "replace", "api_keys": []string{key}}
			}
			m, err := internal.OpenManagement(cmd.Context(), internal.GetConfigPath())
			if err != nil {
				return err
			}
			_, err = m.Do(cmd.Context(), "PATCH", "providers/"+url.PathEscape(args[0]), in, nil)
			return err
		},
	}
	cmd.Flags().BoolVar(&clear, "clear", false, "Explicitly remove the entire key group")
	return cmd
}

func newProviderCommand() *cobra.Command {
	var method, base string
	cmd := &cobra.Command{Use: "provider name protocol", Short: "Create an empty provider account", Args: cobra.ExactArgs(2), RunE: func(cmd *cobra.Command, a []string) error {
		m, err := internal.OpenManagement(cmd.Context(), internal.GetConfigPath())
		if err != nil {
			return err
		}
		pid, err := m.Do(cmd.Context(), "POST", "providers", map[string]string{"name": a[0], "protocol": a[1], "api_base": base, "auth_type": method}, nil)
		if err == nil {
			fmt.Fprintln(cmd.OutOrStdout(), pid)
		}
		return err
	}}
	cmd.Flags().StringVar(&method, "auth", "api_key", "api_key, none or oauth")
	cmd.Flags().StringVar(&base, "api-base", "", "API base")
	return cmd
}

func formatModelName(name string) string {
	if name == "" {
		return "(none)"
	}
	return name
}
