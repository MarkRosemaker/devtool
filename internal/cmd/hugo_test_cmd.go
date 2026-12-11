package cmd

import (
	"errors"
	"fmt"

	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// runHugoTestCmd builds the example site of the Hugo repository it stands in.
// One with no example site passes, as a Go package with no tests does.
func runHugoTestCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s hugo test takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	// The Hugo it installs has to be the one the build finds.
	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	pct, err := local.HugoTest(ctx, ".", maintain.SystemTools{})
	if errors.Is(err, local.ErrNoExampleSite) {
		fmt.Println(err) //nolint:forbidigo

		return nil
	} else if err != nil {
		return err
	}

	fmt.Printf("the example site builds, using %.1f%% of the templates\n", pct) //nolint:forbidigo

	return nil
}
