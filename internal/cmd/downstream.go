package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/MarkRosemaker/devtool/internal/apilibs"
	"github.com/spf13/cobra"
)

// runDownstreamCmd regenerates and tests every API library cloned in --dir against a local checkout of a tool.
func runDownstreamCmd(cmd *cobra.Command, positional []string) error {
	ctx, f := cmd.Context(), cmd.Flags()

	dir, _ := f.GetString("dir")
	if dir == "" {
		return errors.New("--dir is required: where go-api-libs' repositories are cloned")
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

	if len(repos) == 0 {
		return fmt.Errorf("no API library in %s depends on %s", dir, r.Module)
	}

	tmp, err := os.MkdirTemp("", "devtool-downstream-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) //nolint:errcheck

	var failed []string

	for _, repo := range repos {
		res := apilibs.Downstream(ctx, runCommand, dir, repo, tmp, r)
		if res.Err == nil {
			fmt.Printf("✅ %s\n", repo) //nolint:forbidigo
			continue
		}

		failed = append(failed, repo)

		fmt.Printf("❌ %s: %v\n%s\n", repo, res.Err, strings.TrimSpace(string(res.Output))) //nolint:forbidigo
	}

	if len(failed) > 0 {
		return fmt.Errorf("%d of %d libraries fail with %s: %s", len(failed), len(repos), r.Module, strings.Join(failed, ", "))
	}

	return nil
}

// runCommand runs name with args in dir, with stdout and stderr together.
func runCommand(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	c := exec.CommandContext(ctx, name, args...)
	c.Dir = dir

	return c.CombinedOutput()
}
