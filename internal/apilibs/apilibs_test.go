package apilibs

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
)

func TestCandidates(t *testing.T) {
	t.Parallel()

	apis := []freepublicapis.ListedAPI{
		{ID: 1, Title: "Sick", Health: 50, Methods: 1},
		{ID: 2, Title: "Huge", Health: 99, Methods: 40},
		{ID: 3, Title: "No methods", Health: 99},
		{ID: 4, Title: "Started", Health: 99, Methods: 1},
		{ID: 5, Title: "Good", Health: 90, Methods: 2, Popularity: 5},
		{ID: 6, Title: "Best", Health: 95, Methods: 3},
		{ID: 7, Title: "Popular", Health: 90, Methods: 3, Popularity: 9},
		{ID: 8, Title: "Smaller", Health: 90, Methods: 1, Popularity: 5},
	}

	got := Candidates(apis, Filter{MinHealth: 80, MaxMethods: 5, Have: func(id int) bool { return id == 4 }})

	var ids []int
	for _, api := range got {
		ids = append(ids, api.ID)
	}

	if want := []int{6, 7, 8, 5}; !reflect.DeepEqual(ids, want) {
		t.Fatalf("got %v, want %v", ids, want)
	}

	if got := Candidates(apis, Filter{MinHealth: 80, MaxMethods: 5, Limit: 2}); len(got) != 2 {
		t.Fatalf("limited to 2, got %d", len(got))
	}
}

func TestStartedIDs(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "gamerpower", "freepublicapis.json"), `{"id": 182, "title": "GamerPower"}`)
	write(t, filepath.Join(dir, "leetcode", "go.mod"), "module x\n")
	write(t, filepath.Join(dir, "README.md"), "not a repository")

	ids, err := StartedIDs(dir)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(ids, map[int]bool{182: true}) {
		t.Fatalf("got %v", ids)
	}
}

func TestRepoName(t *testing.T) {
	t.Parallel()

	for title, want := range map[string]string{
		"GamerPower":            "gamerpower",
		"Open Library API":      "open-library",
		"API":                   "api",
		"Dólar y Monedas API":   "d-lar-y-monedas",
		"Rick & Morty API (v2)": "rick-morty-api-v2",
	} {
		if got := RepoName(title); got != want {
			t.Errorf("%q: got %q, want %q", title, got, want)
		}
	}
}

func TestPathNames(t *testing.T) {
	t.Parallel()

	spec := `{"components": {
		"schemas": {"ListUserOkItem": {}, "ItemListElementItemItem": {}, "StatStatusPairsItemStat": {}, "ListItem": {},
			"Person": {}, "ItemList": {}, "APIHome": {}},
		"responses": {"ListUserOk": {}, "Profile": {}}
	}}`

	got, err := PathNames([]byte(spec))
	if err != nil {
		t.Fatal(err)
	}

	var names []string
	for _, n := range got {
		names = append(names, n.Kind+" "+n.Name)
	}

	want := []string{
		"schema ItemListElementItemItem", "schema ListUserOkItem", "schema StatStatusPairsItemStat", "response ListUserOk",
	}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("got %v\nwant %v", names, want)
	}

	if _, err := PathNames([]byte("{")); err == nil {
		t.Fatal("broken JSON: expected an error")
	}
}

func TestCamelWords(t *testing.T) {
	t.Parallel()

	if got := camelWords("ListAPIHomeOk2Item"); !reflect.DeepEqual(got, []string{"List", "API", "Home", "Ok", "2", "Item"}) {
		t.Fatalf("got %v", got)
	}
}

func TestParseReplacement(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "go.mod"), "module m\n")

	r, err := ParseReplacement("github.com/x/y=" + dir)
	if err != nil || r.Module != "github.com/x/y" || r.Dir != dir {
		t.Fatalf("got %+v, %v", r, err)
	}

	for _, s := range []string{"github.com/x/y", "=dir", "m=" + t.TempDir()} {
		if _, err := ParseReplacement(s); err == nil {
			t.Errorf("%q: expected an error", s)
		}
	}
}

func TestLibraries(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "a", "devtool.json"), `{"kind": "apilib"}`)
	write(t, filepath.Join(dir, "a", "go.mod"), "require (\n\tgithub.com/x/codegen v1\n)\n")
	write(t, filepath.Join(dir, "b", "devtool.json"), `{"kind": "cli"}`)
	write(t, filepath.Join(dir, "b", "go.mod"), "require github.com/x/codegen v1\n")
	write(t, filepath.Join(dir, "c", "devtool.json"), `{"kind": "apilib"}`)
	write(t, filepath.Join(dir, "c", "go.mod"), "require github.com/x/other v1\n")

	got, err := Libraries(dir, "github.com/x/codegen")
	if err != nil || !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

// TestDownstream works in a worktree, regenerates with the replacement and tests, and removes the worktree, whether
// a step fails or not.
func TestDownstream(t *testing.T) {
	t.Parallel()

	r := Replacement{Module: "github.com/x/codegen", Dir: "/src/codegen"}

	for name, tc := range map[string]struct {
		vendor   bool
		check    Check
		failOn   string
		wantErr  string
		wantRuns []string
	}{
		"passes": {wantRuns: []string{
			"lib: git worktree add --detach TMP/lib HEAD",
			"TMP/lib: go mod edit -replace github.com/x/codegen=/src/codegen",
			"TMP/lib: go mod tidy",
			"TMP/lib: go generate ./...",
			"TMP/lib: go test ./...",
			"lib: git worktree remove --force TMP/lib",
		}},
		"vendored": {vendor: true, wantRuns: []string{
			"lib: git worktree add --detach TMP/lib HEAD",
			"TMP/lib: go mod edit -replace github.com/x/codegen=/src/codegen",
			"TMP/lib: go mod tidy",
			"TMP/lib: go mod vendor",
			"TMP/lib: go generate ./...",
			"TMP/lib: go test ./...",
			"lib: git worktree remove --force TMP/lib",
		}},
		"compile only": {check: Compile, wantRuns: []string{
			"lib: git worktree add --detach TMP/lib HEAD",
			"TMP/lib: go mod edit -replace github.com/x/codegen=/src/codegen",
			"TMP/lib: go mod tidy",
			"TMP/lib: go generate ./...",
			"TMP/lib: go vet ./...",
			"lib: git worktree remove --force TMP/lib",
		}},
		"tests fail": {failOn: "go test ./...", wantErr: "go test ./...: failing", wantRuns: []string{
			"lib: git worktree add --detach TMP/lib HEAD",
			"TMP/lib: go mod edit -replace github.com/x/codegen=/src/codegen",
			"TMP/lib: go mod tidy",
			"TMP/lib: go generate ./...",
			"TMP/lib: go test ./...",
			"lib: git worktree remove --force TMP/lib",
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			dir, tmp := t.TempDir(), t.TempDir()
			if tc.vendor {
				if err := os.MkdirAll(filepath.Join(tmp, "lib", "vendor"), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			var runs []string

			run := func(_ context.Context, d, name string, args ...string) ([]byte, error) {
				d = strings.Replace(strings.Replace(d, tmp, "TMP", 1), filepath.Join(dir, "lib"), "lib", 1)
				line := strings.Join(append([]string{name}, args...), " ")
				runs = append(runs, d+": "+strings.ReplaceAll(line, tmp, "TMP"))

				if tc.failOn != "" && line == tc.failOn {
					return []byte("output"), errors.New("failing")
				}

				return nil, nil
			}

			check := tc.check
			if check == nil {
				check = Test
			}

			res := Downstream(t.Context(), run, dir, "lib", tmp, r, check)

			if !reflect.DeepEqual(runs, tc.wantRuns) {
				t.Fatalf("ran\n%s\nwant\n%s", strings.Join(runs, "\n"), strings.Join(tc.wantRuns, "\n"))
			}

			switch {
			case tc.wantErr == "" && res.Err != nil:
				t.Fatalf("got %v", res.Err)
			case tc.wantErr != "" && (res.Err == nil || res.Err.Error() != tc.wantErr || string(res.Output) != "output"):
				t.Fatalf("got %v, %q, want %q", res.Err, res.Output, tc.wantErr)
			}
		})
	}
}

func write(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestMissing(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	write(t, filepath.Join(dir, "cloned", "go.mod"), "module m\n")
	write(t, filepath.Join(dir, "file"), "")

	got := Missing(dir, []string{"never", "cloned", "file"})
	if !reflect.DeepEqual(got, []string{"never", "file"}) {
		t.Fatalf("got %v", got)
	}
}

func TestClone(t *testing.T) {
	t.Parallel()

	var got string

	run := func(_ context.Context, d, name string, args ...string) ([]byte, error) {
		got = d + ": " + strings.Join(append([]string{name}, args...), " ")
		return []byte("output"), errors.New("refused")
	}

	out, err := Clone(t.Context(), run, "/tmp/clones", "go-api-libs", "lib")
	if want := "/tmp/clones: git clone --quiet --depth 1 https://github.com/go-api-libs/lib.git lib"; got != want {
		t.Errorf("ran %q, want %q", got, want)
	}

	if err == nil || string(out) != "output" {
		t.Errorf("got %q, %v: want what git said and its error", out, err)
	}
}
