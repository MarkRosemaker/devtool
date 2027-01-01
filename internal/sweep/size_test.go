package sweep

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// TestSizeSkipsWhatGoes: a file gone between its folder's listing and its own reading, as git's lock files come and
// go while git maintains a clone, is not counted and fails nothing.
func TestSizeSkipsWhatGoes(t *testing.T) {
	dir := t.TempDir()

	for _, name := range []string{"a", "b.lock"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("xx"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	n, err := size(dir, func(p string, _ fs.DirEntry, _ fs.FileInfo) bool {
		if filepath.Base(p) == "a" {
			if err := os.Remove(filepath.Join(dir, "b.lock")); err != nil {
				t.Fatal(err)
			}
		}

		return true
	})
	if err != nil || n != 2 {
		t.Errorf("%d, %v; want 2 and no error", n, err)
	}
}

// TestSizeOfNothing: a path that is not there is still said.
func TestSizeOfNothing(t *testing.T) {
	if _, err := size(filepath.Join(t.TempDir(), "gone"), nil); err == nil {
		t.Error("no error for a path that is not there")
	}
}
