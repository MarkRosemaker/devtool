// Package newrepo starts a repository under one of the owner's accounts, laid
// out by devtool. An API library under go-api-libs is started from its entry
// in freepublicapis.com's catalog, or from a title and a description for an
// API the catalog does not list, and the requests to make to the API, ready
// for make generate.
package newrepo

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/ghrepo"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/google/go-github/v80/github"
	"github.com/spf13/afero"
)

// Owner is whose API libraries this starts, an organisation on GitHub.
const Owner = "go-api-libs"

// account is what is known of an owner new starts repositories for.
type account struct {
	// org is an organisation on GitHub, rather than a user.
	org bool

	// kind is the kind started where none is asked for, or empty where one
	// must be. With fixed, it is the only kind started there.
	kind  maintain.Kind
	fixed bool
}

// accounts are the owners new starts repositories for.
var accounts = map[string]account{
	"MarkRosemaker": {},
	Owner:           {org: true, kind: maintain.KindAPILib, fixed: true},
	"faetools":      {org: true, kind: maintain.KindHugo},
}

// kinds are the kinds a repository outside go-api-libs can be, in the order
// they are listed.
var kinds = []maintain.Kind{maintain.KindLibrary, maintain.KindCLI, maintain.KindWebapp, maintain.KindHugo, maintain.KindFaesite}

// kindNames are what a repository of each kind is, as a sentence says it.
var kindNames = map[maintain.Kind]string{
	maintain.KindLibrary: "a library",
	maintain.KindCLI:     "a command",
	maintain.KindWebapp:  "a web app",
	maintain.KindHugo:    "a Hugo module",
	maintain.KindFaesite: "a Fae Site",
	maintain.KindAPILib:  "an API library",
}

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

	// Kind is what the repository is. The owner decides it where it can, and
	// it is required otherwise.
	Kind maintain.Kind

	// CatalogID is the API's ID in freepublicapis.com's catalog, or 0 for an
	// API it does not list, which Title and Description then describe.
	CatalogID int

	// Title, Description and Docs describe an API the catalog does not list,
	// as an entry would: its name, such as "LeetCode API", what it offers,
	// and, optionally, where it is documented. No entry is written for it.
	// Description alone is what any other repository offers, optional.
	Title, Description string
	Docs               *url.URL

	// Requests are the URLs to send a GET to, which make generate records
	// and builds the specification from.
	Requests []string

	// Token creates the repository on GitHub, private.
	// Without one it is started here only, and finishing it is said.
	Token string

	// Commit makes the first commit, and pushes it where there is a
	// repository on GitHub to push to.
	Commit bool

	// Fetch asks the catalog for the entry, Start lays out an API the catalog
	// does not list from what its flags say, and Update lays the repository
	// out once its specification files are written: a test replaces them.
	// Only an API library needs Fetch and Start.
	Fetch  func(ctx context.Context, id int) (freepublicapis.API, error)
	Start  func(ctx context.Context, dir string, api freepublicapis.API) error
	Update func(ctx context.Context, dir string) error

	// Out is told what was done and what is next.
	Out io.Writer
}

// New starts the repository Config describes and returns its directory.
func New(ctx context.Context, cfg Config) (string, error) {
	kind, err := kindOf(cfg)
	if err != nil {
		return "", err
	}

	cfg.Kind = kind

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

	api, err := describe(ctx, cfg)
	if err != nil {
		return "", err
	}

	repo, err := create(ctx, base, cfg)
	if err != nil {
		return "", err
	}

	// Committed and pushed below where asked; otherwise main is claimed now.
	if cfg.Token != "" && !cfg.Commit {
		if err := startMain(ctx, dir, startMessage(cfg)); err != nil {
			return dir, err
		}
	}

	if err := writeSpecification(ctx, dir, repo.Fs, cfg, api); err != nil {
		return dir, err
	}

	if apiLib(cfg) && !cataloged(cfg) {
		if err := cfg.Start(ctx, dir, api); err != nil {
			return dir, fmt.Errorf("starting %s: %w", dir, err)
		}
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

// kindOf is the kind cfg starts: the one it names, or its owner's default.
func kindOf(cfg Config) (maintain.Kind, error) {
	acc, ok := accounts[cfg.Owner]
	switch {
	case !ok:
		return "", fmt.Errorf("devtool new starts repositories under %s, not %s", ownerList(), cfg.Owner)
	case acc.fixed && cfg.Kind != "" && cfg.Kind != acc.kind:
		return "", fmt.Errorf("every repository under %s is %s, so --kind=%s is not one", cfg.Owner, acc.kind, cfg.Kind)
	case cfg.Kind == "" && acc.kind != "":
		return acc.kind, nil
	case acc.fixed:
		return acc.kind, nil
	case cfg.Kind == maintain.KindAPILib:
		return "", fmt.Errorf("an API library is started under %s: devtool new %s/%s", Owner, Owner, cfg.Name)
	case cfg.Kind == "":
		return "", fmt.Errorf("--kind is required under %s: %s", cfg.Owner, kindList())
	case !slices.Contains(kinds, cfg.Kind):
		return "", fmt.Errorf("--kind=%s is no kind: %s", cfg.Kind, kindList())
	}

	return cfg.Kind, nil
}

// ownerList names the owners new starts repositories for.
func ownerList() string {
	return strings.Join(slices.Sorted(maps.Keys(accounts)), ", ")
}

// kindList names the kinds a repository outside go-api-libs can be.
func kindList() string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}

	return strings.Join(names, ", ")
}

func check(cfg Config) error {
	switch {
	case len(cfg.Name) > maxName:
		return fmt.Errorf("%q is longer than %d characters", cfg.Name, maxName)
	case !validName.MatchString(cfg.Name):
		return fmt.Errorf("%q is no repository name: lower-case letters and digits, words joined by single dashes", cfg.Name)
	case !apiLib(cfg):
		return checkOther(cfg)
	case cfg.CatalogID < 0:
		return fmt.Errorf("%d is no freepublicapis.com ID", cfg.CatalogID)
	case cfg.CatalogID > 0 && (cfg.Title != "" || cfg.Description != "" || cfg.Docs != nil):
		return errors.New("--title, --description and --docs describe an API freepublicapis.com does not list, " +
			"and its entry describes this one")
	case cfg.CatalogID == 0 && (strings.TrimSpace(cfg.Title) == "" || strings.TrimSpace(cfg.Description) == ""):
		return errors.New("the API's freepublicapis.com ID is required, --freepublicapis=<id>, " +
			"or, for an API it does not list, --title and --description")
	}

	for _, r := range cfg.Requests {
		if !strings.HasPrefix(r, "https://") && !strings.HasPrefix(r, "http://") {
			return fmt.Errorf("request %q is no URL", r)
		}
	}

	return nil
}

// checkOther refuses for a repository other than an API library what only an
// API library takes.
func checkOther(cfg Config) error {
	if cfg.CatalogID != 0 || cfg.Title != "" || cfg.Docs != nil || len(cfg.Requests) > 0 {
		return fmt.Errorf("--freepublicapis, --title, --docs and --request start an API library, under %s, "+
			"and %s/%s is %s", Owner, cfg.Owner, cfg.Name, cfg.Kind)
	}

	return nil
}

// apiLib reports whether the repository started is an API library.
func apiLib(cfg Config) bool { return cfg.Kind == maintain.KindAPILib }

// cataloged reports whether the repository is started from a catalog entry.
func cataloged(cfg Config) bool { return cfg.CatalogID > 0 }

// describe is what the repository is started from: the API's catalog entry,
// or what the flags say of an API the catalog does not list.
func describe(ctx context.Context, cfg Config) (freepublicapis.API, error) {
	if !cataloged(cfg) {
		api := freepublicapis.API{Title: strings.TrimSpace(cfg.Title), Description: strings.TrimSpace(cfg.Description)}
		if cfg.Docs != nil {
			api.Documentation = *cfg.Docs
		}

		return api, nil
	}

	api, err := cfg.Fetch(ctx, cfg.CatalogID)
	if err != nil {
		return freepublicapis.API{}, fmt.Errorf("asking freepublicapis.com for API %d: %w", cfg.CatalogID, err)
	}

	if api.ID != cfg.CatalogID || api.Title == "" {
		return freepublicapis.API{}, fmt.Errorf("freepublicapis.com has no API %d", cfg.CatalogID)
	}

	return api, nil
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
// a token the repository on GitHub, private until it is published, under the
// organisation or, for a user, under whoever the token is.
func create(ctx context.Context, base string, cfg Config) (*ghrepo.Repository, error) {
	opts := []ghrepo.Option{ghrepo.WithBaseDir(base), ghrepo.MakeDirAll, ghrepo.InitGit, ghrepo.CreateRemote}

	if cfg.Token == "" {
		// Nothing to ask GitHub, and nobody to ask it as.
		opts = append(opts, ghrepo.WithGithubRepo(&github.Repository{}))
	} else {
		opts = append(opts, ghrepo.CreateOnGitHub)
		if accounts[cfg.Owner].org {
			opts = append(opts, ghrepo.OwnerIsOrg)
		}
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
// module and devtool.json, and for an API library the catalog entry if there
// is one and the requests to record.
func writeSpecification(ctx context.Context, dir string, fsys afero.Fs, cfg Config, api freepublicapis.API) error {
	if err := run(ctx, dir, "go", "mod", "init", "github.com/"+cfg.Owner+"/"+cfg.Name); err != nil {
		return err
	}

	if !apiLib(cfg) {
		return maintain.SaveDefinition(fsys, maintain.Definition{
			Kind: cfg.Kind, Private: true, Description: strings.TrimSpace(cfg.Description),
		})
	}

	if err := maintain.SaveDefinition(fsys, maintain.Definition{
		Kind: maintain.KindAPILib, Private: true, APILib: maintain.APILib{Debug: true},
	}); err != nil {
		return err
	}

	if cataloged(cfg) {
		if err := maintain.SaveFreePublicAPI(fsys, api); err != nil {
			return err
		}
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
		{"git", "commit", "-q", "-m", startMessage(cfg)},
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

// startMain pushes an empty first commit on main to the empty repository on
// GitHub. GitHub makes the first branch pushed its default, and a session that
// pushes its own branch first leaves that branch the default for good.
func startMain(ctx context.Context, dir, message string) error {
	for _, s := range [][]string{
		{"git", "commit", "-q", "--allow-empty", "-m", message},
		{"git", "push", "-q", "-u", "origin", "main"},
	} {
		if err := run(ctx, dir, s[0], s[1:]...); err != nil {
			return err
		}
	}

	return nil
}

// startMessage is the first commit's message.
func startMessage(cfg Config) string {
	if cataloged(cfg) {
		return "Start " + cfg.Name + " from its freepublicapis.com entry"
	}

	return "Start " + cfg.Name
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

	if apiLib(cfg) {
		//nolint:errcheck
		fmt.Fprintf(w, "Started %s/%s in %s, from %s.\n", cfg.Owner, cfg.Name, dir, api.Title)
	} else {
		//nolint:errcheck
		fmt.Fprintf(w, "Started %s/%s in %s, %s.\n", cfg.Owner, cfg.Name, dir, kindNames[cfg.Kind])
	}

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
		fmt.Fprintf(w, "github.com/%s/%s is created, private, with an empty first commit on main, "+
			"so main is its default branch: commit on top of it and push.\n", cfg.Owner, cfg.Name)
	}

	if apiLib(cfg) {
		//nolint:errcheck
		fmt.Fprintf(w, "Next: make generate, which records the requests and builds the specification and client.\n")
	} else {
		//nolint:errcheck
		fmt.Fprintf(w, "Next: write it, then run make ready.\n")
	}

	//nolint:errcheck
	fmt.Fprintf(w, "To have it maintained, send patchpal /run %s/%s, which adds it to the portfolio.\n", cfg.Owner, cfg.Name)
}
