package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MarkRosemaker/devtool/internal/apilibs"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/newrepo"
	"github.com/spf13/cobra"
)

// runDownstreamCmd regenerates and tests every API library cloned in --dir against a local checkout of a tool, and
// names the libraries --config lists that --dir lacks, or with --clone-missing clones and compiles them.
func runDownstreamCmd(cmd *cobra.Command, positional []string) error {
	ctx, f := cmd.Context(), cmd.Flags()

	dir, _ := f.GetString("dir")
	if dir == "" {
		return errors.New("--dir is required: where go-api-libs' repositories are cloned")
	}

	path, _ := f.GetString("config")
	cloneMissing, _ := f.GetBool("clone-missing")

	if cloneMissing && path == "" {
		return errors.New("--clone-missing needs --config, the portfolio's config.json, to know which libraries --dir lacks")
	}

	if len(positional) != 1 {
		return fmt.Errorf("%s downstream takes one MODULE=DIR, got %q", name, positional)
	}

	r, err := apilibs.ParseReplacement(positional[0])
	if err != nil {
		return err
	}

	repos, err := apilibs.Libraries(dir, r.Module)
	if err != nil {
		return err
	}

	var missing []string

	if path != "" {
		cfg, err := config.Load(path)
		if err != nil {
			return err
		}

		missing = apilibs.Missing(dir, ownerRepos(cfg, newrepo.Owner))
	}

	if len(repos) == 0 && len(missing) == 0 {
		return fmt.Errorf("no API library in %s depends on %s", dir, r.Module)
	}

	tmp, err := os.MkdirTemp("", "devtool-downstream-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck

	d := &downstream{out: cmd.OutOrStdout(), tmp: tmp, r: r}

	for _, repo := range repos {
		d.check(ctx, dir, repo, apilibs.Test)
	}

	var uncloned []string

	switch {
	case path == "":
		fmt.Fprintln(d.out, "Without --config, a library not cloned in --dir is neither checked nor named.") //nolint:errcheck
	case len(missing) == 0:
	case !cloneMissing:
		//nolint:errcheck
		fmt.Fprintf(d.out, "⏭️ %d not cloned in --dir, so not checked: %s\n", len(missing), strings.Join(missing, ", "))
	default:
		if uncloned, err = d.compileMissing(ctx, missing); err != nil {
			return err
		}
	}

	var errs []error

	if len(d.failed) > 0 {
		errs = append(errs, fmt.Errorf("%d of %d libraries fail with %s: %s", len(d.failed), d.checked, r.Module, strings.Join(d.failed, ", ")))
	}

	if len(uncloned) > 0 {
		errs = append(errs, fmt.Errorf("%d could not be cloned, so went unchecked: %s", len(uncloned), strings.Join(uncloned, ", ")))
	}

	return errors.Join(errs...)
}

// downstream checks libraries one after another, in worktrees under tmp, and counts how they fare.
type downstream struct {
	out     io.Writer
	tmp     string
	r       apilibs.Replacement
	checked int
	failed  []string
}

// check checks the library cloned at dir/repo with c and prints how it fared.
func (d *downstream) check(ctx context.Context, dir, repo string, c apilibs.Check) {
	d.checked++

	label := repo
	if !slices.Equal(c, apilibs.Test) {
		label += " (compile-only)"
	}

	res := apilibs.Downstream(ctx, runCommand, dir, repo, d.tmp, d.r, c)
	if res.Err == nil {
		fmt.Fprintf(d.out, "✅ %s\n", label) //nolint:errcheck
		return
	}

	d.failed = append(d.failed, repo)

	fmt.Fprintf(d.out, "❌ %s: %v\n%s\n", label, res.Err, strings.TrimSpace(string(res.Output))) //nolint:errcheck
}

// compileMissing clones each of missing under tmp and checks those that are API libraries depending on the module
// with apilibs.Compile, and returns those it could not clone.
func (d *downstream) compileMissing(ctx context.Context, missing []string) ([]string, error) {
	clones := filepath.Join(d.tmp, "clones")
	if err := os.Mkdir(clones, 0o755); err != nil {
		return nil, err
	}

	var uncloned []string

	for _, repo := range missing {
		if out, err := apilibs.Clone(ctx, runCommand, clones, newrepo.Owner, repo); err != nil {
			uncloned = append(uncloned, repo)

			fmt.Fprintf(d.out, "❌ %s: cloning: %v\n%s\n", repo, err, strings.TrimSpace(string(out))) //nolint:errcheck
		}
	}

	libs, err := apilibs.Libraries(clones, d.r.Module)
	if err != nil {
		return nil, err
	}

	for _, repo := range libs {
		d.check(ctx, clones, repo, apilibs.Compile)
	}

	return uncloned, nil
}

// ownerRepos are the names of owner's repositories that cfg lists, in its order.
func ownerRepos(cfg config.Config, owner string) []string {
	var repos []string

	for o, v := range cfg.ByIndex() {
		if !strings.EqualFold(o, owner) {
			continue
		}

		for repo := range v.Repositories.ByIndex() {
			repos = append(repos, repo)
		}
	}

	return repos
}

// runCommand runs name with args in dir, with stdout and stderr together.
func runCommand(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = dir

	return c.CombinedOutput()
}
