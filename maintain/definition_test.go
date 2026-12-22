package maintain

import (
	"strings"
	"testing"

	"github.com/spf13/afero"
)

// TestLoadDefinitionRefusesTypos: a database type or a tool pin devtool cannot
// use is refused as devtool.json is read, before anything is written, rather
// than part-way through an update.
func TestLoadDefinitionRefusesTypos(t *testing.T) {
	for _, tc := range []struct {
		name, def, want string
	}{
		{
			"a database type", `{"resources": {"databases": [{"name": "user", "type": "postgresql"}]}}`,
			`database "user" has type "postgresql", want sqlite or postgres`,
		},
		{
			"a tool pin", `{"tools": {"golangci-lint": "latest"}}`,
			`tool "golangci-lint" is pinned to "latest", which is no version`,
		},
		{"a review day", `{"reviewed": "2026-12-22T10:00:00Z"}`, `reviewed "2026-12-22T10:00:00Z" is no day`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			writeFile(t, fs, DefinitionPath, tc.def)

			if _, _, err := LoadDefinition(fs); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to say %q", err, tc.want)
			}
		})
	}

	// What is right loads: both types, an untyped database, a Go and an npm pin, and a tool not pinned yet.
	fs := afero.NewMemMapFs()
	writeFile(t, fs, DefinitionPath, `{
		"resources": {"databases": [{"name": "a", "type": "sqlite"}, {"name": "b", "type": "postgres"}, {"name": "c"}]},
		"tools": {"golangci-lint": "v2.16.0", "playwright": "1.49.0", "hugo": ""},
		"reviewed": "2026-12-22"
	}`)

	if _, ok, err := LoadDefinition(fs); err != nil || !ok {
		t.Errorf("a definition with nothing wrong: ok %v, err %v", ok, err)
	}
}
