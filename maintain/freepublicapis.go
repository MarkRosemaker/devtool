package maintain

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"
	"time"
	"unicode"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/jsonutil"
	"github.com/MarkRosemaker/openapi"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// freePublicAPIsPath is an API library's entry in freepublicapis.com's
// catalog, which says what the API is.
const freePublicAPIsPath = "freepublicapis.json"

// freePublicAPIOpts read and write a catalog entry, its documentation link as the string it is written as.
var freePublicAPIOpts = json.JoinOptions(
	json.WithMarshalers(json.MarshalToFunc(jsonutil.URLMarshal)),
	json.WithUnmarshalers(json.UnmarshalFromFunc(jsonutil.URLUnmarshal)),
)

// LoadFreePublicAPI reads the repository's catalog entry, reporting whether
// it has one.
func LoadFreePublicAPI(fs afero.Fs) (freepublicapis.API, bool, error) {
	var api freepublicapis.API

	b, err := afero.ReadFile(fs, freePublicAPIsPath)
	if errors.Is(err, os.ErrNotExist) {
		return api, false, nil
	} else if err != nil {
		return api, false, err
	}

	if err := json.Unmarshal(b, &api, freePublicAPIOpts); err != nil {
		return api, false, fmt.Errorf("%s: %w", freePublicAPIsPath, err)
	}

	return api, true, nil
}

// apilibTools are what generate.go runs, as go tool dependencies.
var apilibTools = []string{
	"github.com/MarkRosemaker/openapi-enrich/cmd/openapi-enrich",
	"github.com/MarkRosemaker/openapi-flatten/cmd/openapi-flatten",
	"github.com/MarkRosemaker/openapi-compress/cmd/openapi-compress",
	"github.com/MarkRosemaker/openapi-codegen/cmd/openapi-codegen",
}

// apilibGenerate is the generate.go of an API library: enrich builds the
// specification from the recorded calls, flatten and compress tidy it, and
// codegen writes the client, and a fake of the API for its users' tests, in the package packageName names.
func apilibGenerate(module string, lib APILib) []byte {
	return fmt.Appendf(nil, "%s\n\npackage %s\n\n%s%s\n", goGenerated, packageName(module),
		directivePrefix, strings.Join(generateDirectives(module, lib), "\n"+directivePrefix))
}

// generateDirectives are the commands an API library's generate.go runs: the standard ones, with -debug where the
// library is not stable yet, and -pkg where the package is not the one openapi-codegen names after the directory.
func generateDirectives(module string, lib APILib) []string {
	directives := slices.Clone(apilibDirectives)
	last := len(directives) - 1

	if lib.Debug {
		directives[last] += " -debug"
	}

	if lib.Agent != "" {
		directives[last] += " -agent " + directiveWord(lib.Agent)
	}

	if pkg := packageName(module); pkg != codegenPackage(module) {
		directives[last] += " -pkg " + pkg
	}

	return append(directives, lib.Generate...)
}

// codegenPackage is the package openapi-codegen names after the directory it runs in, the module's last element.
func codegenPackage(module string) string {
	return strings.ReplaceAll(strings.ToLower(path.Base(module)), "-", "")
}

// apilibDirectives are the standard commands of an API library's generate.go, in order.
var apilibDirectives = []string{
	"go tool openapi-enrich -trim-examples=20",
	"go tool openapi-flatten",
	"go tool openapi-compress -trim-examples=3",
	"go tool openapi-codegen -client -fake",
}

// directivePrefix starts a go:generate line, split so go generate does not
// take this file's own source for one.
const directivePrefix = "//go:" + "generate "

// FreePublicAPIsTask lays an API library out from its catalog entry, where
// it is an apilib with a freepublicapis.json:
//
//   - api/openapi.json, started from the entry where there is none, and its
//     title, description and documentation filled in where they are empty.
//     The rest is openapi-enrich's, which builds the specification from the
//     calls api/interactions.json records and rewrites it every make generate,
//     so a value already there is never replaced.
//   - generate.go, which runs openapi-enrich and the tools after it, with the
//     tools as go tool dependencies. One without devtool's marker is the
//     repository's own and is left alone, tools and all.
//
// Where refresh is set, as on a maintained run, the catalog entry itself is
// brought up to date once it is a week old, for the README's health badge.
func FreePublicAPIsTask(repo engine.Repo, refresh bool) engine.Task {
	return engine.Task{
		Name:  "freepublicapis",
		Short: "freepublicapis",
		Run: func(ctx context.Context) error {
			return writeFreePublicAPI(ctx, repo, refresh)
		},
	}
}

func writeFreePublicAPI(ctx context.Context, repo engine.Repo, refresh bool) error {
	fs := repo.Fs()

	def, _, err := LoadDefinition(fs)
	if err != nil {
		return err
	}

	if def.Kind != KindAPILib {
		return nil
	}

	api, ok, err := LoadFreePublicAPI(fs)
	if err != nil {
		return err
	}

	// Without a catalog entry there is no specification to start, and a
	// library with one of its own still gets devtool's generate.go.
	if !ok {
		if spec, err := afero.Exists(fs, openAPIPath); err != nil || !spec {
			return err
		}

		return writeAPILibGenerate(ctx, repo)
	}

	if refresh {
		if api, err = refreshFreePublicAPI(ctx, repo, api); err != nil {
			return fmt.Errorf("%s: %w", freePublicAPIsPath, err)
		}
	}

	return StartAPILibrary(ctx, repo, api)
}

// StartAPILibrary lays an API library out from what api says of it, as [FreePublicAPIsTask] does from a catalog
// entry: devtool.json's description and topics, api/openapi.json's title, description and documentation, each where
// it is empty, and generate.go with its tools. devtool new calls it for an API the catalog does not list, with what
// its flags say, and writes no entry: later runs leave the library as it was started.
func StartAPILibrary(ctx context.Context, repo engine.Repo, api freepublicapis.API) error {
	fs := repo.Fs()

	if err := fillGitHubMetadata(fs, repo.Name(), api); err != nil {
		return fmt.Errorf("%s: %w", DefinitionPath, err)
	}

	if err := fillOpenAPI(ctx, fs, api); err != nil {
		return fmt.Errorf("%s: %w", openAPIPath, err)
	}

	return writeAPILibGenerate(ctx, repo)
}

// fillOpenAPI starts the specification from the catalog entry, or fills in
// what of it is empty, writing only where something changed.
func fillOpenAPI(ctx context.Context, fs afero.Fs, api freepublicapis.API) error {
	doc := &openapi.Document{OpenAPI: "3.1.0"}

	b, err := afero.ReadFile(fs, openAPIPath)

	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	default:
		if doc, err = openapi.LoadFromDataJSON(b); err != nil {
			return err
		}
	}

	changed := b == nil

	fill := func(field *string, value string) {
		if *field == "" && value != "" {
			*field, changed = value, true
		}
	}

	if doc.Info == nil {
		doc.Info, changed = &openapi.Info{}, true
	}

	fill(&doc.Info.Title, api.Title)
	fill(&doc.Info.Description, api.Description)
	fill(&doc.Info.Version, "0.0.1")

	if doc.ExternalDocs == nil && api.Documentation != (url.URL{}) {
		u := api.Documentation
		doc.ExternalDocs, changed = &openapi.ExternalDocs{Description: "API documentation", URL: &u}, true
	}

	// Once, as the specification is started: whether every method is ever
	// recorded is the library's business, and a warning on every run would
	// be one nobody reads.
	if b == nil && api.Methods > 0 {
		slog.WarnContext(ctx, "the specification is started: record a request to each of the API's "+
			"methods in api/interactions.json, then make generate",
			"methods", api.Methods)
	}

	if !changed {
		return nil
	}

	out, err := doc.ToJSON()
	if err != nil {
		return err
	}

	if err := fs.MkdirAll(path.Dir(openAPIPath), 0o755); err != nil {
		return err
	}

	return afero.WriteFile(fs, openAPIPath, out, 0o644)
}

// writeAPILibGenerate writes generate.go where there is none or it is
// devtool's, and adds the tools it runs to go.mod where they are missing.
func writeAPILibGenerate(ctx context.Context, repo engine.Repo) error {
	fs := repo.Fs()

	existing, err := afero.ReadFile(fs, "generate.go")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	module, err := modulePath(fs)
	if err != nil {
		return err
	}

	def, _, err := LoadDefinition(fs)
	if err != nil {
		return err
	}

	// A generate.go devtool did not write has its say recorded in
	// devtool.json first, which says it from then on.
	if existing != nil && !strings.HasPrefix(string(existing), goGenerated) {
		lib, own := adoptGenerate(existing, module)
		lib.OwnGenerate = own

		if next := def.APILib.merge(lib); !next.equal(def.APILib) {
			def.APILib = next
			if err := SaveDefinition(fs, def); err != nil {
				return err
			}
		}
	}

	if def.APILib.OwnGenerate {
		return nil
	}

	if err := afero.WriteFile(fs, "generate.go", apilibGenerate(module, def.APILib), 0o644); err != nil {
		return err
	}

	missing, err := missingTools(fs, apilibTools)
	if err != nil || len(missing) == 0 {
		return err
	}

	for _, tool := range missing {
		if out, err := repo.ExecCommand(ctx, "go", "get", "-tool", tool); err != nil {
			return fmt.Errorf("go get -tool %s: %w\n%s", tool, err, strings.TrimSpace(string(out)))
		}
	}

	return tidyModules(ctx, repo)
}

// missingTools are those of tools go.mod has no tool directive for.
func missingTools(fs afero.Fs, tools []string) ([]string, error) {
	b, err := afero.ReadFile(fs, "go.mod")
	if err != nil {
		return nil, err
	}

	// Strict: the lax parse skips tool directives.
	mod, err := modfile.Parse("go.mod", b, nil)
	if err != nil {
		return nil, err
	}

	var missing []string

	for _, t := range tools {
		if !slices.ContainsFunc(mod.Tool, func(m *modfile.Tool) bool { return m.Path == t }) {
			missing = append(missing, t)
		}
	}

	return missing, nil
}

// packageSuffixes are dropped from a module's last element before it names the package, since they say what the
// library is rather than what it is for: go-api-libs/snapchat-unofficial is snapchat.
var packageSuffixes = []string{"-unofficial"}

// packageName is the Go package name a module path's last element makes:
// lower-case letters and digits, as go-api-libs/sec-edgar is secedgar, less
// any of packageSuffixes.
func packageName(module string) string {
	base := strings.ToLower(path.Base(module))
	for _, suffix := range packageSuffixes {
		if trimmed, ok := strings.CutSuffix(base, suffix); ok {
			base = trimmed
		}
	}

	name := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return r
		}

		return -1
	}, base)

	if name == "" || unicode.IsDigit(rune(name[0])) {
		name = "api" + name
	}

	return name
}

// freePublicAPITimeout bounds asking the catalog, so a catalog that hangs
// does not hang the run.
var freePublicAPITimeout = 30 * time.Second

// freePublicAPINow is the time a refresh goes by; a test replaces it.
var freePublicAPINow = time.Now

// fetchFreePublicAPI asks freepublicapis.com for the API with id; a test
// replaces it.
var fetchFreePublicAPI = func(ctx context.Context, id int) (freepublicapis.API, error) {
	c, err := freepublicapis.NewClient()
	if err != nil {
		return freepublicapis.API{}, err
	}

	api, err := c.GetAPI(ctx, id)
	if err != nil {
		return freepublicapis.API{}, err
	}

	return *api, nil
}

// catalogDay reports whether the API with id is asked for today. Each has
// its day of the week, so an entry is asked for once a week without a record
// of when it last was, which would be a commit of its own every week.
func catalogDay(id int, now time.Time) bool {
	return (now.Unix()/(24*60*60))%7 == int64(id)%7
}

// refreshFreePublicAPI asks the catalog for the entry again on its day of
// the week, and writes what it answers only where the entry changed. A
// catalog that cannot be reached, or answers with what is not this API's
// entry, leaves it as it is: it is a cache, and the README's title and
// badges read it.
func refreshFreePublicAPI(ctx context.Context, repo engine.Repo, api freepublicapis.API) (freepublicapis.API, error) {
	if !catalogDay(api.ID, freePublicAPINow()) {
		return api, nil
	}

	fresh, err := FetchFreePublicAPI(ctx, api.ID)

	switch {
	case err != nil:
		slog.WarnContext(ctx, "could not refresh the catalog entry, keeping it as it is",
			"id", api.ID, "error", err)

		return api, nil
	case fresh.ID != api.ID || fresh.Title == "" || fresh.Documentation == (url.URL{}):
		slog.WarnContext(ctx, "the catalog answered with an entry that is not this API's, keeping it as it is",
			"id", api.ID, "answered", fresh.ID, "title", fresh.Title, "documentation", fresh.Documentation.String())

		return api, nil
	case fresh == api:
		return api, nil
	}

	return fresh, SaveFreePublicAPI(repo.Fs(), fresh)
}

// FetchFreePublicAPI asks freepublicapis.com for the API with id, giving up
// on a catalog that does not answer within freePublicAPITimeout.
func FetchFreePublicAPI(ctx context.Context, id int) (freepublicapis.API, error) {
	ctx, cancel := context.WithTimeout(ctx, freePublicAPITimeout)
	defer cancel()

	return fetchFreePublicAPI(ctx, id)
}

// SaveFreePublicAPI writes the catalog entry to freepublicapis.json, indented
// as the entries are kept.
func SaveFreePublicAPI(fs afero.Fs, api freepublicapis.API) error {
	b, err := json.Marshal(api, freePublicAPIOpts, jsontext.Multiline(true), jsontext.WithIndent("  "))
	if err != nil {
		return fmt.Errorf("%s: %w", freePublicAPIsPath, err)
	}

	return afero.WriteFile(fs, freePublicAPIsPath, b, 0o644)
}
