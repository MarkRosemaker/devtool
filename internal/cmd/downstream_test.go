package cmd

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestCloneMissingNeedsAList(t *testing.T) {
	err := dispatch(t.Context(), []string{"downstream", "--dir", t.TempDir(), "--clone-missing", "github.com/x/codegen=."})
	if err == nil || !strings.Contains(err.Error(), "--config") {
		t.Fatalf("got %v, want an error naming --config", err)
	}
}

// TestDownstreamNamesTheLibrariesNotCloned names the go-api-libs repositories the list holds and --dir lacks, and
// none of another owner's.
func TestDownstreamNamesTheLibrariesNotCloned(t *testing.T) {
	dir, tool := t.TempDir(), t.TempDir()
	writeTestFile(t, filepath.Join(tool, "go.mod"), "module github.com/x/codegen\n")
	writeTestFile(t, filepath.Join(dir, "cloned", "devtool.json"), `{"kind": "apilib"}`)
	writeTestFile(t, filepath.Join(dir, "cloned", "go.mod"), "require github.com/x/other v1\n")

	list := filepath.Join(t.TempDir(), "config.json")
	writeTestFile(t, list, `{
		"MarkRosemaker": {"repositories": {"elsewhere": {}}},
		"go-api-libs": {"organization": true, "repositories": {"cloned": {}, "absent": {}, "gone": {}}}
	}`)

	var out bytes.Buffer

	devtoolCmd.SetOut(&out)
	t.Cleanup(func() { devtoolCmd.SetOut(nil) })

	if err := dispatch(t.Context(), []string{"downstream", "--dir", dir, "--config", list, "github.com/x/codegen=" + tool}); err != nil {
		t.Fatal(err)
	}

	if want := "⏭️ 2 not cloned in --dir, so not checked: absent, gone\n"; out.String() != want {
		t.Errorf("printed %q, want %q", out.String(), want)
	}
}

func TestDownstreamWithoutLibraries(t *testing.T) {
	tool := t.TempDir()
	writeTestFile(t, filepath.Join(tool, "go.mod"), "module github.com/x/codegen\n")

	err := dispatch(t.Context(), []string{"downstream", "--dir", t.TempDir(), "github.com/x/codegen=" + tool})
	if err == nil || !strings.Contains(err.Error(), "no API library") {
		t.Fatalf("got %v, want an error saying no library depends on the module", err)
	}
}
