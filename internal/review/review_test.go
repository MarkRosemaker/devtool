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
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := maintain.SaveDefinition(fs, maintain.Definition{Kind: maintain.KindLibrary, Reviewed: old}); err != nil {
		t.Fatal(err)
	}

	berlin := time.FixedZone("CET", 3600)
	want := time.Date(2026, 12, 22, 22, 59, 30, 0, time.UTC)

	at, err := Stamp(fs, time.Date(2026, 12, 22, 23, 59, 30, 999, berlin))
	if err != nil || !at.Equal(want) || at.Location() != time.UTC {
		t.Fatalf("Stamp: %v, %v, want %v in UTC to the second", at, err, want)
	}

	b, err := afero.ReadFile(fs, maintain.DefinitionPath)
	if err != nil || !strings.Contains(string(b), `"reviewed": "2026-12-22T22:59:30Z"`) || !strings.Contains(string(b), `"kind": "library"`) {
		t.Fatalf("devtool.json: %s, %v", b, err)
	}
}

func TestStampWithoutDefinition(t *testing.T) {
	if _, err := Stamp(afero.NewMemMapFs(), time.Now()); err == nil || !strings.Contains(err.Error(), "at the root of a repository devtool maintains") {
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
			"old": {"reviewed": "2026-03-01T00:00:00Z"}, "none": {}, "new": {"reviewed": "2026-12-01T00:00:00Z"},
			"unstamped": {"coverage": 90}, "later": {"reviewed": "2026-03-01T09:00:00Z"}
		}},
		"faetools": {"organization": true, "repositories": {"older": {"reviewed": "2026-02-01T00:00:00Z"}}}
	}`))

	day := func(m time.Month, d, h int) time.Time { return time.Date(2026, m, d, h, 0, 0, 0, time.UTC) }

	want := []Entry{
		{"MarkRosemaker/none", time.Time{}},
		{"MarkRosemaker/unstamped", time.Time{}},
		{"faetools/older", day(2, 1, 0)},
		{"MarkRosemaker/old", day(3, 1, 0)},
		{"MarkRosemaker/later", day(3, 1, 9)},
		{"MarkRosemaker/new", day(12, 1, 0)},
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
			repos = append(repos, `"`+name+`": {"reviewed": "2026-06-01T00:00:00Z"}`)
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
