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
// the build used: in percent, to one decimal. It is 100 where the repository
// has no templates, and 0 where it has no example site.
//
// The site builds twice, as a site's build does, so the second build sees the
// hugo_stats.json the first wrote. The first lists the templates no page
// used. The second is strict: it fails at the first warning, such as a call
// Hugo has deprecated, a missing translation or two pages written to the
// same path. Where a build fails, the [ghrepo.ExecError]'s output holds only
// its warnings and errors.
//
// The builds run on a copy of the repository with its example site's npm
// packages installed, so neither a build nor the install changes a file of
// the repository's own. They build the module from the repository, also
// where the example site has vendored a copy of it.
func (r Repository) BuildCover(ctx context.Context) (float64, error) {
	if ok, err := afero.DirExists(r, ExampleSite); err != nil || !ok {
		return 0, err
	}

	tmp, err := os.MkdirTemp("", "hugorepo-")
	if err != nil {
		return 0, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	// Hugo names files by their real path, which can differ, as under /var on macOS.
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return 0, err
	}

	root := filepath.Join(tmp, "repo")
	if err := copyTree(r, root); err != nil {
		return 0, err
	}

	site := filepath.Join(root, ExampleSite)
	if err := r.npmInstall(ctx, site); err != nil {
		return 0, err
	}

	build := []string{
		"--source", site, "--destination", filepath.Join(tmp, "public"),
		"--gc", "--minify", "--noBuildLock",
	}

	// An example site that vendors the module it shows would build that copy.
	if module, err := modulePath(r); err != nil {
		return 0, err
	} else if module != "" {
		build = append(build, "--ignoreVendorPaths", module)
	}

	out, err := r.hugo(ctx, append(build, "--logLevel", "warn", "--printUnusedTemplates")...)
	if err != nil {
		return 0, warnings(err)
	}

	if _, err := r.hugo(ctx, append(build, "--logLevel", "info", "--panicOnWarning",
		"--printI18nWarnings", "--printPathWarnings")...); err != nil {
		return 0, warnings(err)
	}

	return templateCover(filepath.Join(root, "layouts"), out)
}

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

// templateCover returns the share of the templates in layouts that a build
// whose output is out used, in percent, to one decimal.
func templateCover(layouts string, out []byte) (float64, error) {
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

	unused := map[string]bool{}

	for _, m := range reUnused.FindAllSubmatch(out, -1) {
		if source := filepath.Clean(string(m[1])); strings.HasPrefix(source, layouts+string(filepath.Separator)) {
			unused[source] = true
		}
	}

	return math.Round(float64(total-len(unused))/float64(total)*1000) / 10, nil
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
