package maintain

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/openapi"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/afero"
)

// gamerpower is go-api-libs/gamerpower's catalog entry.
const gamerpower = `{
  "id": 182,
  "emoji": "🎮",
  "title": "Free Games API",
  "description": "The GamerPower API provides access to free games.",
  "documentation": "https://www.gamerpower.com/api-read",
  "methods": 1,
  "health": 95,
  "source": "https://freepublicapis.com/free-games-api"
}`

// apilibRepo is an API library with a catalog entry, with go.mod having the
// tools generate.go runs where tools is set.
func apilibRepo(t *testing.T, tools bool) *fakeRepo {
	t.Helper()

	repo := &fakeRepo{}
	mod := "module github.com/go-api-libs/sec-edgar\n\ngo 1.27\n"

	if tools {
		mod += "\ntool (\n\t" + strings.Join(apilibTools, "\n\t") + "\n)\n"
	}

	writeFile(t, repo.Fs(), "go.mod", mod)
	writeFile(t, repo.Fs(), DefinitionPath, `{"kind": "apilib"}`+"\n")
	writeFile(t, repo.Fs(), freePublicAPIsPath, gamerpower)

	return repo
}

func runFreePublicAPIs(t *testing.T, repo *fakeRepo) {
	t.Helper()

	if err := FreePublicAPIsTask(repo, false).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func loadSpec(t *testing.T, repo *fakeRepo) *openapi.Document {
	t.Helper()

	doc, err := openapi.LoadFromDataJSON([]byte(readFile(t, repo.Fs(), openAPIPath)))
	if err != nil {
		t.Fatal(err)
	}

	// Valid but for describing nothing yet, which make generate puts right.
	if err := doc.Validate(); err != nil && !errors.Is(err, openapi.ErrEmptyDocument) {
		t.Fatalf("the specification is not valid: %v", err)
	}

	return doc
}

// A new API library gets a specification started from its catalog entry,
// and a generate.go, in its own package, that builds the rest.
func TestFreePublicAPIsStartsTheSpecification(t *testing.T) {
	repo := apilibRepo(t, true)
	runFreePublicAPIs(t, repo)

	doc := loadSpec(t, repo)

	if doc.OpenAPI != "3.1.0" || doc.Info.Title != "Free Games API" || doc.Info.Version != "0.0.1" ||
		doc.Info.Description != "The GamerPower API provides access to free games." {
		t.Errorf("openapi %q, info %+v", doc.OpenAPI, doc.Info)
	}

	if doc.ExternalDocs == nil || doc.ExternalDocs.URL.String() != "https://www.gamerpower.com/api-read" ||
		doc.ExternalDocs.Description != "API documentation" {
		t.Errorf("externalDocs %+v", doc.ExternalDocs)
	}

	gen := readFile(t, repo.Fs(), "generate.go")
	for _, want := range []string{goGenerated, "package secedgar\n", "go tool openapi-enrich", "go tool openapi-codegen -client"} {
		if !strings.Contains(gen, want) {
			t.Errorf("generate.go lacks %q:\n%s", want, gen)
		}
	}

	if _, err := parser.ParseFile(token.NewFileSet(), "generate.go", gen, parser.ParseComments); err != nil {
		t.Errorf("generate.go is not Go: %v", err)
	}

	if len(repo.commands) != 0 {
		t.Errorf("ran %q with the tools already in go.mod", repo.commands)
	}
}

// What the specification already says stays: enrich owns it, and only what
// is empty is filled in, without a write where nothing is.
func TestFreePublicAPIsFillsOnlyWhatIsEmpty(t *testing.T) {
	repo := apilibRepo(t, true)
	writeFile(t, repo.Fs(), openAPIPath, `{"openapi": "3.1.0", "info": {"title": "GamerPower", "version": "2.0.0"}}`)

	runFreePublicAPIs(t, repo)

	doc := loadSpec(t, repo)
	if doc.Info.Title != "GamerPower" || doc.Info.Version != "2.0.0" {
		t.Errorf("replaced what was there: %+v", doc.Info)
	}

	if doc.Info.Description == "" || doc.ExternalDocs == nil {
		t.Errorf("left empty what the catalog has: %+v, %+v", doc.Info, doc.ExternalDocs)
	}

	written := readFile(t, repo.Fs(), openAPIPath)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), openAPIPath); got != written {
		t.Errorf("a full specification was rewritten:\n%s", got)
	}
}

// Without the tools in go.mod, they are added and go.mod tidied, vendored
// where the repository vendors.
func TestFreePublicAPIsAddsTheTools(t *testing.T) {
	repo := apilibRepo(t, false)
	writeFile(t, repo.Fs(), "vendor/modules.txt", "")

	runFreePublicAPIs(t, repo)

	want := []string{}
	for _, tool := range apilibTools {
		want = append(want, "go get -tool "+tool)
	}

	want = append(want, "go mod tidy", "go mod vendor")

	if !slices.Equal(repo.commands, want) {
		t.Errorf("ran %q\nwant %q", repo.commands, want)
	}
}

// A generate.go of the repository's own, as go-api-libs/proton builds its
// specification otherwise, is left alone, and so is its go.mod.
func TestFreePublicAPIsLeavesAnOwnGenerate(t *testing.T) {
	repo := apilibRepo(t, false)

	const own = "package main\n\n//go:generate make spec\n"

	writeFile(t, repo.Fs(), "generate.go", own)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); got != own {
		t.Errorf("generate.go was replaced:\n%s", got)
	}

	if len(repo.commands) != 0 {
		t.Errorf("ran %q for a generate.go of the repository's own", repo.commands)
	}
}

// Only an apilib with a catalog entry is laid out.
func TestFreePublicAPIsOnlyWithAnEntry(t *testing.T) {
	for name, setup := range map[string]func(*fakeRepo){
		"no catalog entry": func(r *fakeRepo) { _ = r.Fs().Remove(freePublicAPIsPath) },
		"not an apilib":    func(r *fakeRepo) { writeFile(t, r.Fs(), DefinitionPath, `{"kind": "library"}`) },
	} {
		t.Run(name, func(t *testing.T) {
			repo := apilibRepo(t, false)
			setup(repo)
			runFreePublicAPIs(t, repo)

			for _, f := range []string{openAPIPath, "generate.go"} {
				if afeExists(repo, f) {
					t.Errorf("%s written", f)
				}
			}
		})
	}
}

func afeExists(repo *fakeRepo, name string) bool {
	_, err := repo.Fs().Stat(name)

	return err == nil
}

func TestPackageName(t *testing.T) {
	for module, want := range map[string]string{
		"github.com/go-api-libs/gamerpower":          "gamerpower",
		"github.com/go-api-libs/sec-edgar":           "secedgar",
		"github.com/go-api-libs/Yahoo_Fin":           "yahoofin",
		"github.com/go-api-libs/1password":           "api1password",
		"github.com/go-api-libs/snapchat-unofficial": "snapchat",
		"github.com/go-api-libs/Snapchat-Unofficial": "snapchat",
		"github.com/go-api-libs/unofficial":          "unofficial",
		"github.com/go-api-libs/unofficial-api":      "unofficialapi",
	} {
		if got := packageName(module); got != want {
			t.Errorf("packageName(%q) = %q, want %q", module, got, want)
		}
	}
}

// A library whose package is not the one openapi-codegen names after the
// directory says which, with -pkg, and a generate.go that already does is
// taken over.
func TestFreePublicAPIsNamesTheShortenedPackage(t *testing.T) {
	const own = "package snapchatunofficial\n\n" +
		directivePrefix + "go tool openapi-enrich -trim-examples=20\n" +
		directivePrefix + "go tool openapi-flatten\n" +
		directivePrefix + "go tool openapi-compress -trim-examples=3\n" +
		directivePrefix + "go tool openapi-codegen -client -pkg snapchat\n"

	for name, existing := range map[string]string{"new": "", "taken over": own} {
		t.Run(name, func(t *testing.T) {
			repo := apilibRepo(t, true)
			writeFile(t, repo.Fs(), "go.mod", strings.Replace(readFile(t, repo.Fs(), "go.mod"),
				"go-api-libs/sec-edgar", "go-api-libs/snapchat-unofficial", 1))

			if existing != "" {
				writeFile(t, repo.Fs(), "generate.go", existing)
			}

			runFreePublicAPIs(t, repo)

			got := readFile(t, repo.Fs(), "generate.go")
			if !strings.HasPrefix(got, goGenerated) || !strings.Contains(got, "\npackage snapchat\n") ||
				!strings.HasSuffix(got, directivePrefix+"go tool openapi-codegen -client -fake -pkg snapchat\n") {
				t.Errorf("generate.go:\n%s", got)
			}
		})
	}

	repo := apilibRepo(t, true)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); strings.Contains(got, "-pkg") {
		t.Errorf("named the package openapi-codegen names anyway:\n%s", got)
	}
}

// The README takes a specification describing nothing yet for one not built
// yet, and still refuses one that is broken otherwise.
func TestReadOpenAPIWaitsForTheSkeleton(t *testing.T) {
	repo := apilibRepo(t, true)
	runFreePublicAPIs(t, repo)

	if doc, err := readOpenAPI(repo.Fs()); err != nil || doc != nil {
		t.Errorf("readOpenAPI(skeleton) = %v, %v, want nothing yet", doc, err)
	}

	writeFile(t, repo.Fs(), openAPIPath, `{"openapi": "3.1.0", "paths": {}}`)

	if _, err := readOpenAPI(repo.Fs()); err == nil {
		t.Error("a specification without info passed")
	}
}

// A specification valid but wanting, as openapi's ValidateStrict finds it, is refused as a broken one is: here a
// parameter without a description, which habitica's, ibkr's, notion's and pixellab's had. With one, it passes.
func TestReadOpenAPIIsStrict(t *testing.T) {
	repo := apilibRepo(t, true)

	const spec = `{"openapi": "3.1.0", "info": {"title": "t", "version": "1"}, "paths": {"/pets": {"get": {` +
		`"parameters": [{"name": "limit", "in": "query", %s"schema": {"type": "integer"}}], ` +
		`"responses": {"204": {"description": "none"}}}}}}`

	writeFile(t, repo.Fs(), openAPIPath, fmt.Sprintf(spec, ""))

	if _, err := readOpenAPI(repo.Fs()); err == nil || !strings.Contains(err.Error(), "parameters[0].description is required") {
		t.Errorf("a parameter without a description: %v, want it refused", err)
	}

	writeFile(t, repo.Fs(), openAPIPath, fmt.Sprintf(spec, `"description": "How many.", `))

	if doc, err := readOpenAPI(repo.Fs()); err != nil || doc == nil {
		t.Errorf("a parameter with a description: %v, %v, want it read", doc, err)
	}
}

// An API library devtool new started without a catalog entry, through StartAPILibrary, waits for make generate too:
// its README is written from the skeleton. Anything else describing nothing is still refused.
func TestReadOpenAPIWaitsForAnUncatalogedSkeleton(t *testing.T) {
	repo := apilibRepo(t, true)
	if err := repo.Fs().Remove(freePublicAPIsPath); err != nil {
		t.Fatal(err)
	}

	if err := StartAPILibrary(t.Context(), repo, freepublicapis.API{Title: "LeetCode API", Description: "Problems."}); err != nil {
		t.Fatal(err)
	}

	if doc, err := readOpenAPI(repo.Fs()); err != nil || doc != nil {
		t.Errorf("readOpenAPI(skeleton) = %v, %v, want nothing yet", doc, err)
	}

	if err := generateReadme(repo.Fs(), "go-api-libs", "leetcode", true, 0); err != nil {
		t.Errorf("README of the skeleton: %v", err)
	}

	writeFile(t, repo.Fs(), DefinitionPath, `{"kind": "cli"}`+"\n")

	if _, err := readOpenAPI(repo.Fs()); !errors.Is(err, openapi.ErrEmptyDocument) {
		t.Errorf("a CLI's specification describing nothing: %v, want it refused", err)
	}
}

// An API library's README links its documentation and says its health,
// coloured as coverage is.
func TestReadmeHasTheCatalogBadges(t *testing.T) {
	repo := apilibRepo(t, true)

	if err := generateReadme(repo.Fs(), "go-api-libs", "gamerpower", true, 100); err != nil {
		t.Fatal(err)
	}

	got := readFile(t, repo.Fs(), readmePath)
	for _, want := range []string{
		"[![Official Documentation](https://img.shields.io/badge/docs-API-blue)](https://www.gamerpower.com/api-read)",
		"![API Health](https://img.shields.io/badge/API_health-95%25-brightgreen)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the README lacks %s:\n%s", want, got)
		}
	}
}

// onCatalogDay makes today the API's day of the week to be asked for, or
// the day after it.
func onCatalogDay(t *testing.T, id int, on bool) {
	t.Helper()

	day := int64(7*3000 + id%7)
	if !on {
		day++
	}

	was := freePublicAPINow
	freePublicAPINow = func() time.Time { return time.Unix(day*24*60*60+3600, 0) }

	t.Cleanup(func() { freePublicAPINow = was })
}

// fetching replaces what freepublicapis.com answers, counting the calls.
func fetching(t *testing.T, answer freepublicapis.API, err error) *int {
	t.Helper()

	calls := 0
	was := fetchFreePublicAPI

	fetchFreePublicAPI = func(_ context.Context, id int) (freepublicapis.API, error) {
		calls++

		if id != 182 {
			t.Errorf("asked for %d, want gamerpower's 182", id)
		}

		return answer, err
	}

	t.Cleanup(func() { fetchFreePublicAPI = was })

	return &calls
}

func runRefresh(t *testing.T, repo *fakeRepo) {
	t.Helper()

	if err := FreePublicAPIsTask(repo, true).Run(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// On its day of the week a maintained run asks the catalog again, and writes
// what changed, indented as the entries are.
func TestFreePublicAPIsRefreshesOnItsDay(t *testing.T) {
	repo := apilibRepo(t, true)
	onCatalogDay(t, 182, true)

	api, _, _ := LoadFreePublicAPI(repo.Fs())
	api.Health = 61
	calls := fetching(t, api, nil)

	runRefresh(t, repo)

	got := readFile(t, repo.Fs(), freePublicAPIsPath)
	if *calls != 1 || !strings.Contains(got, "\n  \"health\": 61,\n") {
		t.Errorf("asked %d times, and the entry reads:\n%s", *calls, got)
	}
}

// Another day, a local run, an unchanged answer, a catalog that cannot be
// reached, and an answer that is not this API's entry all leave the entry as
// it is, so there is nothing to commit.
func TestFreePublicAPIsKeepsTheEntry(t *testing.T) {
	entry := func(change func(*freepublicapis.API)) freepublicapis.API {
		api := freepublicapis.API{}
		if err := json.Unmarshal([]byte(gamerpower), &api, freePublicAPIOpts); err != nil {
			t.Fatal(err)
		}

		change(&api)

		return api
	}

	same := func(*freepublicapis.API) {}
	healthier := func(a *freepublicapis.API) { a.Health = 99 }

	for _, tc := range []struct {
		name      string
		day       bool
		refresh   bool
		answer    freepublicapis.API
		err       error
		wantCalls int
	}{
		{"another day", false, true, entry(healthier), nil, 0},
		{"a local run", true, false, entry(healthier), nil, 0},
		{"unchanged", true, true, entry(same), nil, 1},
		{"the catalog unreachable", true, true, freepublicapis.API{}, errors.New("offline"), 1},
		{"another API's entry", true, true, entry(func(a *freepublicapis.API) { a.ID = 7 }), nil, 1},
		{"no title", true, true, entry(func(a *freepublicapis.API) { a.Title = "" }), nil, 1},
		{"no documentation", true, true, entry(func(a *freepublicapis.API) { a.Documentation = url.URL{} }), nil, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := apilibRepo(t, true)
			onCatalogDay(t, 182, tc.day)
			calls := fetching(t, tc.answer, tc.err)

			if err := FreePublicAPIsTask(repo, tc.refresh).Run(t.Context()); err != nil {
				t.Fatal(err)
			}

			if *calls != tc.wantCalls {
				t.Errorf("asked %d times, want %d", *calls, tc.wantCalls)
			}

			if got := readFile(t, repo.Fs(), freePublicAPIsPath); got != gamerpower {
				t.Errorf("the entry was rewritten:\n%s", got)
			}
		})
	}
}

// A catalog that hangs is given up on, and the entry kept, rather than
// hanging the run.
func TestFreePublicAPIsGivesUpOnAHangingCatalog(t *testing.T) {
	repo := apilibRepo(t, true)
	onCatalogDay(t, 182, true)

	was, wasTimeout := fetchFreePublicAPI, freePublicAPITimeout
	freePublicAPITimeout = 10 * time.Millisecond
	fetchFreePublicAPI = func(ctx context.Context, _ int) (freepublicapis.API, error) {
		<-ctx.Done()

		return freepublicapis.API{}, ctx.Err()
	}

	t.Cleanup(func() { fetchFreePublicAPI, freePublicAPITimeout = was, wasTimeout })

	done := make(chan struct{})

	go func() {
		defer close(done)

		runRefresh(t, repo)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the run hung on the catalog")
	}

	if got := readFile(t, repo.Fs(), freePublicAPIsPath); got != gamerpower {
		t.Errorf("the entry was rewritten:\n%s", got)
	}
}

// Every API is asked for on exactly one day of the week.
func TestCatalogDay(t *testing.T) {
	for _, id := range []int{0, 1, 182, 349} {
		days := 0

		for d := range 7 {
			if catalogDay(id, time.Unix(int64(7*3000+d)*24*60*60+3600, 0)) {
				days++
			}
		}

		if days != 1 {
			t.Errorf("API %d is asked for on %d days of the week", id, days)
		}
	}
}

// A generate.go written before devtool wrote them, as package main, which go
// build refuses, is taken over where it runs exactly the four tools. One that
// runs anything else stays the repository's.
func TestFreePublicAPIsTakesOverAStandardGenerate(t *testing.T) {
	const legacy = "package main\n\n" +
		directivePrefix + "go tool openapi-enrich -trim-examples=20\n" +
		directivePrefix + "go tool openapi-flatten\n" +
		directivePrefix + "go tool openapi-compress -trim-examples=3\n" +
		directivePrefix + "go tool openapi-codegen -client\n"

	repo := apilibRepo(t, true)
	writeFile(t, repo.Fs(), "generate.go", legacy)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); !strings.HasPrefix(got, goGenerated) || !strings.Contains(got, "package secedgar\n") {
		t.Errorf("a standard generate.go was not taken over:\n%s", got)
	}

	// What it runs beyond the standard commands is recorded, and run after
	// them from then on.
	repo = apilibRepo(t, true)
	writeFile(t, repo.Fs(), "generate.go", legacy+directivePrefix+"go run ./cmd/extra\n")
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); !strings.HasPrefix(got, goGenerated) ||
		!strings.HasSuffix(got, directivePrefix+"go tool openapi-codegen -client -fake\n"+directivePrefix+"go run ./cmd/extra\n") {
		t.Errorf("a generate.go running more was not taken over with it:\n%s", got)
	}

	if def := loadDef(t, repo); !slices.Equal(def.APILib.Generate, []string{"go run ./cmd/extra"}) {
		t.Errorf("recorded %+v", def.APILib)
	}
}

func loadDef(t *testing.T, repo *fakeRepo) Definition {
	t.Helper()

	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		t.Fatal(err)
	}

	return def
}

// The specification's missing operations are warned of once, as it is
// started, and not on every run after.
func TestFreePublicAPIsWarnsOnceOfTheMethods(t *testing.T) {
	var logged bytes.Buffer

	was := slog.Default()

	slog.SetDefault(slog.New(slog.NewTextHandler(&logged, nil)))
	t.Cleanup(func() { slog.SetDefault(was) })

	repo := apilibRepo(t, true)
	runFreePublicAPIs(t, repo)

	if !strings.Contains(logged.String(), "record a request to each") {
		t.Errorf("no warning as the specification was started:\n%s", logged.String())
	}

	logged.Reset()
	runFreePublicAPIs(t, repo)

	if logged.Len() != 0 {
		t.Errorf("warned again:\n%s", logged.String())
	}
}

// A README is headed by the name devtool.json gives, then by an API library's
// catalog title, then by the repository's, a library in the catalog with its
// emoji.
func TestReadmeTitle(t *testing.T) {
	api := &freepublicapis.API{Emoji: "🎮", Title: "Free Games API"}

	for _, tc := range []struct {
		name string
		def  Definition
		api  *freepublicapis.API
		want string
	}{
		{"an API library", Definition{}, api, "🎮 Free Games API"},
		{"a library named otherwise than the catalog titles it", Definition{Name: "GamerPower"}, api, "🎮 GamerPower"},
		{"no emoji", Definition{}, &freepublicapis.API{Title: "Free Games API"}, "Free Games API"},
		{"a named app", Definition{Name: "The Atelier"}, nil, "The Atelier"},
		{"anything else", Definition{}, nil, "gorepo"},
	} {
		if got := readmeTitle("gorepo", tc.def, tc.api); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}

	repo := apilibRepo(t, true)
	if err := generateReadme(repo.Fs(), "go-api-libs", "gamerpower", true, 100); err != nil {
		t.Fatal(err)
	}

	got := readFile(t, repo.Fs(), readmePath)
	if !strings.Contains(got, "-->\n# 🎮 Free Games API\n\n[![") {
		t.Errorf("the README is not headed by the catalog title:\n%s", got)
	}

	if want := "## Additional Information\n\n- [**freepublicapis.com**](https://freepublicapis.com/free-games-api): "; !strings.Contains(got, want) {
		t.Errorf("the README does not credit the catalog:\n%s", got)
	}
}

// A library not stable yet has its client generated in debug mode, and a
// generate.go of the shape the not yet stable libraries were written in is
// taken over.
func TestFreePublicAPIsDebug(t *testing.T) {
	const handWritten = "package secedgar\n\n" +
		directivePrefix + "go tool openapi-enrich -trim-examples=20\n" +
		directivePrefix + "go tool openapi-flatten\n" +
		directivePrefix + "go tool openapi-compress -trim-examples=3\n" +
		directivePrefix + "go tool openapi-codegen -client -debug\n"

	for name, existing := range map[string]string{"new": "", "taken over": handWritten} {
		t.Run(name, func(t *testing.T) {
			repo := apilibRepo(t, true)
			writeFile(t, repo.Fs(), DefinitionPath, `{"kind": "apilib", "apilib": {"debug": true}}`+"\n")

			if existing != "" {
				writeFile(t, repo.Fs(), "generate.go", existing)
			}

			runFreePublicAPIs(t, repo)

			got := readFile(t, repo.Fs(), "generate.go")
			if !strings.HasPrefix(got, goGenerated) ||
				!strings.HasSuffix(got, directivePrefix+"go tool openapi-codegen -client -fake -debug\n") {
				t.Errorf("generate.go:\n%s", got)
			}
		})
	}

	// A library whose devtool.json does not say so yet, but whose
	// generate.go runs in debug mode, keeps it: it is recorded.
	repo := apilibRepo(t, true)
	writeFile(t, repo.Fs(), "generate.go", handWritten)
	runFreePublicAPIs(t, repo)

	if got := readFile(t, repo.Fs(), "generate.go"); !strings.HasPrefix(got, goGenerated) ||
		!strings.HasSuffix(got, "go tool openapi-codegen -client -fake -debug\n") {
		t.Errorf("generate.go:\n%s", got)
	}

	if !loadDef(t, repo).APILib.Debug {
		t.Error("debug mode was not recorded")
	}
}

func TestGenerateDirectivesDebugAndPackage(t *testing.T) {
	got := generateDirectives("github.com/go-api-libs/snapchat-unofficial", APILib{Debug: true})
	if want := "go tool openapi-codegen -client -fake -debug -pkg snapchat"; got[len(got)-1] != want {
		t.Errorf("got %q, want %q", got[len(got)-1], want)
	}

	if !slices.Equal(apilibDirectives, generateDirectives("github.com/go-api-libs/gamerpower", APILib{})) {
		t.Error("changed the standard commands")
	}
}

func TestDefinitionAPILib(t *testing.T) {
	for kind, wantErr := range map[string]bool{`"apilib"`: false, `"cli"`: true, `""`: true} {
		fs := afero.NewMemMapFs()
		writeFile(t, fs, DefinitionPath, `{"kind": `+kind+`, "apilib": {"debug": true}}`)

		def, _, err := LoadDefinition(fs)
		if gotErr := err != nil; gotErr != wantErr {
			t.Errorf("kind %s: got %v", kind, err)
		}

		if !wantErr && !def.APILib.Debug {
			t.Errorf("kind %s: debug lost", kind)
		}
	}

	if (Definition{Kind: KindAPILib}).equal(Definition{Kind: KindAPILib, APILib: APILib{Debug: true}}) {
		t.Error("turning debug off reads as no change")
	}
}
