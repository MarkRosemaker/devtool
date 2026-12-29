package run

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/client"
	"github.com/go-git/go-git/v6/plumbing/transport"
	"github.com/go-git/go-git/v6/storage/memory"
)

// defaultBranch is the branch a repository should have as its default on
// GitHub, given the one it has, head, and all of its branches: main, where
// head is some other branch and there is a main.
//
// The first branch pushed to an empty repository becomes its default. When a
// session scaffolds a repository and pushes its own branch before main, as
// leetcode-catalog's did, the session's branch stays the default after its
// work is merged into main, and a run would pull and push it rather than
// main. master is left alone: it is what an older repository's main is
// called.
func defaultBranch(head string, branches []string) string {
	if head == "main" || head == "master" || !slices.Contains(branches, "main") {
		return head
	}

	return "main"
}

// mainAsDefault makes main the default branch of the repository cloned at
// path, by edit, where [defaultBranch] says it should be, head being its
// default branch now. A clone made while another branch was the default is
// on that branch, and would pull and push it: that clone is removed, and
// reclone says to clone the repository afresh, which puts it on main.
func mainAsDefault(
	ctx context.Context, path, head string, branches []string, edit func(branch string) error,
) (reclone bool, err error) {
	want := defaultBranch(head, branches)
	if want == head {
		return false, nil
	}

	if err := edit(want); err != nil {
		return false, fmt.Errorf("making %s the default branch in place of %s: %w", want, head, err)
	}

	slog.InfoContext(ctx, "made main the default branch", "path", path, "was", head)

	if on, err := onBranch(path, want); err != nil || on {
		return false, err
	}

	if err := os.RemoveAll(path); err != nil {
		return false, fmt.Errorf("removing the clone on %s: %w", head, err)
	}

	return true, nil
}

// remoteBranches returns the default branch of the repository at url, and all
// of its branches.
func remoteBranches(ctx context.Context, url string, opts ...client.Option) (head string, branches []string, err error) {
	refs, err := remoteRefs(ctx, url, opts...)
	if err != nil {
		return "", nil, err
	}

	for _, ref := range refs {
		switch {
		case ref.Name() == plumbing.HEAD && ref.Type() == plumbing.SymbolicReference:
			head = ref.Target().Short()
		case ref.Name().IsBranch():
			branches = append(branches, ref.Name().Short())
		}
	}

	return head, branches, nil
}

// remoteHead returns the commit the default branch of the repository at url is
// at, "" where it has no branch yet.
func remoteHead(ctx context.Context, url string, opts ...client.Option) (string, error) {
	refs, err := remoteRefs(ctx, url, opts...)
	if err != nil {
		return "", err
	}

	// HEAD names the default branch, where the server says which it is, and
	// is the commit itself where it does not.
	head := plumbing.HEAD
	at := make(map[plumbing.ReferenceName]plumbing.Hash, len(refs))

	for _, ref := range refs {
		switch {
		case ref.Name() == plumbing.HEAD && ref.Type() == plumbing.SymbolicReference:
			head = ref.Target()
		case ref.Type() == plumbing.HashReference:
			at[ref.Name()] = ref.Hash()
		}
	}

	if hash, ok := at[head]; ok {
		return hash.String(), nil
	}

	return "", nil
}

// remoteRefs lists the references of the repository at url: none where it has
// no branch yet, which the run makes main.
func remoteRefs(ctx context.Context, url string, opts ...client.Option) ([]*plumbing.Reference, error) {
	remote := git.NewRemote(memory.NewStorage(), &config.RemoteConfig{Name: "origin", URLs: []string{url}})

	refs, err := remote.ListContext(ctx, &git.ListOptions{ClientOptions: opts})
	if errors.Is(err, transport.ErrEmptyRemoteRepository) {
		return nil, nil
	}

	return refs, err
}

// onBranch reports whether the clone at path has branch checked out.
func onBranch(path, branch string) (bool, error) {
	repo, err := git.PlainOpen(path)
	if err != nil {
		return false, fmt.Errorf("opening the clone: %w", err)
	}

	h, err := repo.Head()
	if err != nil {
		return false, fmt.Errorf("reading the clone's branch: %w", err)
	}

	return h.Name() == plumbing.NewBranchReferenceName(branch), nil
}
