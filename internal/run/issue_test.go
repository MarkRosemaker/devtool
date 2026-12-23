package run

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/ghrepo"
	"github.com/google/go-github/v80/github"
)

// testCommand is the command gorepo runs, and failingOutput what it says about
// a failure once gorepo has left out what passed.
const (
	testCommand   = "go test ./... -race -cover -covermode=atomic -coverpkg=./... -coverprofile=cover.out -shuffle=on"
	failingOutput = "-test.shuffle 1794492933930643719\n" +
		"--- FAIL: TestBad (0.00s)\n" +
		"    b_test.go:4: boom\n" +
		"FAIL\n" +
		"FAIL\texample.com/app/b\t0.011s"
	brokenOutput = "# example.com/app/b\n" +
		"b/b.go:3:2: undefined: gone\n" +
		"FAIL\texample.com/app/b [build failed]"
)

func testsFail(out string) error {
	return ghrepo.ExecError{Cmd: testCommand, Out: out, Err: errors.New("exit status 1")}
}

// app is a portfolio of one repository, alice/app.
func app(t *testing.T, cfg string) (*Service, *fakeSource) {
	t.Helper()

	svc, src, _ := appWithEvents(t, cfg)

	return svc, src
}

func appWithEvents(t *testing.T, cfg string) (*Service, *fakeSource, *recorder) {
	t.Helper()

	svc, src, rec := portfolio(t, `{"alice": {"repositories": {"app": {`+cfg+`}}}}`)
	src.add("alice", "app", map[string]string{"go.mod": goMod("github.com/alice/app")})

	return svc, src, rec
}

// issueEvents are the issue events recorded, as "kind issue: title".
func issueEvents(rec *recorder) []string {
	var got []string

	for _, ev := range rec.events {
		if ev.Kind == event.IssueFiled || ev.Kind == event.IssueClosed {
			got = append(got, string(ev.Kind)+" "+ev.Issue+": "+ev.Title)
		}
	}

	return got
}

func labelNames(issue *github.Issue) []string {
	var names []string
	for _, l := range issue.Labels {
		names = append(names, l.GetName())
	}

	return names
}

// Tests failing on main are filed once, and the open issue is brought up to
// date by every run that finds them still failing.
func TestFailingTestsOnMainAreFiledOnce(t *testing.T) {
	svc, src := app(t, "")

	for _, out := range []string{failingOutput, strings.Replace(failingOutput, "boom", "boom again", 1)} {
		src.coverErrs["alice/app"] = []error{testsFail(out)}

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	issues := src.issues["alice/app"]
	if len(issues) != 1 {
		t.Fatalf("filed %d issues over two runs, want 1", len(issues))
	}

	issue := issues[0]
	if got := issue.GetTitle(); got != "Tests fail on main: TestBad" {
		t.Errorf("title = %q", got)
	}

	if got, want := labelNames(issue), []string{"devtool", "failing on main"}; !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}

	for _, want := range []string{
		"<!-- devtool:test-failure ", "`main` itself is broken", "- `TestBad`", "boom again",
		testCommand, "`-shuffle=1794492933930643719`", "make test-race", "AGENTS.md",
	} {
		if !strings.Contains(issue.GetBody(), want) {
			t.Errorf("the issue lacks %q:\n%s", want, issue.GetBody())
		}
	}
}

// Tests a task's change breaks are filed against that task, with the change,
// and labelled by whose task it was and whether the build broke.
func TestATaskThatBreaksTheTestsIsFiledWithItsChange(t *testing.T) {
	for _, tc := range []struct {
		task, out, label, title string
	}{
		{"write go.sum", failingOutput, "devtool breaks tests", `Tests fail after "write go.sum": TestBad`},
		{updateDependencies, brokenOutput, "dependency update breaks build", `Build fails after "update dependencies": example.com/app/b`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			svc, src := app(t, "")

			src.tasks["alice/app"] = func(r *fakeRepo) []engine.Task {
				change := writeTask(r, "go.sum")
				change.Name = tc.task

				return []engine.Task{writeTask(r, "NOTES"), change}
			}
			// The suite passes before any change, fails once both tasks committed,
			// and passes on the first task's commit, so the second is blamed.
			src.coverErrs["alice/app"] = []error{nil, testsFail(tc.out), nil}

			if err := svc.Run(t.Context()); err != nil {
				t.Fatal(err)
			}

			issues := src.issues["alice/app"]
			if len(issues) != 1 {
				t.Fatalf("filed %d issues, want 1", len(issues))
			}

			issue := issues[0]
			if issue.GetTitle() != tc.title {
				t.Errorf("title = %q, want %q", issue.GetTitle(), tc.title)
			}

			if got, want := labelNames(issue), []string{"devtool", tc.label}; !slices.Equal(got, want) {
				t.Errorf("labels = %v, want %v", got, want)
			}

			for _, want := range []string{"**" + tc.task + "**", "changed: go.sum", "**write NOTES**", tc.out} {
				if !strings.Contains(issue.GetBody(), want) {
					t.Errorf("the issue lacks %q:\n%s", want, issue.GetBody())
				}
			}
		})
	}
}

// A build broken by a dependency update, as a maintained run of lso reported
// it in Telegram, names the package that does not compile, not the nineteen
// that import it.
func TestABrokenBuildNamesThePackageThatDoesNotCompile(t *testing.T) {
	text, err := os.ReadFile(filepath.Join("testdata", "lso-build-failure.txt"))
	if err != nil {
		t.Fatal(err)
	}

	head, rest, _ := strings.Cut(strings.TrimSuffix(string(text), "\n"), "\ncommand ")
	task, changes, _ := strings.Cut(head, failedAfterChanges)
	out := strings.TrimSuffix(rest[strings.Index(rest, "\n")+1:], "\nexit status 1")

	failure := fmt.Errorf("%s%s%s\n%w", task, failedAfterChanges, changes, testsFail(out))
	if failure.Error() != strings.TrimSuffix(string(text), "\n") {
		t.Fatalf("the error rebuilt from the message reads differently:\n%s", failure)
	}

	r, ok, err := reportOf(event.Result{Err: failure}, engine.Spec{}, facts{Owner: "MarkRosemaker", Name: "lso"})
	if err != nil || !ok {
		t.Fatalf("reportOf = %v, %v", ok, err)
	}

	if want := `Build fails after "update dependencies": internal/handler`; r.title != want {
		t.Errorf("title = %q, want %q", r.title, want)
	}

	if r.label != depsBreakBuild {
		t.Errorf("label = %q, want %q", r.label.name, depsBreakBuild.name)
	}

	for _, want := range []string{
		"failing to build", "- `github.com/MarkRosemaker/lso/internal/handler`\n\nOnly",
		"mismatched types civil.Date and untyped nil", "golang.org/x/crypto v0.58.0 => v0.59.0",
	} {
		if !strings.Contains(r.body, want) {
			t.Errorf("the issue lacks %q:\n%s", want, r.body)
		}
	}
}

// Coverage fallen below the floor is filed, with the figures.
func TestCoverageBelowTheFloorIsFiled(t *testing.T) {
	svc, src := app(t, `"coverage": 85`)
	src.coverage["alice/app"] = 70

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	issues := src.issues["alice/app"]
	if len(issues) != 1 {
		t.Fatalf("filed %d issues, want 1", len(issues))
	}

	issue := issues[0]
	if want := "Coverage fell below 80%: 85.0% → 70.0%"; issue.GetTitle() != want {
		t.Errorf("title = %q, want %q", issue.GetTitle(), want)
	}

	if got, want := labelNames(issue), []string{"devtool", "coverage"}; !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}

	for _, want := range []string{"<!-- devtool:coverage fell -->", "from 85.0% to 70.0%", "make cover", "-coverpkg=./..."} {
		if !strings.Contains(issue.GetBody(), want) {
			t.Errorf("the issue lacks %q:\n%s", want, issue.GetBody())
		}
	}
}

// A run that succeeds files nothing.
func TestSuccessIsNotFiled(t *testing.T) {
	if _, ok, _ := reportOf(event.Result{}, engine.Spec{}, facts{}); ok {
		t.Error("a run that succeeded was filed")
	}
}

// hugoFails is a build of a Hugo module failing in a temporary directory of
// its own, as every run's does, saying more on some runs than on others.
func hugoFails(dir, more string) error {
	return ghrepo.ExecError{
		Cmd: "hugo --source /tmp/hugorepo-" + dir + "/repo/exampleSite --gc --minify",
		Out: more + "ERROR failed to load modules: fatal: Authentication failed for 'https://github.com/faetools/module-social/'",
		Err: errors.New("exit status 1"),
	}
}

// Every other failure is filed too, as one issue however it varies, and
// closed once a run succeeds.
func TestEveryOtherFailureIsFiled(t *testing.T) {
	for _, err := range []error{
		errors.New("pushing: rejected"),
		fmt.Errorf("testing before any changes: %w", errors.New("no go.mod")),
		ghrepo.ExecError{Cmd: "go mod tidy", Err: errors.New("exit status 1")},
		fmt.Errorf("testing before any changes: %w", hugoFails("2019592697", "")),
	} {
		r, ok, _ := reportOf(event.Result{Err: err}, engine.Spec{}, facts{})
		if !ok {
			t.Errorf("%v was not filed", err)
			continue
		}

		if r.label != runFails || !strings.Contains(r.body, "<!-- devtool:failure ") {
			t.Errorf("%v was filed as %q with %q", err, r.label.name, r.body)
		}
	}

	svc, src, rec := appWithEvents(t, "")

	for i, more := range []string{"", "hugo: collected modules in 721 ms\n"} {
		src.coverErrs["alice/app"] = []error{hugoFails(strconv.Itoa(483267741+i), more)}

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}

		// An issue an earlier devtool filed is found as well.
		if i == 0 {
			old := strings.Replace(src.issues["alice/app"][0].GetBody(), "devtool:failure", "devtool:failure 91a94887a11382a2", 1)
			src.issues["alice/app"][0].Body = &old
		}
	}

	issues := src.issues["alice/app"]
	if len(issues) != 1 {
		t.Fatalf("filed %d issues over two runs, want 1", len(issues))
	}

	issue := issues[0]
	if got, want := labelNames(issue), []string{"devtool", "run fails"}; !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}

	if title := issue.GetTitle(); title != "Maintained run fails: testing before any changes: hugo fails" {
		t.Errorf("title = %q", title)
	}

	if !strings.Contains(issue.GetBody(), "collected modules") {
		t.Errorf("the issue lacks the error:\n%s", issue.GetBody())
	}

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if issue.GetState() != "closed" {
		t.Fatal("the issue stayed open once the run succeeded")
	}

	if got := issueEvents(rec); len(got) != 3 || !strings.HasPrefix(got[2], "issue_closed ") {
		t.Errorf("events = %q", got)
	}

	if comment := src.comments["https://github.com/alice/app/issues/1"]; !strings.Contains(comment, "found that the run succeeds") {
		t.Errorf("closed with %q", comment)
	}
}

// A title quotes no more than the start of a long error.
func TestALongTitleIsShortened(t *testing.T) {
	f := runFailure{Error: strings.Repeat("x", 2*maxTitleError)}
	if title := f.title(); !strings.HasSuffix(title, "…") || utf8.RuneCountInString(title) != len("Maintained run fails: ")+maxTitleError {
		t.Errorf("title = %q", title)
	}
}

// An error too long for an issue is shortened to fit.
func TestALongFailureIsShortened(t *testing.T) {
	r, _, err := reportOf(event.Result{Err: errors.New(strings.Repeat("x\n", maxIssueBody))}, engine.Spec{}, facts{})
	if err != nil {
		t.Fatal(err)
	}

	if n := utf8.RuneCountInString(r.body); n > maxIssueBody {
		t.Errorf("the body is %d characters, over %d", n, maxIssueBody)
	}
}

// The marker names the failure, not the run: timings and seeds do not change it.
func TestTheMarkerIgnoresWhatVariesBetweenRuns(t *testing.T) {
	again := strings.NewReplacer("0.011s", "0.020s", "1794492933930643719", "42").Replace(failingOutput)

	a, _ := parseTestFailure(fmt.Errorf("testing before any changes: %w", testsFail(failingOutput)))
	b, _ := parseTestFailure(fmt.Errorf("testing before any changes: %w", testsFail(again)))

	if a.marker() != b.marker() {
		t.Errorf("the same failure reads as two: %s and %s", a.marker(), b.marker())
	}
}

// Failing tests on main are filed and told, and refreshed while they fail; a
// run that finds them passing leaves the issue open, since a test failing now
// and then passes too.
func TestAFailureOnMainStaysOpen(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")

	for _, fails := range []bool{true, true, false} {
		if fails {
			src.coverErrs["alice/app"] = []error{testsFail(failingOutput)}
		}

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	const url = "https://github.com/alice/app/issues/1"

	want := []string{
		"issue_filed " + url + ": Tests fail on main: TestBad",
		"issue_filed " + url + ": Tests fail on main: TestBad",
	}
	if got := issueEvents(rec); !slices.Equal(got, want) {
		t.Errorf("events = %q\nwant %q", got, want)
	}

	if state := src.issues["alice/app"][0].GetState(); state != "open" {
		t.Errorf("the issue is %s after a passing run, want open", state)
	}
}

// A build that failed on main fails every time, so the first run that finds it
// building closes its issue, with a comment, as it did not for logutil once
// the disk its run filled was cleared.
func TestABuildFailureOnMainIsClosedOnceItBuilds(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")

	for _, fails := range []bool{true, false} {
		if fails {
			src.coverErrs["alice/app"] = []error{testsFail(brokenOutput)}
		}

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	const url = "https://github.com/alice/app/issues/1"

	want := []string{
		"issue_filed " + url + ": Build fails on main: example.com/app/b",
		"issue_closed " + url + ": Build fails on main: example.com/app/b",
	}
	if got := issueEvents(rec); !slices.Equal(got, want) {
		t.Errorf("events = %q\nwant %q", got, want)
	}

	if comment := src.comments[url]; !strings.Contains(comment, "Fixed: devtool v1.0.0 found that `main` builds and its tests pass at") {
		t.Errorf("closed with %q", comment)
	}

	if body := src.issues["alice/app"][0].GetBody(); !strings.Contains(body, "devtool closes it, with a comment,\n  on the first run that finds `main` building") {
		t.Errorf("the issue does not say devtool closes it:\n%s", body)
	}
}

// brokenChange is a task whose change the tests reject on the first run: it
// passes before any change, and fails after the change.
func brokenChange(src *fakeSource) {
	src.tasks["alice/app"] = func(r *fakeRepo) []engine.Task {
		return []engine.Task{writeTask(r, "go.sum")}
	}
	src.coverErrs["alice/app"] = []error{nil, testsFail(failingOutput)}
}

// The tests a task's change broke are closed for, with a comment, and told,
// on the run whose change goes in.
func TestABrokenChangeIsClosedOnceItGoesIn(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")
	brokenChange(src)

	for range 2 {
		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	issue := src.issues["alice/app"][0]
	if issue.GetState() != "closed" {
		t.Fatal("the issue stayed open once the change went in")
	}

	const url = "https://github.com/alice/app/issues/1"

	want := []string{
		"issue_filed " + url + `: Tests fail after "write go.sum": TestBad`,
		"issue_closed " + url + `: Tests fail after "write go.sum": TestBad`,
	}
	if got := issueEvents(rec); !slices.Equal(got, want) {
		t.Errorf("events = %q\nwant %q", got, want)
	}

	if comment := src.comments[url]; !strings.Contains(comment, "Fixed: devtool v1.0.0 found that the change goes in, "+
		"with the build and the tests passing at") {
		t.Errorf("closed with %q", comment)
	}
}

// Coverage that slipped stays reported while it is below the floor, though no
// run fails over it again, and is closed once it is back.
func TestCoverageIsClosedOnlyOnceBackAtTheFloor(t *testing.T) {
	svc, src := app(t, `"coverage": 85`)

	for i, cov := range []float64{70, 75, 82} {
		src.coverage["alice/app"] = cov
		// Coverage moves with the code, which a run as the last left it does not test again.
		src.onPull["alice/app"] = func() { landCode(t, src.repo("alice/app"), i) }

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}

		issues := src.issues["alice/app"]
		if len(issues) != 1 {
			t.Fatalf("at %v%%, %d issues, want 1", cov, len(issues))
		}

		if want := map[bool]string{true: "closed", false: "open"}[cov >= 80]; issues[0].GetState() != want {
			t.Errorf("at %v%%, the issue is %s, want %s", cov, issues[0].GetState(), want)
		}
	}

	if comment := src.comments["https://github.com/alice/app/issues/1"]; !strings.Contains(comment, "coverage is 82.0%, back at the 80% floor") {
		t.Errorf("closed with %q", comment)
	}
}

// A run that fails for another reason shows nothing fixed, and closes nothing.
func TestAnUnrelatedFailureClosesNothing(t *testing.T) {
	svc, src := app(t, "")
	brokenChange(src)

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	// The change goes in now, but a later task fails: that is filed on its own.
	src.tasks["alice/app"] = func(r *fakeRepo) []engine.Task {
		return []engine.Task{
			writeTask(r, "go.sum"),
			{Name: "go vet", Run: func(context.Context) error { return errors.New("vet: bad") }},
		}
	}

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if state := src.issues["alice/app"][0].GetState(); state != "open" {
		t.Errorf("the issue is %s after a run that failed otherwise, want open", state)
	}
}
