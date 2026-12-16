package cmd

import (
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/spf13/cobra"
)

// runHugoFixCmd rewrites what Hugo deprecated in the templates of the Hugo
// repository it stands in.
func runHugoFixCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo fix takes no arguments, got %q", name, args[0])
	}

	return local.HugoFix(cmd.Context(), ".")
}
