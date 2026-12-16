package maintain

import (
	"slices"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// handGenerate is a hand-written generate.go running the standard commands
// without devtool's flags, then the lines given.
func handGenerate(lines ...string) string {
	src := "package main\n\n" +
		directivePrefix + "go tool openapi-enrich\n" +
		directivePrefix + "go tool openapi-flatten\n" +
		directivePrefix + "go tool openapi-compress\n"

	for _, l := range lines {
		src += directivePrefix + l + "\n"
	}

	return src
}

// TestAdoptGenerate reads the generate.go files the go-api-libs in the
// portfolio were written with.
func TestAdoptGenerate(t *testing.T) {
	const asyncapi = "go tool asyncapi-codegen -spec api/asyncapi.json -out pkg/ws -pkg ws -client"

	for name, tc := range map[string]struct {
		module string
		src    string
		want   APILib
		own    bool
	}{
		"plain": {"github.com/go-api-libs/go-pkgsite", handGenerate("go tool openapi-codegen -client"), APILib{}, false},
		"fake":  {"github.com/go-api-libs/go-pkgsite", handGenerate("go tool openapi-codegen -client -fake"), APILib{}, false},
		"debug": {"github.com/go-api-libs/toggl", handGenerate("go tool openapi-codegen -client -debug"), APILib{Debug: true}, false},
		"agent quoted": {
			"github.com/go-api-libs/habitica",
			handGenerate(`go tool openapi-codegen -client -agent "Habitica API Library (github.com/go-api-libs/habitica)" -debug`),
			APILib{Debug: true, Agent: "Habitica API Library (github.com/go-api-libs/habitica)"},
			false,
		},
		"agent with =": {
			"github.com/go-api-libs/yahoo-finance",
			handGenerate("go tool openapi-codegen -client -debug -agent=Mozilla/5.0"),
			APILib{Debug: true, Agent: "Mozilla/5.0"},
			false,
		},
		"a further command": {
			"github.com/go-api-libs/finnhub",
			handGenerate("go tool openapi-codegen -client -debug -agent Mozilla/5.0", asyncapi),
			APILib{Debug: true, Agent: "Mozilla/5.0", Generate: []string{asyncapi}},
			false,
		},
		"the package devtool names": {
			"github.com/go-api-libs/snapchat-unofficial",
			handGenerate("go tool openapi-codegen -client -debug -pkg snapchat"),
			APILib{Debug: true},
			false,
		},
		"its own pipeline":    {"github.com/go-api-libs/notion", "package notion\n\n" + directivePrefix + "go run api/fetch.go\n", APILib{}, true},
		"another package":     {"github.com/go-api-libs/x", handGenerate("go tool openapi-codegen -client -pkg other"), APILib{}, true},
		"a flag unknown":      {"github.com/go-api-libs/x", handGenerate("go tool openapi-codegen -client -server"), APILib{}, true},
		"no client":           {"github.com/go-api-libs/x", handGenerate("go tool openapi-codegen -js"), APILib{}, true},
		"agent without value": {"github.com/go-api-libs/x", handGenerate("go tool openapi-codegen -client -agent"), APILib{}, true},
		"two clients":         {"github.com/go-api-libs/x", handGenerate("go tool openapi-codegen -client", "go tool openapi-codegen -client"), APILib{}, true},
		"a broken quote":      {"github.com/go-api-libs/x", handGenerate(`go tool openapi-codegen -client -agent "open`), APILib{}, true},
		"a quote mid-word":    {"github.com/go-api-libs/x", handGenerate(`go tool openapi-codegen -client -agent="a b"`), APILib{}, true},
		"a bad escape":        {"github.com/go-api-libs/x", handGenerate(`go tool openapi-codegen -client -agent "\q"`), APILib{}, true},
	} {
		t.Run(name, func(t *testing.T) {
			got, own := adoptGenerate([]byte(tc.src), tc.module)
			if own != tc.own || !got.equal(tc.want) {
				t.Errorf("got %+v, own %t; want %+v, own %t", got, own, tc.want, tc.own)
			}
		})
	}
}

// TestGenerateWritesWhatWasAdopted: what is adopted from a generate.go comes
// out of devtool's again, so taking one over changes nothing it runs but the
// standard commands' own flags.
func TestGenerateWritesWhatWasAdopted(t *testing.T) {
	lib := APILib{Debug: true, Agent: "Habitica API Library (x)", Generate: []string{"go run ./cmd/extra"}}
	src := string(apilibGenerate("github.com/go-api-libs/habitica", lib))

	if !strings.Contains(src, `go tool openapi-codegen -client -fake -debug -agent "Habitica API Library (x)"`+"\n"+
		directivePrefix+"go run ./cmd/extra\n") {
		t.Errorf("generate.go:\n%s", src)
	}

	if again, own := adoptGenerate([]byte(src), "github.com/go-api-libs/habitica"); own || !again.equal(lib) {
		t.Errorf("read back %+v, own %t", again, own)
	}
}

// A library with a specification of its own and no catalog entry gets
// devtool's generate.go; a support library with neither gets none.
func TestFreePublicAPIsGenerateWithoutACatalogEntry(t *testing.T) {
	repo := apilibRepo(t, true)
	if err := repo.Fs().Remove(freePublicAPIsPath); err != nil {
		t.Fatal(err)
	}

	writeFile(t, repo.Fs(), openAPIPath, "{}\n")
	writeFile(t, repo.Fs(), "generate.go", handGenerate("go tool openapi-codegen -client -debug"))
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); !strings.HasPrefix(got, goGenerated) || !strings.Contains(got, "package secedgar\n") {
		t.Errorf("generate.go:\n%s", got)
	}

	if !loadDef(t, repo).APILib.Debug {
		t.Error("debug mode was not recorded")
	}

	support := apilibRepo(t, true)
	if err := support.Fs().Remove(freePublicAPIsPath); err != nil {
		t.Fatal(err)
	}

	runFreePublicAPIs(t, support)

	if ok, _ := afero.Exists(support.Fs(), "generate.go"); ok {
		t.Error("gave a library without a specification a generate.go")
	}
}

// A library whose generate.go is its own keeps it, recorded so, and devtool
// leaves even one of its own alone once devtool.json says so.
func TestFreePublicAPIsLeavesAnOwnPipeline(t *testing.T) {
	const own = "package notion\n\n" + directivePrefix + "go run api/fetch.go\n"

	repo := apilibRepo(t, true)
	writeFile(t, repo.Fs(), "generate.go", own)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); got != own {
		t.Errorf("took over its own pipeline:\n%s", got)
	}

	if !loadDef(t, repo).APILib.OwnGenerate {
		t.Error("its own pipeline was not recorded")
	}

	declared := apilibRepo(t, true)
	writeFile(t, declared.Fs(), DefinitionPath, `{"kind": "apilib", "apilib": {"ownGenerate": true}}`+"\n")
	runFreePublicAPIs(t, declared)

	if ok, _ := afero.Exists(declared.Fs(), "generate.go"); ok {
		t.Error("wrote generate.go where devtool.json says it is the library's own")
	}
}

// devtool.json's own say comes before what a generate.go says, and taking
// over a generate.go that says nothing more leaves devtool.json as it was.
func TestFreePublicAPIsAdoptionKeepsDevtoolJSON(t *testing.T) {
	repo := apilibRepo(t, true)
	writeFile(t, repo.Fs(), DefinitionPath,
		`{"kind": "apilib", "description": "Mine.", "topics": ["mine"], "apilib": {"agent": "mine/1"}}`+"\n")
	writeFile(t, repo.Fs(), "generate.go", handGenerate("go tool openapi-codegen -client -agent theirs/2"))
	runFreePublicAPIs(t, repo)

	if got := loadDef(t, repo).APILib.Agent; got != "mine/1" {
		t.Errorf("agent %q, want devtool.json's", got)
	}

	plain := apilibRepo(t, true)
	runFreePublicAPIs(t, plain)

	odd := strings.Replace(readFile(t, plain.Fs(), DefinitionPath), "{", "{ ", 1) // what a rewrite would undo
	writeFile(t, plain.Fs(), DefinitionPath, odd)
	writeFile(t, plain.Fs(), "generate.go", handGenerate("go tool openapi-codegen -client"))
	runFreePublicAPIs(t, plain)

	if got := readFile(t, plain.Fs(), DefinitionPath); got != odd {
		t.Errorf("rewrote devtool.json with nothing to record:\n%s", got)
	}
}

func TestSplitDirective(t *testing.T) {
	got, ok := splitDirective(`go tool x  -a "b c" d`)
	if want := []string{"go", "tool", "x", "-a", "b c", "d"}; !ok || !slices.Equal(got, want) {
		t.Errorf("got %q, %t; want %q", got, ok, want)
	}

	for in, want := range map[string]string{"plain": "plain", "a b": `"a b"`, `say "hi"`: `"say \"hi\""`, "": `""`} {
		if got := directiveWord(in); got != want {
			t.Errorf("directiveWord(%q) = %s, want %s", in, got, want)
		}
	}
}
