package newrepo

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/afero"
)

var gamerpower = freepublicapis.API{
	ID: 182, Emoji: "🎮", Title: "GamerPower", Methods: 3,
	Documentation: url.URL{Scheme: "https", Host: "www.gamerpower.com", Path: "/api-read"},
}

// config starts go-api-libs/gamerpower in dir with one request, the catalog
// and the layout replaced, and what the layout was asked for counted.
func config(t *testing.T, dir string, updated *int) (Config, *bytes.Buffer) {
	t.Helper()

	t.Setenv("GIT_AUTHOR_NAME", "test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@example.com")

	var out bytes.Buffer

	return Config{
		Dir:       dir,
		Owner:     Owner,
		Name:      "gamerpower",
		CatalogID: gamerpower.ID,
		Requests:  []string{"https://www.gamerpower.com/api/giveaways"},
		Fetch: func(context.Context, int) (freepublicapis.API, error) {
			return gamerpower, nil
		},
		Update: func(_ context.Context, d string) error {
			if _, err := os.Stat(filepath.Join(d, "go.mod")); err != nil {
				t.Errorf("laid out before go.mod was written: %v", err)
			}

			*updated++

			return nil
		},
		Out: &out,
	}, &out
}

func TestNewStartsTheLibrary(t *testing.T) {
	updated := 0
	cfg, out := config(t, t.TempDir(), &updated)

	dir, err := New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(cfg.Dir, Owner, "gamerpower"); dir != want {
		t.Fatalf("started in %s, want %s", dir, want)
	}

	if updated != 1 {
		t.Fatalf("laid out %d times, want once", updated)
	}

	gomod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil || !strings.Contains(string(gomod), "module github.com/go-api-libs/gamerpower\n") {
		t.Fatalf("go.mod: %q, %v", gomod, err)
	}

	def, err := os.ReadFile(filepath.Join(dir, "devtool.json"))
	if err != nil || !strings.Contains(string(def), `"kind": "apilib"`) || !strings.Contains(string(def), `"private": true`) ||
		!strings.Contains(string(def), `"debug": true`) {
		t.Fatalf("devtool.json: %s, %v", def, err)
	}

	if entry, ok, err := maintain.LoadFreePublicAPI(afero.NewBasePathFs(afero.NewOsFs(), dir)); err != nil || !ok ||
		entry != gamerpower {
		t.Fatalf("freepublicapis.json: %+v, %t, %v", entry, ok, err)
	}

	var requests []map[string]map[string]string
	if b, err := os.ReadFile(filepath.Join(dir, "api", "interactions.json")); err != nil {
		t.Fatal(err)
	} else if err := json.Unmarshal(b, &requests); err != nil {
		t.Fatal(err)
	}

	if len(requests) != 1 || requests[0]["request"]["method"] != "GET" ||
		requests[0]["request"]["url"] != cfg.Requests[0] {
		t.Fatalf("interactions.json: %v", requests)
	}

	remote, err := exec.CommandContext(t.Context(), "git", "-C", dir, "remote", "get-url", "origin").Output()
	if err != nil || strings.TrimSpace(string(remote)) != "https://github.com/go-api-libs/gamerpower.git" {
		t.Fatalf("origin: %q, %v", remote, err)
	}

	if _, err := exec.CommandContext(t.Context(), "git", "-C", dir, "rev-parse", "HEAD").Output(); err == nil {
		t.Fatal("committed with Commit unset")
	}

	for _, want := range []string{"3 methods and 1 requests", "not on GitHub yet", "make generate"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestNewInTheOwnersDirectory(t *testing.T) {
	updated := 0
	cfg, _ := config(t, filepath.Join(t.TempDir(), Owner), &updated)

	if err := os.Mkdir(cfg.Dir, 0o755); err != nil {
		t.Fatal(err)
	}

	dir, err := New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(cfg.Dir, "gamerpower"); dir != want {
		t.Fatalf("started in %s, want %s", dir, want)
	}
}

func TestNewCommits(t *testing.T) {
	updated := 0
	cfg, out := config(t, t.TempDir(), &updated)
	cfg.Commit = true
	cfg.Requests = append(cfg.Requests, "https://a/1", "https://a/2")

	dir, err := New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	files, err := exec.CommandContext(t.Context(), "git", "-C", dir, "ls-files").Output()
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(string(files), "freepublicapis.json") {
		t.Fatalf("first commit lacks the catalog entry:\n%s", files)
	}

	if strings.Contains(out.String(), "methods and") {
		t.Errorf("warned of missing requests where every method has one:\n%s", out)
	}
}

// TestNewWithoutCatalog starts an API the catalog does not list, from a title and a description, and writes no entry
// for it.
func TestNewWithoutCatalog(t *testing.T) {
	updated := 0
	cfg, out := config(t, t.TempDir(), &updated)
	cfg.Name, cfg.CatalogID, cfg.Commit = "leetcode", 0, true
	cfg.Title, cfg.Description = " LeetCode API ", "Every algorithm problem LeetCode has."
	cfg.Docs = &url.URL{Scheme: "https", Host: "leetcode.com"}
	cfg.Requests = []string{"https://leetcode.com/api/problems/algorithms/"}
	cfg.Fetch = func(context.Context, int) (freepublicapis.API, error) {
		t.Error("asked the catalog for an API it does not list")
		return freepublicapis.API{}, errFail
	}

	var started freepublicapis.API

	cfg.Start = func(_ context.Context, d string, api freepublicapis.API) error {
		if updated != 0 {
			t.Error("started after it was laid out")
		}

		if _, err := os.Stat(filepath.Join(d, "devtool.json")); err != nil {
			t.Errorf("started before devtool.json was written: %v", err)
		}

		started = api

		return nil
	}

	dir, err := New(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}

	want := freepublicapis.API{
		Title: "LeetCode API", Description: cfg.Description, Documentation: url.URL{Scheme: "https", Host: "leetcode.com"},
	}
	if started != want || updated != 1 {
		t.Fatalf("started from %+v and laid out %d times, want %+v and once", started, updated, want)
	}

	if _, ok, err := maintain.LoadFreePublicAPI(afero.NewBasePathFs(afero.NewOsFs(), dir)); ok || err != nil {
		t.Fatalf("wrote a catalog entry: %t, %v", ok, err)
	}

	msg, err := exec.CommandContext(t.Context(), "git", "-C", dir, "log", "-1", "--format=%s").Output()
	if err != nil || strings.TrimSpace(string(msg)) != "Start leetcode" {
		t.Fatalf("first commit: %q, %v", msg, err)
	}

	if !strings.Contains(out.String(), "from LeetCode API") || strings.Contains(out.String(), "methods and") {
		t.Errorf("output:\n%s", out)
	}
}

func TestNewRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*Config)
		want   string
	}{
		"another owner": {func(c *Config) { c.Owner = "MarkRosemaker" }, "under go-api-libs"},
		"upper case":    {func(c *Config) { c.Name = "GamerPower" }, "no repository name"},
		"double dash":   {func(c *Config) { c.Name = "gamer--power" }, "no repository name"},
		"too long":      {func(c *Config) { c.Name = strings.Repeat("a", maxName+1) }, "longer than"},
		"no catalog ID": {func(c *Config) { c.CatalogID = 0 }, "-freepublicapis"},
		"no title":      {func(c *Config) { c.CatalogID, c.Description = 0, "Problems." }, "-title and -description"},
		"both":          {func(c *Config) { c.Title = "GamerPower" }, "freepublicapis.com does not list"},
		"negative ID":   {func(c *Config) { c.CatalogID = -1 }, "no freepublicapis.com ID"},
		"start failing": {func(c *Config) {
			c.CatalogID, c.Title, c.Description = 0, "LeetCode API", "Problems."
			c.Start = func(context.Context, string, freepublicapis.API) error { return errFail }
		}, "starting"},
		"no URL":         {func(c *Config) { c.Requests = []string{"giveaways"} }, "no URL"},
		"catalog fails":  {func(c *Config) { c.Fetch = fail }, "asking freepublicapis.com"},
		"another entry":  {func(c *Config) { c.CatalogID = 7 }, "has no API 7"},
		"existing":       {func(c *Config) { mkdir(t, filepath.Join(c.Dir, Owner, c.Name)) }, "already exists"},
		"inside git":     {func(c *Config) { gitInit(t, c.Dir) }, "inside another"},
		"layout failing": {func(c *Config) { c.Update = func(context.Context, string) error { return errFail } }, "laying out"},
	} {
		t.Run(name, func(t *testing.T) {
			updated := 0
			cfg, _ := config(t, t.TempDir(), &updated)
			tc.change(&cfg)

			_, err := New(t.Context(), cfg)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

var errFail = errors.New("failing")

func fail(context.Context, int) (freepublicapis.API, error) {
	return freepublicapis.API{}, errFail
}

func mkdir(t *testing.T, dir string) {
	t.Helper()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
}

func gitInit(t *testing.T, dir string) {
	t.Helper()

	if out, err := exec.CommandContext(t.Context(), "git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

// TestStartMain: the first branch pushed to an empty repository on GitHub
// becomes its default, so main is pushed first, empty, before anything else
// can be.
func TestStartMain(t *testing.T) {
	updated := 0
	cfg, _ := config(t, t.TempDir(), &updated)

	git := func(dir string, args ...string) string {
		t.Helper()

		out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}

		return strings.TrimSpace(string(out))
	}

	remote := filepath.Join(t.TempDir(), "remote.git")
	git(t.TempDir(), "init", "-q", "--bare", "--initial-branch=main", remote)

	dir := filepath.Join(t.TempDir(), "gamerpower")
	git(t.TempDir(), "init", "-q", "--initial-branch=main", dir)
	git(dir, "config", "commit.gpgsign", "false")
	git(dir, "remote", "add", "origin", remote)

	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := startMain(t.Context(), dir, startMessage(cfg)); err != nil {
		t.Fatal(err)
	}

	if got := git(remote, "for-each-ref", "--format=%(refname)", "refs/heads"); got != "refs/heads/main" {
		t.Errorf("the remote has %q, want main alone", got)
	}

	if got := git(remote, "log", "--format=%s", "main"); got != "Start gamerpower from its freepublicapis.com entry" {
		t.Errorf("main's commits: %q", got)
	}

	if got := git(remote, "ls-tree", "-r", "--name-only", "main"); got != "" {
		t.Errorf("the first commit carries %q, want nothing: what was laid out is the user's to commit", got)
	}

	if got := git(dir, "rev-parse", "--abbrev-ref", "main@{upstream}"); got != "origin/main" {
		t.Errorf("main tracks %q, want origin/main, so a plain push works", got)
	}
}
