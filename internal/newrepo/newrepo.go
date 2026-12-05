// Package newrepo starts a repository: an API library under go-api-libs,
// from its entry in freepublicapis.com's catalog and the requests to make to
// the API, laid out by devtool and ready for make generate.
package newrepo

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/ghrepo"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/google/go-github/v80/github"
	"github.com/spf13/afero"
)

// Owner is whose API libraries this starts, an organisation on GitHub.
const Owner = "go-api-libs"

// maxName is the longest name a repository is given.
const maxName = 45

// validName is a repository's name: lower-case words of letters and digits,
// joined by single dashes.
var validName = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Config is what a repository is started from.
type Config struct {
	// Dir is where it is started: at Dir/Name where Dir is named after the
	// owner, and at Dir/Owner/Name otherwise, as the clones a run keeps are.
	Dir string

	// Owner and Name are the repository's, as in go-api-libs/gamerpower.
	Owner, Name string

	// CatalogID is the API's ID in freepublicapis.com's catalog.
	CatalogID int

	// Requests are the URLs to send a GET to, which make generate records
	// and builds the specification from.
	Requests []string

	// Token creates the repository on GitHub, private, as an organisation's.
	// Without one it is started here only, and finishing it is said.
	Token string

	// Commit makes the first commit, and pushes it where there is a
	// repository on GitHub to push to.
	Commit bool

	// Fetch asks the catalog for the entry, and Update lays the repository
	// out once its specification files are written: a test replaces them.
	Fetch  func(ctx context.Context, id int) (freepublicapis.API, error)
	Update func(ctx context.Context, dir string) error

	// Out is told what was done and what is next.
	Out io.Writer
}

// New starts the repository Config describes and returns its directory.
func New(ctx context.Context, cfg Config) (string, error) {
	if err := check(cfg); err != nil {
		return "", err
	}

	base := cfg.Dir
	if filepath.Base(base) == cfg.Owner {
		base = filepath.Dir(base)
	}

	dir := filepath.Join(base, cfg.Owner, cfg.Name)

	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("%s already exists", dir)
	}

	if inGitRepository(ctx, filepath.Dir(dir)) {
		return "", fmt.Errorf("refusing to start a repository inside another one, at %s", filepath.Dir(dir))
	}

	api, err := cfg.Fetch(ctx, cfg.CatalogID)
	if err != nil {
		return "", fmt.Errorf("asking freepublicapis.com for API %d: %w", cfg.CatalogID, err)
	}

	if api.ID != cfg.CatalogID || api.Title == "" {
		return "", fmt.Errorf("freepublicapis.com has no API %d", cfg.CatalogID)
	}

	repo, err := create(ctx, base, cfg)
	if err != nil {
		return "", err
	}

	if err := writeSpecification(ctx, dir, repo.Fs, cfg, api); err != nil {
		return dir, err
	}

	if err := cfg.Update(ctx, dir); err != nil {
		return dir, fmt.Errorf("laying out %s: %w", dir, err)
	}

	if cfg.Commit {
		if err := commit(ctx, dir, cfg); err != nil {
			return dir, err
		}
	}

	tell(cfg, dir, api)

	return dir, nil
}

func check(cfg Config) error {
	switch {
	case cfg.Owner != Owner:
		return fmt.Errorf("devtool new starts API libraries under %s for now, not %s", Owner, cfg.Owner)
	case len(cfg.Name) > maxName:
		return fmt.Errorf("%q is longer than %d characters", cfg.Name, maxName)
	case !validName.MatchString(cfg.Name):
		return fmt.Errorf("%q is no repository name: lower-case letters and digits, words joined by single dashes", cfg.Name)
	case cfg.CatalogID <= 0:
		return errors.New("the API's freepublicapis.com ID is required: -freepublicapis=<id>")
	}

	for _, r := range cfg.Requests {
		if !strings.HasPrefix(r, "https://") && !strings.HasPrefix(r, "http://") {
			return fmt.Errorf("request %q is no URL", r)
		}
	}

	return nil
}

// inGitRepository reports whether dir is inside a git repository's worktree.
func inGitRepository(ctx context.Context, dir string) bool {
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Stat(d); err == nil {
			cmd := exec.CommandContext(ctx, "git", "rev-parse", "--is-inside-work-tree")
			cmd.Dir = d
			out, err := cmd.Output()

			return err == nil && strings.TrimSpace(string(out)) == "true"
		}

		if filepath.Dir(d) == d {
			return false
		}
	}
}

// create makes the directory, a git repository on main with origin, and with
// a token the repository on GitHub, private until it is published.
func create(ctx context.Context, base string, cfg Config) (*ghrepo.Repository, error) {
	opts := []ghrepo.Option{ghrepo.WithBaseDir(base), ghrepo.MakeDirAll, ghrepo.InitGit, ghrepo.CreateRemote}

	if cfg.Token == "" {
		// Nothing to ask GitHub, and nobody to ask it as.
		opts = append(opts, ghrepo.WithGithubRepo(&github.Repository{}))
	} else {
		opts = append(opts, ghrepo.CreateOnGitHub, ghrepo.OwnerIsOrg)
	}

	repo, err := ghrepo.NewService(ctx, cfg.Token).NewRepository(ctx, cfg.Owner, cfg.Name, opts...)
	if err != nil {
		return nil, fmt.Errorf("creating %s/%s: %w", cfg.Owner, cfg.Name, err)
	}

	return repo, nil
}

// interaction is a request openapi-enrich sends and records the answer to.
type interaction struct {
	Request struct {
		Method string `json:"method"`
		URL    string `json:"url"`
	} `json:"request"`
}

// writeSpecification writes what devtool lays the repository out from: the
// module, devtool.json, the catalog entry and the requests to record.
func writeSpecification(ctx context.Context, dir string, fsys afero.Fs, cfg Config, api freepublicapis.API) error {
	if err := run(ctx, dir, "go", "mod", "init", "github.com/"+cfg.Owner+"/"+cfg.Name); err != nil {
		return err
	}

	if err := maintain.SaveDefinition(fsys, maintain.Definition{
		Kind: maintain.KindAPILib, Private: true, APILib: maintain.APILib{Debug: true},
	}); err != nil {
		return err
	}

	if err := maintain.SaveFreePublicAPI(fsys, api); err != nil {
		return err
	}

	requests := make([]interaction, len(cfg.Requests))
	for i, url := range cfg.Requests {
		requests[i].Request.Method, requests[i].Request.URL = "GET", url
	}

	b, err := json.Marshal(requests, jsontext.Multiline(true), jsontext.WithIndent("\t"))
	if err != nil {
		return err
	}

	if err := fsys.MkdirAll("api", 0o755); err != nil {
		return err
	}

	return afero.WriteFile(fsys, "api/interactions.json", append(b, '\n'), 0o644)
}

// commit makes the first commit, and pushes it where GitHub has the
// repository.
func commit(ctx context.Context, dir string, cfg Config) error {
	steps := [][]string{
		{"git", "add", "-A"},
		{"git", "commit", "-q", "-m", "Start " + cfg.Name + " from its freepublicapis.com entry"},
	}

	if cfg.Token != "" {
		steps = append(steps, []string{"git", "push", "-u", "origin", "main"})
	}

	for _, s := range steps {
		if err := run(ctx, dir, s[0], s[1:]...); err != nil {
			return err
		}
	}

	return nil
}

func run(ctx context.Context, dir, name string, args ...string) error {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir

	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s %s: %w\n%s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}

	return nil
}

// tell says what was started and what is next.
func tell(cfg Config, dir string, api freepublicapis.API) {
	w := cfg.Out

	//nolint:errcheck
	fmt.Fprintf(w, "Started %s/%s in %s, from %s.\n", cfg.Owner, cfg.Name, dir, api.Title)

	if missing := api.Methods - len(cfg.Requests); missing > 0 {
		//nolint:errcheck
		fmt.Fprintf(w, "freepublicapis.com counts %d methods and %d requests were given: "+
			"add one to api/interactions.json for each of the %d missing.\n", api.Methods, len(cfg.Requests), missing)
	}

	switch {
	case cfg.Token == "":
		//nolint:errcheck
		fmt.Fprintf(w, "It is not on GitHub yet: set GITHUB_TOKEN and run devtool new again elsewhere, "+
			"or create github.com/%s/%s, private, and push to it.\n", cfg.Owner, cfg.Name)
	case !cfg.Commit:
		//nolint:errcheck
		fmt.Fprintf(w, "github.com/%s/%s is created, private and empty: commit and push to fill it.\n", cfg.Owner, cfg.Name)
	}

	//nolint:errcheck
	fmt.Fprintf(w, "Next: make generate, which records the requests and builds the specification and client.\n")
}
