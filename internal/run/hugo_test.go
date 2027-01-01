package run

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/maintain"
)

// fakeHugo is a machine's tools as far as Hugo goes: what is installed, and
// every install asked of it.
type fakeHugo struct {
	mu        sync.Mutex
	installed string
	installs  []string
}

func (f *fakeHugo) Installed(maintain.Tool) string {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.installed
}

func (f *fakeHugo) Install(_ context.Context, t maintain.Tool, version string) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.installs = append(f.installs, t.Name+"@"+version)
	f.installed = "v0.172.0"

	return nil
}

func (f *fakeHugo) Latest(context.Context, maintain.Tool) (string, error) {
	return "v0.172.0", nil
}

// withTools has the run use ops in place of the machine's tools until the
// test ends.
func withTools(t *testing.T, ops maintain.ToolOps) {
	t.Helper()

	prev := tools
	tools = ops

	t.Cleanup(func() { tools = prev })
}

// hugoModule is the least a Hugo module is, importing the modules given in
// its configuration only.
func hugoModule(name string, imports ...string) map[string]string {
	config := "imports:\n"
	for _, path := range imports {
		config += "  - path: " + path + "\n"
	}

	return map[string]string{
		"go.mod":                      goMod("github.com/alice/" + name),
		"config/_default/module.yaml": config,
		"layouts/partials/x.html":     "x",
	}
}

// opened is the repository the source opens for alice/name, as the run
// itself has it: the fake's own sequence and test stand in for the real ones.
func opened(t *testing.T, src *fakeSource, name string) *repository {
	t.Helper()

	r, err := src.open(t.Context(), "alice", name)
	if err != nil {
		t.Fatal(err)
	}

	return r.(*fakeRepo).repository
}

// taskNamed is the task of the sequence named name.
func taskNamed(t *testing.T, tasks []engine.Task, name string) engine.Task {
	t.Helper()

	i := slices.IndexFunc(tasks, func(task engine.Task) bool { return task.Name == name })
	if i < 0 {
		t.Fatalf("no task %q in %q", name, taskNames(tasks))
	}

	return tasks[i]
}

func taskNames(tasks []engine.Task) []string {
	names := make([]string, len(tasks))
	for i, task := range tasks {
		names[i] = task.Name
	}

	return names
}

// TestTheSequenceFollowsTheKind: a Hugo module has no Go code for go fix,
// go vet, the linter or go generate to work on, so its sequence is the fix
// of what Hugo and Dart Sass deprecated, the templates formatted, what
// devtool owns, the go directive raised, its modules, a lint and a vet of the
// templates and its first golden output, all of them repairs but the
// formatting, what devtool owns, the go directive, the lint, the vet and the
// golden output. A Fae Site's adds faesite's maintained run. A kind that cannot be read fails the run of
// that repository, saying why, rather than guessing.
func TestTheSequenceFollowsTheKind(t *testing.T) {
	src := newFakeSource(t)
	src.add("alice", "lib", map[string]string{"go.mod": goMod("github.com/alice/lib"), "lib.go": "package lib\n"})
	src.add("alice", "module", hugoModule("module"))
	site := hugoModule("site")
	site["config.yaml"] = "notion:\n  websiteID: 39d500be-f236-4c5b-b786-4540e1843b9d\n"
	src.add("alice", "site", site)
	src.add("alice", "odd", map[string]string{"go.mod": goMod("github.com/alice/odd"), maintain.DefinitionPath: `{"kind": "jekyll"}`})

	sequence := func(name string) []engine.Task {
		return opened(t, src, name).sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{})
	}

	module := sequence("module")
	if got, want := taskNames(module), []string{"hugo fix", "migrate sass", "format templates", "devtool update", "raise the go directive", "update dependencies", "lint templates", "vet templates", "write golden output"}; !slices.Equal(got, want) {
		t.Errorf("the Hugo module's sequence is %q, want %q", got, want)
	}

	for _, task := range module {
		if want := !slices.Contains([]string{"devtool update", "raise the go directive", "format templates", "lint templates", "vet templates", "write golden output"}, task.Name); task.Repair != want {
			t.Errorf("%q is a repair: %t, want %t", task.Name, task.Repair, want)
		}
	}

	// faesite writes the configuration that imports the modules, and the build is published last.
	if got, want := taskNames(sequence("site")), []string{"hugo fix", "migrate sass", "format templates", "devtool update", "raise the go directive", "faesite maintain", "update dependencies", "lint templates", "vet templates", "write golden output", "deploy the build"}; !slices.Equal(got, want) {
		t.Errorf("the Fae Site's sequence is %q, want %q", got, want)
	}

	if got := taskNames(sequence("lib")); !slices.Contains(got, "go vet") {
		t.Errorf("the Go library's sequence is %q, without go vet", got)
	}

	odd := sequence("odd")
	if len(odd) != 1 || odd[0].Run(t.Context()) == nil {
		t.Errorf("an unknown kind gives the sequence %q, want one task that fails", taskNames(odd))
	}
}

// TestMigrateSassRunsInTheRepository: the second task of a Hugo repository's
// sequence runs the Sass migrator on the stylesheets of the clone it runs in.
func TestMigrateSassRunsInTheRepository(t *testing.T) {
	src := newFakeSource(t)

	files := hugoModule("module")
	files["assets/x.scss"] = ""

	dir, err := filepath.EvalSymlinks(src.add("alice", "module", files))
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	log := filepath.Join(bin, "log")

	if err := os.WriteFile(filepath.Join(bin, "sass-migrator"),
		[]byte("#!/bin/sh\necho \"$(pwd -P): $*\" >> '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	repo := opened(t, src, "module")

	migrate := repo.sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{})[1]
	if err := migrate.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}

	if want := dir + ": division assets/x.scss\n" + dir + ": if-function assets/x.scss\n"; string(got) != want {
		t.Errorf("%s ran %q, want both migrations on the clone's stylesheet", migrate.Name, got)
	}
}

// checkedSequence is the sequence of a Hugo module whose partial x.html is
// partial, with a hugo that mounts its layouts, and the tools it installs.
func checkedSequence(t *testing.T, partial string) ([]engine.Task, *fakeHugo) {
	t.Helper()

	ops := &fakeHugo{}
	withTools(t, ops)

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hugo"), []byte(`#!/bin/sh
echo '{"path":"project","dir":"'"$(pwd -P)"'","mounts":[{"source":"layouts","target":"layouts"}]}'
`), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	src := newFakeSource(t)
	files := hugoModule("module")
	files["layouts/partials/x.html"] = partial
	src.add("alice", "module", files)

	return opened(t, src, "module").sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{}), ops
}

// TestLintFailsOnAProblem: lint templates lints the templates of the clone
// it runs in, installing Hugo first, and fails naming each problem.
func TestLintFailsOnAProblem(t *testing.T) {
	tasks, ops := checkedSequence(t, "x")
	lint := taskNamed(t, tasks, "lint templates")

	err := lint.Run(t.Context())
	if want := "layouts/partials/x.html:1: partial x has no contract"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s = %v, want an error naming %q", lint.Name, err, want)
	}

	if len(ops.installs) == 0 {
		t.Errorf("%s installed no Hugo", lint.Name)
	}
}

// TestVetFailsOnAProblem: vet templates vets the templates of the clone it
// runs in, installing Hugo first, and fails naming each problem.
func TestVetFailsOnAProblem(t *testing.T) {
	tasks, ops := checkedSequence(t, "{{ partial \"gone.html\" . }}")
	vet := taskNamed(t, tasks, "vet templates")

	err := vet.Run(t.Context())
	if want := "layouts/partials/x.html:1: partial \"gone.html\" is defined neither here"; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s = %v, want an error naming %q", vet.Name, err, want)
	}

	if len(ops.installs) == 0 {
		t.Errorf("%s installed no Hugo", vet.Name)
	}
}

// TestTheDependencyUpdateUpdatesTheGoogleFont: in a font module, update
// dependencies also brings the font its definition names to that family's
// latest on Google Fonts.
func TestTheDependencyUpdateUpdatesTheGoogleFont(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hugo"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	googleKnowsNoFont(t)

	src := newFakeSource(t)
	files := hugoModule("font-x")
	files[maintain.DefinitionPath] = `{"kind": "hugo", "googleFont": "Testa"}`
	src.add("alice", "font-x", files)

	deps := taskNamed(t, opened(t, src, "font-x").sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{}), "update dependencies")

	err := deps.Run(t.Context())
	if want := `no family on Google Fonts is named "Testa"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("%s = %v, want it to say %q", deps.Name, err, want)
	}
}

// googleKnowsNoFont answers every request this process makes over HTTP as
// Google Fonts answers one for a family it has not: 400 Bad Request.
func googleKnowsNoFont(t *testing.T) {
	t.Helper()

	before := http.DefaultTransport
	http.DefaultTransport = roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusBadRequest, Body: http.NoBody, Request: r}, nil
	})

	t.Cleanup(func() { http.DefaultTransport = before })
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TestHugoFixRewritesTheRepository: the first task of a Hugo repository's
// sequence rewrites what Hugo deprecated in the clone it runs in.
func TestHugoFixRewritesTheRepository(t *testing.T) {
	src := newFakeSource(t)

	files := hugoModule("module")
	files["layouts/partials/x.html"] = "{{ with site.Data.links }}{{ . }}{{ end }}\n"
	dir := src.add("alice", "module", files)

	fix := opened(t, src, "module").sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{})[0]
	if err := fix.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(filepath.Join(dir, "layouts", "partials", "x.html"))
	if err != nil {
		t.Fatal(err)
	}

	if want := "{{ with hugo.Data.links }}{{ . }}{{ end }}\n"; string(got) != want {
		t.Errorf("%s = %q, want %q", fix.Name, got, want)
	}
}

// TestAHugoRepositoryIsTestedByItsBuild: the engine tests a Hugo repository
// with a build of its example site, installing Hugo first where the machine
// has none, and a Go repository with its Go tests as before.
func TestAHugoRepositoryIsTestedByItsBuild(t *testing.T) {
	ops := &fakeHugo{}
	withTools(t, ops)

	src := newFakeSource(t)
	src.add("alice", "lib", map[string]string{"go.mod": goMod("github.com/alice/lib"), "lib.go": "package lib\n"})
	src.add("alice", "module", hugoModule("module"))

	if test, err := opened(t, src, "lib").test(); err != nil || test != nil {
		t.Errorf("a Go library has a test of its own (%v), want its Go tests", err)
	}

	test, err := opened(t, src, "module").test()
	if err != nil || test == nil {
		t.Fatalf("a Hugo module has no test of its own (%v)", err)
	}

	// With no example site there is nothing to build, so nothing is covered.
	if got, err := test(t.Context()); err != nil || got != 0 {
		t.Errorf("test() = %v, %v; want 0 for a module with no example site", got, err)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}
}

// TestRunMaintainsHugoRepositories: Hugo builds with the configuration, so a
// module a theme imports there is maintained before the theme, and one the
// list leaves out is reported, even where the theme's go.mod forgot to
// require it; and each is tested with a build, which installs Hugo on a
// machine that has none.
func TestRunMaintainsHugoRepositories(t *testing.T) {
	ops := &fakeHugo{}
	withTools(t, ops)

	svc, src, rec := portfolio(t, `{"alice": {"repositories": {"theme": {}, "module": {}}}}`)

	src.add("alice", "theme", hugoModule("theme", "github.com/alice/module", "github.com/alice/gone"))
	src.add("alice", "module", hugoModule("module"))

	for _, key := range []string{"alice/theme", "alice/module"} {
		src.tasks[key] = func(r *fakeRepo) []engine.Task {
			return []engine.Task{{Name: "look", Run: func(context.Context) error {
				r.src.record(r.key)

				return nil
			}}}
		}
	}

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if want := []string{"alice/module", "alice/theme"}; !slices.Equal(src.ran, want) {
		t.Errorf("tasks ran for %v, want %v", src.ran, want)
	}

	if gaps := rec.of(event.Unmaintained); len(gaps) != 1 ||
		gaps[0].Repo != "alice/theme" || gaps[0].Dependency != "alice/gone" {
		t.Errorf("unmaintained = %+v, want alice/theme needing alice/gone", gaps)
	}

	// Their Go tests would have needed no Hugo.
	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}
}

// Formatting, linting and vetting the templates are what a site nothing has
// changed in skips: fixing them and migrating its Sass are repairs, and
// faesite's maintain reads Notion.
func TestTheHugoPureTasks(t *testing.T) {
	src := newFakeSource(t)
	src.add("alice", "module", hugoModule("module"))

	var pure []string

	for _, task := range opened(t, src, "module").sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{}) {
		if task.Pure {
			pure = append(pure, task.Name)
		}
	}

	if want := []string{"format templates", "lint templates", "vet templates"}; !slices.Equal(pure, want) {
		t.Errorf("pure = %v, want %v", pure, want)
	}
}

// TestTheFirstGoldenOutput: the last task writes the golden output of a
// Hugo repository with an example site and none yet, installing Hugo first.
// Golden output already there is the test's to compare with, and a golden
// test's would take in a change the updated modules made, so where either is
// there, as where there is no example site, it writes nothing and builds
// nothing.
func TestTheFirstGoldenOutput(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hugo"), []byte(`#!/bin/sh
while [ $# -gt 0 ]; do
	if [ "$1" = --destination ]; then mkdir -p "$2" && echo '<p>rendered</p>' > "$2/index.html"; fi
	shift
done
`), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	site := map[string]string{"exampleSite/hugo.toml": ""}

	for _, c := range []struct {
		name  string
		files map[string]string
		want  string // exampleSite/golden/index.html after the task, empty for none
	}{
		{"first", site, "<p>rendered</p>\n"},
		{"golden output", map[string]string{"exampleSite/hugo.toml": "", "exampleSite/golden/index.html": "<p>reviewed</p>\n"}, "<p>reviewed</p>\n"},
		{"golden test", map[string]string{"exampleSite/hugo.toml": "", "testdata/x.txtar": "-- hugo.yaml --\n"}, ""},
		{"no example site", nil, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ops := &fakeHugo{}
			withTools(t, ops)

			files := hugoModule("module")
			maps.Copy(files, c.files)

			src := newFakeSource(t)
			dir := src.add("alice", "module", files)

			golden := taskNamed(t, opened(t, src, "module").sequence("v1.0.0", config.Clean{})(&engine.Runner{}, nil, engine.Spec{}), "write golden output")
			if err := golden.Run(t.Context()); err != nil {
				t.Fatal(err)
			}

			got, err := os.ReadFile(filepath.Join(dir, "exampleSite", "golden", "index.html"))
			if err != nil && !errors.Is(err, os.ErrNotExist) {
				t.Fatal(err)
			}

			if string(got) != c.want {
				t.Errorf("exampleSite/golden/index.html = %q, want %q", got, c.want)
			}

			if built := len(ops.installs) > 0; built != (c.name == "first") {
				t.Errorf("installs = %v, building %t", ops.installs, built)
			}
		})
	}
}
