package main

import (
	"bytes"
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool-engine/event"
)

// TestStdoutCarriesOnlyEvents is the guard for the bug that made this stream
// unreadable: anything at all on stdout besides events breaks the consumer
// that parses them.
//
// It has to run the real binary. The failure was in an init function pointing
// the default slog handler at stdout, so every in-process test — which never
// runs a run through main, and whose own logger is whatever the test binary
// set up — was blind to it. This builds the command, runs it over a throwaway
// repository, and reads the two streams apart.
func TestStdoutCarriesOnlyEvents(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary and runs git")
	}

	bin := build(t)

	// --jsonl is an alias, and a caller can use either.
	for _, flag := range []string{"--json", "--jsonl"} {
		t.Run(flag, func(t *testing.T) {
			stdoutCarriesOnlyEvents(t, bin, flag)
		})
	}
}

func stdoutCarriesOnlyEvents(t *testing.T, bin, flag string) {
	t.Helper()

	cmd := command(t, bin, throwawayRepo(t), "update", flag)

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("%v\n--- stderr ---\n%s", err, stderr)
	}

	// Every line, not most of them: one stray line is all it takes, and the
	// line that gave this away was the thirty-seventh of a run.
	lines := strings.Split(strings.TrimSuffix(stdout.String(), "\n"), "\n")
	for i, line := range lines {
		if line == "" {
			t.Errorf("stdout line %d is blank", i+1)

			continue
		}

		var ev struct {
			Kind event.Kind `json:"kind"`
		}

		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			t.Errorf("stdout line %d is not an event: %q: %v", i+1, line, err)

			continue
		}

		if !ev.Kind.Valid() {
			t.Errorf("stdout line %d has kind %q, so it is not an event: %q",
				i+1, ev.Kind, line)
		}
	}
}

// TestLogsGoToStderr is the other half, and the one that fails against the
// handler this change replaces: a run that said nothing anywhere would pass
// the purity check above for the wrong reason.
//
// A failing run is the shape that logs on the shortest path — main reports
// what went wrong before returning — so it is what this drives, in each of
// the two forms a caller can ask for.
func TestLogsGoToStderr(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary")
	}

	bin := build(t)

	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, "❌ devtool: naming a repository needs --config"},
		{[]string{"--json"}, `"level":"ERROR"`},
	} {
		t.Run(strings.Join(append([]string{"update"}, tc.flags...), " "), func(t *testing.T) {
			args := append([]string{"update", "MarkRosemaker/openapi"}, tc.flags...)
			cmd := command(t, bin, "", args...)

			stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
			cmd.Stdout, cmd.Stderr = stdout, stderr

			if err := cmd.Run(); err == nil {
				t.Fatal("naming a repository without -config should fail")
			}

			if !strings.Contains(stderr.String(), tc.want) {
				t.Errorf("stderr does not say %q:\n%s", tc.want, stderr)
			}

			if stdout.Len() != 0 {
				t.Errorf("a run that emitted nothing still wrote to stdout:\n%s", stdout)
			}
		})
	}
}

// TestALocalRunSaysWhatItDid: without -json, a person gets words — what was
// changed and that it finished — and no JSON anywhere.
func TestALocalRunSaysWhatItDid(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary and runs git")
	}

	cmd := command(t, build(t), throwawayRepo(t), "update")

	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	if err := cmd.Run(); err != nil {
		t.Fatalf("%v\n--- stderr ---\n%s", err, stderr)
	}

	for _, want := range []string{"📦 ", "✏️  update: ", "README.md", "🏁 done in "} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("stdout does not say %q:\n%s", want, stdout)
		}
	}

	if strings.Contains(stdout.String()+stderr.String(), `{"`) {
		t.Errorf("a run for a person wrote JSON:\n%s\n%s", stdout, stderr)
	}
}

// build compiles the command as it ships, so the test sees the init functions
// a user gets.
func build(t *testing.T) string {
	t.Helper()

	bin := filepath.Join(t.TempDir(), "devtool")

	out, err := exec.CommandContext(t.Context(), "go", "build", "-o", bin, ".").CombinedOutput()
	if err != nil {
		t.Fatalf("building devtool: %v\n%s", err, out)
	}

	return bin
}

// command runs the built binary in dir with a GOBIN of the test's own. A run
// installs there: a tool missing from PATH and, from a clean checkout behind
// the mark, the latest published devtool. In the real GOBIN that would replace
// the devtool the developer installed, and nothing would say so.
func command(t *testing.T, bin, dir string, args ...string) *exec.Cmd {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "GOBIN="+t.TempDir())

	return cmd
}

// throwawayRepo makes the smallest thing a local run will work on: a git
// repository with a Go module in it. No network and no token, which is why
// this shape of run is the one worth testing.
func throwawayRepo(t *testing.T) string {
	t.Helper()

	dir := t.TempDir()

	write := func(name, content string) {
		t.Helper()

		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("go.mod", "module example.com/throwaway\n\ngo 1.27\n")
	write("doc.go", "// Package throwaway is here so the module has one.\npackage throwaway\n")

	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.name", "devtool test"},
		{"config", "user.email", "devtool@example.com"},
		{"add", "."},
		{"commit", "-m", "initial"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir

		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}

	return dir
}
