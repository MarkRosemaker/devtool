package maintain

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
)

// TestWorkflowGolden renders the workflow against a golden file, so a change to
// it is a reviewable diff. Run "go test ./maintain -update" to rewrite it.
func TestWorkflowGolden(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeFile(t, fs, "vendor/modules.txt", "")
	writeFile(t, fs, DefinitionPath, `{"tools": {"golangci-lint": "v2.15.0"}}`)

	if err := generateWorkflow(fs, false); err != nil {
		t.Fatal(err)
	}

	got := readFile(t, fs, workflowPath)
	golden := filepath.Join("testdata", "test.yml.golden")

	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run: go test ./maintain -update)", err)
	}

	if got != string(want) {
		t.Errorf("%s does not match:\n--- got ---\n%s\n--- want ---\n%s", golden, got, want)
	}
}

// A runner reads no private module, so a repository that does not vendor gets
// no workflow, and loses the one it had once it stops.
func TestWorkflowNeedsVendoring(t *testing.T) {
	fs := afero.NewMemMapFs()

	if err := generateWorkflow(fs, false); err != nil {
		t.Fatal(err)
	}

	if ok, _ := afero.Exists(fs, workflowPath); ok {
		t.Fatal("a workflow was written without vendor/")
	}

	writeFile(t, fs, workflowPath, "# "+generatedBy+" — add a workflow of your own beside it instead.\n")

	if err := generateWorkflow(fs, false); err != nil {
		t.Fatal(err)
	}

	if ok, _ := afero.Exists(fs, workflowPath); ok {
		t.Error("the generated workflow stayed after vendor/ went")
	}
}

func TestWorkflowLeavesAHandWrittenOneAlone(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeFile(t, fs, "vendor/modules.txt", "")
	writeFile(t, fs, workflowPath, "name: Test\n")

	if err := generateWorkflow(fs, false); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, fs, workflowPath); got != "name: Test\n" {
		t.Errorf("a hand-written workflow was rewritten:\n%s", got)
	}
}

// devtool records its own version after writing the workflow, and only where
// it changed something, so a workflow naming the version would name the one
// before it: the verify job reads the pin as it runs instead, and the
// workflow is the same whichever version devtool.json records.
func TestWorkflowReadsTheDevtoolPinAsItRuns(t *testing.T) {
	render := func(version string) string {
		t.Helper()

		fs := afero.NewMemMapFs()
		writeFile(t, fs, "vendor/modules.txt", "")
		writeFile(t, fs, DefinitionPath,
			`{"devtoolVersion": "`+version+`", "tools": {"golangci-lint": "v2.15.0"}}`)

		if err := generateWorkflow(fs, false); err != nil {
			t.Fatal(err)
		}

		return readFile(t, fs, workflowPath)
	}

	older := render("v0.0.0-20261201000000-aaaaaaaaaaaa")
	if newer := render("v0.0.0-20261208000000-bbbbbbbbbbbb"); newer != older {
		t.Errorf("the workflow changed with the recorded devtool version:\n%s", newer)
	}

	for _, want := range []string{
		"version=$(jq -r '.devtoolVersion // empty' devtool.json)",
		"go install " + devtoolModule + `@"$version"`,
		"run: make verify",
	} {
		if !strings.Contains(older, want) {
			t.Errorf("the workflow lacks %q:\n%s", want, older)
		}
	}
}

// devtool's own pull requests change the templates its own files are written
// from, and make ready there runs a devtool built from the checkout: the pin
// would write them with the templates before the change. So devtool's verify
// job builds from the checkout, and every other repository's installs the
// pin. A repository that records no pin fails, rather than verifying against
// a devtool nothing says wrote its files.
func TestWorkflowBuildsDevtoolFromItsOwnCheckoutOnly(t *testing.T) {
	render := func(module string) string {
		t.Helper()

		fs := afero.NewMemMapFs()
		writeFile(t, fs, "vendor/modules.txt", "")
		writeFile(t, fs, "go.mod", "module "+module+"\n\ngo 1.27\n")
		writeFile(t, fs, DefinitionPath,
			`{"devtoolVersion": "v0.0.0-20261201000000-aaaaaaaaaaaa", "tools": {"golangci-lint": "v2.15.0"}}`)

		if err := generateWorkflow(fs, false); err != nil {
			t.Fatal(err)
		}

		return readFile(t, fs, workflowPath)
	}

	const fromCheckout, fromPin = "      - run: go install .\n", "go install " + devtoolModule + "@"

	own := render(devtoolModule)
	if !strings.Contains(own, fromCheckout) || strings.Contains(own, fromPin) {
		t.Errorf("devtool's own workflow does not build devtool from the checkout:\n%s", own)
	}

	other := render("github.com/MarkRosemaker/atelier")
	if strings.Contains(other, fromCheckout) || !strings.Contains(other, fromPin) {
		t.Errorf("another repository's workflow does not install the pin:\n%s", other)
	}

	if !strings.Contains(other, "records no devtoolVersion") || !strings.Contains(other, "exit 1") {
		t.Errorf("a repository without a pin is not refused:\n%s", other)
	}

	for _, wf := range []string{own, other} {
		if !strings.Contains(wf, "key: tools-${{ runner.os }}-${{ steps.pins.outputs.key }}") {
			t.Errorf("the pinned tools are not kept between runs:\n%s", wf)
		}
	}
}

// TestHugoWorkflowGolden renders a Hugo repository's workflow against a golden
// file. Run "go test ./maintain -update" to rewrite it.
func TestHugoWorkflowGolden(t *testing.T) {
	fs := afero.NewMemMapFs()
	writeFile(t, fs, "go.mod", "module github.com/faetools/module-x\n\ngo 1.26\n")

	if err := generateWorkflow(fs, true); err != nil {
		t.Fatal(err)
	}

	got := readFile(t, fs, workflowPath)
	golden := filepath.Join("testdata", "test-hugo.yml.golden")

	if *update {
		if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run: go test ./maintain -update)", err)
	}

	if got != string(want) {
		t.Errorf("%s does not match:\n--- got ---\n%s\n--- want ---\n%s", golden, got, want)
	}
}

// A Hugo repository gets a workflow only where a runner, which reads no
// private module, can build it: each module its projects require that may be
// private is replaced with a folder of it or vendored, and loses the one it
// had once that stops holding. faetools' modules are public.
func TestHugoWorkflowNeedsNoPrivateModule(t *testing.T) {
	const site = "module github.com/faetools/module-x/exampleSite\n\ngo 1.26\n\n" +
		"require github.com/faetools/module-x v0.0.0\n\nreplace github.com/faetools/module-x => ../\n"

	for _, tc := range []struct {
		name  string
		files map[string]string
		want  bool
	}{
		{name: "nothing required", want: true},
		{name: "itself, from its folder", files: map[string]string{"exampleSite/go.mod": site}, want: true},
		{name: "a public module", files: map[string]string{"exampleSite/go.mod": site + "require github.com/gohugoio/hugo-mod-jslibs-dist/popperjs/v2 v2.21100.20000\n"}, want: true},
		{name: "a faetools module", files: map[string]string{"exampleSite/go.mod": site + "require github.com/faetools/module-social v1.0.0\n"}, want: true},
		{name: "a module that may be private", files: map[string]string{"exampleSite/go.mod": site + "require github.com/MarkRosemaker/hugo-x v1.0.0\n"}},
		{name: "an API library", files: map[string]string{"exampleSite/go.mod": site + "require github.com/go-api-libs/hugo-x v1.0.0\n"}},
		{name: "one the theme requires", files: map[string]string{"exampleSite/go.mod": site, "go.mod": mod + "require github.com/MarkRosemaker/hugo-icons v1.0.0\n"}},
		{
			name: "a module that may be private, vendored",
			files: map[string]string{
				"exampleSite/go.mod":              site + "require github.com/MarkRosemaker/hugo-x v1.0.0\n",
				"exampleSite/_vendor/modules.txt": "# github.com/MarkRosemaker/hugo-x v1.0.0\n",
			},
			want: true,
		},
		{
			name: "what the theme requires, vendored by the example site",
			files: map[string]string{
				"exampleSite/go.mod":              site,
				"go.mod":                          mod + "require github.com/go-api-libs/hugo-x v1.0.0\n",
				"exampleSite/_vendor/modules.txt": "# github.com/go-api-libs/hugo-x v1.0.0\n",
			},
			want: true,
		},
		{name: "an npm package's go.mod", files: map[string]string{"node_modules/x/go.mod": "module x\n\nrequire github.com/MarkRosemaker/private v1.0.0\n"}, want: true},
		{
			name: "a vendored module's own go.mod",
			files: map[string]string{
				"exampleSite/_vendor/modules.txt":                              "# github.com/faetools/module-social v1.0.0\n",
				"exampleSite/_vendor/github.com/faetools/module-social/go.mod": "module github.com/faetools/module-social\n\nrequire github.com/MarkRosemaker/private v1.0.0\n",
			},
			want: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			writeFile(t, fs, "go.mod", mod)

			for name, content := range tc.files {
				writeFile(t, fs, name, content)
			}

			if err := generateWorkflow(fs, true); err != nil {
				t.Fatal(err)
			}

			if got, _ := afero.Exists(fs, workflowPath); got != tc.want {
				t.Errorf("workflow written = %t, want %t", got, tc.want)
			}

			// One that no longer holds loses the workflow it had.
			if tc.want {
				writeFile(t, fs, "exampleSite/go.mod", site+"require github.com/MarkRosemaker/late v1.0.0\n")

				if err := generateWorkflow(fs, true); err != nil {
					t.Fatal(err)
				}

				if got, _ := afero.Exists(fs, workflowPath); got {
					t.Error("the workflow stayed once a private module was required")
				}
			}
		})
	}
}

// mod is a Hugo module's go.mod, requiring nothing.
const mod = "module github.com/faetools/module-x\n\ngo 1.26\n"

// A Fae Site is guarded as a Hugo module or theme is.
func TestEveryHugoKindGetsTheWorkflow(t *testing.T) {
	for _, kind := range []Kind{KindHugo, KindFaesite} {
		if !slices.ContainsFunc(generators(&fakeRepo{}, UpdateOptions{}, kind), func(task engine.Task) bool {
			return task.Short == "workflow"
		}) {
			t.Errorf("a %s repository gets no workflow", kind)
		}
	}
}
