// Package publish makes an API library public once its tests cover enough of
// it, and writes the post that shows it off.
package publish

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
)

// Host is where the repository is kept: GitHub, or a test's stand-in.
type Host interface {
	// Private reports whether the repository is private, and its description.
	Private(ctx context.Context, owner, name string) (private bool, description string, err error)

	// File is a file on the repository's default branch, with ErrNotFound
	// where it has none.
	File(ctx context.Context, owner, name, path string) ([]byte, error)

	// MakePublic makes the repository public.
	MakePublic(ctx context.Context, owner, name string) error
}

// ErrNotFound is what Host.File returns for a file the repository lacks.
var ErrNotFound = errors.New("not found")

// Files a library is read from.
const (
	specPath    = "api/openapi.json"
	catalogPath = "freepublicapis.json"
)

// Result is what publishing made of the repository.
type Result struct {
	// WasPublic says the repository was public already, so nothing changed.
	WasPublic bool

	// Repo and Spec are the two showcase links: the Go library, and its
	// OpenAPI specification on its own.
	Repo, Spec string

	// Post is the showcase post.
	Post string
}

// Publish makes owner/name public, provided it is an API library with a
// specification whose tests cover at least [maintain.CoverageFloor] of it,
// and returns the showcase links and post. A repository already public is
// left as it is, and its links and post returned all the same.
func Publish(ctx context.Context, host Host, owner, name string) (Result, error) {
	private, description, err := host.Private(ctx, owner, name)
	if err != nil {
		return Result{}, fmt.Errorf("reading %s/%s: %w", owner, name, err)
	}

	files := afero.NewMemMapFs()

	for _, path := range []string{maintain.DefinitionPath, catalogPath, specPath} {
		b, err := host.File(ctx, owner, name, path)

		switch {
		case errors.Is(err, ErrNotFound):
			continue
		case err != nil:
			return Result{}, fmt.Errorf("reading %s: %w", path, err)
		}

		if err := afero.WriteFile(files, path, b, 0o644); err != nil {
			return Result{}, err
		}
	}

	def, ok, err := maintain.LoadDefinition(files)
	switch {
	case err != nil:
		return Result{}, err
	case !ok || def.Kind != maintain.KindAPILib:
		return Result{}, fmt.Errorf("%s/%s is no API library: publish shows off a library's specification", owner, name)
	case def.Coverage < maintain.CoverageFloor:
		return Result{}, fmt.Errorf("%s/%s's tests cover %.1f%%, below the %d%% a public library needs",
			owner, name, def.Coverage, maintain.CoverageFloor)
	}

	if ok, err := afero.Exists(files, specPath); err != nil {
		return Result{}, err
	} else if !ok {
		return Result{}, fmt.Errorf("%s/%s has no %s to show: make generate builds it", owner, name, specPath)
	}

	if private {
		if err := host.MakePublic(ctx, owner, name); err != nil {
			return Result{}, fmt.Errorf("making %s/%s public: %w", owner, name, err)
		}
	}

	api, cataloged, err := maintain.LoadFreePublicAPI(files)
	if err != nil {
		return Result{}, err
	}

	res := Result{
		WasPublic: !private,
		Repo:      "https://github.com/" + owner + "/" + name,
		Spec:      "https://github.com/" + owner + "/" + name + "/blob/main/" + specPath,
	}

	title, emoji := cmp.Or(def.Name, name), ""
	if cataloged {
		title, emoji, description = cmp.Or(def.Name, api.Title), api.Emoji, api.Description
	}

	res.Post = post(owner, name, title, emoji, description, res)

	return res, nil
}

// post is the showcase post. Draft wording, for the owner to change: it must
// say the specification is there on its own, for those who write no Go.
func post(owner, name, title, emoji, description string, res Result) string {
	var b strings.Builder

	heading := title + " for Go"
	if emoji != "" {
		heading = emoji + " " + heading
	}

	b.WriteString(heading + "\n\n")

	if description != "" {
		b.WriteString(strings.TrimSpace(description) + "\n\n")
	}

	fmt.Fprintf(&b, "A typed Go client for the %s API, generated from its real responses and tested against them:\n\n", title)
	fmt.Fprintf(&b, "    go get github.com/%s/%s\n\n", owner, name)
	fmt.Fprintf(&b, "Not writing Go? The OpenAPI specification is there on its own, for any language's generator:\n%s\n\n", res.Spec)
	b.WriteString(res.Repo + "\n")

	return b.String()
}
