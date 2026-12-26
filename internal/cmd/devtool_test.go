package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// dispatch runs devtool with args as the command line, every flag back at its
// default first: cobra keeps what the last run set.
func dispatch(ctx context.Context, args []string) error {
	reset(devtoolCmd)
	withContext(ctx, devtoolCmd)
	devtoolCmd.SetArgs(args)

	return devtoolCmd.ExecuteContext(ctx)
}

// withContext gives every command ctx, which a subcommand otherwise keeps from
// the first run.
func withContext(ctx context.Context, cmd *cobra.Command) {
	cmd.SetContext(ctx)

	for _, c := range cmd.Commands() {
		withContext(ctx, c)
	}
}

func reset(cmd *cobra.Command) {
	cmd.PersistentFlags().VisitAll(func(f *pflag.Flag) {
		if s, ok := f.Value.(pflag.SliceValue); ok {
			_ = s.Replace(nil)
		} else {
			_ = f.Value.Set(f.DefValue)
		}

		f.Changed = false
	})

	for _, c := range cmd.Commands() {
		reset(c)
	}
}

// TestSelfUpdateIsASubcommand keeps "devtool self-update" working without a
// leading dash, which is how patchpal invokes it. A test binary is a local
// build, so selfupdate declines rather than reinstalling anything over it.
func TestSelfUpdateIsASubcommand(t *testing.T) {
	if err := dispatch(t.Context(), []string{"self-update"}); err != nil {
		t.Fatalf("self-update on a local build should decline, not fail: %v", err)
	}
}

func TestVersionFlag(t *testing.T) {
	if err := dispatch(t.Context(), []string{"--version"}); err != nil {
		t.Errorf("--version failed: %v", err)
	}
}

// TestVersionIsASubcommand: "devtool version" is what anybody who has used
// another tool tries first, and it has to reach the same answer as the flag
// rather than falling through to an update.
func TestVersionIsASubcommand(t *testing.T) {
	if err := dispatch(t.Context(), []string{"version"}); err != nil {
		t.Errorf("version failed: %v", err)
	}
}

// TestVersionTakesNoArguments: a word after it is a typo, not something to
// ignore, and ignoring it would quietly answer a question nobody asked.
func TestVersionTakesNoArguments(t *testing.T) {
	err := dispatch(t.Context(), []string{"version", "all"})
	if err == nil {
		t.Fatal("an argument to version was accepted")
	}

	if !strings.Contains(err.Error(), "all") {
		t.Errorf("the error does not name the argument: %v", err)
	}
}

// TestSelfUpdaterKnowsItsCurrentVersion guards a mistake nothing else
// notices. An Updater without Current declines every update it is asked for,
// reporting that it has nothing to compare — so the staleness refusal, which
// only refuses once it has tried to update, would wave through exactly the
// builds it exists to stop. That shipped in #7.
//
// Here rather than against the binary: a "+dirty" build refuses before it
// ever reaches the updater, so a test at that level passes vacuously on any
// machine with an uncommitted change.
func TestSelfUpdaterKnowsItsCurrentVersion(t *testing.T) {
	const current = "v0.0.0-20260919121341-370d2bfa5f6b"

	u := selfUpdater(current, true)

	if u.Current != current {
		t.Errorf("Current = %q, want %q: an updater not told its own version declines every update",
			u.Current, current)
	}

	if u.Module == "" {
		t.Error("Module is empty, so there is nothing to install from")
	}

	if !u.Direct {
		t.Error("Direct is off, so a build published in the last few minutes reads as absent")
	}
}

func TestUnknownCommand(t *testing.T) {
	err := dispatch(t.Context(), []string{"frobnicate"})
	if err == nil {
		t.Fatal("an unknown command was accepted")
	}

	if !strings.Contains(err.Error(), "frobnicate") {
		t.Errorf("the error does not name the command: %v", err)
	}
}

// TestNamingARepositoryNeedsAList: without --config there is only the
// repository you are standing in, so naming another one is a mistake worth
// catching before anything runs.
func TestNamingARepositoryNeedsAList(t *testing.T) {
	err := dispatch(t.Context(), []string{"update", "MarkRosemaker/openapi"})
	if err == nil {
		t.Fatal("a repository was accepted without a list")
	}

	if !strings.Contains(err.Error(), "--config") {
		t.Errorf("the error does not say what is missing: %v", err)
	}
}

func TestMaintainedRejectsAMalformedRepository(t *testing.T) {
	for _, target := range []string{"nope", "/beta", "user/", "a/b/c"} {
		err := maintained(t.Context(), "does-not-exist.json", target, true, false, emitter(false))
		if err == nil {
			t.Errorf("%q was accepted", target)
		}
	}
}

func TestEmitter(t *testing.T) {
	if emitter(false) == nil || emitter(true) == nil {
		t.Error("an emitter is always needed, even when nothing reads it")
	}
}

// TestUpdateWithAListNeedsATarget: "devtool update" with nothing after it
// rebuilds the repository you are standing in, so with a list it has to say
// which — maintaining thirty repositories unattended is not what somebody who
// typed two words and forgot the third meant.
func TestUpdateWithAListNeedsATarget(t *testing.T) {
	err := dispatch(t.Context(), []string{"update", "--config=somewhere.json"})
	if err == nil {
		t.Fatal("a list with no target was accepted")
	}

	if !strings.Contains(err.Error(), "all") {
		t.Errorf("the error does not say what to name: %v", err)
	}
}

// TestMaintainedNeedsAllSpelled: only "all" means all.
func TestMaintainedNeedsAllSpelled(t *testing.T) {
	if err := maintained(t.Context(), "does-not-exist.json", "", true, false, emitter(false)); err == nil {
		t.Error("an empty target was taken for all")
	}
}

// TestMaintainedNeedsCommit: a maintained run commits and pushes to every
// repository on the list, so it says so out loud rather than being the
// default.
func TestMaintainedNeedsCommit(t *testing.T) {
	err := maintained(t.Context(), "somewhere.json", "all", false, false, emitter(false))
	if err == nil {
		t.Fatal("a maintained run without --commit was accepted")
	}

	if !strings.Contains(err.Error(), "--commit") {
		t.Errorf("the error does not say what is missing: %v", err)
	}
}

// TestFlagsAfterAPositional is the bug this guards against: Go's flag package
// stopped at the first argument that is not a flag, so "update all
// --config=... --commit --json" parsed "all" and ignored every flag after it,
// which is exactly how a person, and patchpal, type it.
func TestFlagsAfterAPositional(t *testing.T) {
	for _, tc := range []struct {
		name       string
		args       []string
		wantCfg    string
		wantCommit bool
		wantPos    []string
	}{
		{
			name:    "flags after the positional",
			args:    []string{"all", "--config=c.json", "--commit"},
			wantCfg: "c.json", wantCommit: true, wantPos: []string{"all"},
		},
		{
			name:    "flags before it",
			args:    []string{"--config=c.json", "--commit", "all"},
			wantCfg: "c.json", wantCommit: true, wantPos: []string{"all"},
		},
		{
			name:    "on both sides",
			args:    []string{"--commit", "all", "--config=c.json"},
			wantCfg: "c.json", wantCommit: true, wantPos: []string{"all"},
		},
		{
			name:    "a flag value given as its own argument",
			args:    []string{"all", "--config", "c.json"},
			wantCfg: "c.json", wantPos: []string{"all"},
		},
		{
			name:    "no positional at all",
			args:    []string{"--config=c.json"},
			wantCfg: "c.json", wantPos: []string{},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reset(devtoolCmd)

			if err := updateCmd.ParseFlags(tc.args); err != nil {
				t.Fatal(err)
			}

			cfg, _ := updateCmd.Flags().GetString("config")
			commit, _ := updateCmd.Flags().GetBool("commit")

			if cfg != tc.wantCfg {
				t.Errorf("--config = %q, want %q", cfg, tc.wantCfg)
			}

			if commit != tc.wantCommit {
				t.Errorf("--commit = %v, want %v", commit, tc.wantCommit)
			}

			if pos := updateCmd.Flags().Args(); !slices.Equal(pos, tc.wantPos) {
				t.Errorf("positional = %q, want %q", pos, tc.wantPos)
			}
		})
	}
}

// TestSingleDashLongFlagsAreRefused: cobra reads -commit as the shorthands c,
// o, m…, none of which exist, so a caller still writing Go's single dash is
// told rather than having its flag taken for something else.
func TestSingleDashLongFlagsAreRefused(t *testing.T) {
	reset(devtoolCmd)

	if err := updateCmd.ParseFlags([]string{"all", "-commit"}); err == nil {
		t.Fatal("-commit was accepted")
	}
}

// TestRequestsKeepTheirCommas: a URL's query may hold a comma, and a list flag
// that split on them would record two broken requests.
func TestRequestsKeepTheirCommas(t *testing.T) {
	reset(devtoolCmd)

	const url = "https://api.example.com/v1/items?ids=1,2,3"
	if err := newCmd.ParseFlags([]string{"--request", url, "--request=https://api.example.com/v1/x"}); err != nil {
		t.Fatal(err)
	}

	got, _ := newCmd.Flags().GetStringArray("request")
	if want := []string{url, "https://api.example.com/v1/x"}; !slices.Equal(got, want) {
		t.Errorf("requests %q, want %q", got, want)
	}
}

// TestUpdateAllReachesTheList drives the command line as it is actually typed,
// through dispatch, rather than calling maintained with arguments already
// separated. The unit tests all did the latter, which is why the parsing bug
// survived them.
func TestUpdateAllReachesTheList(t *testing.T) {
	// With a token, the run pulls the checkout the tests stand in and resets it.
	t.Setenv(run.TokenEnv, "")
	tempHome(t)

	err := dispatch(t.Context(),
		[]string{"update", "all", "--config=does-not-exist.json", "--commit", "--json"})
	if err == nil {
		t.Fatal("expected a failure about the list, not success")
	}

	// It must get as far as trying to use the list: a parser that stops at
	// the positional never sees --config.
	if strings.Contains(err.Error(), "naming a repository needs --config") {
		t.Errorf("the flags after the positional were ignored: %v", err)
	}
}

// TestTestTakesNoArguments: "devtool test" measures the repository it stands
// in, so a word after it is a mistake to report, not a target.
func TestTestTakesNoArguments(t *testing.T) {
	// Somewhere empty, so a regression measures nothing rather than this suite.
	t.Chdir(t.TempDir())

	err := dispatch(t.Context(), []string{"test", "--json", "elsewhere"})
	if err == nil || !strings.Contains(err.Error(), "elsewhere") {
		t.Fatalf("err = %v, want the argument named", err)
	}
}

// TestAListedRunNeedsAToken: a list held in a GitHub repository gets as far as
// asking for the token, and stops there without one.
func TestAListedRunNeedsAToken(t *testing.T) {
	dir := tempHome(t)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv(run.TokenEnv, "")

	cmd := exec.CommandContext(t.Context(), "git", "init", "-q", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}

	cmd = exec.CommandContext(t.Context(), "git", "-C", dir, "remote", "add", "origin",
		"https://github.com/alice/portfolio.git")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git remote add: %v: %s", err, out)
	}

	for _, target := range []string{"all", "alice/lib"} {
		err := maintained(t.Context(), filepath.Join(dir, "config.json"), target, true, false, nil)
		if err == nil || !strings.Contains(err.Error(), run.TokenEnv) {
			t.Errorf("%s: err = %v, want the missing token named", target, err)
		}
	}
}

// A repository's own failure is the exit status at a terminal, and left to the events where they stream.
func TestReported(t *testing.T) {
	failed := fmt.Errorf("maintaining: %w", &run.RepoFailed{Err: errors.New("coverage fell")})
	other := errors.New("no token")

	for _, tc := range []struct {
		asJSON bool
		err    error
		want   error
	}{
		{false, failed, failed},
		{true, failed, nil},
		{true, other, other},
		{true, nil, nil},
	} {
		if got := reported(tc.asJSON, tc.err); !errors.Is(got, tc.want) {
			t.Errorf("reported(%t, %v) = %v, want %v", tc.asJSON, tc.err, got, tc.want)
		}
	}
}

// TestNewCommitsByDefault: a library devtool new starts is committed, and
// pushed where it is on GitHub, unless --commit=false says to leave it.
func TestNewCommitsByDefault(t *testing.T) {
	f := newCmd.PersistentFlags().Lookup("commit")
	if f == nil {
		t.Fatal("new has no --commit")
	}

	if f.DefValue != "true" {
		t.Errorf("--commit defaults to %s, want true", f.DefValue)
	}
}

// tempHome is a home of the test's own, configuration and all, with go's
// telemetry off: on, a go command the test runs records counters into it,
// from a process that may outlive the test and its removal of the home.
func tempHome(t *testing.T) string {
	t.Helper()

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	telemetry := filepath.Join(home, ".config", "go", "telemetry")
	if err := os.MkdirAll(telemetry, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(telemetry, "mode"), []byte("off"), 0o600); err != nil {
		t.Fatal(err)
	}

	return home
}
