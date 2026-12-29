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
	"github.com/MarkRosemaker/hugorepo"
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

// npmFails is the install of an example site's npm packages failing, as a build of it begins.
func npmFails(dir, more string) error {
	return ghrepo.ExecError{
		Cmd: "npm ci --prefix /tmp/hugorepo-" + dir + "/repo/exampleSite --no-audit --no-fund",
		Out: more + "npm ERR! code E403",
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
		fmt.Errorf("testing before any changes: %w", npmFails("2019592697", "")),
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

	for i, more := range []string{"", "npm http fetch GET 403 in 721ms\n"} {
		src.coverErrs["alice/app"] = []error{npmFails(strconv.Itoa(483267741+i), more)}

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

	if title := issue.GetTitle(); title != "Maintained run fails: testing before any changes: npm fails" {
		t.Errorf("title = %q", title)
	}

	if !strings.Contains(issue.GetBody(), "http fetch") {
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

// siteFails is a strict build of an example site failing over a template and
// a call Hugo has deprecated, in the copy under dir.
func siteFails(dir string) error {
	return ghrepo.ExecError{
		Cmd: "hugo --source /tmp/hugorepo-" + dir + "/repo/exampleSite --gc --minify --panicOnWarning",
		Out: `WARN  deprecated: .Site.Data was deprecated in Hugo v0.156.0 and will be removed in a future release. Use hugo.Data instead.` + "\n" +
			`ERROR render of "/" failed: "/tmp/hugorepo-` + dir + `/repo/layouts/partials/x.html:5:3": execute of template failed` + "\n" +
			`ERROR render of "/about/" failed: "/tmp/hugorepo-` + dir + `/repo/layouts/partials/x.html:5:3": execute of template failed`,
		Err: errors.New("exit status 1"),
	}
}

// A failing build of a Hugo repository's example site is filed as a build
// failure of its own: what its warnings and errors name, the lines themselves,
// what the repairs left where the run tried them, and how to build it again.
func TestAFailingSiteBuildIsFiledWithItsWarnings(t *testing.T) {
	const names = "layouts/partials/x.html, .Site.Data"

	for _, tc := range []struct {
		name         string
		err          error
		label        label
		title        string
		want, unwant []string
	}{
		{
			name: "on main, unrepaired",
			err: fmt.Errorf("testing before any changes: %w\n\n%w",
				siteFails("1"), fmt.Errorf("after hugo fix, still failing: %w", siteFails("2"))),
			label: failingOnMain,
			title: buildFailsOnMain + ": " + names,
			want: []string{
				"example site failing to\nbuild on `main`", "- `layouts/partials/x.html`\n- `.Site.Data`\n",
				"Use hugo.Data instead.", "## What the repairs left", "after hugo fix, still failing",
				"`devtool hugo test`", "on the first run that finds `main` building",
			},
			unwant: []string{"make test-race", "-shuffle", "## The change that broke it"},
		},
		{
			name:   "on main, with nothing to repair",
			err:    fmt.Errorf("testing before any changes: %w", siteFails("1")),
			label:  failingOnMain,
			title:  buildFailsOnMain + ": " + names,
			unwant: []string{"## What the repairs left"},
		},
		{
			name:   "after a dependency update",
			err:    fmt.Errorf("%s%schanged: go.mod\n%w", updateDependencies, failedAfterChanges, siteFails("1")),
			label:  depsBreakBuild,
			title:  `Build fails after "update dependencies": ` + names,
			want:   []string{"## The change that broke it", "changed: go.mod", "with the build passing"},
			unwant: []string{"## What the repairs left"},
		},
		{
			name:  "naming nothing",
			err:   fmt.Errorf("testing before any changes: %w", hugoFails("1", "")),
			label: failingOnMain,
			title: buildFailsOnMain + ": the example site",
			want:  []string{"Authentication failed"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok, err := reportOf(event.Result{Err: tc.err}, engine.Spec{}, facts{Owner: "alice", Name: "site"})
			if err != nil || !ok {
				t.Fatalf("reportOf = %v, %v", ok, err)
			}

			if r.label != tc.label || r.title != tc.title {
				t.Errorf("filed %q as %q, want %q as %q", r.title, r.label.name, tc.title, tc.label.name)
			}

			for _, want := range tc.want {
				if !strings.Contains(r.body, want) {
					t.Errorf("the issue lacks %q:\n%s", want, r.body)
				}
			}

			for _, unwant := range tc.unwant {
				if strings.Contains(r.body, unwant) {
					t.Errorf("the issue has %q:\n%s", unwant, r.body)
				}
			}
		})
	}
}

// The same failing build is the same issue, wherever the run copied the repository to.
func TestASiteBuildsMarkerIgnoresWhereItWasBuilt(t *testing.T) {
	for _, fails := range []func(string) error{siteFails, func(dir string) error { return hugoFails(dir, "") }} {
		var markers []string

		for _, dir := range []string{"1234", "98765"} {
			f, ok := parseTestFailure(fmt.Errorf("testing before any changes: %w", fails(dir)))
			if !ok {
				t.Fatal("a failing site build was not read as one")
			}

			markers = append(markers, f.marker())
		}

		if markers[0] != markers[1] {
			t.Errorf("markers = %v, want one", markers)
		}
	}
}

// pagesDiffer is pages of the example site and of a golden test differing
// from their golden output, the first page's golden line holding line.
func pagesDiffer(line string) error {
	return hugorepo.GoldenError{Diffs: []string{
		`exampleSite/golden/index.html: line 17 is "<p>` + line + `</p>", the build wrote "<p>changed</p>"`,
		"exampleSite/golden/docs/index.html: no longer built",
		`testdata/callout.txtar: golden/index.html: line 3 is "<div>", the build wrote "<section>"`,
		"testdata/callout.txtar: golden/about/index.html: built, but not in the golden output",
	}}
}

// differingPages is what an issue about pagesDiffer names.
const differingPages = "index.html, docs/index.html, testdata/callout.txtar"

// Pages that differ from their golden output are filed as an issue of their
// own: the pages, each one's first differing line, what the repairs left
// where the run tried them, how to see the whole difference, and when to
// write the golden output rather than fix the cause.
func TestGoldenOutputThatDiffersIsFiledWithItsPages(t *testing.T) {
	for _, tc := range []struct {
		name         string
		err          error
		label        label
		title        string
		want, unwant []string
	}{
		{
			name: "on main, unrepaired",
			err: fmt.Errorf("testing before any changes: %w\n\n%w",
				pagesDiffer("a"), fmt.Errorf("after update dependencies, still failing: %w", pagesDiffer("b"))),
			label: failingOnMain,
			title: goldenDiffersOnMain + ": " + differingPages,
			want: []string{
				"differing from\ntheir golden output on `main`",
				"- `index.html`\n- `docs/index.html`\n- `testdata/callout.txtar`\n",
				`exampleSite/golden/index.html: line 17 is "<p>a</p>", the build wrote "<p>changed</p>"`,
				"## What the repairs left", "after update dependencies, still failing",
				"on a branch from that commit, run `make golden`", "such as a template changed on purpose:",
				"on the first run that finds `main` rendering its golden output",
			},
			unwant: []string{"make deps", "## The change that changed them", "-shuffle", "devtool hugo test"},
		},
		{
			name:   "on main, with nothing to repair",
			err:    fmt.Errorf("testing before any changes: %w", pagesDiffer("a")),
			label:  failingOnMain,
			title:  goldenDiffersOnMain + ": " + differingPages,
			unwant: []string{"## What the repairs left"},
		},
		{
			name:  "after a dependency update",
			err:   fmt.Errorf("%s%schanged: go.mod\n%w", updateDependencies, failedAfterChanges, pagesDiffer("a")),
			label: depsBreakTests,
			title: `Golden output differs after "update dependencies": ` + differingPages,
			want: []string{
				"run `make deps`, which\n  makes the update the run made, then run `make golden`",
				"such as a module's new release changing its markup on purpose:",
				"`make golden` wrote, with the update, in a pull", "in the module whose update changed",
				"## The change that changed them", "changed: go.mod", "whose change goes in with the test passing",
			},
			unwant: []string{"## What the repairs left"},
		},
		{
			name:   "after a devtool task",
			err:    fmt.Errorf("%s%schanged: hugo.yaml\n%w", "devtool update", failedAfterChanges, pagesDiffer("a")),
			label:  toolBreaksTests,
			title:  `Golden output differs after "devtool update": ` + differingPages,
			want:   []string{"make the change below, then run `make golden`", "changed: hugo.yaml"},
			unwant: []string{"make deps", "with the update,"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok, err := reportOf(event.Result{Err: tc.err}, engine.Spec{}, facts{Owner: "alice", Name: "site"})
			if err != nil || !ok {
				t.Fatalf("reportOf = %v, %v", ok, err)
			}

			if r.label != tc.label || r.title != tc.title {
				t.Errorf("filed %q as %q, want %q as %q", r.title, r.label.name, tc.title, tc.label.name)
			}

			for _, want := range tc.want {
				if !strings.Contains(r.body, want) {
					t.Errorf("the issue lacks %q:\n%s", want, r.body)
				}
			}

			for _, unwant := range tc.unwant {
				if strings.Contains(r.body, unwant) {
					t.Errorf("the issue has %q:\n%s", unwant, r.body)
				}
			}
		})
	}
}

// The same pages differing is the same issue, whatever their lines say, and
// other pages differing is another.
func TestTheGoldenMarkerFollowsThePages(t *testing.T) {
	marker := func(err error) string {
		t.Helper()

		f, ok := parseTestFailure(fmt.Errorf("testing before any changes: %w", err))
		if !ok {
			t.Fatal("pages that differ from their golden output were not read as a failing test")
		}

		return f.marker()
	}

	if a, b := marker(pagesDiffer("a")), marker(pagesDiffer("b")); a != b {
		t.Errorf("the same pages have the markers %q and %q", a, b)
	}

	other := hugorepo.GoldenError{Diffs: []string{"exampleSite/golden/index.html: no longer built"}}
	if marker(pagesDiffer("a")) == marker(other) {
		t.Error("other pages have the same marker")
	}
}

// Golden output is built to be the same every time, so pages that differed
// on main differ every run until they are fixed, as a build failing does, and
// the first run that finds them matching closes the issue, with a comment.
func TestGoldenOutputOnMainIsClosedOnceItMatches(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")

	for _, differs := range []bool{true, false} {
		if differs {
			src.coverErrs["alice/app"] = []error{pagesDiffer("a")}
		}

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	const url = "https://github.com/alice/app/issues/1"

	want := []string{
		"issue_filed " + url + ": " + goldenDiffersOnMain + ": " + differingPages,
		"issue_closed " + url + ": " + goldenDiffersOnMain + ": " + differingPages,
	}
	if got := issueEvents(rec); !slices.Equal(got, want) {
		t.Errorf("events = %q\nwant %q", got, want)
	}

	if comment := src.comments[url]; !strings.Contains(comment, "Fixed: devtool v1.0.0 found that `main` renders its golden output at") {
		t.Errorf("closed with %q", comment)
	}
}

// tracking gives the clone at dir a main that tracks GitHub's, as a pull
// leaves it, and returns the commit both are at.
func tracking(t *testing.T, dir string) string {
	t.Helper()

	gitRun(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	gitRun(t, dir, "branch", "--quiet", "--set-upstream-to=origin/main", "main")

	return gitRun(t, dir, "rev-parse", "HEAD")
}

// A failure found on a main that moved during the run is left to the next
// run, which tests the commit there now: a fix may have merged meanwhile, as
// lso's did while a run failed without it. One found on the main still there
// is filed, and so is one where it cannot be asked where main is now, or
// the commit the run tested is not known.
func TestAFailureOnAMainThatMovedIsLeftToTheNextRun(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")
	dir := filepath.Join(src.base, "alice", "app")
	tested := tracking(t, dir)
	moved := strings.Repeat("f", 40)

	for _, c := range []struct {
		name      string
		tip       string
		err       error
		untracked bool
		filed     bool
	}{
		{name: "main moved", tip: moved},
		{name: "main is where it was", tip: tested, filed: true},
		{name: "main cannot be asked", err: errors.New("connection refused"), filed: true},
		// Last, as it leaves the clone tracking nothing.
		{name: "the commit tested is not known", tip: moved, untracked: true, filed: true},
	} {
		if c.untracked {
			gitRun(t, dir, "branch", "--unset-upstream", "main")
		}

		src.issues["alice/app"] = nil
		src.tips["alice/app"], src.tipErr["alice/app"] = c.tip, c.err
		src.coverErrs["alice/app"] = []error{testsFail(failingOutput)}

		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}

		issues := src.issues["alice/app"]
		if filed := len(issues) == 1; filed != c.filed || len(issues) > 1 {
			t.Errorf("%s: filed %d issues, want filed %t", c.name, len(issues), c.filed)
			continue
		}

		if c.filed && !c.untracked && !strings.Contains(issues[0].GetBody(), "/commit/"+tested+")") {
			t.Errorf("%s: the issue does not name %s, the commit tested:\n%s", c.name, tested, issues[0].GetBody())
		}
	}

	if got := issueEvents(rec); len(got) != 3 {
		t.Errorf("issue events = %q, want the three filed", got)
	}
}
