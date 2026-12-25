package cmd

import (
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/MarkRosemaker/devtool/internal/apilibs"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/cobra"
)

// runCandidatesCmd lists the freepublicapis.com APIs the pipeline suits, best first, and the devtool new each starts
// with.
func runCandidatesCmd(cmd *cobra.Command, _ []string) error {
	ctx, f := cmd.Context(), cmd.Flags()

	minHealth, _ := f.GetInt("min-health")
	maxMethods, _ := f.GetInt("max-methods")
	limit, _ := f.GetInt("limit")
	dir, _ := f.GetString("dir")

	filter := apilibs.Filter{MinHealth: minHealth, MaxMethods: maxMethods, Limit: limit}

	if dir != "" {
		started, err := apilibs.StartedIDs(dir)
		if err != nil {
			return err
		}

		filter.Have = func(id int) bool { return started[id] }
	}

	c, err := freepublicapis.NewClient()
	if err != nil {
		return err
	}

	apis, err := c.ListAPIs(ctx, &freepublicapis.ListAPIsParams{Sort: freepublicapis.SortAll})
	if err != nil {
		return fmt.Errorf("asking freepublicapis.com for its APIs: %w", err)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)

	//nolint:errcheck
	fmt.Fprintln(w, "ID\tHEALTH\tMETHODS\tTITLE\tSTART WITH")

	for _, api := range apilibs.Candidates(apis, filter) {
		//nolint:errcheck
		fmt.Fprintf(w, "%d\t%d%%\t%d\t%s\tdevtool new go-api-libs/%s --freepublicapis=%d --request URL…\n",
			api.ID, api.Health, api.Methods, api.Title, apilibs.RepoName(api.Title), api.ID)
	}

	return w.Flush()
}
