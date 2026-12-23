package config

import (
	"errors"
	"io/fs"
	"maps"
	"math"
	"time"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/jsonutil"
)

// StateName is the file the outcome of the last run is recorded in. It is not
// committed: it describes this machine's last run, not the portfolio.
const StateName = "last_run.json"

// State is what one run remembers for the next one.
type State struct {
	Time time.Time `json:"time,omitzero"`

	// HadError is what makes recovery noticeable: a run that succeeds after
	// one that failed is worth saying so, and a run that succeeds after one
	// that also succeeded is not.
	HadError bool `json:"hadError,omitzero"`

	// Opening is how many seconds the last run over every repository took to
	// open them all, before it could start maintaining any.
	Opening float64 `json:"opening,omitzero"`

	// Steps is how long each repository's steps took the last time a run got
	// through it, by "owner/name", for the next run to estimate progress by.
	Steps map[string][]event.StepTime `json:"steps,omitempty"`

	// Clean is where each repository's last run that got through all of it
	// left it, by "owner/name": what the next run compares against to skip
	// what nothing since can change.
	Clean map[string]Clean `json:"clean,omitempty"`
}

// Clean is the commit a repository's run ended clean at, and the Go toolchain
// it was built with.
type Clean struct {
	Commit string `json:"commit"`
	Go     string `json:"go"` // as "go version" reports it
}

// Outcome is what a run learned of the repositories it maintained: how long
// opening them took, how long their steps took, and where each was left
// clean, nil for one that was not.
type Outcome struct {
	Opening time.Duration
	Steps   map[string][]event.StepTime
	Clean   map[string]*Clean
}

// LoadState reads the last run's outcome.
//
// A missing file means there is no previous run — the first run on a new
// machine, or after the file was cleared — which is not an error, and comes back
// as a nil State.
func LoadState(path string) (*State, error) {
	state, err := jsonutil.ReadFile[State](path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}

		return nil, err
	}

	return &state, nil
}

// SaveState records the outcome of a run, and what it learned of each
// repository in place of what previous runs learned of the same ones.
func SaveState(path string, previous *State, results []event.Result, out Outcome) error {
	return jsonutil.WriteFile(path, State{
		Time:     time.Now(),
		HadError: anyFailed(results),
		Opening:  math.Round(out.Opening.Seconds()*10) / 10,
		Steps:    previous.withSteps(out.Steps),
		Clean:    previous.withClean(out.Clean),
	})
}

// SaveOutcome records what a run over part of the portfolio learned of its
// repositories, leaving the outcome of the last run over all of it as it was.
func SaveOutcome(path string, out Outcome) error {
	state, err := LoadState(path)
	if err != nil {
		return err
	}

	if state == nil {
		state = &State{}
	}

	state.Steps = state.withSteps(out.Steps)
	state.Clean = state.withClean(out.Clean)

	return jsonutil.WriteFile(path, state)
}

// withClean is where s recorded the repositories left clean, with clean in
// place of theirs, and those clean holds nil for forgotten.
func (s *State) withClean(clean map[string]*Clean) map[string]Clean {
	merged := map[string]Clean{}
	if s != nil {
		maps.Copy(merged, s.Clean)
	}

	for key, c := range clean {
		if c == nil {
			delete(merged, key)
		} else {
			merged[key] = *c
		}
	}

	if len(merged) == 0 {
		return nil
	}

	return merged
}

// CleanOf is where the last run left the repository key names clean, empty
// where it did not.
func (s *State) CleanOf(key string) Clean {
	if s == nil {
		return Clean{}
	}

	return s.Clean[key]
}

// withSteps is the steps s recorded, with steps in place of theirs.
func (s *State) withSteps(steps map[string][]event.StepTime) map[string][]event.StepTime {
	merged := map[string][]event.StepTime{}
	if s != nil {
		maps.Copy(merged, s.Steps)
	}

	maps.Copy(merged, steps)

	if len(merged) == 0 {
		return nil
	}

	return merged
}

// anyFailed reports whether any repository failed.
func anyFailed(results []event.Result) bool {
	for _, res := range results {
		if res.Err != nil {
			return true
		}
	}

	return false
}
