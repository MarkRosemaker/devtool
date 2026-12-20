package run

import (
	"context"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/hugorepo"
	"golang.org/x/mod/modfile"
)

// hugo is the repository as a Hugo module or theme, or nil where it is of
// another kind. The kind is read each time it is asked for rather than once
// at opening: a run opens a repository before it pulls, and a new one has no
// kind recorded until its first update task.
func (repo *repository) hugo() (*hugorepo.Repository, error) {
	hugo, _, err := repo.hugoKind()
	return hugo, err
}

// hugoKind is [repository.hugo] with the kind, which tells a Fae Site from a
// module or theme.
func (repo *repository) hugoKind() (*hugorepo.Repository, maintain.Kind, error) {
	kind, err := maintain.KindOf(repo.Fs(), repo.Owner())
	if err != nil || !kind.Hugo() {
		return nil, kind, err
	}

	return &hugorepo.Repository{Checkout: repo.Repository.Repository}, kind, nil
}

// Dependencies are what the run orders the repository by. A Hugo
// repository's include the modules its configuration imports and go.mod
// forgot, since Hugo builds with the configuration.
func (repo *repository) Dependencies() ([]*modfile.Require, error) {
	hugo, err := repo.hugo()
	if err != nil {
		return nil, err
	}

	if hugo != nil {
		return hugo.Dependencies()
	}

	return repo.Repository.Dependencies()
}

// test is what the engine tests the repository with in place of its Go
// tests, or nil where those are the test. A Hugo repository's is a strict
// build of its example site, with the Hugo it pins on PATH first.
func (repo *repository) test() (func(context.Context) (float64, error), error) {
	hugo, err := repo.hugo()
	if err != nil || hugo == nil {
		return nil, err
	}

	return func(ctx context.Context) (float64, error) {
		if err := maintain.EnsureHugo(ctx, tools, repo.Fs()); err != nil {
			return 0, err
		}

		return hugo.BuildCover(ctx)
	}, nil
}
