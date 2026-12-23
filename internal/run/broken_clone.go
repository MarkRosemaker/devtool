package run

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/object"
)

// removeBroken removes the clone at path where it cannot be worked in, and says to clone it afresh; a repository with no branches on GitHub has no commit to read yet, so its clone stays.
func removeBroken(ctx context.Context, path string, branches []string) (reclone bool, err error) {
	if len(branches) == 0 {
		return false, nil
	}

	why := unreadable(path)
	if why == nil {
		return false, nil
	}

	slog.WarnContext(ctx, "removing a broken clone, to clone it afresh", "path", path, "why", why)

	if err := os.RemoveAll(path); err != nil {
		return false, fmt.Errorf("removing the broken clone: %w", err)
	}

	return true, nil
}

// unreadable is why the clone at path cannot be worked in: its HEAD, HEAD's commit or a tree under it is missing, as an interrupted pull, a full disk or a clone removed under a run leaves it.
func unreadable(path string) error {
	repo, err := git.PlainOpen(path)
	if err != nil {
		return fmt.Errorf("opening the clone: %w", err)
	}

	head, err := repo.Head()
	if err != nil {
		return fmt.Errorf("reading HEAD: %w", err)
	}

	commit, err := repo.CommitObject(head.Hash())
	if err != nil {
		return fmt.Errorf("reading HEAD's commit: %w", err)
	}

	tree, err := commit.Tree()
	if err != nil {
		return fmt.Errorf("reading HEAD's tree: %w", err)
	}

	walker := object.NewTreeWalker(tree, true, nil)
	defer walker.Close()

	for {
		if _, _, err := walker.Next(); errors.Is(err, io.EOF) {
			return nil
		} else if err != nil {
			return fmt.Errorf("reading HEAD's trees: %w", err)
		}
	}
}
