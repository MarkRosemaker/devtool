// Package review records when an agent last went over a repository, as
// docs/review.md says, and lists a portfolio's repositories by how long ago
// that was, so that none is left out.
package review

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/publish"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
)

// Stamp records today as the day the repository in fs was last reviewed, and
// returns it as devtool.json now says it.
func Stamp(fs afero.Fs, today time.Time) (string, error) {
	def, ok, err := maintain.LoadDefinition(fs)
	if err != nil {
		return "", err
	} else if !ok {
		return "", fmt.Errorf("there is no %s here: run devtool update first", maintain.DefinitionPath)
	}

	def.Reviewed = today.Format(time.DateOnly)

	return def.Reviewed, maintain.SaveDefinition(fs, def)
}

// Files reads a file on a repository's default branch, failing with
// [publish.ErrNotFound] where there is none.
type Files interface {
	File(ctx context.Context, owner, name, path string) ([]byte, error)
}

// Entry is a repository and the day it was last reviewed, empty for never.
type Entry struct {
	Repo, Reviewed string
}

// parallel is how many repositories are asked at once.
const parallel = 8

// List is every repository cfg holds, those never reviewed first and then the
// one reviewed longest ago, each in cfg's order where they tie.
func List(ctx context.Context, files Files, cfg config.Config) ([]Entry, error) {
	keys := config.Keys(cfg)
	entries := make([]Entry, len(keys))
	errs := make([]error, len(keys))

	var wg sync.WaitGroup

	sem := make(chan struct{}, parallel)

	for i, key := range keys {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()

			entries[i].Repo = key
			entries[i].Reviewed, errs[i] = reviewed(ctx, files, key)
		})
	}

	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		return nil, err
	}

	slices.SortStableFunc(entries, func(a, b Entry) int { return cmp.Compare(a.Reviewed, b.Reviewed) })

	return entries, nil
}

// reviewed is the day the repository key names was last reviewed, as its
// devtool.json on the default branch says.
func reviewed(ctx context.Context, files Files, key string) (string, error) {
	owner, name, _ := strings.Cut(key, "/")

	b, err := files.File(ctx, owner, name, maintain.DefinitionPath)
	if errors.Is(err, publish.ErrNotFound) {
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}

	fs := afero.NewMemMapFs()
	if err := afero.WriteFile(fs, maintain.DefinitionPath, b, 0o644); err != nil {
		return "", err
	}

	def, _, err := maintain.LoadDefinition(fs)
	if err != nil {
		return "", fmt.Errorf("%s: %w", key, err)
	}

	return def.Reviewed, nil
}
