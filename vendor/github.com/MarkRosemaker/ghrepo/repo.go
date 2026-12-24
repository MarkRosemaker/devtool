package ghrepo

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/config"
	"github.com/go-git/go-git/v6/plumbing"
	"github.com/google/go-github/v80/github"
	"github.com/spf13/afero"
)

const remoteName = "origin"

// Repository represents a local Git repository linked to a GitHub remote.
type Repository struct {
	muGithub sync.Mutex
	// Use the repository folder as its own file system.
	afero.Fs
	owner         string
	name          string
	path          string // Local filesystem path
	gitrepo       *git.Repository
	defaultBranch plumbing.ReferenceName
	worktree      *git.Worktree
	remote        *git.Remote
	github        *github.Repository
	s             *Service
}

// String returns the owner and the name, as in "owner/name".
func (r *Repository) String() string { return fmt.Sprintf("%s/%s", r.owner, r.name) }

// HasChanges returns true if there are any unstaged, staged, or untracked changes.
// It returns false only if the working tree is completely clean.
func (r *Repository) HasChanges() (bool, error) {
	status, err := r.worktree.Status()
	if err != nil {
		return false, fmt.Errorf("failed to get status: %w", err)
	}

	return !status.IsClean(), nil
}

// GetChangedFiles returns the files that were changed, sorted by path.
func (r *Repository) GetChangedFiles() ([]string, error) {
	s, err := r.worktree.Status()
	if err != nil {
		return nil, fmt.Errorf("failed to get status: %w", err)
	}

	changes := []string{}
	for file, status := range s {
		if status.Worktree != git.Unmodified || status.Staging != git.Unmodified {
			changes = append(changes, file)
		}
	}

	slices.Sort(changes)

	return changes, nil
}

// GitStatus returns the git status of the repository.
func (r *Repository) GitStatus() (git.Status, error) { return r.worktree.Status() }

// GitReset performs a git reset in the repository.
func (r *Repository) GitReset(mode git.ResetMode) error {
	return r.worktree.Reset(&git.ResetOptions{Mode: mode})
}

// GitClean removes the untracked files and directories, but not the ignored ones.
func (r *Repository) GitClean() error {
	return r.worktree.Clean(&git.CleanOptions{Dir: true})
}

// IsDefaultBranch returns true if we are on the default branch.
func (r *Repository) IsDefaultBranch() (bool, error) {
	h, err := r.gitrepo.Head()
	if err != nil {
		return false, err
	}

	return h.Name() == r.defaultBranch, nil
}

// CheckoutDefault checks out the default branch (either main or master).
func (r *Repository) CheckoutDefault() error {
	return r.worktree.Checkout(&git.CheckoutOptions{
		Branch: r.defaultBranch,
	})
}

// Pull brings the default branch of the remote into the current branch.
//
// Where both have commits that the other lacks, the default branch is reset to
// the remote's: its own commits and all uncommitted changes are lost. Any
// other branch is left as it is, and the error is [git.ErrNonFastForwardUpdate].
func (r *Repository) Pull(ctx context.Context) error {
	if err := r.worktree.PullContext(ctx, &git.PullOptions{
		ClientOptions: r.s.gitOpts,
	}); err == nil || errors.Is(err, git.NoErrAlreadyUpToDate) {
		return nil
	} else if !errors.Is(err, git.ErrNonFastForwardUpdate) {
		return err
	}

	// We got [git.ErrNonFastForwardUpdate].
	// The error occurs when the local and remote branches have diverged (meaning both have new commits the other doesn't know about). While the Git CLI handles this by performing a merge, go-git simply rejects the operation with a "non-fast-forward update" error.

	if onDefault, err := r.IsDefaultBranch(); err != nil {
		return err
	} else if !onDefault {
		return fmt.Errorf("pulling %s into another branch: %w", r.defaultBranch.Short(), git.ErrNonFastForwardUpdate)
	}

	if err := r.remote.FetchContext(ctx, &git.FetchOptions{
		RemoteName:    "origin",
		ClientOptions: r.s.gitOpts,
		Force:         true,
	}); err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("fetching origin: %w", err)
	}

	ref, err := r.gitrepo.Reference(plumbing.NewRemoteReferenceName("origin", r.defaultBranch.Short()), true)
	if err != nil {
		return fmt.Errorf("getting default branch reference: %w", err)
	}

	if err := r.worktree.Reset(&git.ResetOptions{
		Mode:   git.HardReset,
		Commit: ref.Hash(),
	}); err != nil {
		return fmt.Errorf("resetting: %w", err)
	}

	return nil
}

var errNoDefaultBranch = errors.New("no default branch found")

func getDefaultBranch(r *git.Repository) (plumbing.ReferenceName, error) {
	// Check remote's default branch (origin/HEAD if valid)
	if ref, err := r.Reference(plumbing.NewRemoteReferenceName("origin", "HEAD"), true); err == nil {
		if short, ok := strings.CutPrefix(refString(ref), "refs/remotes/origin/"); ok {
			return plumbing.NewBranchReferenceName(short), nil
		}
	} else if !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return "", err
	}

	// Check if head is missing, pragmatically assume "main"
	if _, err := r.Head(); errors.Is(err, plumbing.ErrReferenceNotFound) {
		return plumbing.Main, nil
	} else if err != nil {
		return "", err
	}

	// Fallback to existing common branches
	for _, candidate := range []plumbing.ReferenceName{plumbing.Main, plumbing.Master} {
		if _, err := r.Reference(candidate, true); err == nil {
			return candidate, nil
		} else if !errors.Is(err, plumbing.ErrReferenceNotFound) {
			return "", err
		}
	}

	return "", errNoDefaultBranch
}

func refString(ref *plumbing.Reference) string {
	switch ref.Type() {
	case plumbing.SymbolicReference:
		return ref.Target().String()
	case plumbing.HashReference:
		return ref.Name().String()
	default:
		return ""
	}
}

// Commit adds the files and directories at paths, then commits them, with
// anything that was staged before, with the given message. Where there is
// nothing to commit, it does nothing.
func (r *Repository) Commit(paths []string, message string) error {
	for _, path := range paths {
		if _, err := r.worktree.Add(path); err != nil {
			return fmt.Errorf("failed to add %q to worktree: %w", path, err)
		}
	}

	if _, err := r.worktree.Commit(message, &git.CommitOptions{}); err != nil &&
		!errors.Is(err, git.ErrEmptyCommit) {
		return fmt.Errorf("commit failed: %w", err)
	}

	return nil
}

// CommitAll adds all changes and commits them with the given message.
func (r *Repository) CommitAll(msg string) error {
	return r.Commit([]string{"."}, msg)
}

// Push pushes the current branch to GitHub, and no other.
func (r *Repository) Push(ctx context.Context) error {
	h, err := r.gitrepo.Reference(plumbing.HEAD, false)
	if err != nil {
		return fmt.Errorf("push failed: %w", err)
	}

	branch := h.Target()
	if !branch.IsBranch() {
		return errors.New("push failed: not on a branch")
	}

	if err := r.gitrepo.PushContext(ctx, &git.PushOptions{
		RemoteURL:     r.s.remoteURL(r.owner, r.name),
		RefSpecs:      []config.RefSpec{config.RefSpec(branch + ":" + branch)},
		ClientOptions: r.s.gitOpts,
	}); err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
		return fmt.Errorf("push failed: %w", err)
	}

	return nil
}

// SetTopics sets the repository topics on GitHub.
func (r *Repository) SetTopics(ctx context.Context, topics []string) error {
	r.muGithub.Lock()
	defer r.muGithub.Unlock()

	if slices.Equal(r.github.Topics, topics) {
		return nil
	}

	updated, _, err := r.s.github.Repositories.ReplaceAllTopics(ctx, r.owner, r.name, topics)
	if err != nil {
		return err
	}

	r.github.Topics = updated

	return nil
}

// Edit changes the settings on GitHub that update sets, and asks GitHub
// nothing where all of them are as they should be.
func (r *Repository) Edit(ctx context.Context, update *github.Repository) error {
	r.muGithub.Lock()
	defer r.muGithub.Unlock()

	if !hasChanges(r.github, update) {
		return nil
	}

	repo, _, err := r.s.github.Repositories.Edit(ctx, r.owner, r.name, update)
	if err != nil {
		return err
	}

	r.github = repo

	return nil
}

func hasChanges(initial, update *github.Repository) bool {
	uv := reflect.Indirect(reflect.ValueOf(update))
	iv := reflect.Indirect(reflect.ValueOf(initial))

	for i := range uv.NumField() {
		uField := uv.Field(i)
		if uField.IsNil() {
			continue // skip nil fields in update
		}

		uVal := reflect.Indirect(uField)

		// GitHub reports an unset field as null, so setting it to its zero
		// value — an empty description, say — changes nothing.
		iField := iv.Field(i)
		if iField.IsNil() {
			if isEmpty(uVal) {
				continue
			}

			return true
		}

		iVal := reflect.Indirect(iField)
		if !reflect.DeepEqual(uVal.Interface(), iVal.Interface()) {
			return true
		}
	}

	return false
}

// isEmpty reports whether v is its type's zero value, counting an empty slice
// or map as empty however it was made.
func isEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Slice, reflect.Map:
		return v.Len() == 0
	default:
		return v.IsZero()
	}
}

// SetDescription changes the repository description on GitHub.
func (r *Repository) SetDescription(ctx context.Context, descr string) error {
	return r.Edit(ctx, &github.Repository{Description: new(descr)})
}

// Name returns the name of the repository.
func (r *Repository) Name() string { return r.name }

// Owner returns the owner of the repository, which may either be a user or an organization.
func (r *Repository) Owner() string { return r.owner }

// Description returns the GitHub description of the repository.
func (r *Repository) Description() string {
	r.muGithub.Lock()
	defer r.muGithub.Unlock()

	return r.github.GetDescription()
}

// Topics returns the GitHub topics of the repository.
func (r *Repository) Topics() []string {
	r.muGithub.Lock()
	defer r.muGithub.Unlock()

	return r.github.Topics
}

// Archived returns whether the repository is archived.
func (r *Repository) Archived() bool {
	r.muGithub.Lock()
	defer r.muGithub.Unlock()

	return r.github.GetArchived()
}

// Private reports whether the repository is private on GitHub.
//
// A repository GitHub has told us nothing about counts as private: treating an
// unknown repository as public is the answer that leaks, so the safe default is
// the one that holds back.
func (r *Repository) Private() bool {
	r.muGithub.Lock()
	defer r.muGithub.Unlock()

	if r.github == nil || r.github.Private == nil {
		return true
	}

	return *r.github.Private
}
