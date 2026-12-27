package hugorepo

import (
	"context"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// maxUpdates is how many times [Repository.UpdateDependencies] runs Hugo's
// update before it gives up on the modules settling: each one past the first
// moves only modules a newer version of another brought in, and no
// repository's modules import each other that many levels down.
const maxUpdates = 10

// UpdateDependencies moves every module the repository and the Hugo projects
// in it, such as its example site, depend on to its latest version, then
// tidies each. A module that a newer version of another newly imports moves
// to its latest too, not to the version that one requires. A project that vendors its modules has them vendored again,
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

	if err := r.updateModules(ctx, mods, kept); err != nil {
		return err
	}

	for _, name := range mods {
		dir := path.Dir(name)
		// Hugo resolves a module from _vendor/ where it is there, as it was before
		// the update: its templates may no longer parse, and it is not what go.mod
		// now requires. So tidying and vendoring both ignore it.
		if _, err := r.hugo(ctx, "mod", "tidy", "--source", dir, "--ignoreVendorPaths", "**"); err != nil {
			return err
		}

		if ok, err := afero.DirExists(r, path.Join(dir, "_vendor")); err != nil {
			return err
		} else if ok {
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

// updateModules runs hugo mod get -u ./... until it moves nothing, setting the
// requires in kept back to their versions after each run.
//
// Hugo updates the modules active before it runs. A module that only a newer
// version of another imports comes in at the version that one requires, and
// only the next run moves it on. The run ignores _vendor/, as the vendor
// does: Hugo would take a vendoring project's modules from there, as they
// were before any update, and not see what a newer one imports.
func (r Repository) updateModules(ctx context.Context, mods []string, kept map[string]map[string]string) error {
	before, err := readFiles(r, mods)
	if err != nil {
		return err
	}

	var moved []string

	for range maxUpdates {
		// env, as a checkout runs a command with no variables of its own.
		if _, err := r.run(ctx, "env", "HUGO_IGNOREVENDORPATHS=**", r.hugoBin(), "mod", "get", "-u", "./..."); err != nil {
			return err
		}

		for _, name := range mods {
			if err := restoreVersions(r, name, kept[name]); err != nil {
				return err
			}
		}

		after, err := readFiles(r, mods)
		if err != nil {
			return err
		}

		moved = slices.DeleteFunc(slices.Clone(mods), func(name string) bool { return after[name] == before[name] })
		if len(moved) == 0 {
			return nil
		}

		before = after
	}

	return fmt.Errorf("the modules still moved after %d updates, in %s", maxUpdates, strings.Join(moved, ", "))
}

// readFiles returns the content of each file in names, by its name.
func readFiles(fsys afero.Fs, names []string) (map[string]string, error) {
	files := make(map[string]string, len(names))

	for _, name := range names {
		data, err := afero.ReadFile(fsys, name)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}

		files[name] = string(data)
	}

	return files, nil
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
