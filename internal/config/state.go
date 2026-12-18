package config

import (
	"errors"
	"io/fs"
	"maps"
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

	// Steps is how long each repository's steps took the last time a run got
	// through it, by "owner/name", for the next run to estimate progress by.
	Steps map[string][]event.StepTime `json:"steps,omitempty"`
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

// SaveState records the outcome of a run, and the steps it timed in place of
// those previous runs timed for the same repositories.
func SaveState(path string, previous *State, results []event.Result, steps map[string][]event.StepTime) error {
	return jsonutil.WriteFile(path, State{
		Time:     time.Now(),
		HadError: anyFailed(results),
		Steps:    previous.withSteps(steps),
	})
}

// SaveSteps records the steps a run over part of the portfolio timed, leaving
// the outcome of the last run over all of it as it was.
func SaveSteps(path string, steps map[string][]event.StepTime) error {
	state, err := LoadState(path)
	if err != nil {
		return err
	}

	if state == nil {
		state = &State{}
	}

	state.Steps = state.withSteps(steps)

	return jsonutil.WriteFile(path, state)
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
