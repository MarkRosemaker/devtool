package cmd

import (
	"cmp"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/MarkRosemaker/devtool/internal/sweep"
	"github.com/spf13/cobra"
)

// runSweepCmd removes the clones left alone for long that GitHub holds, and
// reports what keeps the others: devtool sweep [DIR].
func runSweepCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 1 {
		return fmt.Errorf("sweep takes one folder, not %d", len(args))
	}

	f := cmd.Flags()
	remove, _ := f.GetBool("remove")
	gc, _ := f.GetBool("gc")
	days, _ := f.GetInt("stale-days")
	minMB, _ := f.GetInt("min-mb")

	root := ""
	if len(args) > 0 {
		root = args[0]
	} else {
		out, err := exec.CommandContext(cmd.Context(), "go", "env", "GOPATH").Output()
		if err != nil {
			return fmt.Errorf("finding GOPATH, to look in its src/github.com: %w", err)
		}

		gopath, _, _ := strings.Cut(strings.TrimSpace(string(out)), string(filepath.ListSeparator))
		root = filepath.Join(gopath, "src", "github.com")
	}

	opts := sweep.Options{
		Root:    root,
		Stale:   time.Duration(days) * 24 * time.Hour,
		Remove:  remove,
		GC:      gc,
		MinSize: int64(minMB) << 20,
		Now:     time.Now(),
	}

	//nolint:errcheck
	fmt.Fprintf(cmd.ErrOrStderr(), "checking the clones in %s against GitHub…\n", root)

	clones, err := sweep.Sweep(cmd.Context(), opts)
	if clones != nil {
		reportSweep(cmd.OutOrStdout(), opts, clones)
	}

	return err
}

// reportSweep writes what Sweep found, a section each.
func reportSweep(w io.Writer, opts sweep.Options, clones []*sweep.Clone) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	//nolint:errcheck
	defer tw.Flush()

	p := func(format string, a ...any) { fmt.Fprintf(tw, format, a...) } //nolint:errcheck

	var removed []*sweep.Clone

	var freed int64

	for _, c := range clones {
		if c.Removed {
			removed = append(removed, c)
			freed += c.Size
		}
	}

	switch {
	case len(removed) == 0:
		p("Nothing is safe to remove: no clone left alone for %d days that GitHub holds all of.\n", int(opts.Stale.Hours()/24))
	case opts.Remove:
		p("Removed %s, %s:\n", clonesN(len(removed)), human(freed))
	default:
		p("Safe to remove, %s, %s (run again with --remove):\n", clonesN(len(removed)), human(freed))
	}

	for _, c := range removed {
		p("  %s\tlast touched %s\t%s\n", c.Name, c.Touched.Format(time.DateOnly), human(c.Size))
	}

	var warned bool

	for _, c := range clones {
		if c.Safe() {
			continue
		}

		if !warned {
			p("\nKept, since removing them would lose something:\n")

			warned = true
		}

		p("  %s\n", c.Name)

		for _, problem := range c.Problems {
			p("    - %s\n", problem)
		}

		if kept := c.Kept(); len(kept) > 0 {
			names := make([]string, len(kept))
			for i, ig := range kept {
				names[i] = fmt.Sprintf("%s (%s)", ig.Path, human(ig.Size))
			}

			p("    - ignored by git, so only here: %s\n", strings.Join(names, ", "))
		}
	}

	section := func(title string, rows [][2]string) {
		if len(rows) == 0 {
			return
		}

		p("\n%s (from %s):\n", title, human(opts.MinSize))

		for _, r := range rows {
			p("  %s\t%s\n", r[0], r[1])
		}
	}

	type file struct {
		size int64
		path string
	}

	var rebuilt []file

	var fat []*sweep.Clone

	for _, c := range clones {
		if c.Removed {
			continue
		}

		for _, ig := range c.Ignored {
			if ig.Rebuilt && ig.Size >= opts.MinSize {
				rebuilt = append(rebuilt, file{ig.Size, c.Name + "/" + ig.Path})
			}
		}

		if c.GitSize >= opts.MinSize {
			fat = append(fat, c)
		}
	}

	slices.SortFunc(rebuilt, func(a, b file) int { return cmp.Compare(b.size, a.size) })

	rows := make([][2]string, len(rebuilt))
	for i, f := range rebuilt {
		rows[i] = [2]string{human(f.size), f.path}
	}

	section("Ignored files a build makes again, safe to delete", rows)

	slices.SortFunc(fat, func(a, b *sweep.Clone) int { return cmp.Compare(b.GitSize, a.GitSize) })

	rows = make([][2]string, len(fat))
	for i, c := range fat {
		rows[i] = [2]string{human(c.GitSize), c.Name}
		if opts.GC && c.GCAfter > 0 {
			rows[i][0] = human(c.GCBefore) + " → " + human(c.GCAfter)
		}
	}

	title := "Largest .git folders"
	if opts.GC {
		title += ", before and after git gc"
	}

	section(title, rows)
}

// clonesN writes n clones, or one.
func clonesN(n int) string {
	if n == 1 {
		return "1 clone"
	}

	return fmt.Sprintf("%d clones", n)
}

// human writes a size as du -h does.
func human(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(n)/(1<<20))
	default:
		return fmt.Sprintf("%dK", n>>10)
	}
}
