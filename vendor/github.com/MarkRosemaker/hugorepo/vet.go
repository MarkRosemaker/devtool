package hugorepo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MarkRosemaker/tmplkit"
	"github.com/spf13/afero"
)

// Vet reports what in the templates of the repository and of the Hugo
// projects in it, such as its example site, Hugo finds only when it renders
// them, or never, as [tmplkit.Vet] does. Each project is vetted with every
// module it imports, directly or not, which Hugo finds as it does to build
// the project: in _vendor, in the module cache or over the network. A
// problem's File is the template's path in the repository.
func (r Repository) Vet(ctx context.Context) ([]tmplkit.Problem, error) {
	return r.checkProjects(ctx, func(mods []tmplkit.Module) ([]tmplkit.Problem, error) {
		return tmplkit.Vet(mods[0], mods[1:]...)
	})
}

// Lint reports what in the templates of the repository and of the Hugo
// projects in it, such as its example site, breaks the rules tmplkit holds
// them to, as [tmplkit.Lint] does: a partial or render hook that does not
// start with its contract. It lints each project's own templates, as Hugo
// mounts them, not those of the modules it imports, which their own
// repositories lint. A problem's File is the template's path in the
// repository.
func (r Repository) Lint(ctx context.Context) ([]tmplkit.Problem, error) {
	return r.checkProjects(ctx, func(mods []tmplkit.Module) ([]tmplkit.Problem, error) {
		return tmplkit.Lint(mods[0])
	})
}

// checkProjects runs check on the modules of each Hugo project in the
// repository, the project's own first, and returns what it reports, sorted
// by file.
func (r Repository) checkProjects(ctx context.Context, check func([]tmplkit.Module) ([]tmplkit.Problem, error)) ([]tmplkit.Problem, error) {
	mods, err := goMods(r)
	if err != nil {
		return nil, err
	}

	self, err := modulePath(r)
	if err != nil {
		return nil, err
	}

	var problems []tmplkit.Problem

	for _, mod := range mods {
		found, err := r.checkProject(ctx, path.Dir(mod), self, check)
		if err != nil {
			return nil, err
		}

		problems = append(problems, found...)
	}

	slices.SortStableFunc(problems, func(a, b tmplkit.Problem) int { return strings.Compare(a.File, b.File) })

	return problems, nil
}

// hugoModule is a module as hugo config mounts lists it: where it is on the
// machine, and where Hugo mounts its folders.
type hugoModule struct {
	Path   string `json:"path"`
	Dir    string `json:"dir"`
	Mounts []struct {
		Source string `json:"source"`
		Target string `json:"target"`
	} `json:"mounts"`
}

// checkProject runs check on the Hugo project in dir and the modules Hugo
// resolves for it. self is the repository's module, which the project takes
// from the repository, never from a copy it vendors.
func (r Repository) checkProject(ctx context.Context, dir, self string, check func([]tmplkit.Module) ([]tmplkit.Problem, error)) ([]tmplkit.Problem, error) {
	args := []string{"config", "mounts", "--source", dir, "--quiet", "--logLevel", "error"}
	if self != "" {
		args = append(args, "--ignoreVendorPaths", self)
	}

	out, err := r.hugo(ctx, args...)
	if err != nil {
		return nil, err
	}

	var (
		mods  []tmplkit.Module
		files map[string]string
	)

	// The project comes first, then the modules it imports.
	for dec := json.NewDecoder(bytes.NewReader(out)); ; {
		var m hugoModule
		if err := dec.Decode(&m); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("reading hugo config mounts of %s: %w", dir, err)
		}

		layouts, sources, err := m.layouts()
		if err != nil {
			return nil, err
		}

		if mods == nil {
			files = map[string]string{}
			for name, src := range sources {
				if !path.IsAbs(src) {
					src = path.Join(dir, src)
				}

				files[name] = src
			}
		}

		mods = append(mods, tmplkit.Module{Path: m.Path, Layouts: layouts})
	}

	if mods == nil {
		return nil, fmt.Errorf("hugo config mounts listed no module for %s", dir)
	}

	problems, err := check(mods)
	for i := range problems {
		problems[i].File = files[problems[i].File]
	}

	return problems, err
}

// layouts returns the module's templates as Hugo mounts them in layouts, and
// the file each came from: its path in the module's folder, or an absolute
// one where a mount reaches outside it.
func (m hugoModule) layouts() (fs.FS, map[string]string, error) {
	mem := afero.NewMemMapFs()
	sources := map[string]string{}

	for _, mount := range m.Mounts {
		if mount.Target != "layouts" && !strings.HasPrefix(mount.Target, "layouts/") {
			continue
		}

		src := mount.Source
		if !filepath.IsAbs(src) {
			src = filepath.Join(m.Dir, src)
		}

		// Hugo lists the default mounts of a project whether or not their folders exist.
		if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}

		if err := filepath.WalkDir(src, func(name string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}

			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}

			rel := filepath.ToSlash(strings.TrimPrefix(name, src))
			dest := strings.TrimPrefix(path.Join(strings.TrimPrefix(mount.Target, "layouts"), rel), "/")
			sources[dest] = path.Join(filepath.ToSlash(mount.Source), rel)

			return afero.WriteFile(mem, dest, data, 0o644)
		}); err != nil {
			return nil, nil, err
		}
	}

	return afero.NewIOFS(mem), sources, nil
}
