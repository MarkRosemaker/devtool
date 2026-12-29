package maintain

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
		{"a review time", `{"reviewed": "2026-12-22"}`, `reviewed`},
		{
			"a Google font on a library", `{"kind": "library", "googleFont": "Arimo"}`,
			`a googleFont on a library, which is no Hugo module`,
		},
		{
			"a Google font on no kind", `{"googleFont": "Arimo"}`,
			`a googleFont on a repository of no kind yet, which is no Hugo module`,
		},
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
		"reviewed": "2026-12-22T10:00:00Z"
	}`)

	if _, ok, err := LoadDefinition(fs); err != nil || !ok {
		t.Errorf("a definition with nothing wrong: ok %v, err %v", ok, err)
	}

	writeFile(t, fs, DefinitionPath, `{"kind": "hugo", "googleFont": "PT Sans"}`)

	if def, _, err := LoadDefinition(fs); err != nil || def.GoogleFont != "PT Sans" {
		t.Errorf("a font module's definition: %+v, err %v", def, err)
	}
}

// TestDefinitionEqualComparesTheGoogleFont: a run that changes only the font
// writes the file.
func TestDefinitionEqualComparesWhereItRuns(t *testing.T) {
	for _, tc := range []struct{ a, b Definition }{
		{Definition{}, Definition{Render: &RenderService{Service: "srv-1"}}},
		{Definition{Render: &RenderService{Service: "srv-1"}}, Definition{Render: &RenderService{Service: "srv-2"}}},
		{Definition{}, Definition{Neon: &NeonProject{Project: "p"}}},
		{Definition{Neon: &NeonProject{Project: "p"}}, Definition{Neon: &NeonProject{Project: "q"}}},
	} {
		if tc.a.equal(tc.b) || tc.b.equal(tc.a) {
			t.Errorf("%+v and %+v are equal", tc.a, tc.b)
		}
	}

	same := Definition{Render: &RenderService{Service: "srv-1"}, Neon: &NeonProject{Project: "p"}}
	if !same.equal(Definition{Render: &RenderService{Service: "srv-1"}, Neon: &NeonProject{Project: "p"}}) {
		t.Error("the same definition is not equal to itself")
	}
}

func TestDefinitionEqualComparesTheGoogleFont(t *testing.T) {
	if (Definition{Kind: KindHugo}).equal(Definition{Kind: KindHugo, GoogleFont: "Arimo"}) {
		t.Error("definitions apart only in their Google font are equal")
	}
}

// TestReviewedMergesWithARun: a review that sets its date merges with a run on main that moved the coverage, the
// version and every pin meanwhile, whatever fields the repository has between them.
func TestReviewedMergesWithARun(t *testing.T) {
	before := Definition{
		Description: "a library", Coverage: 81, DevtoolVersion: "v0.0.0-1", Kind: KindLibrary,
		Tools: map[string]string{"golangci-lint": "v2.16.0", "govulncheck": "v1.11.0"},
	}
	reviewed := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name     string
		private  bool
		reviewed time.Time
	}{
		{"never reviewed", false, time.Time{}},
		{"reviewed before", false, reviewed.AddDate(0, -3, 0)},
		{"private", true, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := before
			base.Private, base.Reviewed = tc.private, tc.reviewed

			review := base
			review.Reviewed = reviewed

			run := base
			run.Coverage, run.DevtoolVersion = 82, "v0.0.0-2"
			run.Tools = map[string]string{"golangci-lint": "v2.17.0", "govulncheck": "v1.12.0"}

			dir := t.TempDir()

			write := func(name string, d Definition) string {
				fs := afero.NewMemMapFs()
				if err := SaveDefinition(fs, d); err != nil {
					t.Fatal(err)
				}

				b, err := afero.ReadFile(fs, DefinitionPath)
				if err != nil {
					t.Fatal(err)
				}

				path := filepath.Join(dir, name)
				if err := os.WriteFile(path, b, 0o644); err != nil {
					t.Fatal(err)
				}

				return path
			}

			out, err := exec.CommandContext(t.Context(), "git", "merge-file", "-p",
				write("review", review), write("base", base), write("run", run)).Output()
			if err != nil {
				t.Fatalf("the review conflicts with the run: %v\n%s", err, out)
			}

			want := run
			want.Reviewed = reviewed

			fs := afero.NewMemMapFs()
			writeFile(t, fs, DefinitionPath, string(out))

			if got, _, err := LoadDefinition(fs); err != nil || !got.equal(want) {
				t.Errorf("merged into %+v, %v, want %+v", got, err, want)
			}
		})
	}
}
