package cmd

import (
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// runHugoFixCmd rewrites what Hugo and Dart Sass deprecated in the Hugo
// repository it stands in.
func runHugoFixCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo fix takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	return local.HugoFix(ctx, ".", maintain.SystemTools{})
}
