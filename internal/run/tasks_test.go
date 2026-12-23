package run

import (
	"slices"
	"testing"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/gorepo"
)

// TestTheMaintainedSequenceWritesTheDefinition pins where devtool.json is
// written in a maintained run: inside the sequence, as part of the first
// task, so the engine commits it with everything else devtool owns.
//
// Written by the service after the engine returned — after the commits and
// the push — it would sit uncommitted until the next run's prepare discarded
// it. The end-to-end half of this is in internal/local, which drives the
// same task through the same engine against a real remote; this is the half
// that says the portfolio still uses it.
func TestTheMaintainedSequenceWritesTheDefinition(t *testing.T) {
	// Building the sequence only takes method values; nothing here is called,
	// so a zero repository is enough.
	repo := &repository{Repository: &gorepo.Repository{}}

	seq := tasks(&engine.Runner{}, repo, engine.Spec{}, "v0.0.0-20260917155344-c047bdcfd843", config.Clean{})

	want := maintain.UpdateTask(nil, maintain.UpdateOptions{}).Name

	if len(seq) == 0 || seq[0].Name != want {
		t.Fatalf("the sequence does not begin with %q", want)
	}

	for _, task := range seq[1:] {
		if task.Name == want {
			t.Errorf("%q appears twice", want)
		}
	}
}

// TestToolsAreUpdatedBeforeTheyGenerate pins the tools' update ahead of the dependencies', which generates: a
// generate.go the first task wrote can give a tool a flag only its latest version knows, and the version go.mod
// pinned before fails on it, as openapi-codegen did on -fake.
func TestToolsAreUpdatedBeforeTheyGenerate(t *testing.T) {
	repo := &repository{Repository: &gorepo.Repository{}}

	seq := tasks(&engine.Runner{}, repo, engine.Spec{}, "v0.0.0-20260917155344-c047bdcfd843", config.Clean{})

	index := func(name string) int {
		return slices.IndexFunc(seq, func(task engine.Task) bool { return task.Name == name })
	}

	tools, deps := index("update tools"), index("update dependencies")
	if tools < 0 || deps < 0 || tools > deps {
		t.Errorf("update tools at %d, update dependencies at %d: the tools must be updated first", tools, deps)
	}
}

// TestTheListsCoverageWinsOverTheDefinitions guards the regression this fix
// would otherwise have caused. Once devtool.json actually lands, every
// repository has a coverage figure in it; if that won over the list, the list's
// figure — the one a run measures and writes back every time — would be
// ignored from then on, and every badge would freeze at its first value.
func TestTheListsCoverageWinsOverTheDefinitions(t *testing.T) {
	def := maintain.Definition{
		Description: "from the repository",
		Topics:      []string{"repo"},
		Coverage:    50,
	}

	for _, tc := range []struct {
		name  string
		list  float64
		found bool
		want  float64
	}{
		{"the list has a measurement", 80, true, 80},
		{"the list has none yet", 0, true, 50},
		{"there is no definition", 80, false, 80},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := withDefinition(engine.Spec{Description: "from the list", Coverage: tc.list}, def, tc.found)

			if got.Coverage != tc.want {
				t.Errorf("coverage = %v, want %v", got.Coverage, tc.want)
			}
		})
	}

	// Everything else goes the ordinary way: the repository says what it is.
	got := withDefinition(engine.Spec{Description: "from the list", Coverage: 80}, def, true)
	if got.Description != def.Description || len(got.Topics) != 1 {
		t.Errorf("the definition did not take over description and topics: %+v", got)
	}
}

// TestAMaintainedRunMovesWhatOnlyItMoves: the latest tools, the catalog and
// LICENSE's years are a maintained run's to move. A local update, which make
// verify runs on every pull request, leaves them, so it writes the same on
// every machine and every day.
func TestAMaintainedRunMovesWhatOnlyItMoves(t *testing.T) {
	opts := updateOptions(engine.Spec{Coverage: 91.5, Description: "A thing."}, "v1.2.3")

	if !opts.CheckLatest || !opts.RefreshCatalog || !opts.AdvanceYear || !opts.RecordPrivate {
		t.Errorf("a maintained run's update: CheckLatest %v, RefreshCatalog %v, AdvanceYear %v, RecordPrivate %v",
			opts.CheckLatest, opts.RefreshCatalog, opts.AdvanceYear, opts.RecordPrivate)
	}

	if opts.Coverage != 91.5 || opts.Description != "A thing." || opts.Version != "v1.2.3" {
		t.Errorf("the spec did not reach the update: %+v", opts)
	}
}

// TestTheGoLineIsRaisedBeforeTheDependencies: the dependency update runs
// against the raised language version, and go fix after it can modernise the
// code the new version allows.
func TestTheGoLineIsRaisedBeforeTheDependencies(t *testing.T) {
	repo := &repository{Repository: &gorepo.Repository{}}
	seq := tasks(&engine.Runner{}, repo, engine.Spec{}, "v0.0.0-20260917155344-c047bdcfd843", config.Clean{})

	names := make([]string, len(seq))
	for i, task := range seq {
		names[i] = task.Name
	}

	raise := maintain.GoDirectiveTask(nil, "").Name

	i, deps, fix := slices.Index(names, raise), slices.Index(names, "update dependencies"), slices.Index(names, "go fix")
	if i != 1 || deps < i || fix < deps {
		t.Errorf("the sequence is %q: want %q right after devtool update and before the dependencies and go fix", names, raise)
	}
}
