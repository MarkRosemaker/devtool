package hugorepo

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/MarkRosemaker/ghrepo"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// reUnused is the warning Hugo's --printUnusedTemplates gives for each
// template no page used, and the file the template came from.
var reUnused = regexp.MustCompile(`(?m)^WARN\s+Template \S+ is unused, source(?: file)?:? "?([^"\n]+?)"?\s*$`)

// BuildCover builds the example site the way a site is built and returns
// the share of the repository's own templates, those in its layouts folder,
// that its build or a golden test's used: in percent, to one decimal. It is
// 100 where the repository has no templates, and 0 where it has no example
// site.
//
// The site builds twice, as a site's build does, so the second build sees the
// hugo_stats.json the first wrote. The first lists the templates no page
// used. The second is strict: it fails at the first warning, such as a call
// Hugo has deprecated, a missing translation or two pages written to the
// same path. Where a build fails, the [ghrepo.ExecError]'s output holds only
// its warnings and errors.
//
// Then the example site and each golden test in [TestData] build again, as
// [Repository.WriteGolden] builds them, and what they render is compared with
// their golden output, which
// [Repository.WriteGolden] writes. Where it differs, BuildCover fails with
// a [GoldenError]. An example site with no [GoldenDir] has none to compare.
// A golden test's build lists the templates no page used, too, so a template
// the example site leaves unused counts as used where a golden test uses it,
// as a Go test counts toward the coverage of every package it runs.
//
// The builds run on a copy of the repository with its example site's npm
// packages installed, so neither a build nor the install changes a file of
// the repository's own. They build the module from the repository, also
// where the example site has vendored a copy of it.
func (r Repository) BuildCover(ctx context.Context) (float64, error) {
	ws, err := r.workspace(ctx)
	if err != nil || ws == nil {
		return 0, err
	}
	defer ws.remove()

	build := []string{
		"--source", ws.site, "--destination", filepath.Join(ws.tmp, "public"),
		"--gc", "--minify", "--noBuildLock",
	}

	// An example site that vendors the module it shows would build that copy.
	if ws.module != "" {
		build = append(build, "--ignoreVendorPaths", ws.module)
	}

	out, err := r.hugo(ctx, append(build, "--logLevel", "warn", "--printUnusedTemplates")...)
	if err != nil {
		return 0, warnings(err)
	}

	if _, err := r.hugo(ctx, append(build, "--logLevel", "info", "--panicOnWarning",
		"--printI18nWarnings", "--printPathWarnings")...); err != nil {
		return 0, warnings(err)
	}

	tests, goldenErr := r.checkGolden(ctx, ws)

	cov, err := templateCover(filepath.Join(ws.root, "layouts"), append([][]byte{out}, tests...)...)
	if err != nil {
		return 0, err
	}

	return cov, goldenErr
}

// workspace is a copy of the repository to build in, with its example
// site's npm packages installed.
type workspace struct {
	tmp  string // the folder that holds the copy and what is built from it
	root string // the copy
	site string // the copy's example site

	// module is the module path of the repository, if it has a go.mod.
	module string
}

// workspace copies the repository to a new folder and installs its example
// site's npm packages there. It returns nil where the repository has no
// example site.
func (r Repository) workspace(ctx context.Context) (*workspace, error) {
	if ok, err := afero.DirExists(r, ExampleSite); err != nil || !ok {
		return nil, err
	}

	tmp, err := os.MkdirTemp("", "hugorepo-")
	if err != nil {
		return nil, err
	}

	ws := &workspace{tmp: tmp}

	// Hugo names files by their real path, which can differ, as under /var on macOS.
	if ws.tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		ws.remove()
		return nil, err
	}

	ws.root = filepath.Join(ws.tmp, "repo")
	ws.site = filepath.Join(ws.root, ExampleSite)

	if ws.module, err = modulePath(r); err != nil {
		ws.remove()
		return nil, err
	}

	if err := copyTree(r, ws.root); err != nil {
		ws.remove()
		return nil, err
	}

	if err := r.npmInstall(ctx, ws.site); err != nil {
		ws.remove()
		return nil, err
	}

	return ws, nil
}

// remove deletes the workspace.
func (ws *workspace) remove() { _ = os.RemoveAll(ws.tmp) }

// npmInstall installs the npm packages a Hugo project at dir lists, such as
// PostCSS and its plugins, exactly as its package-lock.json has them where
// there is one.
func (r Repository) npmInstall(ctx context.Context, dir string) error {
	cmd := "install"

	if ok, err := exists(afero.NewOsFs(), filepath.Join(dir, "package-lock.json")); err != nil {
		return err
	} else if ok {
		cmd = "ci"
	} else if ok, err := exists(afero.NewOsFs(), filepath.Join(dir, "package.json")); err != nil || !ok {
		return err
	}

	_, err := r.run(ctx, "npm", cmd, "--prefix", dir, "--no-audit", "--no-fund")

	return err
}

// templateCover returns the share of the templates in layouts that any of
// the builds whose output outs holds used, in percent, to one decimal: a
// template is unused where each build says so.
func templateCover(layouts string, outs ...[]byte) (float64, error) {
	var total int

	if err := filepath.WalkDir(layouts, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			total++
		}

		return err
	}); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return 0, err
	}

	if total == 0 {
		return 100, nil
	}

	// How many builds said each template was unused.
	unused := map[string]int{}

	for _, out := range outs {
		for source := range unusedTemplates(layouts, out) {
			unused[source]++
		}
	}

	var never int

	for _, n := range unused {
		if n == len(outs) {
			never++
		}
	}

	return math.Round(float64(total-never)/float64(total)*1000) / 10, nil
}

// unusedTemplates returns the templates in layouts that a build whose output
// is out did not use.
func unusedTemplates(layouts string, out []byte) map[string]bool {
	unused := map[string]bool{}

	for _, m := range reUnused.FindAllSubmatch(out, -1) {
		if source := filepath.Clean(string(m[1])); strings.HasPrefix(source, layouts+string(filepath.Separator)) {
			unused[source] = true
		}
	}

	return unused
}

// warnings keeps only the warnings and errors in the output of a failed
// Hugo build, where it has any.
func warnings(err error) error {
	execErr, ok := errors.AsType[ghrepo.ExecError](err)
	if !ok {
		return err
	}

	var kept []string

	for line := range strings.Lines(execErr.Out) {
		if strings.HasPrefix(line, "WARN") || strings.HasPrefix(line, "ERROR") {
			kept = append(kept, strings.TrimRight(line, "\n"))
		}
	}

	if len(kept) > 0 {
		execErr.Out = strings.Join(kept, "\n")
	}

	return execErr
}

// copyTree copies the files of fsys to dir, git's included for a site that
// shows when a page last changed, apart from the npm packages a build
// installs afresh.
func copyTree(fsys afero.Fs, dir string) error {
	return afero.Walk(fsys, ".", func(name string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}

		dst := filepath.Join(dir, filepath.FromSlash(name))

		switch {
		case info.IsDir() && info.Name() == "node_modules":
			return filepath.SkipDir
		case info.IsDir():
			return os.MkdirAll(dst, 0o755)
		case !info.Mode().IsRegular():
			return nil
		}

		return copyFile(fsys, name, dst, info.Mode().Perm())
	})
}

// copyFile copies the file name in fsys to dst.
func copyFile(fsys afero.Fs, name, dst string, perm fs.FileMode) error {
	src, err := fsys.Open(name)
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()

	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}

	if _, err := io.Copy(f, src); err != nil {
		_ = f.Close()
		return err
	}

	return f.Close()
}

// modulePath returns the module path the repository's go.mod declares, or
// nothing where it has no go.mod.
func modulePath(fsys afero.Fs) (string, error) {
	data, err := afero.ReadFile(fsys, "go.mod")
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}

	return modfile.ModulePath(data), nil
}
