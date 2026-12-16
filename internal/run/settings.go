package run

import (
	"context"
	"fmt"
	"log/slog"
	"reflect"

	"github.com/google/go-github/v80/github"
)

// settings is the merge policy every maintained repository has on GitHub:
// squashed pull requests, one commit each on main, titled and described as
// the pull request was; the branch deleted once merged, as AGENTS.md says;
// and no wiki or projects, as docs/ holds what they would. Visibility is not
// among them: it is read from GitHub and recorded, never set.
func settings() *github.Repository {
	return &github.Repository{
		AllowSquashMerge:         new(true),
		AllowMergeCommit:         new(false),
		AllowRebaseMerge:         new(false),
		AllowAutoMerge:           new(true),
		AllowUpdateBranch:        new(true),
		DeleteBranchOnMerge:      new(true),
		HasWiki:                  new(false),
		HasProjects:              new(false),
		HasDownloads:             new(false),
		SquashMergeCommitTitle:   new("PR_TITLE"),
		SquashMergeCommitMessage: new("PR_BODY"),
	}
}

// differing names the fields want sets that have differs from, a field have
// leaves out counting as differing: GitHub's lists of repositories leave the
// merge settings out, so only a repository read on its own says what they are.
func differing(have, want *github.Repository) []string {
	h, w := reflect.ValueOf(have).Elem(), reflect.ValueOf(want).Elem()

	var names []string

	for i := range w.NumField() {
		wf := w.Field(i)
		if wf.Kind() != reflect.Pointer || wf.IsNil() {
			continue
		}

		if hf := h.Field(i); hf.IsNil() || !reflect.DeepEqual(hf.Elem().Interface(), wf.Elem().Interface()) {
			names = append(names, w.Type().Field(i).Name)
		}
	}

	return names
}

// applySettings gives the repository [settings] where it differs from them:
// read reads it as GitHub has it, and edit writes them. A repository that
// has them costs the read and nothing more.
func applySettings(
	ctx context.Context, repo string,
	read func(context.Context) (*github.Repository, error),
	edit func(context.Context, *github.Repository) error,
) error {
	have, err := read(ctx)
	if err != nil {
		return fmt.Errorf("reading %s's settings: %w", repo, err)
	}

	want := settings()

	fields := differing(have, want)
	if len(fields) == 0 {
		return nil
	}

	if err := edit(ctx, want); err != nil {
		return fmt.Errorf("setting %s's merge policy: %w", repo, err)
	}

	slog.InfoContext(ctx, "set the repository's settings", "repo", repo, "fields", fields)

	return nil
}

// onGitHub reads and edits owner/name on GitHub, through client.
func onGitHub(client *github.Client, owner, name string) (
	read func(context.Context) (*github.Repository, error),
	edit func(context.Context, *github.Repository) error,
) {
	read = func(ctx context.Context) (*github.Repository, error) {
		r, _, err := client.Repositories.Get(ctx, owner, name)
		return r, err
	}

	edit = func(ctx context.Context, want *github.Repository) error {
		_, _, err := client.Repositories.Edit(ctx, owner, name, want)
		return err
	}

	return read, edit
}
