package run

import (
	"context"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/hugorepo"
	"github.com/spf13/afero"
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

// goldenTask writes the golden output of a Hugo repository that has none:
// an example site with no golden/ folder, and no golden tests. It is last,
// so the output is what the updated modules render, and the test after the
// run compares the build with it. Golden output already there is never
// written: a change to it fails the test, for a person to review and write
// with make golden.
func goldenTask(repo *repository, hugo *hugorepo.Repository) engine.Task {
	return engine.Task{Name: "write golden output", Short: "golden", Run: func(ctx context.Context) error {
		if ok, err := firstGolden(repo.Fs()); err != nil || !ok {
			return err
		}

		if err := maintain.EnsureHugo(ctx, tools, repo.Fs()); err != nil {
			return err
		}

		return hugo.WriteGolden(ctx)
	}}
}

// firstGolden reports whether fs holds an example site and no golden output
// yet, neither the example site's nor a golden test's.
func firstGolden(fs afero.Fs) (bool, error) {
	if ok, err := afero.DirExists(fs, hugorepo.ExampleSite); err != nil || !ok {
		return false, err
	}

	if ok, err := afero.DirExists(fs, hugorepo.GoldenDir); err != nil || ok {
		return false, err
	}

	tests, err := afero.Glob(fs, hugorepo.TestData+"/*.txtar")

	return len(tests) == 0, err
}
