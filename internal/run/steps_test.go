package run

import (
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
)

// A step is timed from its start to its finish, a step inside it included and
// recorded as one of its parts, and only for a repository the run got through.
func TestTheTimerTimesEachStep(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	ev := func(kind event.Kind, repo, task string, index int, secs float64) event.Event {
		return event.Event{
			Kind: kind, Repo: repo, Task: task, TaskIndex: index,
			Time: at.Add(time.Duration(secs * float64(time.Second))),
		}
	}

	timer := newStepTimer()
	for _, e := range []event.Event{
		ev(event.RepoStart, "a/ok", "", 0, 0),
		// A first attempt, which a push to a branch that moved ended.
		ev(event.TaskStart, "a/ok", "prepare", 1, 0),
		ev(event.TaskDone, "a/ok", "prepare", 1, 7),
		ev(event.TaskStart, "a/ok", "push", 3, 0),
		ev(event.TaskDone, "a/ok", "push", 3, 7),
		ev(event.TaskStart, "a/ok", "prepare", 1, 0),
		ev(event.TaskDone, "a/ok", "prepare", 1, 1.26),
		ev(event.TaskStart, "a/ok", "write go.sum", 2, 3),
		ev(event.TaskStart, "a/ok", "write go.sum → test", 2, 4),
		ev(event.TaskDone, "a/ok", "write go.sum → test", 2, 40),
		ev(event.TaskDone, "a/ok", "write go.sum", 2, 41),
		ev(event.RepoStart, "a/broken", "", 0, 0),
		ev(event.TaskStart, "a/broken", "prepare", 1, 0),
		ev(event.TaskDone, "a/broken", "prepare", 1, 1),
		ev(event.RepoStart, "a/low", "", 0, 0),
		ev(event.TaskStart, "a/low", "test", 1, 0),
		ev(event.TaskDone, "a/low", "test", 1, 9),
	} {
		timer.observe(e)
	}

	got := timer.timed([]event.Result{
		{Owner: "a", Name: "ok"},
		{Owner: "a", Name: "broken", Err: errors.New("boom")},
		{Owner: "a", Name: "low", Err: engine.ErrCoverageFell},
	})

	if want := []event.StepTime{{Task: "prepare", Seconds: 1.3}, {Task: "write go.sum", Seconds: 38, Parts: []event.StepTime{{Task: "test", Seconds: 36}}}}; !reflect.DeepEqual(got["a/ok"], want) {
		t.Errorf("a/ok = %v, want %v", got["a/ok"], want)
	}

	if _, ok := got["a/broken"]; ok {
		t.Error("a repository the run did not get through was timed")
	}

	if want := []event.StepTime{{Task: "test", Seconds: 9}}; !reflect.DeepEqual(got["a/low"], want) {
		t.Errorf("a/low = %v, want %v: coverage below the floor is measured last", got["a/low"], want)
	}
}

// A run announces the steps the last run timed, and times them again.
func TestARunAnnouncesWhatTheLastOneTimed(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")
	src.coverage["alice/app"] = 90

	for range 2 {
		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	starts := rec.of(event.RunStart)
	if len(starts) != 2 || starts[0].Expected != nil {
		t.Fatalf("run starts = %+v, want two, the first expecting nothing", starts)
	}

	state, err := config.LoadState(svc.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}

	steps := state.Steps["alice/app"]
	if !reflect.DeepEqual(starts[1].Expected["alice/app"], rec.timedBefore(1)) || len(steps) == 0 {
		t.Errorf("the second run expected %v, the first timed %v", starts[1].Expected["alice/app"], rec.timedBefore(1))
	}

	var labels []string
	for _, ev := range rec.of(event.TaskStart) {
		if !slices.Contains(labels, ev.Task) {
			labels = append(labels, ev.Task)
		}
	}

	for _, s := range steps {
		if !slices.Contains(labels, s.Task) || s.Seconds < 0 {
			t.Errorf("recorded %+v, which no step was", s)
		}
	}
}

// A run that fails part of the way keeps what the last one timed.
func TestAFailedRunKeepsTheLastTiming(t *testing.T) {
	svc, src, _ := appWithEvents(t, "")
	writeFile(t, svc.cfg.StatePath, `{"steps": {"alice/app": [{"task": "prepare", "seconds": 7}]}}`)

	src.coverErrs["alice/app"] = []error{testsFail(failingOutput)}

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	state, err := config.LoadState(svc.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}

	if want := []event.StepTime{{Task: "prepare", Seconds: 7}}; !reflect.DeepEqual(state.Steps["alice/app"], want) {
		t.Errorf("steps = %v, want %v", state.Steps["alice/app"], want)
	}
}

// A run over one repository announces and records its steps alone, leaving
// the outcome of the last run over the portfolio as it was.
func TestRunOneTimesItsSteps(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")
	src.coverage["alice/app"] = 90

	writeFile(t, svc.cfg.StatePath, `{"hadError": true, "steps": {"alice/app": [{"task": "prepare", "seconds": 7}], "bob/lib": [{"task": "test", "seconds": 3}]}}`)

	if err := svc.RunOne(t.Context(), "alice", "app"); err != nil {
		t.Fatal(err)
	}

	start := rec.of(event.RunStart)[0]
	if want := []event.StepTime{{Task: "prepare", Seconds: 7}}; len(start.Expected) != 1 || !reflect.DeepEqual(start.Expected["alice/app"], want) {
		t.Errorf("expected %v", start.Expected)
	}

	state, err := config.LoadState(svc.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}

	if !state.HadError || len(state.Steps["bob/lib"]) != 1 || len(state.Steps["alice/app"]) < 2 || state.Clean["alice/app"].Commit == "" {
		t.Errorf("state = %+v", state)
	}
}

// A step's time is its work: what it waited its turn is recorded apart, and a skipped step says so.
func TestTheTimerLeavesOutTheWait(t *testing.T) {
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	timer := newStepTimer()

	for _, e := range []event.Event{
		{Kind: event.TaskStart, Repo: "a/ok", Task: "lintfix", TaskIndex: 1, Time: at},
		{Kind: event.TaskDone, Repo: "a/ok", Task: "lintfix", TaskIndex: 1, Time: at.Add(50 * time.Second), Waited: 42.04},
		{Kind: event.TaskStart, Repo: "a/ok", Task: "vet", TaskIndex: 2, Time: at},
		{Kind: event.TaskDone, Repo: "a/ok", Task: "vet", TaskIndex: 2, Time: at, Skipped: true},
		{Kind: event.TaskStart, Repo: "a/ok", Task: "test", TaskIndex: 3, Time: at},
		{Kind: event.TaskDone, Repo: "a/ok", Task: "test", TaskIndex: 3, Time: at.Add(5 * time.Second), Waited: 5.3},
	} {
		timer.observe(e)
	}

	// A wait measured a little longer than the step it was in is no work, not less than none.
	want := []event.StepTime{{Task: "lintfix", Seconds: 8, Waited: 42}, {Task: "vet", Skipped: true}, {Task: "test", Waited: 5.3}}
	if got := timer.timed([]event.Result{{Owner: "a", Name: "ok"}})["a/ok"]; !reflect.DeepEqual(got, want) {
		t.Errorf("steps = %+v, want %+v", got, want)
	}
}

// A second run over a repository nothing has changed in since does not test it going in, and keeps its coverage.
func TestARunSkipsWhatNothingChanged(t *testing.T) {
	svc, src, rec := appWithEvents(t, "")
	src.coverage["alice/app"] = 90

	for range 2 {
		if err := svc.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}

	state, err := config.LoadState(svc.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}

	if c := state.Clean["alice/app"]; c.Commit == "" || c.Go == "" {
		t.Fatalf("clean = %+v, want the commit and Go the run left it at", c)
	}

	var skipped []bool

	for _, ev := range rec.of(event.TaskDone) {
		if ev.Task == "test" {
			skipped = append(skipped, ev.Skipped)
		}
	}

	if !slices.Equal(skipped, []bool{false, true}) {
		t.Errorf("test skipped %v, want only the second time", skipped)
	}

	cfg, err := config.Load(svc.cfg.Path)
	if err != nil {
		t.Fatal(err)
	}

	if cov := cfg["alice"].V.Repositories["app"].V.Coverage; cov != 90 {
		t.Errorf("coverage = %v, want 90 kept", cov)
	}
}

// A run that does not get through a repository forgets where the last left it clean.
func TestAFailedRunForgetsTheCleanState(t *testing.T) {
	svc, src, _ := portfolio(t, `{"alice": {"repositories": {"app": {}, "lib": {}}}}`)
	src.add("alice", "app", map[string]string{"go.mod": goMod("github.com/alice/app")})
	writeFile(t, svc.cfg.StatePath, `{"clean": {"alice/app": {"commit": "abc", "go": "go1"}, "alice/lib": {"commit": "def", "go": "go1"}}}`)

	src.coverErrs["alice/app"] = []error{testsFail(failingOutput)}
	src.openErr["alice/lib"] = errors.New("no such repository")

	if err := svc.Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	state, err := config.LoadState(svc.cfg.StatePath)
	if err != nil {
		t.Fatal(err)
	}

	// One that could not be opened keeps it: the run learned nothing of it.
	if _, ok := state.Clean["alice/app"]; ok || state.Clean["alice/lib"].Commit != "def" {
		t.Errorf("clean = %+v, want alice/app forgotten and alice/lib kept", state.Clean)
	}
}
