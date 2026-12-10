package hugorepo

import (
	"context"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/MarkRosemaker/ghrepo"
	"github.com/spf13/afero"
)

// ExampleSite is the folder holding a module's or theme's example site: a
// Hugo project that imports the repository through a replace directive in
// its go.mod and shows what the repository does.
const ExampleSite = "exampleSite"

// Repository is a Hugo module or theme in a local clone of a GitHub
// repository.
type Repository struct {
	*ghrepo.Repository

	// Hugo is the hugo binary to run. The one on PATH runs where it is empty.
	Hugo string
}

// hugo runs Hugo in the repository's root.
func (r Repository) hugo(ctx context.Context, args ...string) ([]byte, error) {
	bin := r.Hugo
	if bin == "" {
		bin = "hugo"
	}

	return r.ExecCommand(ctx, bin, args...)
}

// components are the folders Hugo mounts from a module by default.
var components = []string{"archetypes", "assets", "content", "data", "i18n", "layouts", "static"}

// IsHugo reports whether fsys holds a Hugo module or theme: a Go module with
// no Go code, and with a Hugo configuration or one of the folders Hugo mounts
// from a module at its root. It takes a filesystem, not a [Repository], so a
// caller can ask before it decides what to open the clone as.
func IsHugo(fsys afero.Fs) (bool, error) {
	if ok, err := exists(fsys, "go.mod"); err != nil || !ok {
		return false, err
	}

	if hasGo, err := hasGoFiles(fsys); err != nil || hasGo {
		return false, err
	}

	if files, err := configFiles(fsys); err != nil || len(files) > 0 {
		return len(files) > 0, err
	}

	for _, dir := range components {
		if ok, err := afero.DirExists(fsys, dir); err != nil || ok {
			return ok, err
		}
	}

	return false, nil
}

// Role is what a Hugo repository is for.
type Role string

const (
	// RoleModule provides partials, shortcodes, assets and parameters for
	// themes and sites to import.
	RoleModule Role = "module"

	// RoleTheme imports modules and adds the layouts and the design a site
	// is built with.
	RoleTheme Role = "theme"
)

// Role reports a theme where the repository has a theme.toml or a name
// starting "theme-", and a module otherwise.
func (r Repository) Role() (Role, error) {
	if strings.HasPrefix(r.Name(), "theme-") {
		return RoleTheme, nil
	}

	if ok, err := exists(r, "theme.toml"); err != nil || !ok {
		return RoleModule, err
	}

	return RoleTheme, nil
}

// skipped are the folders that hold no code of the repository's own.
var skipped = map[string]bool{".git": true, "node_modules": true, "_vendor": true}

// errFound stops a walk at the first file it was looking for.
var errFound = errors.New("found")

// hasGoFiles reports whether the repository holds a .go file of its own.
func hasGoFiles(fsys afero.Fs) (bool, error) {
	err := afero.Walk(fsys, ".", func(path string, info fs.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir() && skipped[info.Name()]:
			return filepath.SkipDir
		case !info.IsDir() && filepath.Ext(path) == ".go":
			return errFound
		default:
			return nil
		}
	})
	if errors.Is(err, errFound) {
		return true, nil
	}

	return false, err
}

// exists reports whether name exists in fsys.
func exists(fsys afero.Fs, name string) (bool, error) {
	if _, err := fsys.Stat(name); err == nil {
		return true, nil
	} else if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else {
		return false, err
	}
}
