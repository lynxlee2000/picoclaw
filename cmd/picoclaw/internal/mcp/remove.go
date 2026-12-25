package mcp

import (
	"fmt"

	"github.com/spf13/cobra"
)

func newRemoveCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove an MCP server from config",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg, err := loadConfig()
			if err != nil {
				return err
			}

			name := args[0]
			if _, exists := cfg.Tools.MCP.Servers[name]; !exists {
				return fmt.Errorf("MCP server %q not found", name)
			}

			mcpPatch := map[string]any{
				"servers": map[string]any{name: nil},
			}
			if len(cfg.Tools.MCP.Servers) == 1 {
				mcpPatch["servers"] = nil
				mcpPatch["enabled"] = false
			}
			patch := map[string]any{
				"tools": map[string]any{
					"mcp": mcpPatch,
				},
			}
			if err := patchConfig(cmd.Context(), patch); err != nil {
				return err
			}

			fmt.Fprintf(cmd.OutOrStdout(), "✓ MCP server %q removed.\n", name)
			return nil
		},
	}
}
