package review

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/config"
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

func TestList(t *testing.T) {
	got := List(load(t, `{
		"MarkRosemaker": {"repositories": {
			"old": {"reviewed": "2026-03-01"}, "none": {}, "new": {"reviewed": "2026-12-01"}, "unstamped": {"coverage": 90}
		}},
		"faetools": {"organization": true, "repositories": {"older": {"reviewed": "2026-02-01"}}}
	}`))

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

// TestListKeepsTheListsOrder: ties stay in the list's order however many there are, as a portfolio of a hundred
// repositories never reviewed has.
func TestListKeepsTheListsOrder(t *testing.T) {
	var repos, want, reviewed []string

	for i := range 40 {
		name := fmt.Sprintf("r%02d", i)
		if i%2 == 0 {
			repos = append(repos, `"`+name+`": {"reviewed": "2026-06-01"}`)
			reviewed = append(reviewed, "MarkRosemaker/"+name)
		} else {
			repos = append(repos, `"`+name+`": {}`)
			want = append(want, "MarkRosemaker/"+name)
		}
	}

	var got []string
	for _, e := range List(load(t, `{"MarkRosemaker": {"repositories": {`+strings.Join(repos, ", ")+`}}}`)) {
		got = append(got, e.Repo)
	}

	if want = append(want, reviewed...); !slices.Equal(got, want) {
		t.Fatalf("got %v\nwant %v", got, want)
	}
}
