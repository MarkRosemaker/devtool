package run

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
)

// TestRemoteMoved: a push refused because a pull request was merged meanwhile
// is marked for the engine to start the repository again; any other failure
// is left as it is.
func TestRemoteMoved(t *testing.T) {
	for _, c := range []struct {
		err   string
		moved bool
	}{
		// What leetcode-catalog's run said.
		{"push failed: non-fast-forward update: refs/heads/main", true},
		{"push failed: command error on refs/heads/main: fetch first", true},
		{"push failed: command error on refs/heads/main: non-fast-forward", true},
		{"push failed: authentication required", false},
	} {
		err := remoteMoved(errors.New(c.err))
		if got := errors.Is(err, engine.ErrRemoteMoved); got != c.moved {
			t.Errorf("%q: moved %v, want %v", c.err, got, c.moved)
		}

		if !strings.Contains(err.Error(), c.err) {
			t.Errorf("%q became %q, losing what it said", c.err, err)
		}
	}

	if remoteMoved(nil) != nil {
		t.Error("a push that succeeded failed")
	}
}

// TestGoGitsRefusalIsMarked: the words remoteMoved looks for are the ones
// go-git says, checked against a real push to a branch that moved meanwhile.
func TestGoGitsRefusalIsMarked(t *testing.T) {
	remote := t.TempDir()
	if _, err := git.PlainInit(remote, true, git.WithDefaultBranch(plumbing.Main)); err != nil {
		t.Fatal(err)
	}

	clone := func(name string) *git.Repository {
		dir := filepath.Join(t.TempDir(), name)

		repo, err := git.PlainInit(dir, false, git.WithDefaultBranch(plumbing.Main))
		if err != nil {
			t.Fatal(err)
		}

		cfg, err := repo.Config()
		if err != nil {
			t.Fatal(err)
		}

		cfg.Raw.Section("commit").SetOption("gpgsign", "false")
		cfg.Remotes["origin"] = &config.RemoteConfig{Name: "origin", URLs: []string{"file://" + remote}}

		if err := repo.SetConfig(cfg); err != nil {
			t.Fatal(err)
		}

		return repo
	}

	commit := func(repo *git.Repository, file string) {
		wt, err := repo.Worktree()
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(filepath.Join(wt.Filesystem().Root(), file), []byte(file), 0o600); err != nil {
			t.Fatal(err)
		}

		if _, err := wt.Add(file); err != nil {
			t.Fatal(err)
		}

		sig := &object.Signature{Name: "t", Email: "t@example.com"}
		if _, err := wt.Commit(file, &git.CommitOptions{Author: sig, Committer: sig}); err != nil {
			t.Fatal(err)
		}
	}

	merged, ours := clone("merged"), clone("ours")

	commit(merged, "pr.txt")

	if err := merged.PushContext(t.Context(), &git.PushOptions{}); err != nil {
		t.Fatal(err)
	}

	commit(ours, "update.txt")

	err := ours.PushContext(t.Context(), &git.PushOptions{})
	if err == nil {
		t.Fatal("pushed onto a branch that moved")
	}

	if !errors.Is(remoteMoved(err), engine.ErrRemoteMoved) {
		t.Errorf("go-git's refusal is not marked: %v", err)
	}
}
