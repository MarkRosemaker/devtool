package run

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/gorepo"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/client"
	"github.com/google/go-github/v80/github"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// repository is one of my repositories, as both the engine and this package
// need it.
//
// [engine.Repo] names only what the engine uses, so the concrete type has
// to be carried here too: the task sequence reaches for gorepo operations the
// engine has no business knowing about — "go mod tidy" is not a thing a
// generic task runner should have heard of.
type repository struct {
	*gorepo.Repository

	// head is the commit the default branch is at on GitHub now, nil where
	// that cannot be asked.
	head func(context.Context) (string, error)
}

// The engine's requirements, checked at compile time. This line is what
// replaces a class of bug: when Repo was a concrete type embedding an
// afero.Fs, a missing filesystem method could only be discovered by running
// against a real repository, which is how ClaudeTask shipped broken. Now
// failing to satisfy it does not build.
var _ engine.Repo = (*repository)(nil)

// Fs satisfies [engine.Repo], which asks for the working tree rather than
// embedding it. gorepo embeds the filesystem as a field, so this hands the
// same value over under the name the engine asks by.
func (r *repository) Fs() afero.Fs { return r.Repository.Fs }

// HardReset and Clean satisfy [engine.Repo], which names them without a
// reset mode so the engine needs no git library for the sake of one constant.
// Supplying the constant is this side's job.
func (r *repository) HardReset() error { return r.GitReset(git.HardReset) }
func (r *repository) Clean() error     { return r.GitClean() }

// tip returns the commit the default branch is at on GitHub now, "" where
// that is not known.
func (r *repository) tip(ctx context.Context) (string, error) {
	if r.head == nil {
		return "", nil
	}

	return r.head(ctx)
}

// Push satisfies [engine.Repo], marking a refusal for the remote's branch
// having moved with [engine.ErrRemoteMoved], so the engine starts the
// repository again from it.
func (r *repository) Push(ctx context.Context) error {
	return remoteMoved(r.Repository.Push(ctx))
}

// remoteMoved wraps [engine.ErrRemoteMoved] into err where it says the
// remote's branch has commits ours has not. go-git says so in prose only:
// "non-fast-forward update" where it refuses before sending, and the
// server's "fetch first" or "non-fast-forward" where the branch moved after.
func remoteMoved(err error) error {
	if err == nil {
		return nil
	}

	if msg := err.Error(); strings.Contains(msg, "non-fast-forward") || strings.Contains(msg, "fetch first") {
		return fmt.Errorf("%w: %w", engine.ErrRemoteMoved, err)
	}

	return err
}

// maintainedRepo is what a run needs of one repository: what the engine asks
// for, its module's requirements, a commit of named files, its sequence, and
// what tests it where its Go tests do not.
type maintainedRepo interface {
	engine.Repo
	Dependencies() ([]*modfile.Require, error)
	Commit(paths []string, message string) error
	sequence(version string, clean config.Clean) engine.Sequence
	test() (func(context.Context) (float64, error), error)

	// tip is the commit the default branch is at on GitHub now, "" where that
	// is not known.
	tip(ctx context.Context) (string, error)

	// The issues a run files about the repository, and their labels.
	FindOpenIssue(ctx context.Context, text string, labels ...string) (*github.Issue, error)
	CreateIssue(ctx context.Context, title, body string, labels ...string) (*github.Issue, error)
	EditIssue(ctx context.Context, number int, title, body string) (*github.Issue, error)
	EnsureLabel(ctx context.Context, name, color, description string) error
	OpenIssues(ctx context.Context, labels ...string) ([]*github.Issue, error)
	CloseIssue(ctx context.Context, number int, comment string) error
}

// repoSource opens repositories and loads their owners' metadata.
type repoSource interface {
	open(ctx context.Context, owner, name string) (maintainedRepo, error)
	prefetch(ctx context.Context, owner string, isOrg bool) error
}

// gitHub is the [repoSource] a run uses: clones under the home directory, with
// their metadata on GitHub.
type gitHub struct {
	*gorepo.Service

	// base is where the clones are, each at owner/name, and remote is what
	// an owner/name is appended to for its address on GitHub, with gitOpts
	// to read it.
	base, remote string
	gitOpts      []client.Option

	// github reads and writes a repository's settings, which gorepo's
	// listing of an owner's repositories leaves out.
	github *github.Client
}

// open opens a repository, cloning it where there is no clone yet or the one
// there is broken, see [removeBroken], with main as its default branch where
// GitHub had another, see [defaultBranch], and the merge policy of [settings].
func (g gitHub) open(ctx context.Context, owner, name string) (maintainedRepo, error) {
	// First, as it creates the repository on GitHub where there is none.
	repo, err := g.NewRepository(ctx, owner, name)
	if err != nil {
		return nil, err
	}

	url := g.remote + owner + "/" + name + ".git"

	head, branches, err := remoteBranches(ctx, url, g.gitOpts...)
	if err != nil {
		return nil, fmt.Errorf("listing %s's branches on GitHub: %w", repo, err)
	}

	path := filepath.Join(g.base, owner, name)

	if broken, err := removeBroken(ctx, path, branches); err != nil {
		return nil, fmt.Errorf("%s: %w", repo, err)
	} else if broken {
		if repo, err = g.NewRepository(ctx, owner, name); err != nil {
			return nil, err
		}
	}

	reclone, err := mainAsDefault(ctx, path, head, branches,
		func(branch string) error {
			return repo.Edit(ctx, &github.Repository{DefaultBranch: new(branch)})
		})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", repo, err)
	}

	if reclone {
		if repo, err = g.NewRepository(ctx, owner, name); err != nil {
			return nil, err
		}
	}

	read, edit := onGitHub(g.github, owner, name)
	if err := applySettings(ctx, repo.String(), read, edit); err != nil {
		return nil, err
	}

	return &repository{Repository: repo, head: func(ctx context.Context) (string, error) {
		return remoteHead(ctx, url, g.gitOpts...)
	}}, nil
}

// prefetch loads an owner's repository metadata in one request, so that opening
// each repository afterwards does not cost one of its own.
func (g gitHub) prefetch(ctx context.Context, owner string, isOrg bool) error {
	if isOrg {
		if err := g.PrefetchOrgRepositories(ctx, owner); err != nil {
			return fmt.Errorf("prefetching repositories for organisation %q: %w", owner, err)
		}

		return nil
	}

	if err := g.PrefetchUserRepositories(ctx, owner); err != nil {
		return fmt.Errorf("prefetching repositories for user %q: %w", owner, err)
	}

	return nil
}
