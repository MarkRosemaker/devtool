package cmd

import "github.com/spf13/cobra"

// runHugoCmd lists the hugo commands, which do the work.
func runHugoCmd(cmd *cobra.Command, _ []string) error {
	return cmd.Help()
}
