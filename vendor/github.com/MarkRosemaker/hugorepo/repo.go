package hugorepo

import (
	"bytes"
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

// Checkout is the working tree a [Repository] works in: its files, and
// commands run in its root. A *ghrepo.Repository is one, and so is any
// checkout on the machine that can run a command.
type Checkout interface {
	afero.Fs
	ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error)
}

// Repository is a Hugo module or theme in a checkout.
type Repository struct {
	Checkout

	// Hugo is the hugo binary to run. The one on PATH runs where it is empty.
	Hugo string

	fonts fontsAPI
}

// hugo runs Hugo in the repository's root.
func (r Repository) hugo(ctx context.Context, args ...string) ([]byte, error) {
	return r.run(ctx, r.hugoBin(), args...)
}

// hugoBin is the hugo binary to run.
func (r Repository) hugoBin() string {
	if r.Hugo == "" {
		return "hugo"
	}

	return r.Hugo
}

// run runs a command in the repository's root. It fails with a
// [ghrepo.ExecError] holding the command's output, however the checkout
// reports a failure: ghrepo's does so, and one that returns the output beside
// a bare error, as os/exec does, would otherwise lose it.
func (r Repository) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	out, err := r.ExecCommand(ctx, name, args...)
	if err == nil {
		return out, nil
	}

	if _, ok := errors.AsType[ghrepo.ExecError](err); ok {
		return out, err
	}

	return out, ghrepo.ExecError{
		Cmd: strings.Join(append([]string{name}, args...), " "),
		Out: string(bytes.TrimSpace(out)),
		Err: err,
	}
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

// Role reports a theme where the repository has a theme.toml or its name
// starts with "theme-", and a module otherwise. The name is the caller's to
// give: a checkout's own Name is afero's, the filesystem's.
func (r Repository) Role(name string) (Role, error) {
	if strings.HasPrefix(name, "theme-") {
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
