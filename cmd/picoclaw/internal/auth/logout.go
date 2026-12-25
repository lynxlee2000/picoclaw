package auth

import "github.com/spf13/cobra"

func newLogoutCommand() *cobra.Command {
	var provider string

	cmd := &cobra.Command{
		Use:   "logout",
		Short: "Remove stored credentials",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return authLogoutCmd(cmd.Context(), provider)
		},
	}

	cmd.Flags().StringVarP(&provider, "provider", "p", "", "OAuth account ID from picoclaw model")

	_ = cmd.MarkFlagRequired("provider")
	return cmd
}
