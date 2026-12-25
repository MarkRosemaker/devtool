package hugorepo

import (
	"context"
	"fmt"
	"io/fs"
	"path"

	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// UpdateDependencies moves every module the repository and the Hugo projects
// in it, such as its example site, depend on to its latest version, then
// tidies each. A project that vendors its modules has them vendored again,
// from what its go.mod now requires, and one with a package-lock.json has its
// npm packages moved to the latest its package.json allows, in the lock alone.
//
// A require that go.mod replaces with a local folder keeps its version. The
// folder is what builds, and the example site's require on the repository
// itself would otherwise move to the repository's latest commit on every run:
// the commit the run before made.
func (r Repository) UpdateDependencies(ctx context.Context) error {
	mods, err := goMods(r)
	if err != nil {
		return err
	}

	kept := map[string]map[string]string{}

	for _, name := range mods {
		if kept[name], err = localRequires(r, name); err != nil {
			return err
		}
	}

	if _, err := r.hugo(ctx, "mod", "get", "-u", "./..."); err != nil {
		return err
	}

	for _, name := range mods {
		if err := restoreVersions(r, name, kept[name]); err != nil {
			return err
		}

		dir := path.Dir(name)
		if _, err := r.hugo(ctx, "mod", "tidy", "--source", dir); err != nil {
			return err
		}

		if ok, err := afero.DirExists(r, path.Join(dir, "_vendor")); err != nil {
			return err
		} else if ok {
			// Hugo resolves a module from _vendor/ where it is there, so only with
			// it ignored does the vendor take what go.mod now requires.
			if _, err := r.hugo(ctx, "mod", "vendor", "--source", dir, "--ignoreVendorPaths", "**"); err != nil {
				return err
			}
		}

		if ok, err := exists(r, path.Join(dir, "package-lock.json")); err != nil {
			return err
		} else if ok {
			if _, err := r.run(ctx, "npm", "update", "--package-lock-only", "--prefix", dir, "--no-audit", "--no-fund"); err != nil {
				return err
			}
		}
	}

	return nil
}

// goMods returns the go.mod of every Hugo project in the repository, as
// hugo mod get -u ./... finds them.
func goMods(fsys afero.Fs) ([]string, error) {
	var mods []string

	err := afero.Walk(fsys, ".", func(name string, info fs.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir() && skipped[info.Name()]:
			return fs.SkipDir
		case !info.IsDir() && info.Name() == "go.mod":
			mods = append(mods, name)
		}

		return nil
	})

	return mods, err
}

// localRequires returns the version of each module the go.mod at name both
// requires and replaces with a local folder.
func localRequires(fsys afero.Fs, name string) (map[string]string, error) {
	f, err := parseGoMod(fsys, name)
	if err != nil {
		return nil, err
	}

	local := map[string]bool{}

	for _, rep := range f.Replace {
		if modfile.IsDirectoryPath(rep.New.Path) {
			local[rep.Old.Path] = true
		}
	}

	versions := map[string]string{}

	for _, req := range f.Require {
		if local[req.Mod.Path] {
			versions[req.Mod.Path] = req.Mod.Version
		}
	}

	return versions, nil
}

// restoreVersions sets the modules in versions back to their versions there
// in the go.mod at name, writing it only where one moved.
func restoreVersions(fsys afero.Fs, name string, versions map[string]string) error {
	if len(versions) == 0 {
		return nil
	}

	f, err := parseGoMod(fsys, name)
	if err != nil {
		return err
	}

	moved := false

	for _, req := range f.Require {
		if v, ok := versions[req.Mod.Path]; ok && v != req.Mod.Version {
			if err := f.AddRequire(req.Mod.Path, v); err != nil {
				return err
			}

			moved = true
		}
	}

	if !moved {
		return nil
	}

	out, err := f.Format()
	if err != nil {
		return err
	}

	return afero.WriteFile(fsys, name, out, 0o644)
}

// parseGoMod reads and parses the go.mod at name.
func parseGoMod(fsys afero.Fs, name string) (*modfile.File, error) {
	data, err := afero.ReadFile(fsys, name)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}

	f, err := modfile.Parse(name, data, nil)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", name, err)
	}

	return f, nil
}
