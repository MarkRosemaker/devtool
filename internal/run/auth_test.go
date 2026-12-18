package run

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAuthEnvGivesGitHubTheRunsToken(t *testing.T) {
	// The machine's own helper, as on the server whose stale token GitHub refused.
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, []byte(
		"[credential]\n\thelper = \"!f() { echo username=bot; echo password=machine-token; }; f\"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_CONFIG_GLOBAL", global)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv(TokenEnv, "run-token")

	// An entry the machine already passes this way.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "user.name")
	t.Setenv("GIT_CONFIG_VALUE_0", "machine")

	env, err := authEnv(t.Context(), []string{"faetools"})
	if err != nil {
		t.Fatal(err)
	}

	for k, v := range env {
		t.Setenv(k, v)
	}

	for host, want := range map[string]string{
		"github.com":  "run-token",
		"example.com": "machine-token",
	} {
		if got := gitPassword(t, host); got != want {
			t.Errorf("git's password for %s = %q, want %q", host, got, want)
		}
	}

	out, err := exec.CommandContext(t.Context(), "git", "config", "user.name").Output()
	if err != nil {
		t.Fatal(err)
	}

	if got := strings.TrimSpace(string(out)); got != "machine" {
		t.Errorf("the machine's entry reads %q, want it kept", got)
	}
}

func TestAuthEnvMakesTheOwnersModulesPrivate(t *testing.T) {
	t.Setenv("GOPRIVATE", "example.com/x, github.com/faetools")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GONOSUMDB", "")

	env, err := authEnv(t.Context(), []string{"faetools", "MarkRosemaker", "MarkRosemaker"})
	if err != nil {
		t.Fatal(err)
	}

	want := "example.com/x,github.com/faetools,github.com/MarkRosemaker"
	for _, name := range []string{"GOPRIVATE", "GONOPROXY", "GONOSUMDB"} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}
}

// gitPassword is the password git would send to host, as its credential
// helpers answer.
func gitPassword(t *testing.T, host string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", "credential", "fill")
	cmd.Stdin = strings.NewReader("protocol=https\nhost=" + host + "\n\n")

	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git credential fill for %s: %v", host, err)
	}

	for line := range strings.Lines(string(out)) {
		if p, ok := strings.CutPrefix(strings.TrimSpace(line), "password="); ok {
			return p
		}
	}

	t.Fatalf("git gave no password for %s:\n%s", host, out)

	return ""
}

func TestRunAuthenticatesItsOwners(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(*Service, context.Context) error
		want []string
	}{
		{"Run", (*Service).Run, []string{"alice", "acme"}},
		{"RunOne", func(s *Service, ctx context.Context) error {
			return s.RunOne(ctx, "bob", "new")
		}, []string{"alice", "acme", "bob"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, src, _ := portfolio(t, portfolioJSON)

			// Listing an owner comes after authenticating, so failing it ends the run there.
			src.prefetchErr["acme"] = errors.New("stop")
			src.prefetchErr["bob"] = errors.New("stop")

			var got []string

			svc.authenticate = func(_ context.Context, owners []string) error {
				got = owners

				return nil
			}

			if err := tc.run(svc, t.Context()); err == nil {
				t.Fatal("the run went on past the listing it was told to fail")
			}

			if !slices.Equal(got, tc.want) {
				t.Errorf("authenticated %q, want %q", got, tc.want)
			}
		})
	}
}
