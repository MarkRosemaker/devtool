package hugorepo

import (
	"bytes"
	"context"
	"errors"
	"io/fs"

	"github.com/MarkRosemaker/tmplkit"
	"github.com/spf13/afero"
)

// Format formats the templates of the repository and of the Hugo projects in
// it, such as its example site, as gofmt does Go code, with tmplkit and the
// gotmplfmt on PATH, so that each renders what it did. It leaves files
// gotmplfmt does not format, such as index.json, alone, formats every
// template it can, and returns, joined, a *tmplkit.OutputError for each it
// leaves as it is because formatting would change what it renders.
func (r Repository) Format(ctx context.Context) error {
	var refused []error

	if err := walkTemplates(r, func(name string, perm fs.FileMode) error {
		src, err := afero.ReadFile(r, name)
		if err != nil {
			return err
		}

		out, err := tmplkit.Format(ctx, name, src)
		if _, ok := errors.AsType[*tmplkit.OutputError](err); ok {
			refused = append(refused, err)

			return nil
		}

		if err != nil || bytes.Equal(out, src) {
			return err
		}

		return afero.WriteFile(r, name, out, perm)
	}); err != nil {
		return err
	}

	return errors.Join(refused...)
}
