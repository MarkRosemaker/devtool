package cmd

import (
	"errors"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/review"
	"github.com/spf13/afero"
	"github.com/spf13/cobra"
)

// runReviewedCmd records now as when the repository here was last
// reviewed: devtool reviewed.
func runReviewedCmd(cmd *cobra.Command, _ []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	at, err := review.Stamp(afero.NewBasePathFs(afero.NewOsFs(), cwd), time.Now())
	if err != nil {
		return err
	}

	//nolint:errcheck
	fmt.Fprintf(cmd.OutOrStdout(), "devtool.json says this repository was reviewed at %s: commit it with the review.\n", at.Format(time.RFC3339))

	return nil
}

// runReviewsCmd lists the repositories by when they were last reviewed:
// devtool reviews --config PATH.
func runReviewsCmd(cmd *cobra.Command, _ []string) error {
	path, _ := cmd.Flags().GetString("config")
	if path == "" {
		return errors.New("--config is required: the portfolio's config.json")
	}

	cfg, err := config.Load(path)
	if err != nil {
		return err
	}

	entries := review.List(cfg)

	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	//nolint:errcheck
	fmt.Fprintln(tw, "Reviewed\tRepository")

	for _, e := range entries {
		day := "never"
		if !e.Reviewed.IsZero() {
			day = e.Reviewed.Format(time.DateOnly)
		}

		//nolint:errcheck
		fmt.Fprintf(tw, "%s\t%s\n", day, e.Repo)
	}

	return tw.Flush()
}
