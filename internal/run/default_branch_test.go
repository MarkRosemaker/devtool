package run

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
)

func TestDefaultBranch(t *testing.T) {
	for _, c := range []struct {
		head     string
		branches []string
		want     string
	}{
		// leetcode-catalog's: a session's branch, pushed before main.
		{"ccr-27971deb-xq3lwa", []string{"ccr-27971deb-xq3lwa", "main"}, "main"},
		{"main", []string{"main", "feat/x"}, "main"},
		{"master", []string{"master", "main"}, "master"},
		{"develop", []string{"develop"}, "develop"},
		{"", nil, ""},
	} {
		if got := defaultBranch(c.head, c.branches); got != c.want {
			t.Errorf("defaultBranch(%q, %q) = %q, want %q", c.head, c.branches, got, c.want)
		}
	}
}

// origin makes a repository at dir with a commit on main and on session, with
// head checked out, standing in for one on GitHub.
func origin(t *testing.T, dir, head string) {
	t.Helper()

	repo, err := git.PlainInit(dir, false, git.WithDefaultBranch(plumbing.Main))
	if err != nil {
		t.Fatal(err)
	}

	// A machine that signs its commits would sign these too, with no key to
	// sign them by.
	cfg, err := repo.Config()
	if err != nil {
		t.Fatal(err)
	}

	cfg.Raw.Section("commit").SetOption("gpgsign", "false")

	if err := repo.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}

	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := wt.Add("README.md"); err != nil {
		t.Fatal(err)
	}

	sig := &object.Signature{Name: "t", Email: "t@example.com"}

	hash, err := wt.Commit("first", &git.CommitOptions{Author: sig, Committer: sig})
	if err != nil {
		t.Fatal(err)
	}

	for _, branch := range []string{"main", "session"} {
		if err := repo.Storer.SetReference(plumbing.NewHashReference(plumbing.NewBranchReferenceName(branch), hash)); err != nil {
			t.Fatal(err)
		}
	}

	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName(head))); err != nil {
		t.Fatal(err)
	}
}

func TestRemoteBranches(t *testing.T) {
	dir := t.TempDir()
	origin(t, dir, "session")

	head, branches, err := remoteBranches(t.Context(), "file://"+dir)
	if err != nil {
		t.Fatal(err)
	}

	slices.Sort(branches)

	if head != "session" || !slices.Equal(branches, []string{"main", "session"}) {
		t.Errorf("head %q, branches %q", head, branches)
	}

	empty := t.TempDir()
	if _, err := git.PlainInit(empty, true); err != nil {
		t.Fatal(err)
	}

	if head, branches, err := remoteBranches(t.Context(), "file://"+empty); err != nil || head != "" || branches != nil {
		t.Errorf("an empty repository: %q, %q, %v", head, branches, err)
	}

	if _, _, err := remoteBranches(t.Context(), "file://"+filepath.Join(dir, "missing")); err == nil {
		t.Error("listed a repository that is not there")
	}
}

// TestRemoteHead: the commit of whichever branch is the default, none where
// there is no branch yet.
func TestRemoteHead(t *testing.T) {
	dir := t.TempDir()
	origin(t, dir, "session")

	repo, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}

	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}

	// The session's branch moves on from main.
	sig := &object.Signature{Name: "t", Email: "t@example.com"}

	session, err := wt.Commit("second", &git.CommitOptions{Author: sig, Committer: sig, AllowEmptyCommits: true})
	if err != nil {
		t.Fatal(err)
	}

	main, err := repo.Reference(plumbing.NewBranchReferenceName("main"), false)
	if err != nil {
		t.Fatal(err)
	}

	if got, err := remoteHead(t.Context(), "file://"+dir); err != nil || got != session.String() {
		t.Errorf("with session the default: %q, %v, want %s", got, err, session)
	}

	if err := repo.Storer.SetReference(plumbing.NewSymbolicReference(plumbing.HEAD, plumbing.NewBranchReferenceName("main"))); err != nil {
		t.Fatal(err)
	}

	if got, err := remoteHead(t.Context(), "file://"+dir); err != nil || got != main.Hash().String() {
		t.Errorf("with main the default: %q, %v, want %s", got, err, main.Hash())
	}

	empty := t.TempDir()
	if _, err := git.PlainInit(empty, true); err != nil {
		t.Fatal(err)
	}

	if got, err := remoteHead(t.Context(), "file://"+empty); err != nil || got != "" {
		t.Errorf("an empty repository: %q, %v", got, err)
	}

	if _, err := remoteHead(t.Context(), "file://"+filepath.Join(dir, "missing")); err == nil {
		t.Error("asked a repository that is not there")
	}

	// A repository opened without GitHub, as in tests, knows of none.
	if got, err := (&repository{}).tip(t.Context()); err != nil || got != "" {
		t.Errorf("a repository not on GitHub: %q, %v", got, err)
	}
}

// TestMainBecomesTheDefault: a repository whose default branch is a session's
// gets main as its default, and a clone left on the session's branch is
// removed to be cloned afresh.
func TestMainBecomesTheDefault(t *testing.T) {
	clone := t.TempDir()
	origin(t, clone, "session")

	var edited []string

	edit := func(branch string) error {
		edited = append(edited, branch)
		return nil
	}

	reclone, err := mainAsDefault(t.Context(), clone, "session", []string{"main", "session"}, edit)
	if err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(edited, []string{"main"}) {
		t.Errorf("set the default to %q, want main", edited)
	}

	if !reclone {
		t.Error("kept a clone that is on the session's branch")
	}

	if _, err := os.Stat(clone); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the clone on the session's branch is still there: %v", err)
	}
}

// TestACloneOnMainIsKept: a clone already on main has nothing wrong with it.
func TestACloneOnMainIsKept(t *testing.T) {
	clone := t.TempDir()
	origin(t, clone, "main")

	reclone, err := mainAsDefault(t.Context(), clone, "session", []string{"main", "session"},
		func(string) error { return nil })
	if err != nil || reclone {
		t.Errorf("reclone %v, error %v", reclone, err)
	}

	if _, err := os.Stat(filepath.Join(clone, "README.md")); err != nil {
		t.Errorf("the clone on main was removed: %v", err)
	}
}

// TestADefaultThatIsRightIsLeftAlone: GitHub is not asked to change what is
// right already, nor the clone touched.
func TestADefaultThatIsRightIsLeftAlone(t *testing.T) {
	clone := t.TempDir()
	origin(t, clone, "session")

	for _, head := range []string{"main", "master"} {
		reclone, err := mainAsDefault(t.Context(), clone, head, []string{"main", "master", "session"},
			func(string) error {
				t.Errorf("changed the default branch from %s", head)
				return nil
			})
		if err != nil || reclone {
			t.Errorf("%s: reclone %v, error %v", head, reclone, err)
		}
	}
}

// TestAFailedSwitchKeepsTheClone: where GitHub refuses, the run stops with
// why, and the clone stays.
func TestAFailedSwitchKeepsTheClone(t *testing.T) {
	clone := t.TempDir()
	origin(t, clone, "session")

	refused := errors.New("403 Forbidden")

	_, err := mainAsDefault(t.Context(), clone, "session", []string{"main", "session"},
		func(string) error { return refused })
	if !errors.Is(err, refused) {
		t.Errorf("error %v, want the refusal", err)
	}

	if _, err := os.Stat(clone); err != nil {
		t.Errorf("removed the clone: %v", err)
	}
}
