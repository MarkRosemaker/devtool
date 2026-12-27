package hugorepo

import (
	"context"
	"os"
	"path/filepath"
)

// BuildSite builds the repository, a site, into the folder dest as it is
// served: minified, with nothing in dest but what the build wrote.
//
// The site builds twice, so the second build prunes its CSS by the
// hugo_stats.json the first wrote. Where a build fails, the
// [ghrepo.ExecError]'s output holds only its warnings and errors.
//
// The builds run on a copy of the repository with its npm packages
// installed, so neither a build nor the install changes a file of the
// repository's own.
func (r Repository) BuildSite(ctx context.Context, dest string) error {
	tmp, err := os.MkdirTemp("", "hugorepo-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	// Hugo names files by their real path, which can differ, as under /var on macOS.
	if tmp, err = filepath.EvalSymlinks(tmp); err != nil {
		return err
	}

	root := filepath.Join(tmp, "repo")

	if err := copyTree(r, root); err != nil {
		return err
	}

	if err := r.npmInstall(ctx, root); err != nil {
		return err
	}

	for range 2 {
		if _, err := r.hugo(ctx, "--source", root, "--destination", dest, "--cleanDestinationDir",
			"--gc", "--minify", "--noBuildLock", "--logLevel", "warn"); err != nil {
			return warnings(err)
		}
	}

	return nil
}
