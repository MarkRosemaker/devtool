package maintain

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

func TestGoFloor(t *testing.T) {
	floor := GoFloor()
	if floor == "" {
		t.Skip("built with a development toolchain, which gives no floor")
	}

	if strings.Count(floor, ".") != 1 || strings.HasPrefix(floor, "go") {
		t.Errorf("GoFloor() = %q, want a language version such as 1.27", floor)
	}
}

func TestPreviousGo(t *testing.T) {
	for floor, want := range map[string]string{"1.27": "1.26", "1.10": "1.9", "1.0": "1.0", "2": "2"} {
		if got := previousGo(floor); got != want {
			t.Errorf("previousGo(%q) = %q, want %q", floor, got, want)
		}
	}
}

// TestGoDirectiveTask: a go line below the floor is raised to it, a public
// library's only to the release before, since what it requires every module
// that imports it requires too; one at or above is left alone.
func TestGoDirectiveTask(t *testing.T) {
	for _, tc := range []struct {
		name, kind, goLine string
		private            bool
		want               string // the -go= edit, "" for none
	}{
		{"a CLI below", "cli", "1.21", false, "1.27"},
		{"a web app below", "webapp", "1.24.0", true, "1.27"},
		{"a private library below", "library", "1.21", true, "1.27"},
		{"a public library below", "library", "1.21", false, "1.26"},
		{"a public API library below", "apilib", "1.25", false, "1.26"},
		{"a public library at the release before", "library", "1.26", false, ""},
		{"at the floor", "cli", "1.27", false, ""},
		{"above the floor", "cli", "1.28", false, ""},
		{"a patch release of the floor", "cli", "1.27.3", false, ""},
		{"no go line", "cli", "", false, "1.27"},
		{"a public Hugo module below", "hugo", "1.20", false, "1.27"},
		{"a Fae Site below", "faesite", "1.19", true, "1.27"},
		{"a Hugo module at the floor", "hugo", "1.27", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{private: tc.private}

			gomod := "module example.com/m\n"
			if tc.goLine != "" {
				gomod += "\ngo " + tc.goLine + "\n"
			}

			writeFile(t, repo.Fs(), "go.mod", gomod)
			writeFile(t, repo.Fs(), DefinitionPath, `{"kind": "`+tc.kind+`"}`)

			if err := GoDirectiveTask(repo, "1.27").Run(t.Context()); err != nil {
				t.Fatal(err)
			}

			// A Hugo repository's requires are Hugo modules, which tidying
			// would drop.
			var want []string
			if tc.want != "" {
				want = []string{"go mod edit -go=" + tc.want}
				if tc.kind != "hugo" && tc.kind != "faesite" {
					want = append(want, "go mod tidy")
				}
			}

			if strings.Join(repo.commands, "; ") != strings.Join(want, "; ") {
				t.Errorf("ran %q, want %q", repo.commands, want)
			}
		})
	}
}

// TestGoDirectiveTaskVendors: a module that vendors its dependencies vendors
// them again, as the go line is part of what vendor/modules.txt is checked
// against.
func TestGoDirectiveTaskVendors(t *testing.T) {
	repo := &fakeRepo{}
	writeFile(t, repo.Fs(), "go.mod", "module example.com/m\n\ngo 1.21\n")
	writeFile(t, repo.Fs(), "vendor/modules.txt", "")

	if err := GoDirectiveTask(repo, "1.27").Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := strings.Join(repo.commands, "; "); !strings.HasSuffix(got, "go mod vendor") {
		t.Errorf("ran %q, want go mod vendor last", got)
	}
}

// TestGoDirectiveTaskLeavesWhatItCannot: no floor, from a development
// toolchain, and no go.mod change nothing.
func TestGoDirectiveTaskLeavesWhatItCannot(t *testing.T) {
	repo := &fakeRepo{}
	writeFile(t, repo.Fs(), "go.mod", "module example.com/m\n\ngo 1.21\n")

	if err := GoDirectiveTask(repo, "").Run(t.Context()); err != nil || len(repo.commands) != 0 {
		t.Errorf("with no floor: ran %q, err %v", repo.commands, err)
	}

	empty := &fakeRepo{}
	if err := GoDirectiveTask(empty, "1.27").Run(t.Context()); err != nil || len(empty.commands) != 0 {
		t.Errorf("with no go.mod: ran %q, err %v", empty.commands, err)
	}
}

// onDisk is a repository whose commands really run, in dir.
type onDisk struct {
	*fakeRepo
	dir string
}

func (r onDisk) ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = r.dir

	return cmd.CombinedOutput()
}

// TestGoDirectiveTaskOnAModule: the go command's own edit raises the line.
func TestGoDirectiveTaskOnAModule(t *testing.T) {
	floor := GoFloor()
	if floor == "" {
		t.Skip("built with a development toolchain, which gives no floor")
	}

	dir := t.TempDir()
	repo := onDisk{fakeRepo: &fakeRepo{fs: afero.NewBasePathFs(afero.NewOsFs(), dir), private: true}, dir: dir}
	writeFile(t, repo.Fs(), "go.mod", "module example.com/m\n\ngo 1.21\n")
	writeFile(t, repo.Fs(), "main.go", "package main\n\nfunc main() {}\n")

	if err := GoDirectiveTask(repo, floor).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	got, err := afero.ReadFile(repo.Fs(), "go.mod")
	if err != nil {
		t.Fatal(err)
	}

	mod, err := modfile.ParseLax("go.mod", got, nil)
	if err != nil {
		t.Fatal(err)
	}

	if mod.Go == nil || !strings.HasPrefix(mod.Go.Version, floor) {
		t.Errorf("go.mod:\n%s\nwant go %s", got, floor)
	}
}
