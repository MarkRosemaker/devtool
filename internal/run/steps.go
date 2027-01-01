package run

import (
	"errors"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
)

// stepTimer times each repository's steps from the events a run emits. A
// step that runs inside another is timed as part of it, and as one of its
// parts.
type stepTimer struct {
	mu    sync.Mutex
	open  map[string]*openStep
	steps map[string][]event.StepTime
}

// openStep is a repository's step under way, and the part of it under way.
type openStep struct {
	task  string
	index int
	start time.Time

	part      string
	partStart time.Time
	parts     []event.StepTime
}

func newStepTimer() *stepTimer {
	return &stepTimer{open: map[string]*openStep{}, steps: map[string][]event.StepTime{}}
}

// timed is the step or part that began at start and ended with ev, its wait left out.
func timed(task string, start time.Time, ev event.Event) event.StepTime {
	return event.StepTime{
		Task:    task,
		Seconds: tenths(ev.Time.Sub(start).Seconds() - ev.Waited),
		Waited:  tenths(ev.Waited),
		Skipped: ev.Skipped,
	}
}

func (t *stepTimer) observe(ev event.Event) {
	t.mu.Lock()
	defer t.mu.Unlock()

	switch ev.Kind {
	case event.TaskStart:
		// A step inside the one under way carries its index, and is a part of it.
		if o, ok := t.open[ev.Repo]; ok && o.index == ev.TaskIndex {
			o.part, o.partStart = ev.Task, ev.Time

			return
		}

		// The first step again is the repository starting over, as when its
		// branch moved: only the run that gets through counts.
		if ev.TaskIndex == 1 {
			delete(t.steps, ev.Repo)
		}

		t.open[ev.Repo] = &openStep{task: ev.Task, index: ev.TaskIndex, start: ev.Time}
	case event.TaskDone:
		o, ok := t.open[ev.Repo]
		if !ok || o.index != ev.TaskIndex {
			return
		}

		if o.part != "" && ev.Task == o.part {
			o.parts = append(o.parts, timed(strings.TrimPrefix(o.part, o.task+" → "), o.partStart, ev))

			return
		}

		if o.task != ev.Task {
			return
		}

		delete(t.open, ev.Repo)

		// The time it waited its turn is the run's contention, not its work.
		step := timed(o.task, o.start, ev)
		step.Parts = o.parts
		t.steps[ev.Repo] = append(t.steps[ev.Repo], step)
	case event.RunStart, event.RunDone, event.RunProgress, event.RepoStart, event.RepoDone,
		event.RepoPushed, event.Unmaintained, event.IssueFiled, event.IssueClosed, event.Released:
	}
}

// tenths is s to a tenth of a second, and none below none.
func tenths(s float64) float64 {
	return math.Max(0, math.Round(s*10)/10)
}

// timed is the steps of the repositories the run got through: a run that
// stopped part of the way would make a repository look cheaper than it is.
func (t *stepTimer) timed(results []event.Result) map[string][]event.StepTime {
	t.mu.Lock()
	defer t.mu.Unlock()

	timed := map[string][]event.StepTime{}

	for _, res := range results {
		if !gotThrough(res) {
			continue
		}

		if steps := t.steps[event.Key(res.Owner, res.Name)]; len(steps) > 0 {
			timed[event.Key(res.Owner, res.Name)] = steps
		}
	}

	return timed
}

// gotThrough reports whether the run did all of a repository's work, which
// coverage below a floor, measured last, does not stop.
func gotThrough(res event.Result) bool {
	return res.Err == nil || errors.Is(res.Err, engine.ErrCoverageFell) ||
		errors.Is(res.Err, engine.ErrPublicCoverage)
}

// expected is how long the steps of each of keys took the last time a run got
// through it, as previous recorded.
func expected(previous *config.State, keys []string) map[string][]event.StepTime {
	if previous == nil {
		return nil
	}

	exp := map[string][]event.StepTime{}

	for _, key := range keys {
		if steps, ok := previous.Steps[key]; ok {
			exp[key] = steps
		}
	}

	if len(exp) == 0 {
		return nil
	}

	return exp
}
