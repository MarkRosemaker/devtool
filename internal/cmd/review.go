package cmd

import (
	"errors"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/publish"
	"github.com/MarkRosemaker/devtool/internal/review"
	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/spf13/afero"
	"github.com/spf13/cobra"
)

// runReviewedCmd records today as the day the repository here was last
// reviewed: devtool reviewed.
func runReviewedCmd(cmd *cobra.Command, _ []string) error {
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}

	day, err := review.Stamp(afero.NewBasePathFs(afero.NewOsFs(), cwd), time.Now().UTC())
	if err != nil {
		return err
	}

	//nolint:errcheck
	fmt.Fprintf(cmd.OutOrStdout(), "devtool.json says this repository was reviewed on %s: commit it with the review.\n", day)

	return nil
}

// runReviewsCmd lists the repositories by when they were last reviewed:
// devtool reviews --config PATH.
func runReviewsCmd(cmd *cobra.Command, _ []string) error {
	path, _ := cmd.Flags().GetString("config")
	if path == "" {
		return errors.New("--config is required: the portfolio's config.json")
	}

	token := os.Getenv(run.TokenEnv)
	if token == "" {
		return fmt.Errorf("%s is not set: reviews reads each repository's devtool.json on GitHub", run.TokenEnv)
	}

	cfg, err := config.Load(path)
	if err != nil {
		return err
	}

	entries, err := review.List(cmd.Context(), publish.NewGitHub(token), cfg)
	if err != nil {
		return err
	}

	tw := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 2, ' ', 0)
	//nolint:errcheck
	fmt.Fprintln(tw, "Reviewed\tRepository")

	for _, e := range entries {
		day := e.Reviewed
		if day == "" {
			day = "never"
		}

		//nolint:errcheck
		fmt.Fprintf(tw, "%s\t%s\n", day, e.Repo)
	}

	return tw.Flush()
}
