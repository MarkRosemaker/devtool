// Package run makes one pass over a list of repositories: it works out what to
// maintain and in what order, does the work, and emits what happened.
//
// It reports as events rather than to a person. Whatever is watching — a
// terminal reading JSON Lines, or patchpal rendering them into a chat — is a
// separate process, which is the point: this one is started fresh for every
// run, so a released change takes effect on the next run rather than the next
// restart of something long-lived.
package run

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MarkRosemaker/devtool-engine/depgraph"
	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/hosting"
	"github.com/MarkRosemaker/devtool/internal/release"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/ghrepo"
	"github.com/MarkRosemaker/gorepo"
	"github.com/go-git/go-git/v6/plumbing/client"
	githttp "github.com/go-git/go-git/v6/plumbing/transport/http"
	"github.com/google/go-github/v80/github"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// TokenEnv names the environment variable holding the GitHub token.
const TokenEnv = "GITHUB_TOKEN"

// Service maintains a list of repositories.
type Service struct {
	repos   repoSource
	runner  *engine.Runner
	events  event.Emitter
	verbose bool

	// version is the build doing the work, recorded in each repository's
	// definition so a repository can say which generator last touched it.
	version string

	// cfg is where the list lives and which repository holds it. The coverage
	// a run measures is written back there, so the next run on any machine
	// starts from it.
	cfg ConfigFile

	// read is the list as the run read it, which what it writes back is
	// merged from where the list changed meanwhile.
	read config.Config

	// authenticate lets what the run starts read the owners' private modules;
	// it changes the process's environment, so a test stands in for it.
	authenticate func(ctx context.Context, owners []string) error

	// releases is where "devtool release" publishes.
	releases release.Host
}

// New builds a service that emits its progress to events.
//
// When verbose is set, the run reports its outcome even if nothing changed;
// otherwise a quiet, uneventful run stays quiet.
func New(
	ctx context.Context, cfg ConfigFile, events event.Emitter, verbose bool, version string,
) (*Service, error) {
	token := os.Getenv(TokenEnv)
	if token == "" {
		return nil, fmt.Errorf("%s is not set", TokenEnv)
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("locating home directory: %w", err)
	}

	if f, err := hosting.FromEnv(); err != nil {
		return nil, err
	} else if f != nil {
		hosts = f
	}

	base := filepath.Join(home, "go/src/github.com/")
	gh := github.NewClient(nil).WithAuthToken(token)

	return &Service{
		repos: gitHub{
			Service: gorepo.NewService(ctx, token,
				ghrepo.WithBaseDir(base),
				ghrepo.MakeDirAll,
				ghrepo.CloneGit,
				ghrepo.CreateRemote,
				ghrepo.CreateOnGitHub,
			),
			base:   base,
			remote: "https://github.com/",
			gitOpts: []client.Option{client.WithHTTPAuth(
				&githttp.BasicAuth{Username: "git", Password: token},
			)},
			github: gh,
		},
		releases:     release.GitHub{Client: gh},
		runner:       &engine.Runner{Inert: maintain.Inert},
		events:       events,
		verbose:      verbose,
		version:      version,
		cfg:          cfg,
		authenticate: authenticate,
	}, nil
}

// Run makes one pass over the portfolio.
func (s *Service) Run(ctx context.Context) error {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return err
	}

	if err := s.authenticate(ctx, owners(cfg)); err != nil {
		return err
	}

	previous, err := config.LoadState(s.cfg.StatePath)
	if err != nil {
		slog.WarnContext(ctx, "could not read the last run's state", "error", err)
	}

	goal := portfolioGoal(time.Now())
	logProgress(ctx, config.Count(cfg), goal)

	// Announced before planning, not after. A Runner only ever sees one
	// repository, so where a run begins and ends is the caller's to say — and
	// saying it here rather than once there is a plan is the difference
	// between a reader seeing the run immediately and seeing nothing for the
	// minutes it takes to open every repository — which plan
	// then reports its way through. The list is the configuration's own
	// order, which is the order planning would have produced and the order
	// the results come back in.
	event.Emit(s.events, event.Event{
		Kind: event.RunStart, Repos: config.Keys(cfg), Goal: goal, Expected: expected(previous, config.Keys(cfg)),
	})
	defer event.Emit(s.events, event.Event{Kind: event.RunDone})

	plan, err := s.plan(ctx, cfg)
	if err != nil {
		return err
	}

	graph, err := depgraph.New(plan.keys, plan.deps)
	if err != nil {
		return fmt.Errorf("ordering repositories: %w", err)
	}

	slog.InfoContext(ctx, "dependency graph built", "repos", len(plan.keys))

	results, out := s.execute(ctx, graph, plan, previous)

	return s.finish(ctx, cfg, previous, results, out)
}

// RunOne maintains a single repository, named "owner/name", instead of the
// whole portfolio. A repository the portfolio does not know about yet is not
// an error: it is maintained the same as any other, and joins the portfolio —
// so a future full [Service.Run] picks it up too — once it has actually
// succeeded. A failed bootstrap leaves no trace, for the next attempt to find
// exactly as it left it.
//
// It skips the dependency graph a full Run builds to order every repository:
// nothing else in this run is being maintained for one repository to wait on.
// Past that, it goes through the same execute path as Run, so a
// single-repository update reports exactly like one row of a full run would.
//
// Unlike Run, a failure in the repository itself is returned as well as carried
// in the event stream, as a [RepoFailed]: a person at a terminal watches for the
// exit code. A reader of the stream has it already, and "update --json" exits
// cleanly on it.
func (s *Service) RunOne(ctx context.Context, owner, name string) error {
	cfg, err := s.loadConfig(ctx)
	if err != nil {
		return err
	}

	if err := s.authenticate(ctx, owners(cfg, owner)); err != nil {
		return err
	}

	repoCfg, org, known := lookupRepo(cfg, owner, name)

	previous, err := config.LoadState(s.cfg.StatePath)
	if err != nil {
		slog.WarnContext(ctx, "could not read the last run's state", "error", err)
	}

	event.Emit(s.events, event.Event{
		Kind: event.RunStart, Repos: []string{event.Key(owner, name)},
		Expected: expected(previous, []string{event.Key(owner, name)}),
	})
	defer event.Emit(s.events, event.Event{Kind: event.RunDone})

	if err := s.repos.prefetch(ctx, owner, org); err != nil {
		return err
	}

	u := &unit{owner: owner, name: name, cfg: repoCfg}
	s.open(ctx, u)
	s.depend(u, config.Keys(cfg), map[string][]string{})

	graph, err := depgraph.New([]string{u.key()}, nil)
	if err != nil {
		return fmt.Errorf("ordering repositories: %w", err)
	}

	results, out := s.execute(ctx, graph, &plan{
		keys:  []string{u.key()},
		units: map[string]*unit{u.key(): u},
	}, previous)

	res := results[0]

	if err := config.SaveOutcome(s.cfg.StatePath, out); err != nil {
		slog.WarnContext(ctx, "could not record what the run learned of the repository", "error", err)
	}

	if !known && res.Err == nil {
		addRepo(cfg, owner, name, org, repoCfg)

		slog.InfoContext(ctx, "added a new repository to the portfolio", "repo", u.key())
	}

	if err := s.saveConfig(ctx, cfg); err != nil {
		return err
	}

	if res.Err != nil {
		return &RepoFailed{Err: res.Err}
	}

	return nil
}

// RepoFailed is a repository's own failure, which the run has reported on its
// repo_done already, as it would for any repository of a full run.
type RepoFailed struct{ Err error }

func (e *RepoFailed) Error() string { return e.Err.Error() }
func (e *RepoFailed) Unwrap() error { return e.Err }

// lookupRepo finds a repository's configuration by owner and name, and
// reports whether the owner is a GitHub organisation.
//
// A repository not yet in the portfolio is not an error: it comes back as a
// fresh, zero-value configuration and known=false, for RunOne to bootstrap.
// Its owner's Organization flag, when the owner is likewise new, is assumed
// false — there is no cheap way to ask GitHub which an owner is without
// listing every one of its repositories, more than opening a single one
// calls for. That covers the common case of a new personal repository; a new
// organisation can be added once by hand in config.json.
func lookupRepo(cfg config.Config, owner, name string) (repo *config.Repository, isOrg, known bool) {
	o, ok := cfg[owner]
	if !ok {
		return &config.Repository{}, false, false
	}

	r, ok := o.V.Repositories[name]
	if !ok {
		return &config.Repository{}, o.V.Organization, false
	}

	return r.V, o.V.Organization, true
}

// addRepo inserts name into owner's repositories, creating the owner's entry
// first if this is its first repository in the portfolio.
//
// Every other owner, and every other repository of this one, keeps its
// existing position in the file: only the new entries are appended, at the
// end of their respective lists.
func addRepo(cfg config.Config, owner, name string, isOrg bool, repo *config.Repository) {
	o, ok := cfg[owner]
	if !ok {
		cfg.Set(owner, config.Owner{Organization: isOrg})

		o = cfg[owner]
	}

	o.V.Repositories.Set(name, repo)
	cfg[owner] = o
}

// unit is one repository's place in a run.
type unit struct {
	owner, name string
	cfg         *config.Repository

	// repo is nil when the repository could not be opened, in which case err
	// says why. Keeping the failure here lets it be reported as that
	// repository's result rather than aborting the whole run.
	repo maintainedRepo
	err  error

	// pulled is whether opening it pulled it, which the maintenance pass then
	// need not do again; requires is what its go.mod requires, nil without one.
	pulled   bool
	requires []*modfile.Require

	// clean is where the run left the repository, nil where it did not get
	// through all of it.
	clean *config.Clean
}

// key returns the unit's canonical identifier.
func (u *unit) key() string { return event.Key(u.owner, u.name) }

// plan is the work a run has decided to do, and the order it has to respect.
type plan struct {
	keys    []string            // every repository, in configuration order
	units   map[string]*unit    // key → unit
	deps    map[string][]string // key → the keys it depends on
	opening time.Duration       // how long opening them all took
}

// openingPhase names the run-level phase plan reports as, for a reader with no
// other way to know what a run is doing before its first repository event.
const openingPhase = "opening"

// openers is how many repositories are opened at once. Opening is mostly
// waiting on GitHub, so several at a time cost about what one does, and a few
// stay well within what GitHub lets one client do at once.
const openers = 8

// plan opens every configured repository and works out which of them depend on
// which others.
//
// Opening each repository here, once, is also what lets the run reuse it later:
// the dependency read and the maintenance that follows work on the same clone.
func (s *Service) plan(ctx context.Context, cfg config.Config) (*plan, error) {
	count := config.Count(cfg)

	p := &plan{
		keys:  make([]string, 0, count),
		units: make(map[string]*unit, count),
		deps:  make(map[string][]string, count),
	}

	units := make([]*unit, 0, count)

	for ownerName, owner := range cfg.ByIndex() {
		if err := s.repos.prefetch(ctx, ownerName, owner.Organization); err != nil {
			return nil, err
		}

		for name, repoCfg := range owner.Repositories.ByIndex() {
			u := &unit{owner: ownerName, name: name, cfg: repoCfg}

			units = append(units, u)
			p.keys = append(p.keys, u.key())
			p.units[u.key()] = u
		}
	}

	start := time.Now()
	opened := s.openAll(ctx, units)

	for i, u := range units {
		// Announced before waiting on it rather than after, so the name on
		// screen is the repository being waited on. A first run clones, and a
		// clone is the slowest thing here by far.
		event.Emit(s.events, event.Event{
			Kind:      event.RunProgress,
			Task:      openingPhase,
			Repo:      u.key(),
			TaskIndex: i + 1,
			TaskCount: count,
		})

		<-opened[i]

		s.depend(u, p.keys, p.deps)
	}

	p.opening = time.Since(start)

	slog.InfoContext(ctx, "opened every repository", "repos", count, "seconds", tenths(p.opening.Seconds()))

	return p, nil
}

// openAll opens units, [openers] at a time and in their order, and closes each
// one's channel once it is open.
func (s *Service) openAll(ctx context.Context, units []*unit) []chan struct{} {
	opened := make([]chan struct{}, len(units))
	for i := range opened {
		opened[i] = make(chan struct{})
	}

	next := make(chan int, len(units))
	for i := range units {
		next <- i
	}

	close(next)

	for range min(openers, len(units)) {
		go func() {
			for i := range next {
				s.open(ctx, units[i])
				close(opened[i])
			}
		}()
	}

	return opened
}

// open clones or locates the unit's repository, pulls it and reads what it
// requires.
//
// Failure to open is recorded on the unit rather than returned: one unreachable
// repository should be reported as such, not stop the rest of the portfolio from
// being maintained.
func (s *Service) open(ctx context.Context, u *unit) {
	repo, err := s.repos.open(ctx, u.owner, u.name)
	if err != nil {
		u.err = fmt.Errorf("opening repository: %w", err)

		slog.WarnContext(ctx, "could not open repository", "repo", u.key(), "error", err)

		return
	}

	u.repo = repo

	// The dependency read needs the current go.mod, so pull before reading it.
	// A failure here is not fatal: the worktree may simply be stale, and the
	// maintenance pass pulls again and reports properly if it cannot.
	if err := u.repo.Pull(ctx); err != nil {
		slog.WarnContext(ctx, "could not pull before reading dependencies",
			"repo", u.key(), "error", err)
	} else {
		u.pulled = true
	}

	requires, err := u.repo.Dependencies()
	if err != nil {
		// No go.mod yet. The repository has no dependencies to order it by,
		// and the maintenance pass will initialise the module.
		slog.DebugContext(ctx, "no dependencies to read", "repo", u.key(), "error", err)

		return
	}

	u.requires = requires
}

// depend records which of keys, the repositories of the run, the unit
// requires, and reports each repository of their owners it requires that keys
// leaves out.
func (s *Service) depend(u *unit, keys []string, deps map[string][]string) {
	maintained, unmaintained := engine.RepoDeps(u.requires, keys)
	deps[u.key()] = maintained

	for _, dep := range unmaintained {
		// A repository run on its own, before it joins the list, is not a gap
		// in its own maintenance.
		if strings.EqualFold(dep, u.key()) {
			continue
		}

		event.Emit(s.events, event.Event{Kind: event.Unmaintained, Repo: u.key(), Dependency: dep})
	}
}

// execute maintains every repository, in dependency order and as parallel as
// that order allows, streaming progress as results arrive.
//
// The run-level pair is the caller's to emit rather than this function's,
// because by the time there is a plan to execute the slowest part of the run
// has already happened in silence.
func (s *Service) execute(
	ctx context.Context, graph *depgraph.Graph, p *plan, previous *config.State,
) ([]event.Result, config.Outcome) {
	rows := make([]event.Result, len(p.keys))
	for i, key := range p.keys {
		u := p.units[key]
		rows[i] = event.Result{Owner: u.owner, Name: u.name}
	}

	// The board is kept for the results it returns in configuration order,
	// which is the order a reader expects. Rendering one is the job of
	// whatever is reading the events, in its own process.
	board := event.NewBoard(rows)

	timer := newStepTimer()

	events := event.EmitterFunc(func(ev event.Event) {
		board.Apply(ev)
		timer.observe(ev)
		s.events.Emit(ev)
	})

	depgraph.Run(ctx, graph,
		func(ctx context.Context, key string) event.Result {
			return s.maintain(ctx, p.units[key], previous.CleanOf(key), events)
		}, nil)

	// The board holds the results in configuration order, which is the order
	// the reader expects, rather than the order they happened to finish in.
	results := board.Results()

	return results, config.Outcome{Opening: p.opening, Steps: timer.timed(results), Clean: left(p)}
}

// left is where the run left each repository it opened clean, nil for one it
// did not: a repository that was not opened keeps what was recorded.
func left(p *plan) map[string]*config.Clean {
	clean := map[string]*config.Clean{}

	for key, u := range p.units {
		if u.err == nil {
			clean[key] = u.clean
		}
	}

	return clean
}

// maintain brings one repository up to standard and records its new coverage.
func (s *Service) maintain(
	ctx context.Context, u *unit, clean config.Clean, events event.Emitter,
) event.Result {
	// A repository that could not be opened never reaches the engine, which
	// is what reports every other repository, failures included. So its one
	// repo_done is sent from here — and only here, or the engine's failures
	// are sent twice.
	if u.err != nil {
		event.Emit(events, event.Event{Kind: event.RepoDone, Repo: u.key(), Err: u.err.Error()})

		return event.Result{Owner: u.owner, Name: u.name, Err: u.err}
	}

	spec := withUnchanged(s.spec(ctx, u), u.repo, clean)
	spec.Pulled = u.pulled

	res := s.runner.Update(ctx, u.repo, spec, u.repo.sequence(s.version, clean), events)
	u.clean = cleanAfter(ctx, u, res)

	s.reportIssues(ctx, u, spec, res, events)

	recordCoverage(ctx, u, res)
	recordReviewed(ctx, u.key(), u.cfg, u.repo.Fs())

	s.pruneOccasionally(ctx, u.repo)

	return res
}

// cleanAfter is where the run left the repository, if it got through all of
// it: what the next run can skip what nothing since changed against.
func cleanAfter(ctx context.Context, u *unit, res event.Result) *config.Clean {
	if !gotThrough(res) {
		return nil
	}

	clean, err := cleanState(ctx, u.repo)
	if err != nil {
		slog.WarnContext(ctx, "could not record where the run left the repository", "repo", u.key(), "error", err)
		return nil
	}

	return &clean
}

// recordCoverage writes the measured coverage back so the next run can report
// the change, and logs a repository found below the floor.
//
// Each unit owns its own configuration entry, so concurrent runs do not
// contend here. Nothing is written into the repository at this point: the
// engine has committed and pushed, so a write now would be left uncommitted
// and discarded by the next run's prepare. devtool.json is written inside the
// sequence instead.
//
// A coverage failure is recorded too. A fall below the floor then fails one
// run, and the next finds the repository below already and only logs it,
// unless it is public, which fails every run until its coverage is up.
func recordCoverage(ctx context.Context, u *unit, res event.Result) {
	if gotThrough(res) {
		u.cfg.Coverage = res.Coverage
	}

	if res.Err == nil && res.Coverage < maintain.CoverageFloor {
		slog.InfoContext(ctx, "coverage is below the floor",
			"repo", u.key(), "coverage", res.Coverage, "floor", maintain.CoverageFloor)
	}
}

// recordReviewed copies when the repository was last reviewed from its
// devtool.json into the list, where "devtool reviews" reads it. An unreadable
// definition leaves it as it was.
func recordReviewed(ctx context.Context, key string, cfg *config.Repository, fs afero.Fs) {
	def, _, err := maintain.LoadDefinition(fs)
	if err != nil {
		slog.WarnContext(ctx, "could not read when the repository was last reviewed", "repo", key, "error", err)
		return
	}

	cfg.Reviewed = def.Reviewed
}

// pruneRate is how often a repository gets its object store tidied. Repacking
// every repository every run would dominate the run time for a saving that only
// matters over weeks, so it is spread thinly instead.
const pruneRate = 0.05

// spec is what this run holds about the repository: the list's entry, merged
// with the repository's own definition by [withDefinition], and what to test
// it with where not its Go tests.
func (s *Service) spec(ctx context.Context, u *unit) engine.Spec {
	def, found, err := maintain.LoadDefinition(u.repo.Fs())
	if err != nil {
		slog.WarnContext(ctx, "could not read the repository's definition",
			"repo", u.repo.String(), "error", err)

		found = false
	}

	spec := withDefinition(u.cfg.Spec(), def, found)
	spec.CoverageFloor = maintain.CoverageFloor
	spec.PublicCoverage = maintain.CoverageFloor

	// A kind that cannot be read fails the sequence's first task, which says
	// why; the test is left to Go until then.
	if spec.Test, err = u.repo.test(); err != nil {
		slog.WarnContext(ctx, "could not tell what to test the repository with",
			"repo", u.repo.String(), "error", err)
	}

	return spec
}

// withDefinition lets the repository's definition take over the list's entry
// wherever it says something — except for coverage, which goes the other way.
//
// The list's coverage is what the last maintained run measured, written back
// after every run, so it is the freshest figure there is; the definition's is
// a copy of an earlier one. Preferring it would stop the badge following the
// tests the moment devtool.json started actually landing. The definition only
// fills in where the list has never recorded a measurement.
func withDefinition(spec engine.Spec, def maintain.Definition, found bool) engine.Spec {
	if !found {
		return spec
	}

	if def.Description != "" {
		spec.Description = def.Description
	}

	if len(def.Topics) > 0 {
		spec.Topics = def.Topics
	}

	if spec.Coverage == 0 {
		spec.Coverage = def.Coverage
	}

	return spec
}

// pruneOccasionally compacts the repository's git objects now and then.
//
// A failure is logged and otherwise ignored: housekeeping that did not happen is
// not a reason to report the repository as failed.
func (s *Service) pruneOccasionally(ctx context.Context, repo maintainedRepo) {
	if rand.Float32() >= pruneRate {
		return
	}

	start := time.Now()

	if _, err := repo.ExecCommand(ctx, "git", "maintenance", "run",
		"--task=gc", "--task=loose-objects", "--task=pack-refs"); err != nil {
		slog.WarnContext(ctx, "pruning failed", "repo", repo.String(), "error", err)

		return
	}

	slog.InfoContext(ctx, "pruned", "repo", repo.String(), "duration", time.Since(start))
}

// finish records the run, reports it, and commits the coverage it measured.
func (s *Service) finish(
	ctx context.Context,
	cfg config.Config,
	previous *config.State,
	results []event.Result,
	out config.Outcome,
) error {
	failed := false
	notable := s.verbose

	for _, res := range results {
		failed = failed || res.Err != nil
		notable = notable || res.Notable()
	}

	if err := config.SaveState(s.cfg.StatePath, previous, results, out); err != nil {
		slog.WarnContext(ctx, "could not record this run's state", "error", err)
	}

	// A clean run after a failing one is worth saying out loud; a clean run
	// after a clean one is not, or the signal stops meaning anything.
	if previous != nil && previous.HadError && !failed {
		slog.InfoContext(ctx, "recovered: this run is clean after a failing one")
	}

	if !notable {
		slog.InfoContext(ctx, "nothing to report")
	}

	return s.saveConfig(ctx, cfg)
}

// saveConfig writes the configuration and commits it to the repository holding
// it, so the coverage this run measured is available to the next run on any
// machine.
func (s *Service) saveConfig(ctx context.Context, cfg config.Config) error {
	if err := config.Save(s.cfg.Path, cfg); err != nil {
		return err
	}

	return s.commitConfig(ctx, cfg)
}

// loadConfig pulls the repository holding the list, then reads it. The list is
// not on itself, so nothing else pulls it: without this, a change merged there
// leaves the run's coverage commit on a stale branch, and its push is refused.
func (s *Service) loadConfig(ctx context.Context) (config.Config, error) {
	repo, err := s.repos.open(ctx, s.cfg.Owner, s.cfg.Name)
	if err != nil {
		return nil, fmt.Errorf("opening the repository holding the config: %w", err)
	}

	if err := repo.Pull(ctx); err != nil {
		return nil, fmt.Errorf("pulling the config: %w", err)
	}

	// Read twice: the run changes the one it returns.
	if s.read, err = config.Load(s.cfg.Path); err != nil {
		return nil, err
	}

	return config.Load(s.cfg.Path)
}

// maxConfigPushes is how often a run tries to push the list, each time on
// top of what was pushed since.
const maxConfigPushes = 3

// commitConfig commits cfg, with the coverage figures this run measured, so
// the next run on any machine starts from them.
//
// A run takes hours, and the list can be changed meanwhile. Where the push is
// refused because the branch moved, it takes the list as pushed and brings
// this run's changes into it, entry by entry ([config.Merge]), then commits
// and pushes that.
func (s *Service) commitConfig(ctx context.Context, cfg config.Config) error {
	repo, err := s.repos.open(ctx, s.cfg.Owner, s.cfg.Name)
	if err != nil {
		return fmt.Errorf("opening the repository holding the config: %w", err)
	}

	for attempt := 1; ; attempt++ {
		if err := repo.Commit([]string{filepath.Base(s.cfg.Path)}, "update config"); err != nil {
			return fmt.Errorf("committing the config: %w", err)
		}

		err := repo.Push(ctx)
		if !errors.Is(err, engine.ErrRemoteMoved) || attempt == maxConfigPushes {
			if err != nil {
				return fmt.Errorf("pushing the config: %w", err)
			}

			return nil
		}

		slog.InfoContext(ctx, "the list changed during the run, merging this run's changes into it",
			"repo", repo.String(), "attempt", attempt+1)

		if err := repo.Pull(ctx); err != nil {
			return fmt.Errorf("pulling the config pushed during the run: %w", err)
		}

		theirs, err := config.Load(s.cfg.Path)
		if err != nil {
			return err
		}

		if err := config.Save(s.cfg.Path, config.Merge(s.read, cfg, theirs)); err != nil {
			return err
		}
	}
}

// goalStart is when the one-repository-a-month goal began.
var goalStart = time.Date(2025, 1, 1, 0, 0, 0, 0, time.Local)

// baseGoal is the three repositories the portfolio started with, less the
// portfolio itself, which is infrastructure rather than a published library.
const baseGoal = 3 - 1

// portfolioGoal is how many repositories the portfolio should hold at now,
// at one more a month since goalStart.
func portfolioGoal(now time.Time) int {
	return baseGoal + fullMonthsSince(goalStart, now)
}

// logProgress records how the portfolio stands against its goal, which the
// run's start also carries for the summary.
func logProgress(ctx context.Context, count, goal int) {
	slog.InfoContext(ctx, "starting to process open source repositories",
		"num_repos", count, "num_repos_goal", goal)
}

// fullMonthsSince counts the whole months between two times, ignoring any
// partial month at the end.
func fullMonthsSince(start, end time.Time) int {
	if end.Before(start) {
		return 0
	}

	startYear, startMonth, startDay := start.Date()
	endYear, endMonth, endDay := end.Date()

	months := (endYear-startYear)*12 + int(endMonth-startMonth)

	// The current month only counts once its day of the month has come round.
	if endDay < startDay {
		months--
	}

	return max(months, 0)
}
