package maintain

import (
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

// TestAHugoRepositoryGetsItsLicenceAndMakefile: the other generators write
// for Go code, so a Hugo repository's update task writes its licence, its
// Makefile and devtool.json, and nothing else.
func TestAHugoRepositoryGetsItsLicenceAndMakefile(t *testing.T) {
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

	if want := []string{licensePath, makefilePath, DefinitionPath, "go.mod", "layouts/partials/x.html"}; !slices.Equal(written, want) {
		t.Errorf("the repository holds %v, want %v", written, want)
	}

	if def, _, err := LoadDefinition(repo.Fs()); err != nil || def.Kind != KindHugo {
		t.Errorf("recorded kind %q, %v; want %q", def.Kind, err, KindHugo)
	}
}

// TestAHugoRepositoryPinsOnlyItsBuild: there is no Go code to lint, scan or
// document, so the Go tools' pins go and Hugo's and Dart Sass's take their
// place.
func TestAHugoRepositoryPinsOnlyItsBuild(t *testing.T) {
	installed := with(with(every(), hugoTool.Name, "v0.172.0"), dartSassTool.Name, "v1.109.0")
	ops := &fakeTools{installed: installed}

	pins, err := pinTools(t.Context(), ops, Definition{Kind: KindHugo, Tools: every()}, false)
	if err != nil {
		t.Fatal(err)
	}

	if want := map[string]string{hugoTool.Name: "v0.172.0", dartSassTool.Name: "v1.109.0"}; !maps.Equal(pins, want) {
		t.Errorf("pins = %v, want %v", pins, want)
	}

	if len(ops.installs) > 0 {
		t.Errorf("installed %v with Hugo and Dart Sass already installed", ops.installs)
	}
}

// TestEnsureHugo: the build that tests a Hugo repository runs before the
// update task pins anything, so it installs the Hugo and the Dart Sass it
// needs itself — and only where the one on PATH is missing or behind the pin.
func TestEnsureHugo(t *testing.T) {
	const sassAtPin = "v1.109.0"

	for _, tc := range []struct {
		name                   string
		hugoPin, hugoInstalled string
		sassPin, sassInstalled string
		wantInstalls           []string
	}{
		{"nothing installed, nothing pinned", "", "", "", "", []string{"hugo@latest", "sass@latest"}},
		{"nothing installed", "v0.172.0", "", sassAtPin, "", []string{"hugo@v0.172.0", "sass@" + sassAtPin}},
		{"Hugo behind the pin", "v0.172.0", "v0.171.0", sassAtPin, sassAtPin, []string{"hugo@v0.172.0"}},
		{"Dart Sass behind the pin", "v0.172.0", "v0.172.0", sassAtPin, "v1.108.0", []string{"sass@" + sassAtPin}},
		{"at the pins", "v0.172.0", "v0.172.0", sassAtPin, sassAtPin, nil},
		{"ahead of the pins", "v0.172.0", "v0.173.0", sassAtPin, "v1.110.0", nil},
		{"installed, nothing pinned", "", "v0.172.0", "", sassAtPin, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			writeFile(t, fs, DefinitionPath, `{"kind": "hugo", "tools": {"hugo": "`+tc.hugoPin+`", "sass": "`+tc.sassPin+`"}}`)

			ops := &fakeTools{
				installed: map[string]string{},
				latest:    map[string]string{"hugo": "v0.180.0", "sass": "v1.120.0"},
			}
			for name, v := range map[string]string{"hugo": tc.hugoInstalled, "sass": tc.sassInstalled} {
				if v != "" {
					ops.installed[name] = v
				}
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
		"\nall: ci\n", "\nci: ready verify\n", "\nready: generate fix test\n", "\nfix:\n\tdevtool hugo fix\n",
		"\ntest:\n\tdevtool hugo test\n", "\ndeps:\n\tdevtool hugo deps\n", "\ngenerate:\n\tdevtool update\n",
		"\nverify: generate\n\tgit diff --exit-code\n",
		"\ntools:\n\tgo install github.com/gohugoio/hugo@latest\n\tgo install " + devtoolModule + "@latest\n",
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
