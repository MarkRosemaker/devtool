package maintain

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"
	"unicode/utf8"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
)

const (
	makefilePath = "Makefile"

	// makefileDir is where a repository's own make fragments live.
	//
	// It is not named after the file it feeds, the way README/ is, because
	// it cannot be: a file and a directory of the same name cannot coexist,
	// and the file has to be called Makefile for make to find it.
	makefileDir = "mk"

	// makefileAdoptedName is where a Makefile written before this task
	// existed ends up: a fragment like any other, included along with the
	// rest, so every target it defined goes on working.
	//
	// The name says whose it is. Only this task ever creates it, which is
	// what makes it safe to take the default goal from it — a fragment a
	// human wrote should not change what plain "make" runs just by being
	// there. It is README/legacy.md's opposite number, though a gentler
	// one: that file stops the generator until somebody deals with it,
	// while this one simply goes on working.
	makefileAdoptedName = "legacy.mk"

	// makefileExt is the extension the include below matches.
	makefileExt = ".mk"

	// makefileFlagsName is the fragment included ahead of everything else,
	// for the settings that shape what follows: an export, a compiler flag,
	// a path. Read at the foot of the file with the rest, it would come too
	// late for the variables and recipes that use it.
	makefileFlagsName = "flags.mk"

	// commandDir is where a Go repository keeps the packages it builds into
	// binaries, and binDir is where the built binary goes.
	commandDir = "cmd"
	binDir     = "bin"

	// coverProfile is where the cover target writes what it measured.
	coverProfile = "cover.out"
)

//go:embed Makefile.tmpl
var makefileTmplText string

var makefileTmpl = template.Must(template.New(makefilePath).Parse(makefileTmplText))

// makefileData is what [makefileTmpl] is executed against.
type makefileData struct {
	// DefaultGoal is what plain "make" runs.
	DefaultGoal string

	// Binary and Pkg are the binary this repository builds and the package
	// it is built from, both empty where there is nothing settled to build.
	// They define BINARY and PKG, which the build target uses.
	Binary, Pkg string

	// Targets are the ones the generated Makefile defines itself.
	Targets []makeTarget

	// CleanFiles is what clean removes, space separated. A fragment adds to
	// it rather than redefining clean.
	CleanFiles string

	// Tools is true where the generated file installs tools, and so needs
	// the variable that says which Go to build them with.
	Tools bool

	// FollowLog is true where the run target starts a web app through
	// follow, which the generated file then defines.
	FollowLog bool

	// Flags is mk/flags.mk's path where the repository has one, and empty
	// where it has not, so the generated file carries no include for a file
	// that is not there.
	Flags string

	// Includes are the repository's other fragments, in the order make
	// reads them, named rather than matched: the generator knows what is in
	// mk/, so the generated file says so.
	Includes []string
}

// makeTarget is one target, its prerequisites and its recipe.
type makeTarget struct {
	Name    string
	Prereqs []string
	Recipe  []string

	// Comment goes above the target: one line, and only where the recipe
	// alone would leave a reader guessing.
	Comment string

	// Needs names house targets this one's recipe depends on the behaviour
	// of, rather than merely on the name resolving. Where the repository
	// defines one of them itself, this target is left out too: run drives
	// the binary that this file's own build produces, and a repository that
	// builds its own is the only thing that knows where that lands.
	Needs []string
}

// repoShape is what the repository itself settles about the house targets:
// what there is to build, and whether there is anything to benchmark.
type repoShape struct {
	// Binary and Pkg are what this repository builds, from what: the one
	// package under cmd/, or a web app's main package at the root, named
	// after the repository. Both are empty where neither settles it.
	Binary, Pkg string

	// Smoke is true for a web app with smoke/smoke.js, which renders its
	// frontend in a real browser.
	Smoke bool

	// Icons is true for a web app with icons/icon.svg, whose icons
	// smoke/icons.cjs draws.
	Icons bool

	// Benchmarks is true where some test file defines one, so a bench
	// target is worth having.
	Benchmarks bool

	// LoggoTemplate is true when the repo has a loggo.template
	LoggoTemplate bool

	// FollowLog is true where the binary is a web app's that runs locally. It
	// logs to a file under logs/ as well as to stdout (MarkRosemaker/webapp),
	// so run can have loggo follow that file (see follow in Makefile.tmpl).
	FollowLog bool

	// Cloud is true where the binary is a web app's that runs in the cloud,
	// as one with auth does: run starts it by itself, without loggo.
	Cloud bool

	// Tools are what the tools target installs: sqlc joins the house
	// tools where the repository declares a database.
	Tools []Tool

	// NoGo is true where the module has no Go file of its own, as a
	// repository holding only data does, where every go command given
	// ./... fails for want of a package.
	NoGo bool

	// Hugo is true for a Hugo module or theme, whose targets run Hugo.
	Hugo bool

	// Record is the package of an API library whose record_test.go records
	// its calls against the real API, such as "./pkg/deepl/", or empty.
	Record string
}

// houseTargets are the targets every repository gets, so anything — a
// person, or an agent told to run "make lint" — can count on them.
//
// A repository defining one of these names in a fragment keeps its own and
// this one is left out, since make warns about an overridden recipe on
// every invocation.
func houseTargets(shape repoShape) []makeTarget {
	if shape.Hugo {
		return hugoTargets(shape.Tools)
	}

	if shape.NoGo {
		return noGoTargets()
	}

	// Three bundles, each a superset of the last. ready is what somebody
	// about to commit runs, ci adds the check that suits a runner which did
	// not just regenerate, and all adds what needs the network. All of them
	// run the race detector; plain "make test" stays quick.
	//
	// ready and ci are separate because they answer different questions.
	// ready puts the tree right and reports whether it is good: regenerating
	// is the point of it, so the files it writes are its output, not a
	// failure. ci asks whether a tree somebody else produced was left right,
	// which is a gate, and a gate belongs where the work has already been
	// done rather than in the middle of doing it.
	//
	// fix rather than lint, since it lints as it goes, and before generate so
	// that what it changed is what the generators see.
	ready := makeTarget{
		Name:    "ready",
		Comment: "After any code change. Needs no network beyond the module cache.",
		Prereqs: []string{"generate", "fix", "vet", "test-race"},
	}
	ci := makeTarget{
		Name:    "ci",
		Comment: "ready, plus a stop on anything left unregenerated.",
		Prereqs: []string{"ready", "verify"},
	}
	all := makeTarget{
		Name:    "all",
		Comment: "ci, plus the checks that need the network.",
		Prereqs: []string{"ci", "vuln"},
	}

	var build []makeTarget

	if shape.Binary != "" {
		loggoArgs := ""
		if shape.LoggoTemplate {
			loggoArgs = " --template loggo.template"
		}

		// Quoted, because cmd.exe runs a path with a slash in it only quoted.
		runRecipe := `"$(BINARY)" $(ARGS) | loggo stream` + loggoArgs
		switch {
		case shape.FollowLog:
			// Silent, as make would otherwise echo all of follow's script.
			runRecipe = "@$(call follow," + strings.TrimSpace(loggoArgs) + ")"
		case shape.Cloud:
			runRecipe = `"$(BINARY)" $(ARGS)`
		}

		ready.Prereqs = append(ready.Prereqs, "build")

		// Through BINARY and PKG, so a fragment can repoint either. go build
		// creates bin/ itself.
		build = []makeTarget{{
			Name:   "build",
			Recipe: []string{"go build -o $(BINARY) $(PKG)"},
		}, {
			Name:    "run",
			Comment: "ARGS passes flags through, e.g. `make run ARGS=-debug`.",
			Prereqs: []string{"build"},
			Needs:   []string{"build"},
			Recipe:  []string{runRecipe},
		}}
	}

	tools := makeTarget{
		Name:    "tools",
		Comment: "Installs what the targets above shell out to, into $(go env GOPATH)/bin.",
		Recipe:  toolInstalls(shape.Tools),
	}

	var smoke []makeTarget

	if shape.Smoke {
		ready.Prereqs = append(ready.Prereqs, "smoke")

		// Its npm dependencies are tools like the rest, so fetching them is
		// make tools' use of the network and not ready's.
		tools.Comment = "Installs what the targets above shell out to, into $(go env GOPATH)/bin " +
			"and " + smokeDir + "/node_modules."
		tools.Recipe = append(tools.Recipe, "cd "+smokeDir+" && npm install && npx playwright install chromium")

		smoke = []makeTarget{{
			Name:    "smoke",
			Comment: "Renders the frontend in a browser, failing on any console error or uncaught exception.",
			Recipe:  []string{"cd " + smokeDir + " && node " + smokeScript},
		}}
	}

	if shape.Icons {
		smoke = append(smoke, makeTarget{
			Name:    iconsTarget,
			Comment: "Draws frontend/'s icons again from " + iconSource + ", with the smoke test's Playwright.",
			Recipe:  []string{"cd " + smokeDir + " && node " + iconRenderer},
		})
	}

	var bench []makeTarget

	if shape.Benchmarks {
		// The dollar is doubled to reach the shell as "^$", which matches
		// no test, so only benchmarks run. Quoted, because cmd.exe takes a
		// bare ^ for its escape character.
		bench = []makeTarget{{
			Name:   "bench",
			Recipe: []string{`go test -run="^$$" -bench=. -benchmem ./...`},
		}}
	}

	var record []makeTarget
	if shape.Record != "" {
		// Run by itself, which is what apitest.Recording of go-api-libs/api
		// records for: make ready runs every test, and must never record.
		record = []makeTarget{{
			Name:    "record",
			Comment: "Records each call the library makes to api/interactions.json, with its keys in the environment.",
			Recipe:  []string{`go test -run="^TestRecord$$" -count=1 -v ` + shape.Record},
		}}
	}

	return slices.Concat([]makeTarget{all, ci, ready}, build, smoke, record, []makeTarget{
		{Name: "lint", Recipe: []string{"golangci-lint run"}},
		{Name: "vet", Recipe: []string{"go vet ./..."}},
		{
			Name:    "vuln",
			Comment: "Reads the vulnerability database, so it needs the network.",
			Recipe:  []string{"govulncheck ./..."},
		},
		{Name: "test", Recipe: []string{"go test ./..."}},
		{Name: "test-race", Recipe: []string{"go test -race ./..."}},
	}, bench, []makeTarget{
		{
			Name: "cover",
			Recipe: []string{
				"go test -coverpkg=./... -coverprofile=" + coverProfile + " ./...",
				"go tool cover -func=" + coverProfile,
			},
		},
		// golangci-lint fmt, not gofumpt directly: .golangci.yaml is what
		// says which formatters run and how.
		{Name: "format", Recipe: []string{"golangci-lint fmt"}},
		{
			Name: "fix",
			Recipe: []string{
				"go fix ./...",
				// In golangci-lint v2, run --fix already runs format, so no separate fmt needed.
				"golangci-lint run --fix",
			},
		},
		{Name: "tidy", Recipe: []string{"go mod tidy", "go mod vendor"}},
		{
			Name:   "deps",
			Recipe: []string{"go get -u -t ./...", "$(MAKE) tidy"},
		},
		{
			Name: "generate",
			Comment: "Everything a tool writes: the files devtool owns, " +
				"then the go:generate directives, some of which devtool writes.",
			Recipe: []string{"devtool update", "go generate ./..."},
		},
		{
			Name: "verify",
			Comment: "For a runner that did not just regenerate: it reports through git, " +
				"so your own uncommitted edits look like drift.",
			Prereqs: []string{"generate"},
			Recipe:  []string{"git diff --exit-code"},
		},
		{
			Name:    "doc",
			Comment: "Serves this module's documentation on :8080, as pkg.go.dev will show it.",
			Recipe:  []string{"pkgsite ."},
		},
		tools,
		{
			Name:    "clean",
			Comment: "A fragment adds its own with CLEAN_FILES += dist.",
			Recipe:  []string{"$(call remove,$(CLEAN_FILES))"},
		},
	})
}

// noGoTargets are the house targets of a module with no Go code: the
// bundles keep their names, which AGENTS.md tells everybody to run, and keep
// only what has something to work on.
func noGoTargets() []makeTarget {
	return []makeTarget{
		{Name: "all", Comment: "Everything there is to check: there is no Go code here.", Prereqs: []string{"ci"}},
		{Name: "ci", Comment: "ready, plus a stop on anything left unregenerated.", Prereqs: []string{"ready", "verify"}},
		{Name: "ready", Comment: "After any change. Needs no network.", Prereqs: []string{"generate"}},
		{Name: "tidy", Recipe: []string{"go mod tidy", "go mod vendor"}},
		{Name: "generate", Comment: "The files devtool owns.", Recipe: []string{"devtool update"}},
		{
			Name: "verify",
			Comment: "For a runner that did not just regenerate: it reports through git, " +
				"so your own uncommitted edits look like drift.",
			Prereqs: []string{"generate"},
			Recipe:  []string{"git diff --exit-code"},
		},
		{Name: "tools", Comment: "devtool, which generate runs.", Recipe: []string{"go install " + devtoolModule + "@latest"}},
		{
			Name:    "clean",
			Comment: "A fragment adds its own with CLEAN_FILES += dist.",
			Recipe:  []string{"$(call remove,$(CLEAN_FILES))"},
		},
	}
}

// hugoTargets are the house targets of a Hugo module or theme. The bundles
// keep their names; test and deps go through devtool, which tests and updates
// one as a maintained run does: a build of a copy, since the example site
// commits the hugo_stats.json a build in place would rewrite, and an update
// that keeps a local replacement's version, which hugo mod get alone moves to
// the last commit pushed. golden is in no bundle: it writes what test
// compares with, so only a person decides to run it.
func hugoTargets(tools []Tool) []makeTarget {
	installs := "Hugo, gotmplfmt"
	if slices.Contains(tools, faesiteTool) {
		installs += ", faesite"
	}

	return []makeTarget{
		{Name: "all", Comment: "Everything there is to check.", Prereqs: []string{"ci"}},
		{Name: "ci", Comment: "ready, plus a stop on anything left unregenerated.", Prereqs: []string{"ready", "verify"}},
		{
			Name:    "ready",
			Comment: "After any change. Needs the network only for modules and npm packages not cached yet.",
			Prereqs: []string{"generate", "fix", "fmt", "lint", "vet", "test"},
		},
		{
			Name:    "test",
			Comment: "Builds the example site, failing at the first warning or a page that differs from its golden output.",
			Recipe:  []string{"devtool hugo test"},
		},
		{Name: "fix", Comment: "Rewrites what Hugo deprecated in the templates and configuration.", Recipe: []string{"devtool hugo fix"}},
		{Name: "fmt", Comment: "Formats the templates, keeping what they render.", Recipe: []string{"devtool hugo fmt"}},
		{Name: "lint", Comment: "Reports each partial and render hook without its contract.", Recipe: []string{"devtool hugo lint"}},
		{Name: "vet", Comment: "Reports what in the templates Hugo finds only when it renders them.", Recipe: []string{"devtool hugo vet"}},
		{
			Name:    "golden",
			Comment: "After a change meant to change what the example site or a golden test renders: review the difference.",
			Recipe:  []string{"devtool hugo golden"},
		},
		{Name: "deps", Comment: "Moves every module to its latest version.", Recipe: []string{"devtool hugo deps"}},
		{Name: "generate", Comment: "The files devtool owns.", Recipe: []string{"devtool update"}},
		{
			Name: "verify",
			Comment: "For a runner that did not just regenerate: it reports through git, " +
				"so your own uncommitted edits look like drift.",
			Prereqs: []string{"generate"},
			Recipe:  []string{"git diff --exit-code"},
		},
		{
			Name:    "tools",
			Comment: "Installs " + installs + " and devtool into $(go env GOPATH)/bin.",
			Recipe:  toolInstalls(tools),
		},
	}
}

// toolInstalls is the recipe that installs the tools, and devtool — the
// generator itself, installed like any other tool rather than vendored into
// every repository it writes.
//
// At latest, like make deps, rather than at the pins: installing a pin would
// take a machine with a newer copy back to an older one. The next devtool
// update moves the pins up to what is installed.
//
// Through GOTOOLCHAIN, because a tool that analyses this module has to be
// built with a Go at least as new as the one the module targets, and
// "go install" otherwise honours the tool's own pinned toolchain, which can
// be older: golangci-lint and govulncheck both refuse to run at all when it
// is. With "+auto", so that a tool needing a newer Go than this machine's,
// as Hugo v0.173.1 needs Go 1.27, is built with that one rather than refused. The Makefile exports it for the tools target rather than the recipe
// setting it before the command, which cmd.exe cannot do.
//
// Where they land is then put on the Makefile's own PATH, since installing a
// current tool is no use while an older copy earlier on somebody's PATH is
// the one that runs — which is the same failure, arriving by a different
// route. GOBIN is where "go install" writes when it is set, so the PATH line
// reads that first and falls back to GOPATH/bin rather than assuming.
func toolInstalls(tools []Tool) []string {
	installs := make([]string, 0, len(tools)+1)
	for _, t := range tools {
		// Not Go: devtool hugo test installs it, at the pin.
		if _, ok := npmBuilds[t]; ok {
			continue
		}

		installs = append(installs, "go install "+t.Package+"@latest")
	}

	return append(installs, "go install "+devtoolModule+"@latest")
}

// devtoolModule is this generator, which the tools target also installs.
const devtoolModule = "github.com/MarkRosemaker/devtool"

// defaultGoal is what plain "make" runs where nothing says otherwise. It is
// always defined, since houseTargets defines it.
const defaultGoal = "all"

// benchmarkFunc matches a benchmark declaration at the start of a line, as
// a top-level function is.
var benchmarkFunc = regexp.MustCompile(`(?m)^func Benchmark[A-Z_]`)

// makeTargetLine matches a line defining a target: a name, then a colon
// that is not an assignment. A recipe line is tab-indented and so cannot
// match, a "." name is one of make's own, and the character after the
// colons may be neither "=" nor another colon — allowing a colon there
// would let "::=" match by taking only the first.
var makeTargetLine = regexp.MustCompile(`^([A-Za-z0-9_][A-Za-z0-9_./%+-]*)\s*:+([^=:]|$)`)

// MakefileTask returns a task that writes the repository's Makefile: the
// targets every repository gets, and an include of each fragment in mk/.
//
// The generated file includes the fragments rather than containing them,
// since make's own include merges them into one database — "make foo"
// reaches any target any fragment defines, and a path inside one resolves
// from the repository root where make was run. They are named rather than
// matched, so a fragment added by hand is not read until the next run
// regenerates the file.
//
// A repository that already had a hand-written Makefile keeps everything in
// it: the file moves verbatim to mk/legacy.mk and is included from there,
// with .DEFAULT_GOAL set to its own first target so plain "make" goes on
// meaning what it meant. A Makefile this task wrote carries the stamp and
// is simply rewritten.
//
// .DEFAULT_GOAL is set explicitly and before the includes: the first target
// make sees would otherwise become the default, which a fragment could take
// just by being included.
func MakefileTask(repo engine.Repo) engine.Task {
	return engine.Task{
		Name:  "generate Makefile",
		Short: "makefile",
		Run: func(context.Context) error {
			return generateMakefile(repo.Fs(), repo.Name())
		},
	}
}

// generateMakefile is [MakefileTask]'s work, factored out so it can run
// against an in-memory filesystem in tests without a real repository.
func generateMakefile(fs afero.Fs, name string) error {
	if err := adoptExistingMakefile(fs); err != nil {
		return err
	}

	data, err := collectMakefileData(fs, name)
	if err != nil {
		return err
	}

	b, err := renderMakefile(data)
	if err != nil {
		return err
	}

	return afero.WriteFile(fs, makefilePath, b, 0o644)
}

// adoptExistingMakefile moves a Makefile written before this task existed
// into mk/, where it goes on being included like any other fragment.
//
// A Makefile this task wrote carries the stamp and is left for the caller to
// overwrite. One that does not is somebody's work, and is never overwritten
// — if mk/legacy.mk is somehow taken already, that is for a human to sort
// out rather than for this to guess at.
func adoptExistingMakefile(fs afero.Fs) error {
	existing, err := afero.ReadFile(fs, makefilePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("reading existing %s: %w", makefilePath, err)
	}

	// By the marker rather than by this run's own stamp: a Makefile an older
	// generator wrote is still this task's, and matching the exact stamp
	// would move it to mk/ the first time the generator is renamed.
	if generatedMarker.Match(firstLine(existing)) {
		return nil
	}

	if !utf8.Valid(existing) {
		return fmt.Errorf("%s: not valid UTF-8", makefilePath)
	}

	adopted := path.Join(makefileDir, makefileAdoptedName)

	if taken, err := afero.Exists(fs, adopted); err != nil {
		return fmt.Errorf("checking for %s: %w", adopted, err)
	} else if taken {
		return fmt.Errorf(
			"%s was not written by this task and %s already exists: move one of them aside",
			makefilePath, adopted,
		)
	}

	if err := fs.MkdirAll(makefileDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", makefileDir, err)
	}

	return afero.WriteFile(fs, adopted, existing, 0o644)
}

// collectMakefileData reads mk/ and works out what the generated Makefile
// should say: which of the house targets the repository has not already
// defined for itself, and what plain "make" should run.
func collectMakefileData(fs afero.Fs, name string) (makefileData, error) {
	fragments, err := readMakeFragments(fs)
	if err != nil {
		return makefileData{}, err
	}

	shape, err := readRepoShape(fs, name)
	if err != nil {
		return makefileData{}, err
	}

	// A Hugo repository's build writes nothing into it, so there is nothing
	// to clean.
	var cleanFiles []string
	if !shape.Hugo {
		cleanFiles = []string{coverProfile}
	}

	if shape.Binary != "" {
		cleanFiles = append([]string{binDir}, cleanFiles...)
	}

	data := makefileData{
		DefaultGoal: defaultGoal,
		Binary:      shape.Binary,
		Pkg:         shape.Pkg,
		CleanFiles:  strings.Join(cleanFiles, " "),
		Flags:       fragments.Flags,
		Includes:    fragments.Paths,
	}

	// An adopted Makefile's own first target stays the default, so plain
	// "make" in a repository that had one goes on meaning what it meant.
	if fragments.AdoptedFirst != "" {
		data.DefaultGoal = fragments.AdoptedFirst
	}

	for _, target := range houseTargets(shape) {
		if fragments.Defined[target.Name] {
			continue
		}

		if target.Name == "tools" {
			data.Tools = true
		}

		if target.Name == "run" && shape.FollowLog {
			data.FollowLog = true
		}

		// Where what this one relies on is the repository's, so is this.
		if slices.ContainsFunc(target.Needs, func(name string) bool {
			return fragments.Defined[name]
		}) {
			continue
		}

		data.Targets = append(data.Targets, target)
	}

	return data, nil
}

// smokeDir holds a web app's smoke test, and smokeScript is what runs it.
const (
	smokeDir    = "smoke"
	smokeScript = "smoke.js"
)

// hasSmoke reports whether this is a web app, which every one has a smoke test.
func hasSmoke(def Definition) bool { return def.Webapp != nil }

// readRepoShape works out what the repository itself settles about the
// house targets. name is the repository's, which a web app's binary is
// named after.
func readRepoShape(fs afero.Fs, name string) (repoShape, error) {
	def, _, err := LoadDefinition(fs)
	if err != nil {
		return repoShape{}, err
	}

	shape := repoShape{Tools: toolsFor(def), Hugo: def.Kind.Hugo()}

	command, err := repoCommand(fs)
	if err != nil {
		return repoShape{}, err
	}

	if command != "" {
		shape.Binary, shape.Pkg = command, "./"+commandDir+"/"+command+"/"
	}

	if def.Kind == KindWebapp {
		// The root main package is what serves the frontend; cmd/ holds the
		// tools beside it.
		if isMain, err := rootIsMain(fs); err != nil {
			return repoShape{}, err
		} else if isMain {
			shape.Binary, shape.Pkg = name, "./"
			shape.Cloud = def.Webapp != nil && def.Webapp.Auth
			shape.FollowLog = !shape.Cloud
		}
	}

	shape.Smoke = hasSmoke(def)

	if shape.Icons, err = hasIcons(fs, def); err != nil {
		return repoShape{}, err
	}

	if def.Kind == KindAPILib {
		if shape.Record, err = recordPackage(fs); err != nil {
			return repoShape{}, err
		}
	}

	if shape.Benchmarks, err = hasBenchmarks(fs); err != nil {
		return repoShape{}, err
	}

	hasGo, err := hasGoCode(fs)
	if err != nil {
		return repoShape{}, err
	}

	shape.NoGo = !hasGo

	if shape.LoggoTemplate, err = afero.Exists(fs, "loggo.template"); err != nil {
		return repoShape{}, err
	}

	return shape, nil
}

// recordTest is the file an API library's TestRecord is in, beside its client.
const recordTest = "record_test.go"

// recordPackage is the package under pkg/ that has a record_test.go, as
// "./pkg/NAME/", or empty where none has.
func recordPackage(fs afero.Fs) (string, error) {
	matches, err := afero.Glob(fs, path.Join("pkg", "*", recordTest))
	if err != nil || len(matches) == 0 {
		return "", err
	}

	slices.Sort(matches)

	return "./" + path.Dir(filepath.ToSlash(matches[0])) + "/", nil
}

// errBenchmarkFound stops the walk in [hasBenchmarks] at the first
// benchmark, there being nothing more to learn.
//
// A sentinel rather than filepath.SkipAll: [afero.Walk] follows the older
// filepath.Walk, which does not know that one and would hand it back as a
// real error — as it did, on the first repository whose tree happened to
// have a file sorting after the one with the benchmark in it.
var errBenchmarkFound = errors.New("benchmark found")

// hasBenchmarks reports whether any test file defines a benchmark, so that
// a bench target is only written where there is something for it to run.
func hasBenchmarks(fs afero.Fs) (bool, error) {
	err := afero.Walk(fs, ".", func(p string, info os.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir():
			// Nothing under vendor/ is this repository's to benchmark, and
			// a dotted directory is not source.
			if base := filepath.Base(p); base == "vendor" ||
				(strings.HasPrefix(base, ".") && base != ".") {
				return filepath.SkipDir
			}

			return nil
		case !strings.HasSuffix(p, "_test.go"):
			return nil
		}

		b, err := afero.ReadFile(fs, p)
		if err != nil {
			return err
		}

		if benchmarkFunc.Match(b) {
			return errBenchmarkFound
		}

		return nil
	})

	switch {
	case errors.Is(err, errBenchmarkFound):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("looking for benchmarks: %w", err)
	default:
		return false, nil
	}
}

// errGoFound stops the walk in [hasGoCode] at the first Go file.
var errGoFound = errors.New("go file found")

// hasGoCode reports whether the module has a Go file of its own, outside
// vendor/ and dotted directories.
func hasGoCode(fs afero.Fs) (bool, error) {
	err := afero.Walk(fs, ".", func(p string, info os.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir():
			if base := filepath.Base(p); base == "vendor" || base == "testdata" ||
				(strings.HasPrefix(base, ".") && base != ".") {
				return filepath.SkipDir
			}

			return nil
		case strings.HasSuffix(p, ".go"):
			return errGoFound
		default:
			return nil
		}
	})

	switch {
	case errors.Is(err, errGoFound):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("looking for Go code: %w", err)
	default:
		return false, nil
	}
}

// repoCommand returns the name of the one package under cmd/ that this
// repository builds, or "" where there is not exactly one of them.
//
// Exactly one is the case worth acting on: the binary is the repository,
// and its name is settled. Several means picking one, and picking wrong
// would put a build target in every repository that quietly builds the
// wrong thing, so a repository with several says what it wants in a
// fragment of its own instead.
func repoCommand(fs afero.Fs) (string, error) {
	entries, err := afero.ReadDir(fs, commandDir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("reading %s: %w", commandDir, err)
	}

	found := ""

	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		if found != "" {
			return "", nil
		}

		found = entry.Name()
	}

	return found, nil
}

// makeFragments is what mk/ holds.
type makeFragments struct {
	// Flags is mk/flags.mk's path, where there is one.
	Flags string

	// Paths are the rest, in the order make will read them, which is the
	// order the directory lists them in.
	Paths []string

	// Defined names every target they define between them, so a house
	// target of the same name can be left to whichever fragment defines it.
	Defined map[string]bool

	// AdoptedFirst is the first target mk/legacy.mk defines — the one an
	// adopted Makefile ran by default.
	AdoptedFirst string
}

// readMakeFragments reads everything in mk/.
//
// An entry that is not a fragment is an error rather than something passed
// over: a file sitting in mk/ looks for all the world like part of the
// build, and nothing would otherwise say that it is not.
func readMakeFragments(fs afero.Fs) (makeFragments, error) {
	entries, err := afero.ReadDir(fs, makefileDir)
	if errors.Is(err, os.ErrNotExist) {
		return makeFragments{}, nil
	} else if err != nil {
		return makeFragments{}, fmt.Errorf("reading %s: %w", makefileDir, err)
	}

	found := makeFragments{Defined: map[string]bool{}}

	for _, entry := range entries {
		// A dotfile is nothing anybody expects make to read.
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		p := path.Join(makefileDir, entry.Name())

		if !entry.Mode().IsRegular() {
			return makeFragments{}, fmt.Errorf("%s: not a regular file", p)
		}

		if path.Ext(entry.Name()) != makefileExt {
			return makeFragments{}, fmt.Errorf(
				"%s: not a %s fragment, so it would never be included", p, makefileExt,
			)
		}

		b, err := afero.ReadFile(fs, p)
		if err != nil {
			return makeFragments{}, fmt.Errorf("%s: %w", p, err)
		}

		if !utf8.Valid(b) {
			return makeFragments{}, fmt.Errorf("%s: not valid UTF-8", p)
		}

		targets := makeTargets(b)
		for _, name := range targets {
			found.Defined[name] = true
		}

		switch entry.Name() {
		case makefileFlagsName:
			// Included ahead of everything else, so not again with the rest.
			found.Flags = p
		case makefileAdoptedName:
			found.Paths = append(found.Paths, p)

			if len(targets) > 0 {
				found.AdoptedFirst = targets[0]
			}
		default:
			found.Paths = append(found.Paths, p)
		}
	}

	return found, nil
}

// makeTargets returns the names of the targets a fragment defines, in the
// order it defines them.
func makeTargets(fragment []byte) []string {
	var names []string

	for line := range strings.SplitSeq(string(fragment), "\n") {
		m := makeTargetLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}

		if !slices.Contains(names, m[1]) {
			names = append(names, m[1])
		}
	}

	return names
}

// renderMakefile executes [makefileTmpl] against data, ending the file in
// exactly one newline.
func renderMakefile(data makefileData) ([]byte, error) {
	buf := &bytes.Buffer{}
	if err := makefileTmpl.Execute(buf, data); err != nil {
		return nil, fmt.Errorf("rendering %s: %w", makefilePath, err)
	}

	return append(bytes.TrimRight(buf.Bytes(), "\n"), '\n'), nil
}
