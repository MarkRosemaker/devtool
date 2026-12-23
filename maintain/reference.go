package maintain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/tmplkit"
	"github.com/spf13/afero"
)

// referencePath is where a Hugo module or theme documents its partials and render hooks.
var referencePath = path.Join("docs", "reference.md")

const referenceHeader = "<!-- " + generatedBy + " from each template's contract — edit those instead. -->\n"

// ReferenceTask returns a task that documents a Hugo module's or theme's
// partials and render hooks by their contracts, as tmplkit's Doc does, in
// docs/reference.md.
func ReferenceTask(repo engine.Repo) engine.Task {
	return engine.Task{
		Name:  "generate template reference",
		Short: "reference",
		Run: func(context.Context) error {
			return generateReference(repo.Fs())
		},
	}
}

// generateReference writes the reference of the templates in layouts/, or
// removes the one devtool wrote where there is nothing to document. A
// reference devtool did not write is an error, rather than overwritten.
func generateReference(fs afero.Fs) error {
	old, err := afero.ReadFile(fs, referencePath)
	exists := err == nil

	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case !generatedMarker.Match(old):
		return fmt.Errorf("%s is not devtool's, which writes the template reference there: move it", referencePath)
	}

	var ref tmplkit.Reference

	if ok, err := afero.DirExists(fs, "layouts"); err != nil {
		return err
	} else if ok {
		mod, err := modulePath(fs)
		if err != nil {
			return err
		}

		if ref, err = tmplkit.Doc(tmplkit.Module{Path: mod, Layouts: afero.NewIOFS(afero.NewBasePathFs(fs, "layouts"))}); err != nil {
			return err
		}
	}

	if len(ref.Templates) == 0 {
		if !exists {
			return nil
		}

		return fs.Remove(referencePath)
	}

	if err := fs.MkdirAll(path.Dir(referencePath), 0o755); err != nil {
		return err
	}

	return afero.WriteFile(fs, referencePath, append([]byte(referenceHeader), ref.Markdown(path.Dir(referencePath))...), 0o644)
}
