package cmd

import (
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// runHugoDepsCmd moves the modules of the Hugo repository it stands in to
// their latest versions.
func runHugoDepsCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo deps takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	return local.HugoDeps(ctx, ".", maintain.SystemTools{})
}
