package publish

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fake is a repository on a stand-in for GitHub.
type fake struct {
	private     bool
	description string
	files       map[string]string
	fileErr     error

	madePublic bool
}

func (f *fake) Private(context.Context, string, string) (bool, string, error) {
	return f.private, f.description, nil
}

func (f *fake) File(_ context.Context, _, _, path string) ([]byte, error) {
	if f.fileErr != nil {
		return nil, f.fileErr
	}

	b, ok := f.files[path]
	if !ok {
		return nil, ErrNotFound
	}

	return []byte(b), nil
}

func (f *fake) MakePublic(context.Context, string, string) error {
	f.madePublic = true
	return nil
}

const gamerpowerEntry = `{
  "id": 182,
  "emoji": "🎮",
  "title": "GamerPower",
  "description": "Free games and loot, as they are given away.",
  "documentation": "https://www.gamerpower.com/api-read",
  "methods": 3,
  "health": 100,
  "source": "https://www.freepublicapis.com/gamerpower-api"
}`

// library is go-api-libs/gamerpower as publish finds it: private, an API
// library whose tests cover coverage of it.
func library(coverage string) *fake {
	return &fake{private: true, files: map[string]string{
		"devtool.json":        `{"kind": "apilib", "private": true, "coverage": ` + coverage + `}`,
		"freepublicapis.json": gamerpowerEntry,
		"api/openapi.json":    `{"openapi": "3.1.0"}`,
	}}
}

func TestPublish(t *testing.T) {
	host := library("85.5")

	res, err := Publish(t.Context(), host, "go-api-libs", "gamerpower")
	if err != nil {
		t.Fatal(err)
	}

	if !host.madePublic || res.WasPublic {
		t.Errorf("made public %v, WasPublic %v: want it made public now", host.madePublic, res.WasPublic)
	}

	if res.Repo != "https://github.com/go-api-libs/gamerpower" ||
		res.Spec != "https://github.com/go-api-libs/gamerpower/blob/main/api/openapi.json" {
		t.Errorf("links %q and %q", res.Repo, res.Spec)
	}

	for _, want := range []string{
		"🎮 GamerPower for Go\n",
		"Free games and loot, as they are given away.",
		"go get github.com/go-api-libs/gamerpower",
		// The specification on its own, for those who write no Go.
		"Not writing Go? The OpenAPI specification is there on its own",
		res.Spec,
		res.Repo + "\n",
	} {
		if !strings.Contains(res.Post, want) {
			t.Errorf("the post lacks %q:\n%s", want, res.Post)
		}
	}
}

func TestPublishRefuses(t *testing.T) {
	for name, c := range map[string]struct {
		host *fake
		want string
	}{
		"coverage below the floor": {library("79.9"), "cover 79.9%, below the 80%"},
		"no coverage recorded":     {library("0"), "cover 0.0%"},
		"not an API library": {&fake{private: true, files: map[string]string{
			"devtool.json": `{"kind": "library", "coverage": 95}`, "api/openapi.json": "{}",
		}}, "is no API library"},
		"no definition":    {&fake{private: true, files: map[string]string{}}, "is no API library"},
		"no specification": {func() *fake { f := library("90"); delete(f.files, "api/openapi.json"); return f }(), "has no api/openapi.json"},
		"a file unread":    {func() *fake { f := library("90"); f.fileErr = errors.New("403 Forbidden"); return f }(), "403 Forbidden"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Publish(t.Context(), c.host, "go-api-libs", "gamerpower")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want it to say %q", err, c.want)
			}

			if c.host.madePublic {
				t.Error("made a repository public that was refused")
			}
		})
	}
}

// TestPublishWhatIsPublic: a library public already is left as it is, and
// its post given all the same.
func TestPublishWhatIsPublic(t *testing.T) {
	host := library("90")
	host.private = false

	res, err := Publish(t.Context(), host, "go-api-libs", "gamerpower")
	if err != nil {
		t.Fatal(err)
	}

	if host.madePublic || !res.WasPublic || res.Post == "" {
		t.Errorf("made public %v, WasPublic %v, post %q", host.madePublic, res.WasPublic, res.Post)
	}
}

// TestPublishNamed: a library devtool.json names is posted under that name,
// with the catalog's emoji, as its README is titled.
func TestPublishNamed(t *testing.T) {
	host := library("90")
	host.files["devtool.json"] = `{"name": "Free Games", "kind": "apilib", "private": true, "coverage": 90}`

	res, err := Publish(t.Context(), host, "go-api-libs", "gamerpower")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(res.Post, "🎮 Free Games for Go\n") {
		t.Errorf("post:\n%s", res.Post)
	}
}

// TestPublishWithoutCatalog: a library the catalog does not list is named
// after its repository and described as GitHub describes it.
func TestPublishWithoutCatalog(t *testing.T) {
	host := library("90")
	delete(host.files, "freepublicapis.json")
	host.description = "Every LeetCode problem, to scaffold a solution from."

	res, err := Publish(t.Context(), host, "go-api-libs", "leetcode")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.HasPrefix(res.Post, "leetcode for Go\n\nEvery LeetCode problem") {
		t.Errorf("post:\n%s", res.Post)
	}
}
