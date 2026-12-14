package maintain

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// followApp stands in for a web app: it logs to a new file under logs/, a line
// every 50ms, and on SIGTERM logs its shutdown over half a second, leaves a file
// named closed, and exits cleanly. Nothing goes to stdout but a line that the
// recipe must not show.
const followApp = `#!/bin/sh
log=logs/$(date +%Y%m%d_%H%M%S).log
mkdir -p logs
echo '{"msg":"starting"}' >> "$log"
echo 'stdout, which nobody reads'
trap 'echo "{\"msg\":\"closing\"}" >> "$log"; sleep 0.5; echo "{\"msg\":\"closed\"}" >> "$log"; : > closed; exit 0' TERM
while :; do echo '{"msg":"serving"}' >> "$log"; sleep 0.05; done
`

// followLoggo stands in for loggo: it notes what it was given, then quits after
// a moment, as a person does who has read enough.
const followLoggo = `#!/bin/sh
echo "$@" > loggo.args
sleep 0.3
`

// followTail stands in for tail as a slow machine runs it: it starts the real one only after a moment, by when the
// app has logged the start of its shutdown, so a recipe that tails from wherever the log ends when tail starts
// misses it. %s is the real tail, quoted for sh.
const followTail = `#!/bin/sh
sleep 0.3
exec %s "$@"
`

// followWc stands in for wc as a slow machine runs it: a moment passes before it measures and another before it
// ends. A recipe that tells the app to stop before measuring, without holding it still, misses the start of the
// shutdown; one that tells it only afterwards shows lines logged before it. %s is the real wc, quoted for sh.
const followWc = `#!/bin/sh
sleep 0.3
%s "$@"
sleep 0.3
`

// shellQuote is s as sh reads it literally, whatever it holds: in single quotes, where nothing is special, each
// single quote in it ending the quotes, escaped, and starting them again.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// runFollow writes the web app's Makefile, the stand-ins and earlier runs' logs
// beside it, runs make run with app as the binary, and answers what it printed.
func runFollow(t *testing.T, app string) (string, error) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("follow runs under sh; cmd.exe pipes stdout to loggo")
	}

	dir := t.TempDir()

	b, err := renderMakefile(makefileData{
		DefaultGoal: defaultGoal,
		Binary:      "app",
		Pkg:         "./",
		FollowLog:   true,
		Targets:     houseTargets(repoShape{Binary: "app", Pkg: "./", FollowLog: true}),
	})
	if err != nil {
		t.Fatal(err)
	}

	// looked up before fakebin goes on the PATH, wherever this system keeps them
	tail, err := exec.LookPath("tail")
	if err != nil {
		t.Fatal("the recipe needs tail:", err)
	}

	wc, err := exec.LookPath("wc")
	if err != nil {
		t.Fatal("the recipe needs wc:", err)
	}

	bin := filepath.Join(dir, "fakebin")
	for name, content := range map[string]string{
		"Makefile":                 string(b),
		"app.sh":                   app,
		"fakebin/loggo":            followLoggo,
		"fakebin/tail":             fmt.Sprintf(followTail, shellQuote(tail)),
		"fakebin/wc":               fmt.Sprintf(followWc, shellQuote(wc)),
		"logs/19990101_000000.log": `{"msg":"an earlier run"}` + "\n",
		// An earlier run's on a clock set wrong, sorting after this one's.
		"logs/30000101_000000.log": `{"msg":"an earlier run"}` + "\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// A recipe that never stops the app would wait on it for good.
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	// -o build: the binary is the stand-in, not one built from a package.
	cmd := exec.CommandContext(ctx, "make", "-o", "build", "run", "BINARY=./app.sh")
	cmd.WaitDelay = time.Second
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	out, err := cmd.CombinedOutput()

	t.Chdir(dir)

	return string(out), err
}

// make run has loggo follow the log file the web app writes, not its stdout;
// once loggo quits, the app is stopped, and its shutdown is shown as it goes.
func TestRunFollowsTheLogFile(t *testing.T) {
	out, err := runFollow(t, followApp)
	if err != nil {
		t.Fatalf("make run: %v\n%s", err, out)
	}

	args, err := os.ReadFile("loggo.args")
	if err != nil {
		t.Fatalf("loggo never ran: %v\n%s", err, out)
	}

	if a := strings.TrimSpace(string(args)); !strings.HasPrefix(a, "stream -f logs/") || strings.Contains(a, "1999") || strings.Contains(a, "3000") {
		t.Errorf("loggo was given %q; want this run's log file to follow", a)
	}

	if _, err := os.Stat("closed"); err != nil {
		t.Errorf("the app was not shut down: %v\n%s", err, out)
	}

	for _, want := range []string{"Shutting down; Ctrl+C now quits at once", `{"msg":"closing"}`, `{"msg":"closed"}`} {
		if !strings.Contains(out, want) {
			t.Errorf("make run printed no %q:\n%s", want, out)
		}
	}

	for _, unwanted := range []string{"stdout, which nobody reads", "an earlier run", `{"msg":"serving"}`} {
		if strings.Contains(out, unwanted) {
			t.Errorf("make run printed %q, which loggo was for:\n%s", unwanted, out)
		}
	}
}

// An app that ends before it logs anything ends make run with it, its failure
// told, and loggo never opens.
func TestRunEndsWithAnAppThatFailsToStart(t *testing.T) {
	out, err := runFollow(t, "#!/bin/sh\necho 'no key set' >&2\nexit 3\n")

	var exit *exec.ExitError
	if !errors.As(err, &exit) || !strings.Contains(out, "no key set") {
		t.Fatalf("make run = %v, printing:\n%s\nwant it failed, saying why", err, out)
	}

	if _, err := os.Stat("loggo.args"); err == nil {
		t.Error("loggo opened for an app that never logged")
	}
}

// On Windows, cmd.exe pipes the app's stdout to loggo, as before.
func TestRunPipesOnWindows(t *testing.T) {
	dir := t.TempDir()

	b, err := renderMakefile(makefileData{
		DefaultGoal: defaultGoal,
		Binary:      "app",
		Pkg:         "./",
		FollowLog:   true,
		Targets:     houseTargets(repoShape{Binary: "app", Pkg: "./", FollowLog: true, LoggoTemplate: true}),
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "Makefile"), b, 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := exec.CommandContext(t.Context(), "make", "-n", "-o", "build", "run", "OS=Windows_NT", "BINARY=bin/app.exe")
	cmd.Dir = dir

	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make -n run: %v\n%s", err, out)
	}

	if got := strings.TrimSpace(string(out)); got != `"bin/app.exe"  | loggo stream --template loggo.template` {
		t.Errorf("make -n run on Windows printed %q; want stdout piped to loggo", got)
	}
}

// shellQuote's word is read back by sh as it was, $, backticks, backslashes and single quotes included.
func TestShellQuote(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sh quoting")
	}

	for _, s := range []string{"/usr/bin/tail", "/opt/my tools/tail", `/a/$HOME/b`, "/a/`id`/b", `/a\b\\c`, "/it's/tail", "'", ""} {
		out, err := exec.CommandContext(t.Context(), "sh", "-c", "printf %s "+shellQuote(s)).Output()
		if err != nil {
			t.Fatalf("%q: %v", s, err)
		}

		if string(out) != s {
			t.Errorf("sh read %q back as %q", s, out)
		}
	}
}

// TestRunSignalsOnlyARunningApp: macOS drops a signal sent to a stopped process rather than delivering it on SIGCONT,
// so an app told to stop while held still never stopped there, and the next make run found its port taken. Linux
// delivers it, so no run here can show it: the recipe itself is read instead.
func TestRunSignalsOnlyARunningApp(t *testing.T) {
	b, err := renderMakefile(makefileData{
		DefaultGoal: defaultGoal,
		Binary:      "app",
		Pkg:         "./",
		FollowLog:   true,
		Targets:     houseTargets(repoShape{Binary: "app", Pkg: "./", FollowLog: true}),
	})
	if err != nil {
		t.Fatal(err)
	}

	mk := string(b)

	_, held, ok := strings.Cut(mk, "kill -STOP $$app;")
	if !ok {
		t.Fatalf("the app is not held still while its log is measured:\n%s", mk)
	}

	held, after, ok := strings.Cut(held, "kill -CONT $$app;")
	if !ok {
		t.Fatalf("the app is never let go:\n%s", mk)
	}

	if strings.Contains(held, "kill $$app") {
		t.Errorf("the app is told to stop while it is held still, which macOS drops:\n%s", held)
	}

	if !strings.Contains(after, "kill $$app") {
		t.Errorf("the app is not told to stop once it runs again:\n%s", after)
	}
}
