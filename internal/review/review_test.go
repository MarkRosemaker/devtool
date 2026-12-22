package review

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/publish"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
)

func TestStamp(t *testing.T) {
	fs := afero.NewMemMapFs()
	if err := maintain.SaveDefinition(fs, maintain.Definition{Kind: maintain.KindLibrary, Reviewed: "2026-01-01"}); err != nil {
		t.Fatal(err)
	}

	day, err := Stamp(fs, time.Date(2026, 12, 22, 23, 59, 0, 0, time.UTC))
	if err != nil || day != "2026-12-22" {
		t.Fatalf("Stamp: %q, %v", day, err)
	}

	def, _, err := maintain.LoadDefinition(fs)
	if err != nil || !reflect.DeepEqual(def, maintain.Definition{Kind: maintain.KindLibrary, Reviewed: "2026-12-22"}) {
		t.Fatalf("devtool.json: %+v, %v", def, err)
	}
}

func TestStampWithoutDefinition(t *testing.T) {
	if _, err := Stamp(afero.NewMemMapFs(), time.Now()); err == nil || !strings.Contains(err.Error(), "devtool update first") {
		t.Fatalf("got %v", err)
	}
}

// files serves each repository's devtool.json from a map, a missing key being a repository without one.
type files map[string]string

func (f files) File(_ context.Context, owner, name, path string) ([]byte, error) {
	if path != maintain.DefinitionPath {
		return nil, errors.New("asked for " + path)
	}

	b, ok := f[owner+"/"+name]
	if !ok {
		return nil, publish.ErrNotFound
	}

	return []byte(b), nil
}

func load(t *testing.T, cfg string) config.Config {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}

	c, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}

	return c
}

const portfolio = `{
	"MarkRosemaker": {"repositories": {"old": {}, "none": {}, "new": {}, "unstamped": {}}},
	"faetools": {"organization": true, "repositories": {"older": {}}}
}`

func TestList(t *testing.T) {
	got, err := List(t.Context(), files{
		"MarkRosemaker/old":       `{"reviewed": "2026-03-01"}`,
		"MarkRosemaker/new":       `{"reviewed": "2026-12-01"}`,
		"MarkRosemaker/unstamped": `{"kind": "library"}`,
		"faetools/older":          `{"reviewed": "2026-02-01"}`,
	}, load(t, portfolio))
	if err != nil {
		t.Fatal(err)
	}

	want := []Entry{
		{"MarkRosemaker/none", ""},
		{"MarkRosemaker/unstamped", ""},
		{"faetools/older", "2026-02-01"},
		{"MarkRosemaker/old", "2026-03-01"},
		{"MarkRosemaker/new", "2026-12-01"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}

func TestListFails(t *testing.T) {
	for name, tc := range map[string]struct {
		def, want string
	}{
		"no day":  {`{"reviewed": "today"}`, `MarkRosemaker/old: devtool.json: reviewed "today" is no day`},
		"no JSON": {`{`, "MarkRosemaker/old: devtool.json"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := List(t.Context(), files{"MarkRosemaker/old": tc.def}, load(t, portfolio))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

// failing fails every read, as GitHub does without access.
type failing struct{}

func (failing) File(context.Context, string, string, string) ([]byte, error) {
	return nil, errors.New("403")
}

func TestListNamesEachFailure(t *testing.T) {
	_, err := List(t.Context(), failing{}, load(t, portfolio))
	if err == nil || !strings.Contains(err.Error(), "MarkRosemaker/new: 403") || !strings.Contains(err.Error(), "faetools/older: 403") {
		t.Fatalf("got %v", err)
	}
}

// TestListKeepsTheListsOrder: ties stay in the list's order however many there are, as a portfolio of a hundred
// repositories never reviewed has.
func TestListKeepsTheListsOrder(t *testing.T) {
	var names, want []string

	f := files{}

	for i := range 40 {
		name := fmt.Sprintf("r%02d", i)
		names = append(names, `"`+name+`": {}`)

		if i%2 == 0 {
			f["MarkRosemaker/"+name] = `{"reviewed": "2026-06-01"}`
		} else {
			want = append(want, "MarkRosemaker/"+name)
		}
	}

	for i := 0; i < 40; i += 2 {
		want = append(want, fmt.Sprintf("MarkRosemaker/r%02d", i))
	}

	entries, err := List(t.Context(), f, load(t, `{"MarkRosemaker": {"repositories": {`+strings.Join(names, ", ")+`}}}`))
	if err != nil {
		t.Fatal(err)
	}

	got := make([]string, len(entries))
	for i, e := range entries {
		got[i] = e.Repo
	}

	if !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
