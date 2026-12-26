package config_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"reflect"
	"testing"

	"github.com/MarkRosemaker/devtool/internal/config"
)

func parse(t *testing.T, s string) config.Config {
	t.Helper()

	var cfg config.Config
	if err := json.Unmarshal([]byte(s), &cfg); err != nil {
		t.Fatal(err)
	}

	return cfg
}

func show(t *testing.T, cfg config.Config) string {
	t.Helper()

	b, err := json.Marshal(cfg, jsontext.Multiline(false))
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

// TestMerge: what a run changed goes into the list as pushed meanwhile, and
// everything changed meanwhile stays.
func TestMerge(t *testing.T) {
	const base = `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}}}}`

	for _, tc := range []struct {
		name, ours, theirs, want string
	}{
		{
			name:   "a repository added meanwhile, and the coverage measured",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 88}, "old": {}}}}`,
			theirs: `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}, "new": {}}}}`,
			want:   `{"alice":{"repositories":{"app":{"coverage":88},"old":{},"new":{}}}}`,
		},
		{
			name:   "a repository removed meanwhile",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 88}, "old": {"coverage": 70}}}}`,
			theirs: `{"alice": {"repositories": {"app": {"coverage": 50}}}}`,
			want:   `{"alice":{"repositories":{"app":{"coverage":88}}}}`,
		},
		{
			name:   "a value changed meanwhile that the run left alone",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}}}}`,
			theirs: `{"alice": {"repositories": {"app": {"coverage": 50, "description": "An app."}, "old": {}}}}`,
			want:   `{"alice":{"repositories":{"app":{"description":"An app.","coverage":50},"old":{}}}}`,
		},
		{
			name:   "a value changed on both sides",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 88}, "old": {}}}}`,
			theirs: `{"alice": {"repositories": {"app": {"coverage": 12}, "old": {}}}}`,
			want:   `{"alice":{"repositories":{"app":{"coverage":88},"old":{}}}}`,
		},
		{
			name:   "a repository and an owner the run added",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}, "cli": {"coverage": 90}}}, "acme": {"organization": true, "repositories": {"tool": {}}}}`,
			theirs: `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}}}}`,
			want:   `{"alice":{"repositories":{"app":{"coverage":50},"old":{},"cli":{"coverage":90}}},"acme":{"organization":true,"repositories":{"tool":{}}}}`,
		},
		{
			name:   "a repository added on both sides",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}, "cli": {"coverage": 90}}}}`,
			theirs: `{"alice": {"repositories": {"app": {"coverage": 50}, "old": {}, "cli": {"description": "A command."}}}}`,
			want:   `{"alice":{"repositories":{"app":{"coverage":50},"old":{},"cli":{"description":"A command.","coverage":90}}}}`,
		},
		{
			name:   "an owner removed meanwhile",
			ours:   `{"alice": {"repositories": {"app": {"coverage": 88}, "old": {}}}}`,
			theirs: `{"bob": {"repositories": {"x": {}}}}`,
			want:   `{"bob":{"repositories":{"x":{}}}}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := config.Merge(parse(t, base), parse(t, tc.ours), parse(t, tc.theirs))
			if s := show(t, got); s != tc.want {
				t.Errorf("merged =\n%s\nwant\n%s", s, tc.want)
			}
		})
	}
}

// TestMergeEveryValue: each value a repository has is carried over where the
// run changed it. A field added to Repository has to be added to the merge
// too, and this test to it.
func TestMergeEveryValue(t *testing.T) {
	if n := reflect.TypeFor[config.Repository]().NumField(); n != 5 {
		t.Fatalf("Repository has %d fields; merge each new one in mergeRepository and here", n)
	}

	base := parse(t, `{"alice": {"repositories": {"app": {}}}}`)
	ours := parse(t, `{"alice": {"repositories": {"app": {"description": "d", "topics": ["go"], "coverage": 90, "reviewed": "2026-12-01T00:00:00Z", "lintInTests": true}}}}`)
	theirs := parse(t, `{"alice": {"repositories": {"app": {}}}}`)

	if got, want := show(t, config.Merge(base, ours, theirs)), show(t, ours); got != want {
		t.Errorf("merged =\n%s\nwant\n%s", got, want)
	}
}
