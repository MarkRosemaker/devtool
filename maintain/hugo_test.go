package maintain

import (
	"bytes"
	"encoding/json/v2"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// hugoModule writes the least a Hugo module is: a go.mod and a partial.
func hugoModule(t *testing.T, fs afero.Fs) {
	t.Helper()

	writeFile(t, fs, "go.mod", "module github.com/faetools/module-x\n\ngo 1.27\n")
	writeFile(t, fs, "layouts/partials/x.html", "x")
}

// TestKindOf: before the update task has written the kind down, a run works
// it out the same way the task will; once written, the record wins.
func TestKindOf(t *testing.T) {
	fs := afero.NewMemMapFs()
	hugoModule(t, fs)

	if got, err := KindOf(fs, "faetools"); err != nil || got != KindHugo {
		t.Errorf("KindOf() = %q, %v; want the inferred %q", got, err, KindHugo)
	}

	writeFile(t, fs, DefinitionPath, `{"kind": "library"}`)

	if got, err := KindOf(fs, "faetools"); err != nil || got != KindLibrary {
		t.Errorf("KindOf() = %q, %v; want the recorded %q", got, err, KindLibrary)
	}

	writeFile(t, fs, DefinitionPath, `{"kind": "jekyll"}`)

	if _, err := KindOf(fs, "faetools"); err == nil {
		t.Error("KindOf() accepted a kind there is no such thing as")
	}
}

// TestAHugoRepositoryGetsItsGenerators: the other generators write for Go
// code, so a Hugo module's update task writes its licence, its Makefile, its
// template reference, a README linking it with a badge for its templates'
// coverage, its pull request workflow, a .gitignore with Hugo's rules, an
// AGENTS.md with rules for its templates, and devtool.json, and nothing
// else.
func TestAHugoRepositoryGetsItsGenerators(t *testing.T) {
	repo := &fakeRepo{output: []byte("2025\n")}
	hugoModule(t, repo.Fs())

	if err := UpdateTask(repo, UpdateOptions{Holder: "H", Version: "v1.0.0"}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	var written []string

	if err := afero.Walk(repo.Fs(), ".", func(path string, info fs.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			written = append(written, path)
		}

		return err
	}); err != nil {
		t.Fatal(err)
	}

	slices.Sort(written)

	if want := []string{
		workflowPath, gitignorePath, agentsPath, licensePath, makefilePath, readmePath, DefinitionPath, referencePath,
		"go.mod", "layouts/partials/x.html",
	}; !slices.Equal(written, want) {
		t.Errorf("the repository holds %v, want %v", written, want)
	}

	// The reference comes first, so that the README links it in the same run.
	if readme, _ := afero.ReadFile(repo.Fs(), readmePath); !bytes.Contains(readme, []byte("(docs/reference.md)")) ||
		!bytes.Contains(readme, []byte("![Template Coverage](https://img.shields.io/badge/template_coverage-")) {
		t.Errorf("README.md does not link the reference or show the templates' coverage:\n%s", readme)
	}

	if ignore, _ := afero.ReadFile(repo.Fs(), gitignorePath); !bytes.Contains(ignore, []byte("\nresources/_gen/\n")) ||
		bytes.Contains(ignore, []byte("\nbin/\n")) {
		t.Errorf(".gitignore holds not Hugo's rules but:\n%s", ignore)
	}

	if agents, _ := afero.ReadFile(repo.Fs(), agentsPath); !bytes.Contains(agents, []byte("\n## Templates\n")) ||
		bytes.Contains(agents, []byte("govulncheck")) {
		t.Errorf("AGENTS.md has not the rules for templates, or has Go's:\n%s", agents)
	}

	if def, _, err := LoadDefinition(repo.Fs()); err != nil || def.Kind != KindHugo {
		t.Errorf("recorded kind %q, %v; want %q", def.Kind, err, KindHugo)
	}
}

// TestAnExampleSiteMinifies: the update task writes the setting, also over one that turns it off.
func TestAnExampleSiteMinifies(t *testing.T) {
	repo := &fakeRepo{output: []byte("2025\n")}
	hugoModule(t, repo.Fs())
	writeFile(t, repo.Fs(), "exampleSite/config/_default/config.yaml", "title: x\n")
	writeFile(t, repo.Fs(), minifyPath, "minifyOutput: false\n")

	if err := UpdateTask(repo, UpdateOptions{Holder: "H", Version: "v1.0.0"}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got, err := afero.ReadFile(repo.Fs(), minifyPath); err != nil || !strings.Contains(string(got), "\nminifyOutput: true\n") {
		t.Errorf("%s = %q, %v; want minifyOutput: true", minifyPath, got, err)
	}
}

// TestAHugoRepositoryPinsOnlyItsBuild: there is no Go code to lint, scan or
// document, so the Go tools' pins go and the Hugo tools' take their place.
func TestAHugoRepositoryPinsOnlyItsBuild(t *testing.T) {
	ops := &fakeTools{installed: with(with(with(with(every(),
		hugoTool.Name, "v0.172.0"), dartSassTool.Name, "v1.109.0"), sassMigratorTool.Name, "v2.7.0"),
		gotmplfmtTool.Name, "v0.5.0")}

	pins, err := pinTools(t.Context(), ops, Definition{Kind: KindHugo, Tools: every()}, false)
	if err != nil {
		t.Fatal(err)
	}

	if want := hugoPins; !maps.Equal(pins, want) {
		t.Errorf("pins = %v, want %v", pins, want)
	}

	if len(ops.installs) > 0 {
		t.Errorf("installed %v with the Hugo tools already installed", ops.installs)
	}
}

// hugoPins pins each of the Hugo tools.
var hugoPins = map[string]string{"hugo": "v0.172.0", "sass": "v1.109.0", "sass-migrator": "v2.7.0", "gotmplfmt": "v0.5.0"}

// TestEnsureHugo: the build that tests a Hugo repository runs before the
// update task pins anything, so it installs the Hugo tools it needs itself —
// and only where the one on PATH is missing or behind the pin.
func TestEnsureHugo(t *testing.T) {
	for _, tc := range []struct {
		name            string
		pins, installed map[string]string
		wantInstalls    []string
	}{
		{"nothing installed, nothing pinned", nil, nil, []string{"hugo@latest", "sass@latest", "sass-migrator@latest", "gotmplfmt@latest"}},
		{"nothing installed", hugoPins, nil, []string{"hugo@v0.172.0", "sass@v1.109.0", "sass-migrator@v2.7.0", "gotmplfmt@v0.5.0"}},
		{"Hugo behind the pin", hugoPins, with(hugoPins, "hugo", "v0.171.0"), []string{"hugo@v0.172.0"}},
		{"Dart Sass behind the pin", hugoPins, with(hugoPins, "sass", "v1.108.0"), []string{"sass@v1.109.0"}},
		{"the migrator behind the pin", hugoPins, with(hugoPins, "sass-migrator", "v2.6.1"), []string{"sass-migrator@v2.7.0"}},
		{"gotmplfmt behind the pin", hugoPins, with(hugoPins, "gotmplfmt", "v0.4.1"), []string{"gotmplfmt@v0.5.0"}},
		{"at the pins", hugoPins, hugoPins, nil},
		{"ahead of the pins", hugoPins, map[string]string{"hugo": "v0.173.0", "sass": "v1.110.0", "sass-migrator": "v2.8.0", "gotmplfmt": "v0.6.0"}, nil},
		{"installed, nothing pinned", nil, hugoPins, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			def, err := json.Marshal(Definition{Kind: KindHugo, Tools: tc.pins})
			if err != nil {
				t.Fatal(err)
			}

			fs := afero.NewMemMapFs()
			writeFile(t, fs, DefinitionPath, string(def))

			ops := &fakeTools{
				installed: maps.Clone(tc.installed),
				latest:    map[string]string{"hugo": "v0.180.0", "sass": "v1.120.0", "sass-migrator": "v2.9.0", "gotmplfmt": "v0.6.0"},
			}
			if ops.installed == nil {
				ops.installed = map[string]string{}
			}

			if err := EnsureHugo(t.Context(), ops, fs); err != nil {
				t.Fatal(err)
			}

			if !slices.Equal(ops.installs, tc.wantInstalls) {
				t.Errorf("installs = %v, want %v", ops.installs, tc.wantInstalls)
			}
		})
	}
}

// TestAHugoMakefile: the bundles keep their names, test and deps run Hugo
// through devtool, and nothing runs a go command, which finds no package in
// a Hugo repository.
func TestAHugoMakefile(t *testing.T) {
	fs := afero.NewMemMapFs()
	hugoModule(t, fs)
	writeFile(t, fs, DefinitionPath, `{"kind": "hugo"}`)

	if err := generateMakefile(fs, "module-x"); err != nil {
		t.Fatal(err)
	}

	got := readFile(t, fs, makefilePath)

	for _, want := range []string{
		"\nall: ci\n", "\nci: ready verify\n", "\nready: generate fix fmt lint vet test\n", "\nfix:\n\tdevtool hugo fix\n", "\nfmt:\n\tdevtool hugo fmt\n", "\nlint:\n\tdevtool hugo lint\n", "\nvet:\n\tdevtool hugo vet\n",
		"\ntest:\n\tdevtool hugo test\n", "\ngolden:\n\tdevtool hugo golden\n", "\ndeps:\n\tdevtool hugo deps\n", "\ngenerate:\n\tdevtool update\n",
		"\nverify: generate\n\tgit diff --exit-code\n",
		"\ntools:\n\tgo install github.com/gohugoio/hugo@latest\n\tgo install github.com/gohugoio/gotmplfmt@latest\n\tgo install " + devtoolModule + "@latest\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}

	for _, unwanted := range []string{"\tgo test", "\tgo vet", "\tgo mod", "golangci-lint", "clean", "CLEAN_FILES"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("has %q, which a Hugo repository has no use for:\n%s", unwanted, got)
		}
	}
}
