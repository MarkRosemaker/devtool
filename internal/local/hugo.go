package local

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/hugorepo"
	"github.com/spf13/afero"
)

// ErrNoExampleSite is a Hugo repository with no example site to build.
var ErrNoExampleSite = errors.New("no " + hugorepo.ExampleSite + " to build")

// HugoTest builds the example site of the Hugo repository at dir as a
// maintained run tests one, with the Hugo its definition pins installed
// first through tools where the one on PATH is missing or older, and returns
// the share of its templates the build used. It records nothing.
func HugoTest(ctx context.Context, dir string, tools maintain.ToolOps) (float64, error) {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return 0, err
	}

	if ok, err := afero.DirExists(r.fs, hugorepo.ExampleSite); err != nil {
		return 0, err
	} else if !ok {
		return 0, ErrNoExampleSite
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return 0, err
	}

	return hugo.BuildCover(ctx)
}

// HugoGolden writes the golden output of the Hugo repository at dir, as
// after a change meant to change what it renders: the pages its example site
// renders into exampleSite/golden, and each golden test's into its
// testdata/*.txtar archive. The Hugo its definition pins is installed first,
// as for HugoTest.
func HugoGolden(ctx context.Context, dir string, tools maintain.ToolOps) error {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return err
	}

	if ok, err := afero.DirExists(r.fs, hugorepo.ExampleSite); err != nil {
		return err
	} else if !ok {
		return ErrNoExampleSite
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return err
	}

	return hugo.WriteGolden(ctx)
}

// HugoDeps moves the modules of the Hugo repository at dir to their latest
// versions, and a font module's Google font with them, with the Hugo its
// definition pins, as a maintained run does.
func HugoDeps(ctx context.Context, dir string, tools maintain.ToolOps) error {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return err
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return err
	}

	return maintain.UpdateHugoDependencies(ctx, r.fs, hugo)
}

// HugoFix rewrites what Hugo deprecated in the templates and the YAML
// configuration of the Hugo repository at dir, and what Dart Sass deprecated
// in its stylesheets, as a maintained run does when a new Hugo or Dart Sass
// breaks it. A deprecated setting it cannot rewrite fails it, named. The Sass
// migrator its definition pins is installed first, as for HugoTest.
func HugoFix(ctx context.Context, dir string, tools maintain.ToolOps) error {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return err
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return err
	}

	if err := hugo.Fix(); err != nil {
		return err
	}

	return hugo.MigrateSass(ctx)
}

// HugoFmt formats the templates of the Hugo repository at dir with
// gotmplfmt, as a maintained run does, keeping what each renders. The
// gotmplfmt its definition pins is installed first, as for HugoTest. It
// formats every template it can, and fails naming each it leaves as it is.
func HugoFmt(ctx context.Context, dir string, tools maintain.ToolOps) error {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return err
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return err
	}

	return hugo.Format(ctx)
}

// HugoVet vets the templates of the Hugo repository at dir, with those of
// the modules Hugo resolves for it, as a maintained run does, and fails
// naming each problem's file and line. The Hugo its definition pins is
// installed first, as for HugoTest.
func HugoVet(ctx context.Context, dir string, tools maintain.ToolOps) error {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return err
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return err
	}

	return maintain.VetHugo(ctx, hugo)
}

// HugoLint lints the templates of the Hugo repository at dir and its example
// site, as a maintained run does, and fails naming each problem's file and
// line. The Hugo its definition pins is installed first, as for HugoTest.
func HugoLint(ctx context.Context, dir string, tools maintain.ToolOps) error {
	r, hugo, err := openHugo(ctx, dir)
	if err != nil {
		return err
	}

	if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
		return err
	}

	return maintain.LintHugo(ctx, hugo)
}

// hugoTest is what a Hugo module, theme or site is tested with in place of its
// Go tests, as a maintained run tests one: a build of its example site, with
// the Hugo its definition pins installed first through tools. It is nil for
// any other kind, which its Go tests test.
func hugoTest(r *repo, tools maintain.ToolOps) (func(context.Context) (float64, error), error) {
	kind, err := maintain.KindOf(r.fs, r.owner)
	if err != nil || !kind.Hugo() {
		return nil, err
	}

	hugo := &hugorepo.Repository{Checkout: checkout{Fs: r.fs, r: r}}

	return func(ctx context.Context) (float64, error) {
		if err := maintain.EnsureHugo(ctx, tools, r.fs); err != nil {
			return 0, err
		}

		return hugo.BuildCover(ctx)
	}, nil
}

// openHugo opens the repository at dir, refusing one that is not a Hugo
// module or theme.
func openHugo(ctx context.Context, dir string) (*repo, *hugorepo.Repository, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, nil, fmt.Errorf("resolving %s: %w", dir, err)
	}

	r, err := open(ctx, abs, Options{})
	if err != nil {
		return nil, nil, err
	}

	kind, err := maintain.KindOf(r.fs, r.owner)
	if err != nil {
		return nil, nil, err
	}

	if !kind.Hugo() {
		return nil, nil, fmt.Errorf("%s is of the kind %q, not a Hugo module, theme or site", r, kind)
	}

	return r, &hugorepo.Repository{Checkout: checkout{Fs: r.fs, r: r}}, nil
}

// checkout is the repository as hugorepo works in it: its files, and
// commands run in its directory.
type checkout struct {
	afero.Fs

	r *repo
}

func (c checkout) ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return c.r.ExecCommand(ctx, name, args...)
}
