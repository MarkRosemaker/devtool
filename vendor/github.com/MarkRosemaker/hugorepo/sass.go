package hugorepo

import (
	"context"
	"io/fs"
	"path/filepath"

	"github.com/spf13/afero"
)

// sassMigrations are the Sass migrator's migrations MigrateSass runs: those
// that rewrite a stylesheet without reading the stylesheets it loads, and
// leave the CSS it compiles to as it was.
var sassMigrations = []string{"division", "if-function"}

// MigrateSass rewrites what Dart Sass has deprecated in the repository's own
// stylesheets, its example site's included, with the sass-migrator on PATH:
// division with a slash, and the if() function. It passes the migrator no
// stylesheet from _vendor or node_modules, and the migrator rewrites none it
// is not given, so the stylesheets of the modules a project imports are left
// to their own repositories.
func (r Repository) MigrateSass(ctx context.Context) error {
	sheets, err := stylesheets(r)
	if err != nil || len(sheets) == 0 {
		return err
	}

	for _, migration := range sassMigrations {
		if _, err := r.run(ctx, "sass-migrator", append([]string{migration}, sheets...)...); err != nil {
			return err
		}
	}

	return nil
}

// stylesheets returns the repository's own Sass stylesheets, in either
// syntax.
func stylesheets(r Repository) ([]string, error) {
	var sheets []string

	err := afero.Walk(r, ".", func(name string, info fs.FileInfo, err error) error {
		switch {
		case err != nil:
			return err
		case info.IsDir() && skipped[info.Name()]:
			return filepath.SkipDir
		case info.Mode().IsRegular() && (filepath.Ext(name) == ".scss" || filepath.Ext(name) == ".sass"):
			sheets = append(sheets, name)
		}

		return nil
	})

	return sheets, err
}
