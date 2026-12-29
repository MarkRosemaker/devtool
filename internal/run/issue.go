package run

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"text/template"
	"time"
	"unicode/utf8"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/ghrepo"
	"github.com/MarkRosemaker/hugorepo"
	"github.com/google/go-github/v80/github"
)

// label is a label devtool puts on the issues it files, created in a
// repository the first time an issue there needs it.
type label struct{ name, color, description string }

// reported is on every issue devtool files, so a person can list them all.
var reported = label{"devtool", "5319e7", "Reported by a maintained devtool run"}

// The labels that say what an issue is about, one to each.
var (
	coverageLabel   = label{"coverage", "fbca04", "Test coverage is below the floor"}
	failingOnMain   = label{"failing on main", "b60205", "The build or the tests fail on main, before any change"}
	depsBreakBuild  = label{"dependency update breaks build", "d93f0b", "Updating dependencies breaks the build"}
	depsBreakTests  = label{"dependency update breaks tests", "d93f0b", "Updating dependencies breaks the tests"}
	toolBreaksBuild = label{"devtool breaks build", "1d76db", "A devtool task breaks the build"}
	toolBreaksTests = label{"devtool breaks tests", "1d76db", "A devtool task breaks the tests"}
	runFails        = label{"run fails", "e99695", "A maintained devtool run fails"}
)

// updateDependencies is the task that moves dependencies; every other task is
// devtool's own.
const updateDependencies = "update dependencies"

// report is an issue a maintained run files on a repository: what it is about,
// the comment that identifies it, and what it says.
type report struct {
	label       label
	marker      string
	title, body string
}

// facts is what an issue says about the run that found the problem.
type facts struct {
	Owner, Name                      string
	Commit, GoVersion, Version, Time string
}

// ShortCommit is the commit as GitHub abbreviates it.
func (f facts) ShortCommit() string { return f.Commit[:min(len(f.Commit), 12)] }

// testFailure is a repository's tests failing in a maintained run: its Go
// tests, the build of a Hugo repository's example site, or what that
// renders differing from its golden output.
type testFailure struct {
	facts

	// Site marks a failing build of a Hugo repository's example site.
	Site bool

	// Golden marks pages of a Hugo repository differing from their golden
	// output, which Failing names and Output describes.
	Golden bool

	// Task is the task whose change broke the tests, and Changes what it
	// changed. Task is empty where the tests failed on main, before any change.
	Task, Changes string

	// Command is the go test command, Output what it said about what failed,
	// Failing the tests that failed (their packages where none is named), and
	// Seed the shuffle seed that ordered them.
	Command, Output string
	Failing         []string
	Seed            string

	// Unpushed are what the run committed, none of it pushed because the tests failed.
	Unpushed []string

	// Unrepaired is why the repairs the run tried on main did not cure it,
	// empty where it tried none.
	Unrepaired string

	Marker string
}

// The engine's words for the two places a test run fails: on main, before any
// task, and after a task changed something.
const (
	failedBeforeChanges = "testing before any changes: "
	failedAfterChanges  = ": testing after changes:\n"
)

// parseTestFailure reads err as the engine reports a failing test run; ok is
// false for any other failure.
func parseTestFailure(err error) (testFailure, bool) {
	if golden, ok := errors.AsType[hugorepo.GoldenError](err); ok {
		f := testFailure{Golden: true, Output: golden.Error(), Failing: goldenPages(golden.Diffs)}
		if !f.locate(err.Error(), golden.Error()) {
			return testFailure{}, false
		}

		return f, true
	}

	exec, ok := errors.AsType[ghrepo.ExecError](err)
	if !ok {
		return testFailure{}, false
	}

	f := testFailure{Command: exec.Cmd, Output: strings.TrimSpace(exec.Out)}

	switch {
	case strings.HasPrefix(exec.Cmd, "go test"):
	case strings.HasPrefix(exec.Cmd, "hugo "):
		f.Site = true
	default:
		return testFailure{}, false
	}

	if !f.locate(err.Error(), exec.Error()) {
		return testFailure{}, false
	}

	if f.Site {
		f.Failing = failingInSite(f.Output)

		return f, true
	}

	f.Failing = failingTests(f.Output)

	if m := shuffleSeed.FindStringSubmatch(f.Output); m != nil {
		f.Seed = m[1]
	}

	return f, true
}

// locate reads from msg, the engine's error, where the tests failed: on
// main, with why the repairs the engine tried did not cure it, or after a
// task, with its change. failure is the test run's own error, which msg
// holds.
func (f *testFailure) locate(msg, failure string) bool {
	if strings.HasPrefix(msg, failedBeforeChanges) {
		_, f.Unrepaired, _ = strings.Cut(msg, failure+"\n\n")

		return true
	}

	before, after, ok := strings.Cut(msg, failedAfterChanges)
	if !ok {
		return false
	}

	f.Task = before
	f.Changes, _, _ = strings.Cut(after, "\n"+failure)

	return true
}

// goldenPages names the pages that differ from their golden output, each
// once: the example site's by its path in the golden output, and a golden
// test's by its archive.
func goldenPages(diffs []string) []string {
	var names []string

	for _, d := range diffs {
		name, _, _ := strings.Cut(d, ": ")
		if name = strings.TrimPrefix(name, hugorepo.GoldenDir+"/"); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}

	return names
}

var (
	failedTest    = regexp.MustCompile(`(?m)^\s*--- FAIL: (\S+)`)
	brokenPackage = regexp.MustCompile(`(?m)^# (\S+)`)
	failedPackage = regexp.MustCompile(`(?m)^FAIL[ \t]+(\S+)`)
	failedBuild   = regexp.MustCompile(`\[(build|setup) failed\]`)
	shuffleSeed   = regexp.MustCompile(`(?m)^-test\.shuffle (\d+)`)
	digits        = regexp.MustCompile(`\d+`)
)

// failingTests names what failed: the tests; where none is named, the
// packages that do not compile, rather than every package that imports them;
// failing those, the packages that failed.
func failingTests(out string) []string {
	var names []string

	for _, re := range []*regexp.Regexp{failedTest, brokenPackage, failedPackage} {
		for _, m := range re.FindAllStringSubmatch(out, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}

		if len(names) > 0 {
			return names
		}
	}

	return nil
}

var (
	// siteFile is a file of the repository a Hugo build names, in the copy
	// it builds, whose directory differs every run.
	siteFile = regexp.MustCompile(`/repo/([^"\s:]+):\d+`)
	// deprecated is a call Hugo has deprecated.
	deprecated = regexp.MustCompile(`deprecated: (\S+) was deprecated`)
)

// failingInSite names what a Hugo build failed over: the repository's files
// its warnings and errors name, then the deprecated calls they name.
func failingInSite(out string) []string {
	var names []string

	for _, re := range []*regexp.Regexp{siteFile, deprecated} {
		for _, m := range re.FindAllStringSubmatch(out, -1) {
			if !slices.Contains(names, m[1]) {
				names = append(names, m[1])
			}
		}
	}

	return names
}

// Build reports whether a package or the site failed to build, rather than
// the tests.
func (f testFailure) Build() bool { return f.Site || failedBuild.MatchString(f.Output) }

// label is what the failure is about: main itself, or the task that broke
// the build or the tests.
func (f testFailure) label() label {
	build := f.Build()

	switch {
	case f.Task == "":
		return failingOnMain
	case f.Task == updateDependencies && build:
		return depsBreakBuild
	case f.Task == updateDependencies:
		return depsBreakTests
	case build:
		return toolBreaksBuild
	default:
		return toolBreaksTests
	}
}

// marker identifies the failure in its issue, so a later run finds the issue
// rather than filing another: where the tests failed, and which, none of which
// a timing or a line number changes.
func (f testFailure) marker() string {
	what := slices.Sorted(slices.Values(f.Failing))
	if len(what) == 0 {
		what = []string{digits.ReplaceAllString(f.Output, "")}
	}

	sum := sha256.Sum256([]byte(strings.Join(append([]string{f.Task}, what...), "\n")))

	return "devtool:test-failure " + hex.EncodeToString(sum[:8])
}

// buildFailsOnMain begins the title of an issue about main failing to build,
// which tells it apart from one about main's tests failing.
const buildFailsOnMain = "Build fails on main"

// goldenDiffers begins the title of an issue about pages that differ from
// their golden output, and goldenDiffersOnMain one about main's.
const (
	goldenDiffers       = "Golden output differs"
	goldenDiffersOnMain = goldenDiffers + " on main"
)

// maxTitled is how many failing tests an issue's title names.
const maxTitled = 3

func (f testFailure) title() string {
	short := make([]string, 0, min(len(f.Failing), maxTitled))
	for _, name := range f.Failing[:cap(short)] {
		short = append(short, strings.TrimPrefix(name, "github.com/"+f.Owner+"/"+f.Name+"/"))
	}

	names := strings.Join(short, ", ")
	if more := len(f.Failing) - maxTitled; more > 0 {
		names += fmt.Sprintf(" and %d more", more)
	}

	switch {
	case names != "":
	case f.Site, f.Golden:
		names = "the example site"
	default:
		names = "the suite"
	}

	if f.Golden && f.Task == "" {
		return goldenDiffersOnMain + ": " + names
	}

	if f.Golden {
		return fmt.Sprintf("%s after %q: %s", goldenDiffers, f.Task, names)
	}

	if f.Task == "" && f.Build() {
		return buildFailsOnMain + ": " + names
	}

	what := "Tests fail"
	if f.Build() {
		what = "Build fails"
	}

	if f.Task == "" {
		return what + " on main: " + names
	}

	return fmt.Sprintf("%s after %q: %s", what, f.Task, names)
}

// coverageSlip is a repository's coverage below the floor a run holds it to:
// fallen below it in this run, or below what a public repository needs.
type coverageSlip struct {
	facts

	Floor, Prev, Coverage float64
	Public                bool

	Marker string
}

// parseCoverageSlip reads err as the engine reports coverage below a floor.
func parseCoverageSlip(err error, spec engine.Spec, res event.Result) (coverageSlip, bool) {
	c := coverageSlip{Prev: res.PrevCoverage, Coverage: res.Coverage}

	switch {
	case errors.Is(err, engine.ErrPublicCoverage):
		c.Public, c.Floor = true, spec.PublicCoverage
	case errors.Is(err, engine.ErrCoverageFell):
		c.Floor = spec.CoverageFloor
	default:
		return coverageSlip{}, false
	}

	return c, true
}

func (c coverageSlip) marker() string {
	if c.Public {
		return "devtool:coverage public"
	}

	return "devtool:coverage fell"
}

func (c coverageSlip) title() string {
	if c.Public {
		return fmt.Sprintf("Coverage is below the %g%% a public repository needs: %.1f%%", c.Floor, c.Coverage)
	}

	return fmt.Sprintf("Coverage fell below %g%%: %.1f%% → %.1f%%", c.Floor, c.Prev, c.Coverage)
}

// runFailure is any other failure of a maintained run.
type runFailure struct {
	facts

	Error    string
	Unpushed []string

	// Program is the command that failed, if one did.
	Program string

	Marker string
}

// marker is the same for every such failure: a run stops at its first, so a
// repository has one open at a time, and what one says varies between runs.
func (runFailure) marker() string { return "devtool:failure" }

// maxTitleError is how much of the error an issue's title quotes.
const maxTitleError = 100

func (f runFailure) title() string {
	line, _, _ := strings.Cut(f.Error, "\n")
	line = strings.TrimSuffix(strings.TrimSpace(line), ":")

	// A command's arguments say where it ran, which differs every run.
	if before, _, ok := strings.Cut(line, "command \""); ok && f.Program != "" {
		line = before + f.Program + " fails"
	}

	if utf8.RuneCountInString(line) > maxTitleError {
		line = string([]rune(line)[:maxTitleError-1]) + "…"
	}

	return "Maintained run fails: " + line
}

var (
	//go:embed issue_tests.md.tmpl
	testsIssueText string
	//go:embed issue_site.md.tmpl
	siteIssueText string
	//go:embed issue_golden.md.tmpl
	goldenIssueText string
	//go:embed issue_coverage.md.tmpl
	coverageIssueText string
	//go:embed issue_failure.md.tmpl
	failureIssueText string

	testsIssue    = template.Must(template.New("tests").Parse(testsIssueText))
	siteIssue     = template.Must(template.New("site").Parse(siteIssueText))
	goldenIssue   = template.Must(template.New("golden").Parse(goldenIssueText))
	coverageIssue = template.Must(template.New("coverage").Parse(coverageIssueText))
	failureIssue  = template.Must(template.New("failure").Parse(failureIssueText))
)

// reportOf is the issue a repository's result calls for: none where it
// succeeded, else one about its failing tests, its coverage below a floor, or
// whatever else failed.
func reportOf(res event.Result, spec engine.Spec, run facts) (report, bool, error) {
	if res.Err == nil {
		return report{}, false, nil
	}

	var (
		r    report
		tmpl *template.Template
		data any
	)

	if f, ok := parseTestFailure(res.Err); ok {
		f.facts, f.Unpushed = run, res.Commits
		f.Marker = f.marker()
		r, tmpl, data = report{label: f.label(), marker: f.Marker, title: f.title()}, testsIssue, f

		switch {
		case f.Site:
			tmpl = siteIssue
		case f.Golden:
			tmpl = goldenIssue
		}
	} else if c, ok := parseCoverageSlip(res.Err, spec, res); ok {
		c.facts = run
		c.Marker = c.marker()
		r, tmpl, data = report{label: coverageLabel, marker: c.Marker, title: c.title()}, coverageIssue, c
	} else {
		f := runFailure{facts: run, Error: strings.TrimSpace(res.Err.Error()), Unpushed: res.Commits}
		if exec, ok := errors.AsType[ghrepo.ExecError](res.Err); ok {
			f.Program, _, _ = strings.Cut(exec.Cmd, " ")
		}

		f.Marker = f.marker()
		r, tmpl, data = report{label: runFails, marker: f.Marker, title: f.title()}, failureIssue, f
	}

	var b bytes.Buffer
	if err := tmpl.Execute(&b, data); err != nil {
		return report{}, false, err
	}

	r.body = b.String()

	// GitHub refuses a body over its limit, so a test run that said too much
	// is shortened to what fits beside the rest of the issue.
	if f, ok := data.(testFailure); ok && utf8.RuneCountInString(r.body) > maxIssueBody {
		rest := utf8.RuneCountInString(r.body) - utf8.RuneCountInString(f.Output)
		f.Output = shortenOutput(f.Output, maxIssueBody-rest-issueBodySlack)

		b.Reset()

		if err := tmpl.Execute(&b, f); err != nil {
			return report{}, false, err
		}

		r.body = b.String()
	}

	if f, ok := data.(runFailure); ok && utf8.RuneCountInString(r.body) > maxIssueBody {
		rest := utf8.RuneCountInString(r.body) - utf8.RuneCountInString(f.Error)
		f.Error = shortenOutput(f.Error, maxIssueBody-rest-issueBodySlack)

		b.Reset()

		if err := tmpl.Execute(&b, f); err != nil {
			return report{}, false, err
		}

		r.body = b.String()
	}

	return r, true, nil
}

// issueBodySlack is room left under GitHub's limit, so an issue that only
// just fits is not refused over a character counted differently.
const issueBodySlack = 256

// reportIssues brings a repository's issues in line with its result: the
// problem it failed with filed, or the open issue about it refreshed, and the
// issues about problems the run found gone closed. Each is told to events, and
// none is the run's work, so a failure to report is logged rather than
// returned.
func (s *Service) reportIssues(ctx context.Context, u *unit, spec engine.Spec, res event.Result, events event.Emitter) {
	log := slog.With("repo", u.key())
	run := facts{Owner: u.owner, Name: u.name, Version: s.version, Time: time.Now().UTC().Format("2006-01-02 15:04 MST")}

	// Only where something is filed or closed: go version can be slow.
	once := sync.OnceFunc(func() {
		run.Commit = commandOutput(ctx, u.repo, "git", "rev-parse", "@{upstream}")
		run.GoVersion = commandOutput(ctx, u.repo, "go", "version")
	})

	if res.Err != nil {
		once()

		if tip := movedFrom(ctx, u.repo, run.Commit); tip != "" {
			log.InfoContext(ctx, "filed nothing: main moved during the run, and the next run tests it",
				"tested", run.Commit, "main", tip, "error", res.Err)
		} else if r, ok, err := reportOf(res, spec, run); err != nil {
			log.WarnContext(ctx, "could not write an issue", "error", err)
		} else if ok {
			issue, err := fileReport(ctx, u.repo, r)
			if err != nil {
				log.WarnContext(ctx, "could not file an issue", "title", r.title, "error", err)
			} else {
				event.Emit(events, event.Event{
					Kind: event.IssueFiled, Repo: u.key(), Issue: issue.GetHTMLURL(), Title: issue.GetTitle(),
				})
			}
		}
	}

	closed, err := closeFixed(ctx, u.repo, spec, res, func() facts { once(); return run })
	for _, issue := range closed {
		event.Emit(events, event.Event{
			Kind: event.IssueClosed, Repo: u.key(), Issue: issue.GetHTMLURL(), Title: issue.GetTitle(),
		})
	}

	if err != nil {
		log.WarnContext(ctx, "could not close the issues the run found fixed", "error", err)
	}
}

// movedFrom returns the commit repo's default branch is at on GitHub where it
// has moved on from tested, the commit the run found it at, and "" where it
// has not or either is not known. A failure the run found may be gone from
// the commit there now, as when a fix merges while the run that failed
// without it is under way: the run files nothing, and the next one, which
// tests the new commit, files what is left.
func movedFrom(ctx context.Context, repo maintainedRepo, tested string) string {
	if tested == unknown {
		return ""
	}

	tip, err := repo.tip(ctx)
	if err != nil {
		slog.WarnContext(ctx, "could not ask where main is now, so the failure is filed as found",
			"repo", repo.String(), "error", err)

		return ""
	}

	if tip == tested {
		return ""
	}

	return tip
}

// fileReport files r on repo, or refreshes the open issue it was filed as,
// and returns the issue.
func fileReport(ctx context.Context, repo maintainedRepo, r report) (*github.Issue, error) {
	for _, l := range []label{reported, r.label} {
		if err := repo.EnsureLabel(ctx, l.name, l.color, l.description); err != nil {
			return nil, fmt.Errorf("creating label %q: %w", l.name, err)
		}
	}

	open, err := repo.FindOpenIssue(ctx, r.marker, reported.name)
	if err != nil {
		return nil, fmt.Errorf("looking for the issue: %w", err)
	}

	if open != nil {
		issue, err := repo.EditIssue(ctx, open.GetNumber(), r.title, r.body)
		if err != nil {
			return nil, fmt.Errorf("refreshing %s: %w", open.GetHTMLURL(), err)
		}

		slog.InfoContext(ctx, "refreshed the issue", "repo", repo.String(), "issue", issue.GetHTMLURL())

		return issue, nil
	}

	issue, err := repo.CreateIssue(ctx, r.title, r.body, reported.name, r.label.name)
	if err != nil {
		return nil, err
	}

	slog.InfoContext(ctx, "filed an issue", "repo", repo.String(), "issue", issue.GetHTMLURL())

	return issue, nil
}

// closeFixed closes the open issues devtool filed whose problem the result
// shows gone, and returns them. A task's change that broke the build or the
// tests is tried again every run, so a run that succeeds, or fails only on
// coverage, measured after the tests, shows it gone in. So does a build that
// failed on main, golden output main differed from, and any other failure.
// Tests that failed on main are left for a person to close: one may fail now
// and then. Coverage that slipped is gone only once it is
// back at its floor,
// which a later run that succeeds does not show by itself, since coverage
// below the floor fails a run only when it falls there.
func closeFixed(ctx context.Context, repo maintainedRepo, spec engine.Spec, res event.Result, run func() facts) ([]*github.Issue, error) {
	if res.Err != nil && !errors.Is(res.Err, engine.ErrCoverageFell) && !errors.Is(res.Err, engine.ErrPublicCoverage) {
		return nil, nil
	}

	open, err := repo.OpenIssues(ctx, reported.name)
	if err != nil {
		return nil, fmt.Errorf("listing the open issues: %w", err)
	}

	var closed []*github.Issue

	for _, issue := range open {
		var why string

		switch body := issue.GetBody(); {
		case hasLabel(issue, failingOnMain.name):
			// One run passing is no proof for a test: one that fails on main
			// now and then would be closed and filed again without end. A
			// build that fails, fails every time, and so do pages that differ
			// from their golden output, which is built to be the same each time.
			switch title := issue.GetTitle(); {
			case strings.HasPrefix(title, buildFailsOnMain):
				why = "`main` builds and its tests pass"
			case strings.HasPrefix(title, goldenDiffersOnMain):
				why = "`main` renders its golden output"
			default:
				continue
			}
		case strings.Contains(body, "<!-- devtool:test-failure "):
			why = "the change goes in, with the build and the tests passing"
		case strings.Contains(body, "<!-- devtool:failure "):
			why = "the run succeeds"
		case strings.Contains(body, "<!-- devtool:coverage fell -->") && res.Coverage >= spec.CoverageFloor:
			why = fmt.Sprintf("coverage is %.1f%%, back at the %g%% floor", res.Coverage, spec.CoverageFloor)
		case strings.Contains(body, "<!-- devtool:coverage public -->") && res.Coverage >= spec.PublicCoverage:
			why = fmt.Sprintf("coverage is %.1f%%, at the %g%% a public repository needs", res.Coverage, spec.PublicCoverage)
		default:
			continue
		}

		f := run()
		comment := fmt.Sprintf("Fixed: devtool %s found that %s at [`%s`](https://github.com/%s/%s/commit/%s), on %s.",
			f.Version, why, f.ShortCommit(), f.Owner, f.Name, f.Commit, f.Time)

		if err := repo.CloseIssue(ctx, issue.GetNumber(), comment); err != nil {
			return closed, fmt.Errorf("closing %s: %w", issue.GetHTMLURL(), err)
		}

		slog.InfoContext(ctx, "closed the issue", "repo", repo.String(), "issue", issue.GetHTMLURL())

		closed = append(closed, issue)
	}

	return closed, nil
}

// unknown is what [commandOutput] gives where the command failed.
const unknown = "unknown"

// commandOutput is what a command says in the repository, or [unknown].
func commandOutput(ctx context.Context, repo maintainedRepo, name string, args ...string) string {
	out, err := repo.ExecCommand(ctx, name, args...)
	if err != nil {
		return unknown
	}

	return strings.TrimSpace(string(out))
}

// hasLabel reports whether the issue carries the label named.
func hasLabel(issue *github.Issue, name string) bool {
	return slices.ContainsFunc(issue.Labels, func(l *github.Label) bool { return l.GetName() == name })
}
