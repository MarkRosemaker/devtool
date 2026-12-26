package maintain

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"text/template"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

const workflowPath = ".github/workflows/test.yml"

var (
	//go:embed test.yml.tmpl
	workflowText string
	//go:embed test-hugo.yml.tmpl
	hugoWorkflowText string

	workflowTmpl     = template.Must(template.New(workflowPath).Parse(workflowText))
	hugoWorkflowTmpl = template.Must(template.New(workflowPath).Parse(hugoWorkflowText))
)

// WorkflowTask returns a task that writes the GitHub Actions workflow which
// guards every pull request. For Go code, it lints and tests with
// golangci-lint at the version devtool.json pins, and beside that runs make
// verify with the devtool it pins, or in devtool's own repository with
// devtool built from the checkout. For a Hugo repository, it runs make ci
// with the devtool it pins, which installs Hugo and the rest at their pins.
//
// Only where a runner can build it: a runner reads no private module, so Go
// code has to vendor its dependencies, and a Hugo repository has to vendor
// any module that may be private or need none (see [runnerBuildsSite]). A workflow
// somebody wrote is left alone.
func WorkflowTask(repo engine.Repo, kind Kind) engine.Task {
	return engine.Task{
		Name:  "generate test workflow",
		Short: "workflow",
		Run: func(context.Context) error {
			return generateWorkflow(repo.Fs(), kind.Hugo())
		},
	}
}

// generateWorkflow is [WorkflowTask]'s work, factored out so it can run
// against an in-memory filesystem in tests without a real repository.
func generateWorkflow(fs afero.Fs, hugo bool) error {
	existing, err := afero.ReadFile(fs, workflowPath)

	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return fmt.Errorf("reading %s: %w", workflowPath, err)
	case !generatedMarker.Match(firstLine(existing)):
		return nil
	}

	runnable, err := afero.Exists(fs, "vendor/modules.txt")
	if hugo {
		runnable, err = runnerBuildsSite(fs)
	}

	if err != nil {
		return err
	}

	if !runnable {
		if existing != nil {
			return fs.Remove(workflowPath)
		}

		return nil
	}

	def, _, err := LoadDefinition(fs)
	if err != nil {
		return err
	}

	// devtool's own files come from the devtool being changed, not the pin.
	module, err := modulePath(fs)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}

	b, err := renderWorkflow(def, module == devtoolModule)
	if hugo {
		b, err = renderHugoWorkflow()
	}

	if err != nil {
		return err
	}

	if err := fs.MkdirAll(path.Dir(workflowPath), 0o755); err != nil {
		return fmt.Errorf("creating %s: %w", path.Dir(workflowPath), err)
	}

	return afero.WriteFile(fs, workflowPath, b, 0o644)
}

// renderWorkflow is the workflow for a repository with this definition;
// self is devtool's own, whose verify job builds devtool from the checkout.
func renderWorkflow(def Definition, self bool) ([]byte, error) {
	i := slices.IndexFunc(houseTools, func(t Tool) bool { return t.Name == "golangci-lint" })
	lint := houseTools[i]

	version := def.Tools[lint.Name]
	if version == "" {
		version = "latest"
	}

	buf := &bytes.Buffer{}
	if err := workflowTmpl.Execute(buf, struct {
		Stamp, Lint, Devtool string
		Self                 bool
	}{
		Stamp: generatedBy,
		Lint:  lint.Package + "@" + version,
		// Without its version, which the job reads from devtool.json: this
		// file is written before devtool records itself there.
		Devtool: devtoolModule,
		Self:    self,
	}); err != nil {
		return nil, fmt.Errorf("rendering %s: %w", workflowPath, err)
	}

	return buf.Bytes(), nil
}

// renderHugoWorkflow is the workflow for a Hugo repository.
func renderHugoWorkflow() ([]byte, error) {
	buf := &bytes.Buffer{}
	if err := hugoWorkflowTmpl.Execute(buf, struct{ Stamp, Devtool string }{
		Stamp: generatedBy, Devtool: devtoolModule,
	}); err != nil {
		return nil, fmt.Errorf("rendering %s: %w", workflowPath, err)
	}

	return buf.Bytes(), nil
}

// privateModules are where the owners' modules are that may be private. A
// module of theirs is not known to be public without asking GitHub, so one
// there is taken for private. faetools' Hugo modules are all public, so a
// runner fetches them as it does anyone's.
var privateModules = []string{"github.com/MarkRosemaker/", "github.com/go-api-libs/"}

// runnerBuildsSite reports whether a runner, which reads no private module,
// can build every Hugo project in the repository: each module that a
// project's go.mod requires and that may be private (see [privateModules]) is
// replaced with a folder of the repository, or vendored in a _vendor/ of it.
// Any other module is fetched, as public.
func runnerBuildsSite(fsys afero.Fs) (bool, error) {
	var (
		requires []string
		vendored = map[string]bool{}
	)

	err := afero.Walk(fsys, ".", func(name string, info fs.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir() && (info.Name() == ".git" || info.Name() == "node_modules"):
			return fs.SkipDir
		case info.IsDir():
			return nil
		case info.Name() == "modules.txt" && path.Base(path.Dir(name)) == "_vendor":
			return readVendored(fsys, name, vendored)
		case info.Name() == "go.mod" && !strings.Contains(name, "_vendor/"):
			r, err := remoteRequires(fsys, name)
			requires = append(requires, r...)

			return err
		}

		return nil
	})
	if err != nil {
		return false, err
	}

	for _, mod := range requires {
		private := slices.ContainsFunc(privateModules, func(p string) bool { return strings.HasPrefix(mod, p) })
		if private && !vendored[mod] {
			return false, nil
		}
	}

	return true, nil
}

// remoteRequires is what the go.mod at name requires that it does not
// replace with a folder.
func remoteRequires(fsys afero.Fs, name string) ([]string, error) {
	b, err := afero.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}

	f, err := modfile.Parse(name, b, nil)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", name, err)
	}

	local := map[string]bool{}

	for _, r := range f.Replace {
		if modfile.IsDirectoryPath(r.New.Path) {
			local[r.Old.Path] = true
		}
	}

	var mods []string

	for _, r := range f.Require {
		if !local[r.Mod.Path] {
			mods = append(mods, r.Mod.Path)
		}
	}

	return mods, nil
}

// readVendored adds to vendored the modules Hugo's _vendor/modules.txt at
// name lists, a line each: "# path version".
func readVendored(fsys afero.Fs, name string, vendored map[string]bool) error {
	b, err := afero.ReadFile(fsys, name)
	if err != nil {
		return err
	}

	for line := range strings.Lines(string(b)) {
		if fields := strings.Fields(line); len(fields) >= 2 && fields[0] == "#" {
			vendored[fields[1]] = true
		}
	}

	return nil
}

// hasGeneratedWorkflow reports whether the test workflow is this task's.
func hasGeneratedWorkflow(fs afero.Fs) (bool, error) {
	b, err := afero.ReadFile(fs, workflowPath)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("reading %s: %w", workflowPath, err)
	}

	return generatedMarker.Match(firstLine(b)), nil
}
