// Package local rebuilds the generated files of the repository you are
// standing in.
//
// No GitHub, no network, no commits: it writes the files and leaves the
// worktree dirty for whoever ran it to read the diff and decide. That is the
// difference between this and a maintained run, which tests, commits each task
// separately and pushes — one is a person asking for their README to be
// brought up to date, the other is unattended.
package local

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool-engine/selfupdate"
	"github.com/MarkRosemaker/devtool/internal/remote"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/go-api-libs/freepublicapis/pkg/freepublicapis"
	"github.com/spf13/afero"
)

// Options are what cannot be worked out from the directory itself.
type Options struct {
	// Holder is the copyright holder written into LICENSE.
	Holder string

	// Private marks a repository whose README should not carry the badges a
	// public one gets, and is recorded in devtool.json: devtool new's, which
	// starts every library private. Otherwise devtool.json is where it is
	// read from, as this runs without GitHub to ask.
	Private bool

	// Coverage is the figure the README badge shows. Left at zero, the
	// generator uses what devtool.json records, and failing that what the
	// current badge already claims.
	Coverage float64

	// Commit turns the rebuild into a run: test, commit each task that
	// changed something, and push once at the end, which is what a
	// maintained run does. Without it nothing is committed and the worktree
	// is left for whoever ran it to read.
	Commit bool

	// Version is the build doing the work, as the toolchain reports it. It is
	// recorded in the repository's definition and compared against what is
	// already there, which is how a build that is behind gets told so.
	//
	// A parameter rather than a call to selfupdate.Version, because a test
	// has to be able to be a build it is not.
	Version string

	// SelfUpdate fetches the newest published build, and is called only when
	// the run finds itself behind the one that last maintained the
	// repository. Nil means not to try, and the refusal then says to update
	// by hand.
	//
	// A function rather than the updater itself, so a test can be behind
	// without a network, and so the caller keeps its own say over which
	// module and whether to go direct.
	SelfUpdate func(context.Context) (selfupdate.Outcome, error)

	// Restart runs the command again as binary, the build SelfUpdate just
	// installed, and reports how that run ended, which becomes Update's
	// result: this process does no work of its own once it has handed over.
	// Nil means not to, and an update then ends in a refusal that says to run
	// the command again.
	Restart func(ctx context.Context, binary string) error

	// Tools and CheckLatest pin the tools devtool.json lists: see
	// [maintain.UpdateOptions].
	Tools       maintain.ToolOps
	CheckLatest bool
}

// Update rebuilds dir's generated files, emitting an event per task.
func Update(ctx context.Context, dir string, opts Options, events event.Emitter) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}

	if _, err := os.Stat(filepath.Join(abs, ".git")); err != nil {
		return fmt.Errorf("%s is not a git repository", abs)
	}

	r, err := open(ctx, abs, opts)
	if err != nil {
		return err
	}

	if done, err := refuseIfBehind(ctx, r.fs, opts); done || err != nil {
		return err
	}

	if opts.Commit {
		return commitRun(ctx, r, opts, events)
	}

	event.Emit(events, event.Event{Kind: event.RunStart, Repos: []string{r.String()}})
	defer event.Emit(events, event.Event{Kind: event.RunDone})

	event.Emit(events, event.Event{Kind: event.RepoStart, Repo: r.String()})

	for _, t := range tasks(r, opts) {
		event.Emit(events, event.Event{
			Kind: event.TaskStart, Repo: r.String(), Task: t.Short,
		})

		before, err := r.GetChangedFiles()
		if err != nil {
			return err
		}

		if err := t.Run(ctx); err != nil {
			event.Emit(events, event.Event{
				Kind: event.RepoDone, Repo: r.String(),
				Err: fmt.Sprintf("%s: %v", t.Name, err),
			})

			return fmt.Errorf("%s: %w", t.Name, err)
		}

		after, err := r.GetChangedFiles()
		if err != nil {
			return err
		}

		event.Emit(events, event.Event{
			Kind: event.TaskDone, Repo: r.String(), Task: t.Short,
			Files: newlyChanged(before, after),
		})
	}

	event.Emit(events, event.Event{Kind: event.RepoDone, Repo: r.String()})

	return nil
}

// newlyChanged is what a step left changed that was not already, which on a
// worktree somebody is working in is the part that is this run's doing.
func newlyChanged(before, after []string) []string {
	var files []string

	for _, f := range after {
		if !slices.Contains(before, f) {
			files = append(files, f)
		}
	}

	return files
}

// open is the repository at abs, private if the caller says so or its
// definition does: a flag left off must not turn a private repository's
// README into a public one's.
func open(ctx context.Context, abs string, opts Options) (*repo, error) {
	owner, name := identify(ctx, abs)
	fs := afero.NewBasePathFs(afero.NewOsFs(), abs)

	def, _, err := maintain.LoadDefinition(fs)
	if err != nil {
		return nil, err
	}

	return &repo{
		dir:     abs,
		owner:   owner,
		name:    name,
		private: opts.Private || def.Private,
		fs:      fs,
	}, nil
}

// Start lays out dir, an API library just started, from what api says of it, see [maintain.StartAPILibrary], before
// [Update] rebuilds it.
func Start(ctx context.Context, dir string, api freepublicapis.API, opts Options) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}

	r, err := open(ctx, abs, opts)
	if err != nil {
		return err
	}

	return maintain.StartAPILibrary(ctx, r, api)
}

// tasks is what a local rebuild runs: the one task that writes everything
// devtool owns, the same one a maintained run begins with.
func tasks(r *repo, opts Options) []engine.Task {
	return []engine.Task{
		maintain.UpdateTask(r, maintain.UpdateOptions{
			Holder:   opts.Holder,
			Coverage: opts.Coverage,
			Version:  opts.Version,
			// Set, the flag says the repository is private; left off, it
			// says nothing, since no generated Makefile passes it.
			RecordPrivate: opts.Private,
			Tools:         opts.Tools,
			CheckLatest:   opts.CheckLatest,
		}),
	}
}

// refuseIfBehind stops a run whose generators are older than the ones that
// last maintained this repository. Where it can fetch the newer build, it
// hands the run over to it instead, and done says the work has been done
// there.
//
// The comparison itself costs nothing: it is against a version already on
// disk, put there by whichever build last ran here.
//
// This was a notice, on the reasoning that files written by a build which is
// behind are corrected by the next run that is not. That reasoning was wrong.
// Behind is not a worse opinion, it is a different one, so the older
// generators rewrite what the newer ones wrote and the repository goes
// backwards — which happened here: a stale devtool reverted twenty-five lines
// of this repository's own generated files, and the warning in the log did
// not stop it.
//
// The one thing it must never do is refuse forever. A repository recording a
// version nobody can install would be unusable on every machine, so a record
// this build cannot catch up to goes back to being a notice.
func refuseIfBehind(ctx context.Context, fs afero.Fs, opts Options) (done bool, err error) {
	recorded, err := maintain.RecordedVersion(fs)
	if err != nil {
		slog.DebugContext(ctx, "could not read the repository's definition", "error", err)

		return false, nil
	}

	if !maintain.Outdated(opts.Version, recorded) {
		return false, nil
	}

	// A local build cannot be replaced by self-update — it refuses, rightly,
	// to overwrite something nobody published — so the remedy is the other
	// one. This is the case that actually bit: the binary that reverted this
	// repository's generated files was a "+dirty" build a day behind.
	if !maintain.Installable(opts.Version) {
		return false, behind(opts.Version, recorded,
			"it is a local build, so rebuild it from a current checkout")
	}

	if opts.SelfUpdate == nil {
		return false, behind(opts.Version, recorded, "run "+updateHint)
	}

	slog.InfoContext(ctx, "behind the build that last maintained this repository, updating",
		"running", opts.Version, "recorded", recorded)

	out, err := opts.SelfUpdate(ctx)

	switch {
	case err != nil:
		return false, behind(opts.Version, recorded, fmt.Sprintf("could not update: %v", err))
	case out.Updated && out.Installed != "" && opts.Restart != nil:
		return true, opts.Restart(ctx, out.Installed)
	case out.Updated:
		return false, behind(opts.Version, recorded,
			fmt.Sprintf("updated to %s, so run the command again", out.Latest))
	}

	// There is nothing newer to fetch, so the record names a build that was
	// never published — a local one that leaked into the file, most likely.
	// Refusing on it would lock the repository for everybody.
	slog.WarnContext(ctx, "this repository records a devtool build that cannot be installed",
		"running", opts.Version, "recorded", recorded, "reason", out.Reason)

	return false, nil
}

// updateHint is the command that fixes it, named once.
const updateHint = "devtool self-update"

// behind builds the refusal, saying what is wrong before what to do about it.
func behind(current, recorded, remedy string) error {
	return fmt.Errorf(
		"devtool %s is behind %s, which last maintained this repository: "+
			"its generators would write over the newer ones' output; %s",
		current, recorded, remedy,
	)
}

// identify names the repository from its git remote, falling back to the
// directory name: a checkout without a remote is still worth rebuilding.
func identify(ctx context.Context, dir string) (owner, name string) {
	owner, name, ok := remote.Of(ctx, dir)
	if !ok {
		return "", filepath.Base(dir)
	}

	return owner, name
}

// commitRun hands the repository to the engine's runner, which tests, commits
// each task that changed something, and pushes once at the end.
//
// It refuses a dirty worktree, and that refusal is the whole reason this is
// not simply the same call with a flag: the runner starts by discarding
// whatever it finds uncommitted, which is correct for a checkout it owns on a
// server and catastrophic for the one somebody is working in. Commits not
// pushed yet are refused for the same reason: the runner starts from the
// remote's branch, and drops them.
func commitRun(
	ctx context.Context, r *repo, opts Options, events event.Emitter,
) error {
	files, err := r.GetChangedFiles()
	if err != nil {
		return err
	}

	if len(files) > 0 {
		return fmt.Errorf(
			"the worktree has uncommitted changes and --commit would discard them; "+
				"commit or stash first (%d: %s)",
			len(files), strings.Join(files, ", "),
		)
	}

	if commits := r.unpushed(ctx); len(commits) > 0 {
		return fmt.Errorf(
			"the branch has commits that are not pushed and --commit would drop them; "+
				"push first (%d: %s)",
			len(commits), strings.Join(commits, ", "),
		)
	}

	test, err := hugoTest(r, opts.Tools)
	if err != nil {
		return err
	}

	event.Emit(events, event.Event{Kind: event.RunStart, Repos: []string{r.String()}})
	defer event.Emit(events, event.Event{Kind: event.RunDone})

	res := (&engine.Runner{Inert: maintain.Inert}).Update(ctx, r,
		engine.Spec{
			Coverage: opts.Coverage, CoverageFloor: maintain.CoverageFloor, PublicCoverage: maintain.CoverageFloor,
			Test: test,
		},
		func(*engine.Runner, engine.Repo, engine.Spec) []engine.Task {
			return tasks(r, opts)
		}, events)

	return res.Err
}

// Test runs the repository's tests, records the coverage they report in
// devtool.json, and rewrites the README if the badge moved. A Hugo
// module, theme or site is tested by building its example site, as a
// maintained run tests one, with the Hugo it pins installed through
// opts.Tools, and records the share of its templates the build used.
//
// Separate from Update because measuring is the expensive half: a rebuild of
// the generated files should not need the test suite, and a measurement should
// not need a reason.
func Test(ctx context.Context, dir string, opts Options, events event.Emitter) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("resolving %s: %w", dir, err)
	}

	r, err := open(ctx, abs, opts)
	if err != nil {
		return err
	}

	test, err := hugoTest(r, opts.Tools)
	if err != nil {
		return err
	}

	if test == nil {
		test = r.GoTestCover
	}

	event.Emit(events, event.Event{Kind: event.RunStart, Repos: []string{r.String()}})
	defer event.Emit(events, event.Event{Kind: event.RunDone})

	event.Emit(events, event.Event{Kind: event.RepoStart, Repo: r.String()})
	event.Emit(events, event.Event{Kind: event.TaskStart, Repo: r.String(), Task: "test"})

	pct, err := test(ctx)
	if err != nil {
		event.Emit(events, event.Event{
			Kind: event.RepoDone, Repo: r.String(), Err: err.Error(),
		})

		return err
	}

	event.Emit(events, event.Event{Kind: event.TaskDone, Repo: r.String(), Task: "test"})

	if err := maintain.RecordCoverage(r.fs, pct); err != nil {
		return err
	}

	// The badge is rendered from the figure just recorded, so this is what
	// makes the README agree with it.
	if err := maintain.ReadmeTask(r, pct).Run(ctx); err != nil {
		return fmt.Errorf("rewriting the README: %w", err)
	}

	event.Emit(events, event.Event{
		Kind: event.RepoDone, Repo: r.String(), Coverage: pct,
	})

	return nil
}
