package maintain

import (
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"strings"

	"github.com/MarkRosemaker/hugorepo"
	"github.com/spf13/afero"
)

// Kind is what sort of repository this is.
type Kind string

const (
	// KindLibrary is a Go package and nothing more.
	KindLibrary Kind = "library"

	// KindCLI is a command, whether or not it is also a library.
	KindCLI Kind = "cli"

	// KindWebapp is a Go backend with a frontend.
	KindWebapp Kind = "webapp"

	// KindAPILib is an API client library under go-api-libs.
	KindAPILib Kind = "apilib"

	// KindHugo is a Hugo module or theme: a Go module of templates and
	// assets, with no Go code.
	KindHugo Kind = "hugo"

	// KindFaesite is a Fae Site: a Hugo site that faesite keeps in step with
	// its Notion workspace.
	KindFaesite Kind = "faesite"
)

var kinds = []Kind{KindLibrary, KindCLI, KindWebapp, KindAPILib, KindHugo, KindFaesite}

// Hugo reports whether a repository of this kind is built by Hugo.
func (k Kind) Hugo() bool { return k == KindHugo || k == KindFaesite }

func kindList() string {
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = string(k)
	}

	return strings.Join(names, ", ")
}

// apiLibOwner is the organisation every API library lives under.
const apiLibOwner = "go-api-libs"

// inferKind guesses what a repository is from what it holds, for a
// repository whose definition does not say yet. It runs once: the answer is
// recorded, and the record wins from then on.
//
// The owner first, because an API library may well have a cmd/; then a Fae
// Site, which is a Hugo repository too; then a Hugo repository, which has no
// Go code to be anything else; then frontend/,
// because a web app has a command to serve it too. A command is cmd/ or a
// main package at the root, which is where devtool keeps its own.
func inferKind(fs afero.Fs, owner string) (Kind, error) {
	if owner == apiLibOwner {
		return KindAPILib, nil
	}

	if ok, err := isFaesite(fs); err != nil {
		return "", err
	} else if ok {
		return KindFaesite, nil
	}

	if ok, err := hugorepo.IsHugo(fs); err != nil {
		return "", fmt.Errorf("checking for a Hugo repository: %w", err)
	} else if ok {
		return KindHugo, nil
	}

	for _, c := range []struct {
		dir  string
		kind Kind
	}{
		{"frontend", KindWebapp},
		{"cmd", KindCLI},
	} {
		info, err := fs.Stat(c.dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return "", fmt.Errorf("checking for %s/: %w", c.dir, err)
		}

		if info.IsDir() {
			return c.kind, nil
		}
	}

	if isMain, err := rootIsMain(fs); err != nil {
		return "", err
	} else if isMain {
		return KindCLI, nil
	}

	return KindLibrary, nil
}

// KindOf is the kind the repository's definition records, or the one
// [inferKind] gives where it records none yet: what a run needs to know
// before the update task has written it down.
func KindOf(fs afero.Fs, owner string) (Kind, error) {
	def, _, err := LoadDefinition(fs)
	if err != nil {
		return "", err
	}

	if def.Kind != "" {
		return def.Kind, nil
	}

	return inferKind(fs, owner)
}

// rootIsMain reports whether the root package is a command.
func rootIsMain(fs afero.Fs) (bool, error) {
	entries, err := afero.ReadDir(fs, ".")
	if err != nil {
		return false, fmt.Errorf("reading the root directory: %w", err)
	}

	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}

		b, err := afero.ReadFile(fs, name)
		if err != nil {
			return false, fmt.Errorf("%s: %w", name, err)
		}

		f, err := parser.ParseFile(token.NewFileSet(), name, b, parser.PackageClauseOnly)
		if err != nil {
			continue
		}

		return f.Name.Name == "main", nil
	}

	return false, nil
}
