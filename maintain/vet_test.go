package maintain

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarkRosemaker/hugorepo"
	"github.com/spf13/afero"
)

// vetCheckout is a Hugo repository in dir whose commands really run there.
type vetCheckout struct {
	afero.Fs

	dir string
}

func (c vetCheckout) ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = c.dir

	return cmd.CombinedOutput()
}

// fakeMounts stands in for hugo config mounts: the project alone, mounting its layouts.
const fakeMounts = "#!/bin/sh\necho '{\"path\":\"project\",\"dir\":\"'\"$(pwd -P)\"'\",\"mounts\":[{\"source\":\"layouts\",\"target\":\"layouts\"}]}'\n"

// vetRepo is a Hugo module holding templates, with a hugo that runs script.
func vetRepo(t *testing.T, templates map[string]string, script string) *hugorepo.Repository {
	t.Helper()

	dir := t.TempDir()
	repo := vetCheckout{Fs: afero.NewBasePathFs(afero.NewOsFs(), dir), dir: dir}
	writeFile(t, repo, "go.mod", "module example.com/module-x\n")

	for name, content := range templates {
		if err := repo.MkdirAll(filepath.Dir(filepath.Join("layouts", name)), 0o755); err != nil {
			t.Fatal(err)
		}

		writeFile(t, repo, filepath.Join("layouts", name), content)
	}

	bin := filepath.Join(t.TempDir(), "hugo")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	return &hugorepo.Repository{Checkout: repo, Hugo: bin}
}

// TestVetHugo: any problem fails, each named by its file and line.
func TestVetHugo(t *testing.T) {
	for _, tc := range []struct {
		name      string
		templates map[string]string
		script    string
		want      string
	}{
		{"none", map[string]string{"home.html": "{{ partial \"a.html\" . }}", "_partials/a.html": "a"}, fakeMounts, ""},
		{
			"one",
			map[string]string{"home.html": "\n{{ partial \"a.html\" . }}"},
			fakeMounts,
			"vet found 1 problem in the templates:\n" +
				`layouts/home.html:2: partial "a.html" is defined neither here, in a module imported, nor by Hugo`,
		},
		{
			"two",
			map[string]string{"home.html": "{{ fooBar }}", "x.html": "{{ strings.Contians }}"},
			fakeMounts,
			"vet found 2 problems in the templates:\n" +
				"layouts/home.html:1: function \"fooBar\" is not defined\n" +
				"layouts/x.html:1: strings.Contians is not defined",
		},
		{"Hugo fails", nil, "#!/bin/sh\necho no such module\nexit 1\n", "no such module"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := VetHugo(t.Context(), vetRepo(t, tc.templates, tc.script))

			switch {
			case tc.want == "" && err != nil:
				t.Errorf("VetHugo = %v, want nil", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("VetHugo = %v, want an error holding\n%s", err, tc.want)
			}
		})
	}
}

// TestLintHugo: any partial or render hook without its contract fails, each
// named by its file and line.
func TestLintHugo(t *testing.T) {
	for _, tc := range []struct {
		name      string
		templates map[string]string
		script    string
		want      string
	}{
		{"none", map[string]string{"home.html": "home", "_partials/a.html": "{{/* a says a. */}}a"}, fakeMounts, ""},
		{
			"one",
			map[string]string{"_partials/a.html": "a"},
			fakeMounts,
			"lint found 1 problem in the templates:\n" +
				"layouts/_partials/a.html:1: partial a has no contract: start it with a comment whose first word is a",
		},
		{
			"two",
			map[string]string{"_partials/a.html": "\n{{/* Says a. */}}a", "_markup/render-link.html": "{{ .Text }}"},
			fakeMounts,
			"lint found 2 problems in the templates:\n" +
				"layouts/_markup/render-link.html:1: render hook render-link has no contract: start it with a comment whose first word is render-link\n" +
				"layouts/_partials/a.html:2: partial a starts with a comment that is no contract: its first word must be a",
		},
		{"Hugo fails", nil, "#!/bin/sh\necho no such module\nexit 1\n", "no such module"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := LintHugo(t.Context(), vetRepo(t, tc.templates, tc.script))

			switch {
			case tc.want == "" && err != nil:
				t.Errorf("LintHugo = %v, want nil", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("LintHugo = %v, want an error holding\n%s", err, tc.want)
			}
		})
	}
}
