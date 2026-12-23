package run

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/go-git/go-git/v6/plumbing/object"
)

// TestABrokenCloneIsRemoved: a clone missing HEAD's branch, HEAD's commit or a tree under it is removed, to be cloned afresh.
func TestABrokenCloneIsRemoved(t *testing.T) {
	for name, breakClone := range map[string]func(t *testing.T, clone string, repo *git.Repository, commit *object.Commit){
		"HEAD's branch": func(t *testing.T, _ string, repo *git.Repository, _ *object.Commit) {
			t.Helper()

			if err := repo.Storer.RemoveReference(plumbing.NewBranchReferenceName("main")); err != nil {
				t.Fatal(err)
			}
		},
		"HEAD's commit": func(t *testing.T, clone string, _ *git.Repository, commit *object.Commit) {
			t.Helper()
			removeObject(t, clone, commit.Hash)
		},
		"a tree under HEAD": func(t *testing.T, clone string, _ *git.Repository, commit *object.Commit) {
			t.Helper()

			tree, err := commit.Tree()
			if err != nil {
				t.Fatal(err)
			}

			sub, err := tree.FindEntry("sub")
			if err != nil {
				t.Fatal(err)
			}

			removeObject(t, clone, sub.Hash)
		},
	} {
		t.Run(name, func(t *testing.T) {
			clone := t.TempDir()
			repo, commit := withSubdirectory(t, clone)
			breakClone(t, clone, repo, commit)

			reclone, err := removeBroken(t.Context(), clone, []string{"main"})
			if err != nil || !reclone {
				t.Errorf("reclone %v, error %v", reclone, err)
			}

			if _, err := os.Stat(clone); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the broken clone is still there: %v", err)
			}
		})
	}
}

// TestAWholeCloneIsKept: a clone whose HEAD and trees all read is worked in as it is.
func TestAWholeCloneIsKept(t *testing.T) {
	clone := t.TempDir()
	withSubdirectory(t, clone)

	reclone, err := removeBroken(t.Context(), clone, []string{"main"})
	if err != nil || reclone {
		t.Errorf("reclone %v, error %v", reclone, err)
	}

	if _, err := os.Stat(filepath.Join(clone, "sub", "f.txt")); err != nil {
		t.Errorf("the whole clone was removed: %v", err)
	}
}

// TestTheCloneOfAnEmptyRepositoryIsKept: with no branch on GitHub, a clone has no HEAD to read, which is no fault.
func TestTheCloneOfAnEmptyRepositoryIsKept(t *testing.T) {
	clone := t.TempDir()
	if _, err := git.PlainInit(clone, false); err != nil {
		t.Fatal(err)
	}

	if err := unreadable(clone); err == nil {
		t.Fatal("read a HEAD in a repository with no commits")
	}

	reclone, err := removeBroken(t.Context(), clone, nil)
	if err != nil || reclone {
		t.Errorf("reclone %v, error %v", reclone, err)
	}

	if _, err := os.Stat(filepath.Join(clone, ".git")); err != nil {
		t.Errorf("the clone of an empty repository was removed: %v", err)
	}
}

// withSubdirectory makes dir a clone on main whose HEAD has a file in a subdirectory, so a tree under HEAD's.
func withSubdirectory(t *testing.T, dir string) (*git.Repository, *object.Commit) {
	t.Helper()
	origin(t, dir, "main")

	repo, err := git.PlainOpen(dir)
	if err != nil {
		t.Fatal(err)
	}

	wt, err := repo.Worktree()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o750); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "sub", "f.txt"), []byte("in a subtree\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := wt.Add("sub/f.txt"); err != nil {
		t.Fatal(err)
	}

	sig := &object.Signature{Name: "t", Email: "t@example.com"}

	hash, err := wt.Commit("second", &git.CommitOptions{Author: sig, Committer: sig})
	if err != nil {
		t.Fatal(err)
	}

	commit, err := repo.CommitObject(hash)
	if err != nil {
		t.Fatal(err)
	}

	return repo, commit
}

// removeObject removes the loose object h from the clone at dir.
func removeObject(t *testing.T, dir string, h plumbing.Hash) {
	t.Helper()

	s := h.String()
	if err := os.Remove(filepath.Join(dir, ".git", "objects", s[:2], s[2:])); err != nil {
		t.Fatal(err)
	}
}
