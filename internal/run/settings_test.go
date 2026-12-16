package run

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"

	"github.com/google/go-github/v80/github"
)

// devtoolNow is devtool's own repository as GitHub reported it before the
// policy: merge commits and rebases allowed, the default squash message, a
// wiki and projects.
const devtoolNow = `{
  "allow_squash_merge": true, "allow_merge_commit": true, "allow_rebase_merge": true,
  "allow_auto_merge": false, "allow_update_branch": false, "delete_branch_on_merge": true,
  "has_wiki": true, "has_projects": true, "has_downloads": false,
  "squash_merge_commit_title": "COMMIT_OR_PR_TITLE", "squash_merge_commit_message": "COMMIT_MESSAGES"
}`

// gitHubServer stands in for GitHub's API, answering go-api-libs/pets with
// repo and recording each edit sent to it.
func gitHubServer(t *testing.T, repo string) (*github.Client, *[]map[string]any) {
	t.Helper()

	var edits []map[string]any

	mux := http.NewServeMux()
	mux.HandleFunc("GET /repos/go-api-libs/pets", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(repo))
	})
	mux.HandleFunc("PATCH /repos/go-api-libs/pets", func(w http.ResponseWriter, r *http.Request) {
		var edit map[string]any
		if err := json.NewDecoder(r.Body).Decode(&edit); err != nil {
			t.Error(err)
		}

		edits = append(edits, edit)
		_, _ = w.Write([]byte(`{}`))
	})

	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	client := github.NewClient(srv.Client())
	client.BaseURL, _ = url.Parse(srv.URL + "/")

	return client, &edits
}

// TestSettingsAreApplied: a repository whose settings differ gets the policy,
// squash merges only, in one edit.
func TestSettingsAreApplied(t *testing.T) {
	client, edits := gitHubServer(t, devtoolNow)
	read, edit := onGitHub(client, "go-api-libs", "pets")

	if err := applySettings(t.Context(), "go-api-libs/pets", read, edit); err != nil {
		t.Fatal(err)
	}

	if len(*edits) != 1 {
		t.Fatalf("%d edits, want one", len(*edits))
	}

	for field, want := range map[string]any{
		"allow_squash_merge": true, "allow_merge_commit": false, "allow_rebase_merge": false,
		"allow_auto_merge": true, "allow_update_branch": true, "delete_branch_on_merge": true,
		"has_wiki": false, "has_projects": false, "has_downloads": false,
		"squash_merge_commit_title": "PR_TITLE", "squash_merge_commit_message": "PR_BODY",
	} {
		if got := (*edits)[0][field]; got != want {
			t.Errorf("%s = %v, want %v", field, got, want)
		}
	}

	for _, unwanted := range []string{"private", "visibility", "name", "description"} {
		if _, ok := (*edits)[0][unwanted]; ok {
			t.Errorf("the edit sets %s, which is not policy", unwanted)
		}
	}
}

// TestSettingsInPlaceCostOneRead: a repository that has the policy already is
// read and left alone.
func TestSettingsInPlaceCostOneRead(t *testing.T) {
	b, err := json.Marshal(settings())
	if err != nil {
		t.Fatal(err)
	}

	client, edits := gitHubServer(t, string(b))
	read, edit := onGitHub(client, "go-api-libs", "pets")

	if err := applySettings(t.Context(), "go-api-libs/pets", read, edit); err != nil {
		t.Fatal(err)
	}

	if len(*edits) != 0 {
		t.Errorf("edited a repository that has the policy: %v", *edits)
	}
}

func TestDiffering(t *testing.T) {
	var have github.Repository
	if err := json.Unmarshal([]byte(devtoolNow), &have); err != nil {
		t.Fatal(err)
	}

	want := []string{
		"AllowRebaseMerge", "AllowMergeCommit", "AllowAutoMerge", "AllowUpdateBranch",
		"HasWiki", "HasProjects", "SquashMergeCommitTitle", "SquashMergeCommitMessage",
	}

	got := differing(&have, settings())
	slices.Sort(got)
	slices.Sort(want)

	if !slices.Equal(got, want) {
		t.Errorf("differing = %v, want %v", got, want)
	}

	// A listing leaves the merge settings out: unknown is not the same.
	if got := differing(&github.Repository{}, settings()); len(got) != 11 {
		t.Errorf("a repository with nothing said differs in %v, want every field", got)
	}
}

// TestSettingsFailures: a repository that cannot be read is not written, and
// either failure stops the repository with why.
func TestSettingsFailures(t *testing.T) {
	refused := errors.New("403 Forbidden")
	edited := false

	err := applySettings(t.Context(), "go-api-libs/pets",
		func(context.Context) (*github.Repository, error) { return nil, refused },
		func(context.Context, *github.Repository) error { edited = true; return nil })
	if !errors.Is(err, refused) || edited {
		t.Errorf("a failed read: err %v, edited %v", err, edited)
	}

	err = applySettings(t.Context(), "go-api-libs/pets",
		func(context.Context) (*github.Repository, error) { return &github.Repository{}, nil },
		func(context.Context, *github.Repository) error { return refused })
	if !errors.Is(err, refused) {
		t.Errorf("a failed edit: err %v", err)
	}
}
