package cmd

import (
	"context"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/MarkRosemaker/devtool/internal/apilibs"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/cobra"
)

// catalogLimit is the most APIs freepublicapis.com lists in one answer. Asked for no number, it lists 100.
const catalogLimit = 1000

// catalog lists freepublicapis.com's APIs, the healthiest first, so that those past the limit are the least healthy.
func catalog(ctx context.Context, c *freepublicapis.Client) (freepublicapis.ListedAPIs, error) {
	apis, err := c.ListAPIs(ctx, &freepublicapis.ListAPIsParams{Limit: new(catalogLimit), Sort: freepublicapis.SortBest})
	if err != nil {
		return nil, fmt.Errorf("asking freepublicapis.com for its APIs: %w", err)
	}

	return apis, nil
}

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

	apis, err := catalog(ctx, c)
	if err != nil {
		return err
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
