package local

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
)

// fakeHugo is a machine's tools as far as Hugo goes: what is installed, and
// every install asked of it.
type fakeHugo struct {
	installed string
	installs  []string
}

func (f *fakeHugo) Installed(maintain.Tool) string { return f.installed }

func (f *fakeHugo) Install(_ context.Context, t maintain.Tool, version string) error {
	f.installs = append(f.installs, t.Name+"@"+version)
	f.installed = "v0.172.0"

	return nil
}

func (f *fakeHugo) Latest(context.Context, maintain.Tool) (string, error) { return "v0.172.0", nil }

// hugoOnPath puts a hugo first on PATH that logs its arguments, one run a
// line, to the file it returns, and does nothing else.
func hugoOnPath(t *testing.T) string {
	t.Helper()

	bin := t.TempDir()
	log := filepath.Join(bin, "log")

	if err := os.WriteFile(filepath.Join(bin, "hugo"),
		[]byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return log
}

// migratorOnPath puts a sass-migrator first on PATH that logs its arguments,
// one run a line, to the file it returns, and does nothing else.
func migratorOnPath(t *testing.T) string {
	t.Helper()

	bin := t.TempDir()
	log := filepath.Join(bin, "log")

	if err := os.WriteFile(filepath.Join(bin, "sass-migrator"),
		[]byte("#!/bin/sh\necho \"$*\" >> '"+log+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return log
}

// hugoDir is a Hugo module in a directory of its own: a partial, and an
// example site where site is true.
func hugoDir(t *testing.T, site bool) string {
	t.Helper()

	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.com/module-x\n\ngo 1.27.0\n")

	for _, sub := range []string{"layouts/partials", "exampleSite"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	write(t, dir, "layouts/partials/x.html", "x")

	if site {
		write(t, dir, "exampleSite/hugo.toml", "")
	} else if err := os.Remove(filepath.Join(dir, "exampleSite")); err != nil {
		t.Fatal(err)
	}

	return dir
}

// TestHugoTest: make test in a Hugo repository builds its example site with
// the Hugo it pins, installing one where there is none, and records nothing.
func TestHugoTest(t *testing.T) {
	log := hugoOnPath(t)
	dir := hugoDir(t, true)
	ops := &fakeHugo{}

	got, err := HugoTest(t.Context(), dir, ops)
	if err != nil {
		t.Fatal(err)
	}

	// The fake reports no template unused.
	if got != 100 {
		t.Errorf("coverage = %v, want 100", got)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}

	if b, err := os.ReadFile(log); err != nil || strings.Count(string(b), "--source") != 2 {
		t.Errorf("hugo ran %q, %v; want the two builds", b, err)
	}

	if _, err := os.Stat(filepath.Join(dir, maintain.DefinitionPath)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("wrote %s: %v", maintain.DefinitionPath, err)
	}
}

// TestHugoTestWithoutAnExampleSite: there is nothing to build, which the
// command reports and passes on, as go test does a package with no tests.
func TestHugoTestWithoutAnExampleSite(t *testing.T) {
	hugoOnPath(t)

	ops := &fakeHugo{}
	if _, err := HugoTest(t.Context(), hugoDir(t, false), ops); !errors.Is(err, ErrNoExampleSite) {
		t.Errorf("err = %v, want %v", err, ErrNoExampleSite)
	}

	if len(ops.installs) > 0 {
		t.Errorf("installed %v with nothing to build", ops.installs)
	}
}

// TestHugoDeps: make deps moves the modules through hugorepo, as a
// maintained run does.
func TestHugoDeps(t *testing.T) {
	log := hugoOnPath(t)

	if err := HugoDeps(t.Context(), hugoDir(t, true), &fakeHugo{installed: "v0.172.0"}); err != nil {
		t.Fatal(err)
	}

	if b, err := os.ReadFile(log); err != nil || !strings.HasPrefix(string(b), "mod get -u ./...\n") {
		t.Errorf("hugo ran %q, %v; want hugo mod get -u ./... first", b, err)
	}
}

// TestHugoDepsUpdatesTheGoogleFont: in a font module, make deps also brings
// the font its definition names to that family's latest on Google Fonts.
func TestHugoDepsUpdatesTheGoogleFont(t *testing.T) {
	hugoOnPath(t)
	googleKnowsNoFont(t)

	dir := hugoDir(t, true)
	write(t, dir, maintain.DefinitionPath, `{"kind": "hugo", "googleFont": "Testa"}`)

	err := HugoDeps(t.Context(), dir, &fakeHugo{installed: "v0.172.0"})
	if want := `no family on Google Fonts is named "Testa"`; err == nil || !strings.Contains(err.Error(), want) {
		t.Errorf("err = %v, want it to say %q", err, want)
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

// TestHugoCommandsRefuseAGoRepository: they would run Hugo on Go code.
func TestHugoCommandsRefuseAGoRepository(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, "go.mod", "module example.com/lib\n\ngo 1.27.0\n")
	write(t, dir, "lib.go", "package lib\n")

	if _, err := HugoTest(t.Context(), dir, &fakeHugo{}); err == nil || !strings.Contains(err.Error(), `"library"`) {
		t.Errorf("hugo test: err = %v, want a refusal naming the kind", err)
	}

	if err := HugoDeps(t.Context(), dir, &fakeHugo{}); err == nil {
		t.Error("hugo deps ran on a Go library")
	}

	if err := HugoFix(t.Context(), dir, &fakeHugo{}); err == nil {
		t.Error("hugo fix ran on a Go library")
	}

	if err := HugoFmt(t.Context(), dir, &fakeHugo{}); err == nil {
		t.Error("hugo fmt ran on a Go library")
	}

	if err := HugoVet(t.Context(), dir, &fakeHugo{}); err == nil {
		t.Error("hugo vet ran on a Go library")
	}

	if err := HugoLint(t.Context(), dir, &fakeHugo{}); err == nil {
		t.Error("hugo lint ran on a Go library")
	}

	if err := HugoGolden(t.Context(), dir, &fakeHugo{}); err == nil {
		t.Error("hugo golden ran on a Go library")
	}
}

// goldenHugoOnPath puts a hugo first on PATH that writes a page holding page
// into the destination it builds to, as the golden build reads it.
func goldenHugoOnPath(t *testing.T, page string) {
	t.Helper()

	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "hugo"), []byte(`#!/bin/sh
while [ $# -gt 0 ]; do
	if [ "$1" = --destination ]; then mkdir -p "$2" && echo '`+page+`' > "$2/index.html"; fi
	shift
done
`), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestHugoGolden: make golden writes what the example site renders as its
// golden output, with the Hugo it pins, installing one where there is none.
func TestHugoGolden(t *testing.T) {
	goldenHugoOnPath(t, "<p>rendered</p>")

	dir := hugoDir(t, true)
	ops := &fakeHugo{}

	if err := HugoGolden(t.Context(), dir, ops); err != nil {
		t.Fatal(err)
	}

	if b, err := os.ReadFile(filepath.Join(dir, "exampleSite", "golden", "index.html")); err != nil || string(b) != "<p>rendered</p>\n" {
		t.Errorf("exampleSite/golden/index.html = %q, %v; want the page the build wrote", b, err)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}
}

// TestHugoGoldenWithoutAnExampleSite: there is nothing to write, which the
// command reports and passes on, as hugo test does.
func TestHugoGoldenWithoutAnExampleSite(t *testing.T) {
	goldenHugoOnPath(t, "<p>rendered</p>")

	ops := &fakeHugo{}
	if err := HugoGolden(t.Context(), hugoDir(t, false), ops); !errors.Is(err, ErrNoExampleSite) {
		t.Errorf("err = %v, want %v", err, ErrNoExampleSite)
	}

	if len(ops.installs) > 0 {
		t.Errorf("installed %v with nothing to build", ops.installs)
	}
}

// TestHugoFix: make fix rewrites what Hugo deprecated through hugorepo, then
// what Dart Sass deprecated with the Sass migrator, installing the tools
// first.
func TestHugoFix(t *testing.T) {
	migrator := migratorOnPath(t)
	dir := hugoDir(t, true)
	write(t, dir, "layouts/partials/x.html", `{{ .Site.LanguageCode }}`)

	if err := os.MkdirAll(filepath.Join(dir, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}

	write(t, dir, "assets/x.scss", "")

	ops := &fakeHugo{}
	if err := HugoFix(t.Context(), dir, ops); err != nil {
		t.Fatal(err)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}

	if b, err := os.ReadFile(migrator); err != nil || string(b) != "division assets/x.scss\nif-function assets/x.scss\n" {
		t.Errorf("sass-migrator ran %q, %v; want both migrations on the stylesheet", b, err)
	}

	if b, err := os.ReadFile(filepath.Join(dir, "layouts/partials/x.html")); err != nil || string(b) != `{{ .Site.Language.Locale }}` {
		t.Errorf("the partial is %q, %v; want it rewritten", b, err)
	}
}

// gotmplfmtOnPath puts a gotmplfmt first on PATH that moves every line of
// the template it reads to the left margin.
func gotmplfmtOnPath(t *testing.T) {
	t.Helper()

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "gotmplfmt"),
		[]byte("#!/bin/sh\nsed 's/^ *//'\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestHugoFmt: make fmt formats the templates through hugorepo with the
// gotmplfmt on PATH, installing the tools first, and fails naming a template
// it leaves as it is because formatting would change what it renders.
func TestHugoFmt(t *testing.T) {
	gotmplfmtOnPath(t)
	dir := hugoDir(t, true)
	write(t, dir, "layouts/partials/x.html", "<p>\n  x\n</p>\n")

	ops := &fakeHugo{}
	if err := HugoFmt(t.Context(), dir, ops); err != nil {
		t.Fatal(err)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}

	if b, err := os.ReadFile(filepath.Join(dir, "layouts/partials/x.html")); err != nil || string(b) != "<p>\nx\n</p>\n" {
		t.Errorf("the partial is %q, %v; want it formatted", b, err)
	}

	write(t, dir, "layouts/robots.txt", "a\n  b\n")

	if err := HugoFmt(t.Context(), dir, ops); err == nil || !strings.Contains(err.Error(), "layouts/robots.txt:2") {
		t.Errorf("err = %v, want one naming layouts/robots.txt:2", err)
	}
}

// mountsOnPath puts a hugo first on PATH that lists the project it is given,
// mounting its layouts, as hugo config mounts does.
func mountsOnPath(t *testing.T) {
	t.Helper()

	bin := t.TempDir()

	if err := os.WriteFile(filepath.Join(bin, "hugo"), []byte(`#!/bin/sh
while [ "$1" != --source ]; do shift; done
echo '{"path":"project","dir":"'"$(pwd -P)/$2"'","mounts":[{"source":"layouts","target":"layouts"}]}'
`), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestHugoVet: make vet vets the templates of the repository and its example
// site through hugorepo, installing the tools first, and fails naming each
// problem's file and line.
func TestHugoVet(t *testing.T) {
	mountsOnPath(t)
	dir := hugoDir(t, true)

	ops := &fakeHugo{}
	if err := HugoVet(t.Context(), dir, ops); err != nil {
		t.Fatal(err)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}

	if err := os.MkdirAll(filepath.Join(dir, "exampleSite/layouts"), 0o755); err != nil {
		t.Fatal(err)
	}

	write(t, dir, "exampleSite/go.mod", "module example.com/module-x/exampleSite\n")
	write(t, dir, "exampleSite/layouts/home.html", "{{ partial \"x.html\" . }}")

	if err := HugoVet(t.Context(), dir, ops); err == nil || !strings.Contains(err.Error(), "exampleSite/layouts/home.html:1:") {
		t.Errorf("err = %v, want one naming exampleSite/layouts/home.html:1", err)
	}
}

// TestHugoLint: make lint lints the templates of the repository and its
// example site through hugorepo, installing the tools first, and fails naming
// each problem's file and line.
func TestHugoLint(t *testing.T) {
	mountsOnPath(t)
	dir := hugoDir(t, true)

	ops := &fakeHugo{}
	if err := HugoLint(t.Context(), dir, ops); err == nil || !strings.Contains(err.Error(), "layouts/partials/x.html:1: partial x has no contract") {
		t.Errorf("err = %v, want one naming layouts/partials/x.html:1", err)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want %v", ops.installs, want)
	}

	write(t, dir, "layouts/partials/x.html", "{{/* x says x. */}}x")

	if err := HugoLint(t.Context(), dir, ops); err != nil {
		t.Fatal(err)
	}

	if err := os.MkdirAll(filepath.Join(dir, "exampleSite/layouts/partials"), 0o755); err != nil {
		t.Fatal(err)
	}

	write(t, dir, "exampleSite/go.mod", "module example.com/module-x/exampleSite\n")
	write(t, dir, "exampleSite/layouts/partials/site.html", "site")

	if err := HugoLint(t.Context(), dir, ops); err == nil || !strings.Contains(err.Error(), "exampleSite/layouts/partials/site.html:1:") {
		t.Errorf("err = %v, want one naming exampleSite/layouts/partials/site.html:1", err)
	}
}

// TestTestBuildsAHugoSite: devtool test in a Hugo repository builds its
// example site, as a maintained run tests one, and records the share of the
// templates it used.
func TestTestBuildsAHugoSite(t *testing.T) {
	log := hugoOnPath(t)
	dir := hugoDir(t, true)
	ops := &fakeHugo{}

	if err := Test(t.Context(), dir, Options{Holder: "T", Tools: ops}, nopEmitter{}); err != nil {
		t.Fatal(err)
	}

	def, found, err := maintain.LoadDefinition(afero.NewBasePathFs(afero.NewOsFs(), dir))
	if err != nil || !found {
		t.Fatalf("no definition: %v", err)
	}

	// The fake reports no template unused.
	if def.Coverage != 100 {
		t.Errorf("recorded %v, want 100", def.Coverage)
	}

	if want := []string{"hugo@latest"}; !slices.Equal(ops.installs, want) {
		t.Errorf("installs = %v, want the Hugo it pins", ops.installs)
	}

	if b, err := os.ReadFile(log); err != nil || strings.Count(string(b), "--source") != 2 {
		t.Errorf("hugo ran %q, %v; want the two builds", b, err)
	}
}

// TestACommitRunBuildsAHugoSite: devtool update --commit tests a Hugo
// repository by building its example site, not with go test, which finds no
// packages in one.
func TestACommitRunBuildsAHugoSite(t *testing.T) {
	log := hugoOnPath(t)
	dir := hugoDir(t, true)

	remote := t.TempDir()
	git(t, remote, "init", "-q", "--bare")
	git(t, dir, "init", "-q")
	git(t, dir, "config", "user.email", "t@example.com")
	git(t, dir, "config", "user.name", "T")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-qm", "first")
	git(t, dir, "remote", "add", "origin", remote)
	git(t, dir, "push", "-q", "-u", "origin", "HEAD")

	opts := Options{Holder: "T", Commit: true, Private: true, Tools: &fakeHugo{}}
	if err := Update(t.Context(), dir, opts, nopEmitter{}); err != nil {
		t.Fatal(err)
	}

	if b, err := os.ReadFile(log); err != nil || !strings.Contains(string(b), "--source") {
		t.Errorf("hugo ran %q, %v; want the example site built", b, err)
	}
}
