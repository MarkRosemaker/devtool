package maintain

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/afero"
)

// readmeInAnotherCase renames a README named in another case, such as ReadMe.md, to README.md, for the task to adopt as it does a hand-written README.md; left beside README.md, it stops Go from zipping the module.
func readmeInAnotherCase(fs afero.Fs, fragments bool) error {
	entries, err := afero.ReadDir(fs, ".")
	if err != nil {
		return fmt.Errorf("reading the repository root: %w", err)
	}

	var others []string

	for _, entry := range entries {
		if !entry.IsDir() && entry.Name() != readmePath && strings.EqualFold(entry.Name(), readmePath) {
			others = append(others, entry.Name())
		}
	}

	switch {
	case len(others) == 0:
		return nil
	case len(others) > 1:
		return fmt.Errorf("%s are each a README: keep one", strings.Join(others, " and "))
	case fragments:
		return fmt.Errorf("%s: %s/ holds the README already: move what %s says there, and remove it", others[0], readmeDir, others[0])
	}

	other, err := afero.ReadFile(fs, others[0])
	if err != nil {
		return err
	}

	existing, err := afero.ReadFile(fs, readmePath)

	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return err
	case bytes.Equal(existing, other):
		// Where file names ignore case, both names open the one file.
	case !generatedMarker.Match(firstLine(existing)):
		return fmt.Errorf("%s and %s are both hand-written: keep one", readmePath, others[0])
	}

	return fs.Rename(others[0], readmePath)
}
