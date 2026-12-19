package run

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	t.Setenv(hugoOsEnvVar, "")

	env, err := authEnv(t.Context(), []string{"faetools"})
	if err != nil {
		t.Fatal(err)
	}

	for k, v := range env {
		t.Setenv(k, v)
	}

	for name, environ := range map[string][]string{
		"the run": os.Environ(),
		"Hugo":    hugoEnviron(),
	} {
		for host, want := range map[string]string{
			"github.com":  "run-token",
			"example.com": "machine-token",
		} {
			if got := gitPassword(t, environ, host); got != want {
				t.Errorf("in what %s starts, git's password for %s = %q, want %q", name, host, got, want)
			}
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
	t.Setenv("GOENV", filepath.Join(t.TempDir(), "env"))
	t.Setenv("GOPRIVATE", "example.com/x, github.com/faetools")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GONOSUMDB", "example.com/y")

	env, err := authEnv(t.Context(), []string{"faetools", "MarkRosemaker", "MarkRosemaker"})
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"GOPRIVATE": "example.com/x,github.com/faetools,github.com/MarkRosemaker",
		"GONOSUMDB": "example.com/y,github.com/faetools,github.com/MarkRosemaker",
	} {
		if env[name] != want {
			t.Errorf("%s = %q, want %q", name, env[name], want)
		}
	}

	if v, ok := env["GONOPROXY"]; ok {
		t.Errorf("GONOPROXY = %q, want it left to follow GOPRIVATE", v)
	}
}

func TestAuthEnvLeavesHugoEveryModulePrivate(t *testing.T) {
	t.Setenv("GOENV", filepath.Join(t.TempDir(), "env"))
	t.Setenv("GOPRIVATE", "")
	t.Setenv("GONOPROXY", "")
	t.Setenv("GONOSUMDB", "")
	t.Setenv(hugoOsEnvVar, "")

	env, err := authEnv(t.Context(), []string{"faetools"})
	if err != nil {
		t.Fatal(err)
	}

	if env["GOPRIVATE"] != "github.com/faetools" {
		t.Errorf("GOPRIVATE = %q, want %q", env["GOPRIVATE"], "github.com/faetools")
	}

	for k, v := range env {
		t.Setenv(k, v)
	}

	// Hugo runs go with these, by default, so that no module is looked up in the public checksum database.
	cmd := exec.CommandContext(t.Context(), "go", "env", "-json", "GONOSUMDB")

	cmd.Env = append(hugoEnviron(), "GOPRIVATE=*.*", "GONOPROXY=none", "GOPROXY=direct")

	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}

	var got map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}

	if got["GONOSUMDB"] != "*.*" {
		t.Errorf("where Hugo runs go, GONOSUMDB = %q, want %q", got["GONOSUMDB"], "*.*")
	}
}

// hugoEnviron is the environment Hugo gives what it runs: the process's, less
// what its security.exec.osEnv does not accept. The machine's git
// configuration, which it finds under HOME, and go's prompt setting stay.
func hugoEnviron() []string {
	accept := regexp.MustCompile(cmp.Or(os.Getenv(hugoOsEnvVar), hugoOsEnv))

	var environ []string

	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); accept.MatchString(name) {
			environ = append(environ, kv)
		}
	}

	return append(environ, "GIT_CONFIG_GLOBAL="+os.Getenv("GIT_CONFIG_GLOBAL"),
		"GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0")
}

func TestAuthEnvKeepsWhatHugoPasses(t *testing.T) {
	for _, tc := range []struct {
		name, machine  string
		accept, reject []string
	}{{
		name:   "Hugo's default",
		accept: []string{"PATH", "HOME", "GOFLAGS", "HTTPS_PROXY", "GIT_CONFIG_COUNT", "GIT_CONFIG_KEY_12", "GIT_CONFIG_VALUE_3", TokenEnv},
		reject: []string{"AWS_SECRET_ACCESS_KEY", "GIT_CONFIG_GLOBAL", TokenEnv + "_X"},
	}, {
		name:    "the machine's",
		machine: "^CI$",
		accept:  []string{"CI", "GIT_CONFIG_COUNT", TokenEnv},
		reject:  []string{"PATH"},
	}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(hugoOsEnvVar, tc.machine)

			env, err := authEnv(t.Context(), nil)
			if err != nil {
				t.Fatal(err)
			}

			accept := regexp.MustCompile(env[hugoOsEnvVar])
			for _, name := range tc.accept {
				if !accept.MatchString(name) {
					t.Errorf("Hugo drops %s", name)
				}
			}

			for _, name := range tc.reject {
				if accept.MatchString(name) {
					t.Errorf("Hugo passes on %s", name)
				}
			}
		})
	}
}

// gitPassword is the password git, run in environ, would send to host, as its
// credential helpers answer.
func gitPassword(t *testing.T, environ []string, host string) string {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), "git", "credential", "fill")
	cmd.Env = environ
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
