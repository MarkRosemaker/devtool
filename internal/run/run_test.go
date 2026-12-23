package run

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool-engine/depgraph"
	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/ordmap"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
	"golang.org/x/mod/module"
)

func TestFullMonthsSince(t *testing.T) {
	date := func(y int, m time.Month, d int) time.Time {
		return time.Date(y, m, d, 0, 0, 0, 0, time.Local)
	}

	for _, tc := range []struct {
		name       string
		start, end time.Time
		want       int
	}{
		{"same day", date(2025, time.January, 1), date(2025, time.January, 1), 0},
		{"part of a month does not count", date(2025, time.January, 1), date(2025, time.January, 31), 0},
		{"one whole month", date(2025, time.January, 1), date(2025, time.February, 1), 1},
		{"a day short of a month", date(2025, time.January, 15), date(2025, time.February, 14), 0},
		{"a year", date(2025, time.January, 1), date(2026, time.January, 1), 12},
		{"across a year boundary", date(2025, time.November, 10), date(2026, time.February, 10), 3},
		// A clock behind the start date must not produce a negative goal.
		{"end before start", date(2025, time.June, 1), date(2025, time.January, 1), 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := fullMonthsSince(tc.start, tc.end); got != tc.want {
				t.Errorf("got %d, want %d", got, tc.want)
			}
		})
	}
}

func testConfig() config.Config {
	var repos ordmap.OrderedMap[string, *config.Repository]
	repos.Set("gorepo", &config.Repository{Coverage: 42})

	var orgRepos ordmap.OrderedMap[string, *config.Repository]
	orgRepos.Set("api", &config.Repository{Coverage: 100})

	var cfg config.Config
	cfg.Set("MarkRosemaker", config.Owner{Repositories: repos})
	cfg.Set("go-api-libs", config.Owner{Organization: true, Repositories: orgRepos})

	return cfg
}

func TestLookupRepo(t *testing.T) {
	cfg := testConfig()

	t.Run("found", func(t *testing.T) {
		repo, org, known := lookupRepo(cfg, "MarkRosemaker", "gorepo")

		if !known {
			t.Fatal("gorepo should be known")
		}

		if repo.Coverage != 42 {
			t.Errorf("got coverage %v, want 42", repo.Coverage)
		}

		if org {
			t.Error("MarkRosemaker should not be reported as an organisation")
		}
	})

	t.Run("organisation is reported", func(t *testing.T) {
		_, org, known := lookupRepo(cfg, "go-api-libs", "api")

		if !known {
			t.Fatal("api should be known")
		}

		if !org {
			t.Error("go-api-libs should be reported as an organisation")
		}
	})

	t.Run("unknown repository under a known, organisation owner", func(t *testing.T) {
		repo, org, known := lookupRepo(cfg, "go-api-libs", "new-lib")

		if known {
			t.Fatal("new-lib should not be known")
		}

		if !org {
			t.Error("an unknown repository under go-api-libs should still be reported as belonging to an organisation")
		}

		if repo.Coverage != 0 || repo.Description != "" {
			t.Errorf("a bootstrap repository should be the zero value, got %+v", repo)
		}
	})

	t.Run("unknown owner defaults to not an organisation", func(t *testing.T) {
		_, org, known := lookupRepo(cfg, "nobody", "x")

		if known {
			t.Fatal("a repository under an unknown owner should not be known")
		}

		if org {
			t.Error("an unknown owner should default to Organization: false")
		}
	})
}

func TestAddRepo(t *testing.T) {
	t.Run("new repository under a known owner keeps every existing position", func(t *testing.T) {
		cfg := testConfig()

		addRepo(cfg, "MarkRosemaker", "newrepo", false, &config.Repository{Coverage: 7})

		repo, org, known := lookupRepo(cfg, "MarkRosemaker", "newrepo")
		if !known || repo.Coverage != 7 || org {
			t.Fatalf("got (%+v, %v, %v)", repo, org, known)
		}

		// The owner order in the file, and gorepo's place within
		// MarkRosemaker, must both survive: a bootstrap is an addition, not
		// a reshuffle of everything already there.
		wantOwners := []string{"MarkRosemaker", "go-api-libs"}
		for i, o := range orderedKeys(cfg) {
			if o != wantOwners[i] {
				t.Errorf("owner %d is %q, want %q", i, o, wantOwners[i])
			}
		}

		wantRepos := []string{"gorepo", "newrepo"}
		for i, r := range orderedKeys(cfg["MarkRosemaker"].V.Repositories) {
			if r != wantRepos[i] {
				t.Errorf("repository %d is %q, want %q", i, r, wantRepos[i])
			}
		}
	})

	t.Run("new owner is appended", func(t *testing.T) {
		cfg := testConfig()

		addRepo(cfg, "newowner", "firstrepo", true, &config.Repository{})

		repo, org, known := lookupRepo(cfg, "newowner", "firstrepo")
		if !known || !org {
			t.Fatalf("got (%+v, %v, %v)", repo, org, known)
		}

		wantOwners := []string{"MarkRosemaker", "go-api-libs", "newowner"}
		for i, o := range orderedKeys(cfg) {
			if o != wantOwners[i] {
				t.Errorf("owner %d is %q, want %q", i, o, wantOwners[i])
			}
		}
	})
}

// orderedKeys returns m's keys in the order ByIndex reports them.
func orderedKeys[V any](m ordmap.OrderedMap[string, V]) []string {
	var keys []string
	for k := range m.ByIndex() {
		keys = append(keys, k)
	}

	return keys
}

// TestAFailureIsReportedOnce: patchpal sends a failure to the chat for every
// repo_done that carries one, so a failure reported twice reaches the reader
// twice. Only a repository the engine never saw — one that could not be
// opened — is reported by the run itself, and as text, not as the HTML a chat
// message is rendered in.
func TestAFailureIsReportedOnce(t *testing.T) {
	u := &unit{owner: "user", name: "gone", err: errors.New("opening repository: not found")}

	graph, err := depgraph.New([]string{u.key()}, nil)
	if err != nil {
		t.Fatal(err)
	}

	var done []event.Event

	s := &Service{events: event.EmitterFunc(func(ev event.Event) {
		if ev.Kind == event.RepoDone {
			done = append(done, ev)
		}
	})}

	results, _ := s.execute(t.Context(), graph, &plan{
		keys:  []string{u.key()},
		units: map[string]*unit{u.key(): u},
	}, nil)

	if len(done) != 1 {
		t.Fatalf("reported %d times, want once: %+v", len(done), done)
	}

	if done[0].Err != "opening repository: not found" {
		t.Errorf("Err = %q, want the error as text", done[0].Err)
	}

	if len(results) != 1 || results[0].Err == nil {
		t.Errorf("results = %+v, want the failure recorded", results)
	}
}

// A dependency of an owner the run maintains, left out of the run, is
// reported every time it is found; the repository itself is not.
func TestDependReportsWhatTheRunLeavesOut(t *testing.T) {
	var got []event.Event

	s := &Service{events: event.EmitterFunc(func(ev event.Event) { got = append(got, ev) })}

	deps := map[string][]string{}
	u := &unit{owner: "MarkRosemaker", name: "app", requires: []*modfile.Require{
		{Mod: module.Version{Path: "github.com/MarkRosemaker/lib"}},
		{Mod: module.Version{Path: "github.com/MarkRosemaker/gone/v2"}},
		{Mod: module.Version{Path: "github.com/markrosemaker/app/sub"}},
		{Mod: module.Version{Path: "github.com/spf13/afero"}},
	}}

	s.depend(u, []string{"MarkRosemaker/lib"}, deps)

	if want := []string{"MarkRosemaker/lib"}; !slices.Equal(deps[u.key()], want) {
		t.Errorf("deps = %v, want %v", deps[u.key()], want)
	}

	if len(got) != 1 || got[0].Kind != event.Unmaintained ||
		got[0].Repo != "MarkRosemaker/app" || got[0].Dependency != "MarkRosemaker/gone" {
		t.Errorf("events = %+v, want one Unmaintained for MarkRosemaker/gone", got)
	}
}

// A fall below the floor is recorded with the rest, so it fails one run and
// the next finds the repository below already; any other failure leaves the
// figure as it was.
func TestRecordCoverage(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want float64
	}{
		{"a clean run records its figure", nil, 79.6},
		{"a fall below the floor is recorded", fmt.Errorf("%w 80%%: 84.2%% → 79.6%%", engine.ErrCoverageFell), 79.6},
		{"a public repository short of it is recorded", fmt.Errorf("%w 80%% coverage, and this has 79.6%%", engine.ErrPublicCoverage), 79.6},
		{"any other failure keeps the old figure", errors.New("tests failed"), 84.2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := &unit{owner: "user", name: "lib", cfg: &config.Repository{Coverage: 84.2}}

			recordCoverage(t.Context(), u, event.Result{Coverage: 79.6, Err: tc.err})

			if u.cfg.Coverage != tc.want {
				t.Errorf("recorded %v, want %v", u.cfg.Coverage, tc.want)
			}
		})
	}
}

// TestPortfolioGoal: one repository a month on top of the base, from the start
// of 2025; a month counts once its day has come round.
func TestPortfolioGoal(t *testing.T) {
	for _, tc := range []struct {
		now  time.Time
		want int
	}{
		{goalStart, baseGoal},
		{time.Date(2025, 12, 31, 0, 0, 0, 0, time.Local), baseGoal + 11},
		{time.Date(2026, 12, 16, 0, 0, 0, 0, time.Local), baseGoal + 23},
	} {
		if got := portfolioGoal(tc.now); got != tc.want {
			t.Errorf("portfolioGoal(%s) = %d, want %d", tc.now.Format(time.DateOnly), got, tc.want)
		}
	}
}

// TestRecordReviewed: the time is copied from devtool.json, taken away with it, and kept where devtool.json cannot be
// read.
func TestRecordReviewed(t *testing.T) {
	old := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	for _, tc := range []struct {
		name, def string
		want      time.Time
	}{
		{"copied", `{"reviewed": "2026-12-22T10:00:00Z"}`, time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)},
		{"taken away", `{"kind": "library"}`, time.Time{}},
		{"no definition", "", time.Time{}},
		{"unreadable", `{"reviewed": "today"}`, old},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := afero.NewMemMapFs()
			if tc.def != "" {
				if err := afero.WriteFile(fs, maintain.DefinitionPath, []byte(tc.def), 0o644); err != nil {
					t.Fatal(err)
				}
			}

			cfg := &config.Repository{Reviewed: old}
			recordReviewed(t.Context(), "user/lib", cfg, fs)

			if !cfg.Reviewed.Equal(tc.want) {
				t.Errorf("recorded %v, want %v", cfg.Reviewed, tc.want)
			}
		})
	}
}

// gatedSource opens a repository only once as many are being opened as the
// run opens at once, and fails it then: what it tells is how many it opened
// together.
type gatedSource struct {
	mu      sync.Mutex
	opening int
	most    int
	all     chan struct{}
	once    sync.Once
}

func (g *gatedSource) open(ctx context.Context, owner, name string) (maintainedRepo, error) {
	g.mu.Lock()
	g.opening++
	g.most = max(g.most, g.opening)

	if g.opening == openers {
		g.once.Do(func() { close(g.all) })
	}
	g.mu.Unlock()

	select {
	case <-g.all:
	case <-time.After(time.Second):
	}

	g.mu.Lock()
	g.opening--
	g.mu.Unlock()

	return nil, errors.New("gone")
}

func (*gatedSource) prefetch(context.Context, string, bool) error { return nil }

// Repositories are opened several at a time, and each is reported once it is.
func TestOpeningIsInParallel(t *testing.T) {
	src := &gatedSource{all: make(chan struct{})}
	s := &Service{repos: src}

	units := make([]*unit, 3*openers)
	for i := range units {
		units[i] = &unit{owner: "alice", name: strconv.Itoa(i)}
	}

	for i, opened := range s.openAll(t.Context(), units) {
		<-opened

		if units[i].err == nil {
			t.Errorf("%s: no failure to open recorded", units[i].key())
		}
	}

	if src.most != openers {
		t.Errorf("opened %d at once, want %d", src.most, openers)
	}
}
