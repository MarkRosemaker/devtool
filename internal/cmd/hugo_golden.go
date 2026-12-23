package cmd

import (
	"errors"
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// runHugoGoldenCmd writes the golden output of the Hugo repository it stands
// in. One with no example site has none to write, and passes.
func runHugoGoldenCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo golden takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	// The Hugo it installs has to be the one the build finds.
	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	if err := local.HugoGolden(ctx, ".", maintain.SystemTools{}); errors.Is(err, local.ErrNoExampleSite) {
		fmt.Println(err) //nolint:forbidigo

		return nil
	} else if err != nil {
		return err
	}

	return nil
}
