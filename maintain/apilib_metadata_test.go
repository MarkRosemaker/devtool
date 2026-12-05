package maintain

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
)

func TestFreePublicAPIsFillsTheGitHubMetadata(t *testing.T) {
	repo := apilibRepo(t, true)
	runFreePublicAPIs(t, repo)

	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		t.Fatal(err)
	}

	if want := "Go library for the Free Games API."; !strings.HasPrefix(def.Description, want) {
		t.Errorf("description %q, want it to start %q", def.Description, want)
	}

	want := []string{
		"api", "api-client", "api-library", "go", "golang", "gorepo", "gorepo-api",
		"integration", "openapi", "openapi3", "secedgar",
	}
	if !slices.Equal(def.Topics, want) {
		t.Errorf("topics %q, want %q", def.Topics, want)
	}
}

func TestFreePublicAPIsKeepsTheOwnersMetadata(t *testing.T) {
	for name, file := range map[string]string{
		"both":        `{"kind": "apilib", "description": "Mine.", "topics": ["mine"]}`,
		"description": `{"kind": "apilib", "description": "Mine."}`,
		"topics":      `{"kind": "apilib", "topics": ["mine"]}`,
	} {
		t.Run(name, func(t *testing.T) {
			repo := apilibRepo(t, true)
			writeFile(t, repo.Fs(), DefinitionPath, file+"\n")
			runFreePublicAPIs(t, repo)

			def, _, err := LoadDefinition(repo.Fs())
			if err != nil {
				t.Fatal(err)
			}

			if name != "topics" && def.Description != "Mine." {
				t.Errorf("replaced the description: %q", def.Description)
			}

			if name != "description" && !slices.Equal(def.Topics, []string{"mine"}) {
				t.Errorf("replaced the topics: %q", def.Topics)
			}

			if def.Description == "" || len(def.Topics) == 0 {
				t.Errorf("did not fill in what was empty: %+v", def)
			}
		})
	}
}

// A run with nothing to fill in leaves devtool.json byte for byte.
func TestFreePublicAPIsLeavesFilledMetadata(t *testing.T) {
	repo := apilibRepo(t, true)
	runFreePublicAPIs(t, repo)

	before := readFile(t, repo.Fs(), DefinitionPath)
	odd := strings.Replace(before, "{", "{ ", 1) // what a rewrite would undo

	writeFile(t, repo.Fs(), DefinitionPath, odd)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), DefinitionPath); got != odd {
		t.Errorf("rewrote devtool.json:\n%s", got)
	}
}

func TestFreePublicAPIsMetadataOnlyForCatalogedLibraries(t *testing.T) {
	cli := apilibRepo(t, true)
	writeFile(t, cli.Fs(), DefinitionPath, `{"kind": "cli"}`+"\n")

	uncataloged := apilibRepo(t, true)
	if err := uncataloged.Fs().Remove(freePublicAPIsPath); err != nil {
		t.Fatal(err)
	}

	for name, repo := range map[string]*fakeRepo{"cli": cli, "no catalog entry": uncataloged} {
		before := readFile(t, repo.Fs(), DefinitionPath)
		runFreePublicAPIs(t, repo)

		if got := readFile(t, repo.Fs(), DefinitionPath); got != before {
			t.Errorf("%s: wrote devtool.json:\n%s", name, got)
		}
	}
}

func TestAPILibDescription(t *testing.T) {
	long := strings.Repeat("Ünïcödé sentence that is rather long. ", 12)

	for name, tc := range map[string]struct {
		title, description, want string
	}{
		"filler and prefix": {
			"Gamer Power", "Description: Find free games! FreePublicAPIs now has a free public API! Updated daily.",
			"Go library for the Gamer Power. Find free games! Updated daily.",
		},
		"version numbers": {
			"X", "Supports v1.2 and 3.5.1 alike. Done", "Go library for the X. Supports v1.2 and 3.5.1 alike. Done",
		},
		"nothing more": {"X", "", "Go library for the X."},
		"one long sentence": {
			"X", strings.Repeat("word ", 80) + "end.", "Go library for the X.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := apilibDescription(freepublicapis.API{Title: tc.title, Description: tc.description}); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	got := apilibDescription(freepublicapis.API{Title: "Ünïcödé", Description: long})
	if n := utf8.RuneCountInString(got); n > maxDescription || n < maxDescription-40 {
		t.Errorf("%d characters, want the most whole sentences within %d:\n%s", n, maxDescription, got)
	}

	if len(got) <= maxDescription {
		t.Errorf("the test needs more bytes than characters: %d", len(got))
	}

	if !strings.HasSuffix(got, "long.") {
		t.Errorf("cut a sentence part-way: %q", got)
	}
}

func TestAPILibTopics(t *testing.T) {
	got := apilibTopicsFor("Snapchat_Unofficial", "snapchat")
	for _, want := range []string{"snapchat", "snapchat-unofficial", "snapchat-unofficial-api", "go"} {
		if !slices.Contains(got, want) {
			t.Errorf("lacks %q: %q", want, got)
		}
	}

	if !slices.IsSorted(got) || len(slices.Compact(slices.Clone(got))) != len(got) {
		t.Errorf("not sorted without duplicates: %q", got)
	}

	if got := apilibTopicsFor(strings.Repeat("a", 48), "a"); slices.Contains(got, strings.Repeat("a", 48)+"-api") {
		t.Errorf("kept a topic longer than %d characters: %q", maxTopic, got)
	}

	for in, want := range map[string]string{"--Odd  Name!": "odd-name", "ü": "", "-": ""} {
		if got := topic(in); got != want {
			t.Errorf("topic(%q) = %q, want %q", in, got, want)
		}
	}
}
