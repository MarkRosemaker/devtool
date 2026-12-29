package maintain

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"text/template"
	"unicode/utf8"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
)

const (
	agentsPath = "AGENTS.md"
	agentsDir  = "AGENTS"

	// agentsAdoptedName is where an AGENTS.md written before this task
	// existed ends up: a fragment like any other, linked along with the
	// rest, so nothing an agent was being told goes missing.
	agentsAdoptedName = "legacy.md"

	agentsExt = ".md"
)

//go:embed AGENTS.md.tmpl
var agentsTmplText string

var agentsTmpl = template.Must(template.New(agentsPath).Parse(agentsTmplText))

// agentsHeading matches a fragment's first level-one heading.
var agentsHeading = regexp.MustCompile(`(?m)^#\s+(.+?)\s*$`)

// agentsData is what [agentsTmpl] is executed against.
type agentsData struct {
	// Generated are the root files this repository has that this tool
	// wrote, each paired with the directory to edit instead.
	Generated []generatedRoot

	// Fragments are what AGENTS/ holds, in the order the directory lists
	// them.
	Fragments []agentsFragment

	// Gitignore is true where .gitignore carries this tool's block, which
	// needs saying differently from the rest: the file is part-generated, so
	// the instruction is where in it to write rather than not to.
	Gitignore bool

	// OpenAPIEnrich is true where api/openapi.json is partly generated from
	// api/interactions.json, which needs saying: a plain edit to the spec
	// can be overwritten by the next enrich run, or can itself overwrite
	// what enrich already wrote.
	OpenAPIEnrich bool

	// OpenAPIGenerator is, where a program go:generate runs builds
	// api/openapi.json whole, enriching it on the way, that program as the
	// directive names it, such as ./cmd/generate. It wins over OpenAPIEnrich:
	// an edit to the spec is not kept at all, rather than kept unless an
	// interaction contradicts it.
	OpenAPIGenerator string

	// OpenAPIFetch is true where OpenAPIGenerator first fetches the newest
	// upstream specification, which it does outside a Claude Code session.
	OpenAPIFetch bool

	// Databases are the names of the databases devtool.json declares,
	// whose packages an agent needs to know how to change.
	Databases []string

	// Stores are the stores devtool.json declares, each with what its
	// variables' names begin with.
	Stores []agentsStore

	// SQLite and Postgres split Databases by type, since each opens and is
	// tested differently.
	SQLite, Postgres []string

	// Frontend is true where OpenAPIEnrich or OpenAPIGenerator also holds and devtool.json says
	// this is a web app, whose frontend uses api/interactions.json as its mock data, so a stale
	// interaction means a wrong mock too.
	Frontend bool

	// Recorded is true where OpenAPIEnrich or OpenAPIGenerator also holds and this is an API
	// library, whose api/interactions.json is recorded calls to the real API: the evidence its
	// types rest on, never written by hand.
	Recorded bool

	// Smoke is true for a web app with a smoke test, which make ready runs.
	Smoke bool

	// Roadmap is true where docs/roadmap.md exists, which then has rules of
	// its own.
	Roadmap bool

	// Webapp is true where devtool.json has a webapp section, whose main.go is
	// generated, Auth where it asks for sign-in, and Notifications where
	// devtool keeps its notification message.
	Webapp, Auth, Notifications bool

	// Render is true where devtool.json names the app's service on Render,
	// whose logs an agent then reads itself.
	Render bool

	// Workflow is true where [WorkflowTask] wrote the test workflow.
	Workflow bool

	// NoGo is true where the module has no Go code, so make ready only
	// regenerates and there is nothing for govulncheck to read.
	NoGo bool

	// APIClients is true where Go code here may call an API: any Go
	// repository but an API library, which is the client itself.
	APIClients bool

	// DebugFiles is true where Go code here creates a go-api-libs client with
	// WithDebugFile, so the owner may hand over the answers it wrote down
	// to be actioned, as devtool's action-interactions skill says.
	DebugFiles bool

	// Hugo is true for a Hugo module or theme, whose templates, example site
	// and golden output have rules of their own.
	Hugo bool

	// Branch is the default branch: main, or master where an older
	// repository's main is still called that.
	Branch string
}

// generatedRoot is one generated root file and the directory it is built
// from.
type generatedRoot struct {
	File string
	Dir  string
}

// agentsFragment is one fragment, as it appears in the list of links.
type agentsFragment struct {
	Title string
	Path  string
}

// AgentsTask returns a task that writes the repository's AGENTS.md: the
// working conventions, and a link to each fragment in AGENTS/.
//
// Links, not the text itself. AGENTS.md is read into nearly every agent
// session, so what it costs is paid over and over, whether or not the task
// at hand needed any of it — while a link costs a line and is followed only
// when it is wanted. That is the one way this differs from README.md, which
// embeds its fragments because a README is meant to be read whole.
//
// The header is the conventions themselves — how to branch, commit, push
// and open a pull request, which root files are generated and where to edit
// instead, which documents have to be kept true, and where review feedback
// goes. Everything general lives there so an agent is told once rather than
// corrected later, which is why it is not short; AGENTS/ is then only what
// is particular to the one repository.
//
// A repository that already had a hand-written AGENTS.md keeps it: the file
// moves verbatim to AGENTS/legacy.md and is linked from the generated one.
func AgentsTask(repo engine.Repo) engine.Task {
	return engine.Task{
		Name:  "generate AGENTS.md",
		Short: "agents",
		Run: func(context.Context) error {
			return generateAgents(repo.Fs(), repo.Name())
		},
	}
}

// generateAgents is [AgentsTask]'s work, factored out so it can run against
// an in-memory filesystem in tests without a real repository.
func generateAgents(fs afero.Fs, name string) error {
	if err := adoptExistingAgents(fs); err != nil {
		return err
	}

	data, err := collectAgentsData(fs, name)
	if err != nil {
		return err
	}

	b, err := renderAgents(data)
	if err != nil {
		return err
	}

	return afero.WriteFile(fs, agentsPath, b, 0o644)
}

// adoptExistingAgents moves an AGENTS.md written before this task existed
// into AGENTS/, where it goes on being linked like any other fragment.
func adoptExistingAgents(fs afero.Fs) error {
	existing, err := afero.ReadFile(fs, agentsPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("reading existing %s: %w", agentsPath, err)
	}

	if generatedMarker.Match(firstLine(existing)) {
		return nil
	}

	if !utf8.Valid(existing) {
		return fmt.Errorf("%s: not valid UTF-8", agentsPath)
	}

	adopted := path.Join(agentsDir, agentsAdoptedName)

	if taken, err := afero.Exists(fs, adopted); err != nil {
		return fmt.Errorf("checking for %s: %w", adopted, err)
	} else if taken {
		return fmt.Errorf(
			"%s was not written by this task and %s already exists: move one of them aside",
			agentsPath, adopted,
		)
	}

	if err := fs.MkdirAll(agentsDir, 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", agentsDir, err)
	}

	return afero.WriteFile(fs, adopted, existing, 0o644)
}

// collectAgentsData reads AGENTS/ and works out which root files this
// repository has that were generated.
func collectAgentsData(fs afero.Fs, repoName string) (agentsData, error) {
	fragments, err := readAgentsFragments(fs)
	if err != nil {
		return agentsData{}, err
	}

	generated, err := generatedRoots(fs)
	if err != nil {
		return agentsData{}, err
	}

	blocked, err := hasGitignoreBlock(fs)
	if err != nil {
		return agentsData{}, err
	}

	openAPIEnrich, err := hasOpenAPIEnrich(fs)
	if err != nil {
		return agentsData{}, err
	}

	generator, fetch, err := openAPIGenerator(fs)
	if err != nil {
		return agentsData{}, err
	}

	def, _, err := LoadDefinition(fs)
	if err != nil {
		return agentsData{}, err
	}

	smoke := hasSmoke(def)

	roadmap, err := afero.Exists(fs, roadmapPath)
	if err != nil {
		return agentsData{}, err
	}

	workflow, err := hasGeneratedWorkflow(fs)
	if err != nil {
		return agentsData{}, err
	}

	hasGo, err := hasGoCode(fs)
	if err != nil {
		return agentsData{}, err
	}

	branch, err := defaultBranchOf(fs)
	if err != nil {
		return agentsData{}, err
	}

	debugFiles, err := hasDebugClients(fs)
	if err != nil {
		return agentsData{}, err
	}

	return agentsData{
		Generated:        generated,
		Fragments:        fragments,
		Gitignore:        blocked,
		OpenAPIEnrich:    openAPIEnrich && generator == "",
		OpenAPIGenerator: generator,
		OpenAPIFetch:     fetch,
		Frontend:         (openAPIEnrich || generator != "") && def.Kind == KindWebapp,
		Recorded:         (openAPIEnrich || generator != "") && def.Kind == KindAPILib,
		Smoke:            smoke,
		Roadmap:          roadmap,
		Webapp:           def.Webapp != nil,
		Auth:             def.Webapp != nil && def.Webapp.Auth,
		Render:           def.Render != nil,
		Notifications:    def.Webapp != nil && def.Webapp.Notifications,
		Databases:        databaseNames(def, ""),
		Stores:           agentsStores(def, repoName),
		SQLite:           databaseNames(def, sqlite),
		Postgres:         databaseNames(def, postgres),
		Workflow:         workflow,
		NoGo:             !hasGo,
		APIClients:       hasGo && def.Kind != KindAPILib,
		DebugFiles:       debugFiles && def.Kind != KindAPILib,
		Hugo:             def.Kind == KindHugo,
		Branch:           branch,
	}, nil
}

// hasDebugClients reports whether a Go file here, tests, vendor and testdata
// aside, imports a go-api-libs library and calls a WithDebugFile, as creating
// its client in debug mode does. The import is read, not searched for, so
// this file, which names both, does not count.
func hasDebugClients(fs afero.Fs) (bool, error) {
	err := afero.Walk(fs, ".", func(p string, info os.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir():
			if base := path.Base(p); base == "vendor" || base == "testdata" || (strings.HasPrefix(base, ".") && base != ".") {
				return filepath.SkipDir
			}

			return nil
		case !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go"):
			return nil
		}

		src, err := afero.ReadFile(fs, p)
		if err != nil {
			return err
		}

		if !bytes.Contains(src, []byte(".WithDebugFile(")) {
			return nil
		}

		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.ImportsOnly)
		if err != nil {
			return nil // not Go this tool can read; make ready says so elsewhere
		}

		for _, imp := range f.Imports {
			if strings.HasPrefix(strings.Trim(imp.Path.Value, `"`), "github.com/go-api-libs/") {
				return errGoFound
			}
		}

		return nil
	})

	switch {
	case errors.Is(err, errGoFound):
		return true, nil
	case err != nil:
		return false, fmt.Errorf("looking for go-api-libs clients in debug mode: %w", err)
	default:
		return false, nil
	}
}

// defaultBranchOf is the default branch of the repository whose clone fs
// holds, as its remote branches show it: main where the remote has one, else
// master where it has that. A run's clone and a person's both have the
// remote's branches, so both write the same, whichever branch they are on.
//
// GitHub Actions' checkout of a pull request fetches the pull request's merge
// ref alone, so no remote branch is there; the branch the run names is then
// the one: the pull request's base, or the branch a push went to. Else it is
// main.
func defaultBranchOf(fs afero.Fs) (string, error) {
	packed, err := afero.ReadFile(fs, ".git/packed-refs")
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("reading .git/packed-refs: %w", err)
	}

	for _, branch := range []string{"main", "master"} {
		ref := "refs/remotes/origin/" + branch

		if ok, err := afero.Exists(fs, ".git/"+ref); err != nil {
			return "", err
		} else if ok || bytes.Contains(packed, []byte(" "+ref+"\n")) {
			return branch, nil
		}
	}

	for _, env := range []string{"GITHUB_BASE_REF", "GITHUB_REF_NAME"} {
		if b := os.Getenv(env); b == "main" || b == "master" {
			return b, nil
		}
	}

	return "main", nil
}

// interactionsPath is openapi-enrich's input, and the frontend's mock data.
const interactionsPath = "api/interactions.json"

// openAPIEnrichDirective matches a go:generate line that runs openapi-enrich,
// wherever the line goes on after the tool name — an -out flag or similar
// does not disqualify it.
var openAPIEnrichDirective = regexp.MustCompile(`(?m)^//go:generate go tool openapi-enrich\b`)

// hasOpenAPIEnrich reports whether this repository's api/openapi.json is
// partly generated: the interactions file exists, and some root Go file
// carries a go:generate directive that runs openapi-enrich.
//
// Root only, because that is where go:generate itself looks — a directive
// nested in a subpackage would not be the one editing api/openapi.json, so
// finding one there would say this holds when it does not.
func hasOpenAPIEnrich(fs afero.Fs) (bool, error) {
	if ok, err := afero.Exists(fs, interactionsPath); err != nil {
		return false, fmt.Errorf("checking for %s: %w", interactionsPath, err)
	} else if !ok {
		return false, nil
	}

	entries, err := afero.ReadDir(fs, ".")
	if err != nil {
		return false, fmt.Errorf("reading the root directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}

		b, err := afero.ReadFile(fs, entry.Name())
		if err != nil {
			return false, fmt.Errorf("%s: %w", entry.Name(), err)
		}

		if openAPIEnrichDirective.Match(b) {
			return true, nil
		}
	}

	return false, nil
}

// goRunDirective matches a go:generate line that runs a program of this
// repository, capturing the file or package it names.
var goRunDirective = regexp.MustCompile(`(?m)^//go:generate go run (\S+)`)

const (
	// openAPIEnrichImport is what a program that enriches api/openapi.json
	// imports.
	openAPIEnrichImport = `"github.com/MarkRosemaker/openapi-enrich"`

	// claudeCodeEnv is what a program reads to tell a Claude Code session,
	// whose sandbox may not reach the upstream specification.
	claudeCodeEnv = `"CLAUDECODE"`
)

// openAPIGenerator returns the program that builds this repository's
// api/openapi.json whole, as the root go:generate directive that runs it
// names it, or "" where none does, and whether it fetches the upstream
// specification first. A program counts where it imports openapi-enrich:
// one that enriches the spec as it builds it, as pixellab's ./cmd/generate
// and notion's api/fetch.go do. It fetches where it reads CLAUDECODE, which
// both skip the fetch in.
func openAPIGenerator(fs afero.Fs) (string, bool, error) {
	if ok, err := afero.Exists(fs, interactionsPath); err != nil {
		return "", false, fmt.Errorf("checking for %s: %w", interactionsPath, err)
	} else if !ok {
		return "", false, nil
	}

	entries, err := afero.ReadDir(fs, ".")
	if err != nil {
		return "", false, fmt.Errorf("reading the root directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") {
			continue
		}

		b, err := afero.ReadFile(fs, entry.Name())
		if err != nil {
			return "", false, fmt.Errorf("%s: %w", entry.Name(), err)
		}

		for _, m := range goRunDirective.FindAllSubmatch(b, -1) {
			target := string(m[1])

			src, err := programSource(fs, target)
			if err != nil {
				return "", false, err
			}

			if bytes.Contains(src, []byte(openAPIEnrichImport)) {
				return target, bytes.Contains(src, []byte(claudeCodeEnv)), nil
			}
		}
	}

	return "", false, nil
}

// programSource returns the Go source of what go run is given: a file, or
// the non-test files of a package directory. A target that is neither, such
// as a module path, has none here.
func programSource(fs afero.Fs, target string) ([]byte, error) {
	if strings.HasSuffix(target, ".go") {
		b, err := afero.ReadFile(fs, target)
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}

		return b, err
	}

	dir := path.Clean(target)

	entries, err := afero.ReadDir(fs, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("reading %s: %w", dir, err)
	}

	var src []byte

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}

		b, err := afero.ReadFile(fs, path.Join(dir, name))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path.Join(dir, name), err)
		}

		src = append(src, b...)
	}

	return src, nil
}

// hasGitignoreBlock reports whether .gitignore carries [GitignoreTask]'s
// block, so a repository whose .gitignore is wholly its own is not told
// otherwise.
func hasGitignoreBlock(fs afero.Fs) (bool, error) {
	b, err := afero.ReadFile(fs, gitignorePath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("reading %s: %w", gitignorePath, err)
	}

	return bytes.Contains(b, []byte(gitignoreOpen)), nil
}

// readAgentsFragments reads AGENTS/, returning one entry per fragment.
//
// An entry that is not a fragment is an error rather than something passed
// over, the same as in README/ and mk/: a file sitting there looks for all
// the world like an agent is being told to read it.
func readAgentsFragments(fs afero.Fs) ([]agentsFragment, error) {
	entries, err := afero.ReadDir(fs, agentsDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("reading %s: %w", agentsDir, err)
	}

	var fragments []agentsFragment

	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}

		p := path.Join(agentsDir, entry.Name())

		if !entry.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: not a regular file", p)
		}

		if path.Ext(entry.Name()) != agentsExt {
			return nil, fmt.Errorf("%s: not a %s fragment", p, agentsExt)
		}

		b, err := afero.ReadFile(fs, p)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", p, err)
		}

		if !utf8.Valid(b) {
			return nil, fmt.Errorf("%s: not valid UTF-8", p)
		}

		fragments = append(fragments, agentsFragment{
			Title: fragmentTitle(entry.Name(), b),
			Path:  p,
		})
	}

	return fragments, nil
}

// fragmentTitle is what the link says: the fragment's own first heading
// where it has one, since that tells an agent whether opening the file is
// worth it, and the file name otherwise.
func fragmentTitle(name string, content []byte) string {
	if m := agentsHeading.FindSubmatch(content); m != nil {
		return strings.TrimSpace(string(m[1]))
	}

	return strings.TrimSuffix(name, agentsExt)
}

// generatedRootDirs are the root files this package generates, each with
// the directory it is built from.
var generatedRootDirs = []generatedRoot{
	{File: agentsPath, Dir: agentsDir + "/"},
	{File: readmePath, Dir: readmeDir + "/"},
	{File: makefilePath, Dir: makefileDir + "/"},
}

// generatedRoots returns the root files this repository has that carry the
// marker, so an agent is only told to leave alone what really is generated:
// a repository whose README this tool has not taken over still has one
// somebody edits by hand.
//
// AGENTS.md counts whatever it looks like now, since this task is about to
// write it.
func generatedRoots(fs afero.Fs) ([]generatedRoot, error) {
	var found []generatedRoot

	for _, root := range generatedRootDirs {
		if root.File == agentsPath {
			found = append(found, root)

			continue
		}

		b, err := afero.ReadFile(fs, root.File)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, fmt.Errorf("reading %s: %w", root.File, err)
		}

		if generatedMarker.Match(firstLine(b)) {
			found = append(found, root)
		}
	}

	return found, nil
}

// firstLine returns b up to its first newline.
func firstLine(b []byte) []byte {
	line, _, _ := bytes.Cut(b, []byte("\n"))

	return line
}

// renderAgents executes [agentsTmpl] against data.
func renderAgents(data agentsData) ([]byte, error) {
	buf := &bytes.Buffer{}
	if err := agentsTmpl.Execute(buf, data); err != nil {
		return nil, fmt.Errorf("rendering %s: %w", agentsPath, err)
	}

	return append(bytes.TrimSpace(buf.Bytes()), '\n'), nil
}

// agentsStore is one store, as AGENTS.md names it.
type agentsStore struct{ Name, Env string }

// agentsStores are the stores def declares, as [StoresTask] lays them out.
func agentsStores(def Definition, repo string) []agentsStore {
	stores := make([]agentsStore, 0, len(def.Resources.Stores))

	for _, st := range def.Resources.Stores {
		stores = append(stores, agentsStore{st.Name, envStorage(repo, st.Name, len(def.Resources.Stores) == 1)})
	}

	return stores
}
