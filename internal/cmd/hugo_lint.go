package cmd

import (
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// runHugoLintCmd lints the templates of the Hugo repository it stands in,
// failing on any problem.
func runHugoLintCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo lint takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	return local.HugoLint(ctx, ".", maintain.SystemTools{})
}
