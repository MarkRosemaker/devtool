package cmd

import (
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// runHugoFmtCmd formats the templates of the Hugo repository it stands in,
// keeping what each renders.
func runHugoFmtCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo fmt takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	return local.HugoFmt(ctx, ".", maintain.SystemTools{})
}
