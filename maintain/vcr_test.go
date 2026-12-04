package maintain

import (
	"errors"
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// cassette is how go-api-libs/freepublicapis's pkg/freepublicapis/vcr/2024-11-30.yaml starts.
const cassette = "---\nversion: 2\ninteractions:\n    - id: 0\n      request:\n        url: https://www.freepublicapis.com/api/random\n"

func TestUpdateRefusesOldRecordings(t *testing.T) {
	repo := &fakeRepo{}
	write(t, repo.Fs(), "pkg/freepublicapis/vcr/2024-11-30.yaml", cassette)

	err := UpdateTask(repo, UpdateOptions{}).Run(t.Context())
	if !errors.Is(err, ErrOldRecordings) || !strings.Contains(err.Error(), "pkg/freepublicapis/vcr/2024-11-30.yaml") {
		t.Fatalf("got %v, want the cassette refused", err)
	}

	if ok, _ := afero.Exists(repo.Fs(), DefinitionPath); ok {
		t.Fatal("wrote devtool.json before refusing")
	}
}

func TestOldRecordings(t *testing.T) {
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
	}{
		"none":            {map[string]string{"api/interactions.json": "[]", ".golangci.yaml": "version: \"2\"\n"}, ""},
		"cassette":        {map[string]string{"vcr/a.yaml": cassette}, "vcr/a.yaml"},
		"without ---":     {map[string]string{"x/b.yml": "version: 1\ninteractions:\n"}, "x/b.yml"},
		"windows endings": {map[string]string{"c.yaml": "---\r\nversion: 2\r\ninteractions: []\r\n"}, "c.yaml"},
		"both named":      {map[string]string{"a/1.yaml": cassette, "b/2.yaml": cassette}, "a/1.yaml, b/2.yaml"},
		"vendored":        {map[string]string{"vendor/x/vcr/a.yaml": cassette, "node_modules/y/a.yaml": cassette}, ""},
		"other yaml":      {map[string]string{"config.yaml": "interactions:\nversion: 2\n", "empty.yaml": ""}, ""},
		"not yaml":        {map[string]string{"notes.txt": cassette}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			fsys := afero.NewMemMapFs()
			for p, s := range tc.files {
				write(t, fsys, p, s)
			}

			err := checkOldRecordings(fsys)

			switch {
			case tc.want == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case tc.want != "" && (!errors.Is(err, ErrOldRecordings) || !strings.Contains(err.Error(), " in "+tc.want+":")):
				t.Fatalf("got %v, want %s refused", err, tc.want)
			}
		})
	}
}

func write(t *testing.T, fsys afero.Fs, p, s string) {
	t.Helper()

	if err := afero.WriteFile(fsys, p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}
