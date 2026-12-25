package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"go.mau.fi/util/shlex"

	"github.com/sipeed/picoclaw/cmd/picoclaw/internal"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/controlapi"
)

func newEditCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "edit",
		Short: "Open the PicoClaw config in $EDITOR",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			editor := strings.TrimSpace(os.Getenv("EDITOR"))
			if editor == "" {
				return fmt.Errorf("$EDITOR is not set")
			}

			configPath := internal.GetConfigPath()
			if _, statErr := os.Stat(configPath); errors.Is(statErr, os.ErrNotExist) {
				if err := patchConfig(cmd.Context(), map[string]any{}); err != nil {
					return err
				}
			}

			editorArgs, err := shlex.Split(editor)
			if err != nil {
				return fmt.Errorf("failed to parse $EDITOR: %w", err)
			}
			if len(editorArgs) == 0 {
				return fmt.Errorf("$EDITOR is empty")
			}

			editorArgs = append(editorArgs, configPath)
			process := editorCommand(editorArgs[0], editorArgs[1:]...)
			process.Stdin = cmd.InOrStdin()
			process.Stdout = cmd.OutOrStdout()
			process.Stderr = cmd.ErrOrStderr()

			if err := process.Run(); err != nil {
				return fmt.Errorf("failed to start editor: %w", err)
			}

			// The editor may have left an invalid document behind; report it
			// now, while the user is still in front of the command, instead of
			// failing on the next start.
			return validateEditedConfig()
		},
	}
}

// validateEditedConfig re-reads the config file written by the editor and
// validates MCP server entries using the shared controlapi rules.
func validateEditedConfig() error {
	data, err := os.ReadFile(internal.GetConfigPath())
	if err != nil {
		return fmt.Errorf("failed to read edited config: %w", err)
	}
	var cfg config.Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("edited config is not valid: %w", err)
	}
	if err := controlapi.ValidateMCPReauthorize(&config.Config{}, &cfg); err != nil {
		return fmt.Errorf("edited config is not valid: %w", err)
	}
	return nil
}
