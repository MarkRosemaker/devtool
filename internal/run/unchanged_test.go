package run

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
)

// Go code and a Hugo site are each skipped by their own rule: only Go code by Go's version.
func TestWithUnchanged(t *testing.T) {
	repo, dir := newGoRepository(t, map[string]string{"go.mod": vendMod})
	clean := commitClean(t, repo, dir)
	clean.Go = "go1.1"

	if withUnchanged(engine.Spec{}, repo, clean).Unchanged(t.Context()) {
		t.Error("Go code is skipped under another Go")
	}

	own := engine.Spec{Test: func(context.Context) (float64, error) { return 0, nil }}
	if !withUnchanged(own, repo, clean).Unchanged(t.Context()) {
		t.Error("a Hugo site is not skipped under another Go, which does not build it")
	}
}

const (
	pins    = `{"tools":{"golangci-lint":"v2.1.0"}}`
	vendMod = "module example.com/test\n\ngo 1.26\n\nrequire example.com/dep v1.0.0\n"
)

// TestUnchangedSince: what a repository can change since its last clean run
// and still be skipped, and what it cannot.
func TestUnchangedSince(t *testing.T) {
	for _, tc := range []struct {
		name     string
		vendored bool
		change   map[string]string
		remove   []string
		stage    bool
		want     bool
	}{
		{name: "code renamed to documentation", remove: []string{"a.go"}, change: map[string]string{"NOTES.md": "package a\n\nconst A = 1\n"}, stage: true},
		{name: "no longer vendored", vendored: true, remove: []string{"vendor/modules.txt", "vendor/example.com/dep/dep.go"}},
		{name: "another requirement in its place", vendored: true, change: map[string]string{"go.mod": "module example.com/test\n\ngo 1.26\n\nrequire example.com/other v1.0.0\n"}},
		{name: "nothing", want: true},
		{name: "its documentation", change: map[string]string{"README.md": "# new\n", "README/x.md": "x"}, want: true},
		{name: "code", change: map[string]string{"a.go": "package a\n\nconst A = 2\n"}},
		{name: "new code", change: map[string]string{"b.go": "package a\n"}},
		{name: "the linter's configuration", change: map[string]string{".golangci.yaml": "version: 2\n"}},
		{name: "a definition with the same pins", change: map[string]string{"devtool.json": `{"description":"new","tools":{"golangci-lint":"v2.1.0"}}`}, want: true},
		{name: "a pin", change: map[string]string{"devtool.json": `{"tools":{"golangci-lint":"v2.2.0"}}`}},
		{name: "the checksums", change: map[string]string{"go.sum": "x"}, want: true},
		{name: "a version, vendored", vendored: true, change: map[string]string{"go.mod": "module example.com/test\n\ngo 1.26\n\nrequire example.com/dep v1.1.0\n"}, want: true},
		{name: "a version, not vendored", change: map[string]string{"go.mod": "module example.com/test\n\ngo 1.26\n\nrequire example.com/dep v1.1.0\n"}},
		{name: "a new requirement", vendored: true, change: map[string]string{"go.mod": vendMod + "require example.com/other v1.0.0\n"}},
		{name: "the language", vendored: true, change: map[string]string{"go.mod": "module example.com/test\n\ngo 1.26.1\n\nrequire example.com/dep v1.0.0\n"}},
		{name: "a dependency's documents", vendored: true, change: map[string]string{
			"vendor/modules.txt":                     "# example.com/dep v1.1.0\n## explicit; go 1.26\nexample.com/dep\n",
			"vendor/example.com/dep/README.md":       "# dep\n",
			"vendor/example.com/dep/devtool.json":    `{"tools":{"x":"v2"}}`,
			"vendor/example.com/dep/LICENSE":         "MIT\n",
			"vendor/example.com/dep/mk/tools.mk":     "x:\n",
			"vendor/example.com/dep/README/intro.md": "hi\n",
		}, want: true},
		{name: "a dependency's language", vendored: true, change: map[string]string{"vendor/modules.txt": "# example.com/dep v1.1.0\n## explicit; go 1.27\nexample.com/dep\n"}},
		{name: "a dependency's packages", vendored: true, change: map[string]string{"vendor/modules.txt": "# example.com/dep v1.1.0\n## explicit; go 1.26\nexample.com/dep\nexample.com/dep/sub\n"}},
		{name: "a dependency's code", vendored: true, change: map[string]string{"vendor/example.com/dep/dep.go": "package dep\n\nconst D = 2\n"}},
		{name: "a dependency's data", vendored: true, change: map[string]string{"vendor/example.com/dep/data.json": "{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"go.mod": vendMod, "a.go": "package a\n\nconst A = 1\n", "devtool.json": pins}
			if tc.vendored {
				files["vendor/modules.txt"] = "# example.com/dep v1.0.0\n## explicit; go 1.26\nexample.com/dep\n"
				files["vendor/example.com/dep/dep.go"] = "package dep\n\nconst D = 1\n"
			}

			repo, dir := newGoRepository(t, files)
			clean := commitClean(t, repo, dir)

			for path, content := range tc.change {
				writeFile(t, filepath.Join(dir, path), content)
			}

			for _, path := range tc.remove {
				if err := os.Remove(filepath.Join(dir, path)); err != nil {
					t.Fatal(err)
				}
			}

			if tc.stage {
				gitRun(t, dir, "add", "-A")
			}

			if got := unchangedSince(t.Context(), repo, clean); got != tc.want {
				t.Errorf("unchanged = %t, want %t", got, tc.want)
			}
		})
	}
}

// Since a commit nobody recorded, another Go, or a commit git does not have, everything has changed.
func TestUnchangedSinceWhatItCannotTell(t *testing.T) {
	repo, dir := newGoRepository(t, map[string]string{"go.mod": vendMod})
	clean := commitClean(t, repo, dir)

	for name, c := range map[string]config.Clean{
		"no record":      {},
		"another Go":     {Commit: clean.Commit, Go: "go1.1"},
		"unknown commit": {Commit: "0123456789012345678901234567890123456789", Go: clean.Go},
	} {
		if unchangedSince(t.Context(), repo, c) {
			t.Errorf("%s: unchanged", name)
		}
	}

	gitRun(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "--allow-empty", "-m", "later")

	if !unchangedSince(t.Context(), repo, clean) {
		t.Error("an empty commit since is a change")
	}
}

// commitClean commits the repository as it is and records it as left clean there.
func commitClean(t *testing.T, repo *repository, dir string) config.Clean {
	t.Helper()

	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "clean")

	clean, err := cleanState(t.Context(), repo)
	if err != nil {
		t.Fatal(err)
	}

	if clean.Commit != gitRun(t, dir, "rev-parse", "HEAD") || clean.Go == "" {
		t.Fatalf("clean = %+v", clean)
	}

	return clean
}

const (
	genHeader = "// Code generated by openapi-codegen. DO NOT EDIT.\n\n"
	byHand    = "package a\n\nconst A = 1\n"
)

// TestLintUnchangedSince: the linter finds nothing new where only what it reports nothing in has changed.
func TestLintUnchangedSince(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change map[string]string
		remove []string
		want   bool
	}{
		{name: "nothing", want: true},
		{name: "generated code", change: map[string]string{"types.gen.go": genHeader + "package a\n\nconst T = 2\n"}, want: true},
		{name: "new generated code", change: map[string]string{"more.gen.go": genHeader + "package a\n"}, want: true},
		{name: "generated code gone", remove: []string{"types.gen.go"}, want: true},
		{name: "code by hand", change: map[string]string{"a.go": "package a\n\nconst A = 2\n"}},
		{name: "new code by hand", change: map[string]string{"b.go": "package a\n"}},
		{name: "code by hand gone", remove: []string{"a.go"}},
		{name: "generated code taken over by hand", change: map[string]string{"types.gen.go": "package a\n\nconst T = 2\n"}},
		{name: "vendored code", change: map[string]string{"vendor/example.com/dep/dep.go": "package dep\n\nconst D = 2\n"}, want: true},
		{name: "a version", change: map[string]string{"go.mod": "module example.com/test\n\ngo 1.26\n\nrequire example.com/dep v1.1.0\n"}, want: true},
		{name: "the language", change: map[string]string{"go.mod": "module example.com/test\n\ngo 1.26.1\n\nrequire example.com/dep v1.0.0\n"}},
		{name: "the specification", change: map[string]string{"api/openapi.json": "{}"}, want: true},
		{name: "the linter's configuration", change: map[string]string{".golangci.yaml": "version: 2\n"}},
		{name: "a pin", change: map[string]string{"devtool.json": `{"tools":{"golangci-lint":"v2.2.0"}}`}},
		{name: "a definition with the same pins", change: map[string]string{"devtool.json": `{"description":"new","tools":{"golangci-lint":"v2.1.0"}}`}, want: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, dir := newGoRepository(t, map[string]string{
				"go.mod": vendMod, "a.go": byHand, "types.gen.go": genHeader + "package a\n\nconst T = 1\n", "devtool.json": pins,
			})
			clean := commitClean(t, repo, dir)

			for path, content := range tc.change {
				writeFile(t, filepath.Join(dir, path), content)
			}

			for _, path := range tc.remove {
				if err := os.Remove(filepath.Join(dir, path)); err != nil {
					t.Fatal(err)
				}
			}

			if got := lintUnchangedSince(t.Context(), repo, clean); got != tc.want {
				t.Errorf("unchanged for the linter = %t, want %t", got, tc.want)
			}
		})
	}

	repo, dir := newGoRepository(t, map[string]string{"go.mod": vendMod})
	if clean := commitClean(t, repo, dir); lintUnchangedSince(t.Context(), repo, config.Clean{Commit: clean.Commit, Go: "go1.1"}) {
		t.Error("another Go is no change to the linter")
	}
}

// TestHugoUnchangedSince: what a Hugo site can change since its last clean run
// and still be skipped, and what it cannot.
func TestHugoUnchangedSince(t *testing.T) {
	const mod = "module github.com/alice/site\n\ngo 1.26\n\nrequire github.com/alice/theme v1.0.0\n"

	for _, tc := range []struct {
		name   string
		change map[string]string
		remove []string
		want   bool
	}{
		{name: "nothing", want: true},
		{name: "its documentation", change: map[string]string{"README.md": "# new\n", "AGENTS/x.md": "x"}, want: true},
		{name: "the checksums", change: map[string]string{"go.sum": "x"}, want: true},
		{name: "a definition with the same pins", change: map[string]string{"devtool.json": `{"description":"new","tools":{"hugo":"v0.150.0"}}`}, want: true},
		{name: "Hugo's pin", change: map[string]string{"devtool.json": `{"tools":{"hugo":"v0.151.0"}}`}},
		{name: "a module's version", change: map[string]string{"go.mod": "module github.com/alice/site\n\ngo 1.26\n\nrequire github.com/alice/theme v1.1.0\n"}},
		{name: "a template", change: map[string]string{"layouts/partials/x.html": "y"}},
		{name: "a template gone", remove: []string{"layouts/partials/x.html"}},
		{name: "a new stylesheet", change: map[string]string{"assets/main.scss": "a {}\n"}},
		{name: "the configuration", change: map[string]string{"config/_default/module.yaml": "imports: []\n"}},
		{name: "the node packages", change: map[string]string{"package.json": `{"devDependencies":{}}`}},
		{name: "their lock", change: map[string]string{"package-lock.json": "{}"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo, dir := newGoRepository(t, map[string]string{
				"go.mod": mod, "devtool.json": `{"tools":{"hugo":"v0.150.0"}}`,
				"config/_default/module.yaml": "imports:\n", "layouts/partials/x.html": "x",
			})
			clean := commitClean(t, repo, dir)

			for path, content := range tc.change {
				writeFile(t, filepath.Join(dir, path), content)
			}

			for _, path := range tc.remove {
				if err := os.Remove(filepath.Join(dir, path)); err != nil {
					t.Fatal(err)
				}
			}

			if got := hugoUnchangedSince(t.Context(), repo, clean); got != tc.want {
				t.Errorf("unchanged = %t, want %t", got, tc.want)
			}
		})
	}

	repo, dir := newGoRepository(t, map[string]string{"go.mod": mod})
	if clean := commitClean(t, repo, dir); hugoUnchangedSince(t.Context(), repo, config.Clean{Go: clean.Go}) {
		t.Error("a site with no clean run to go by is skipped")
	}
}
