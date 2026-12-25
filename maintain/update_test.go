package maintain

import (
	"slices"
	"strings"
	"testing"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
)

// TestDescribeUpdate: one commit, reported as the parts that made it, in the
// order they run.
func TestDescribeUpdate(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []string
		want  []string
	}{
		{"coverage moved", []string{"README.md", "devtool.json"}, []string{"definition", "readme"}},
		{"a roadmap file linked", []string{"AGENTS.md", "docs/roadmap.md"}, []string{"roadmap", "agents"}},
		{
			"everything, out of order",
			[]string{".golangci.yaml", "CLAUDE.md", "AGENTS.md", ".gitignore", "Makefile", "LICENSE"},
			[]string{"license", "makefile", "gitignore", "agents", "claude", "lintgen"},
		},
		{
			"adopted into fragments",
			[]string{"mk/legacy.mk", "AGENTS/rules.md", "README/badges.md"},
			[]string{"readme", "makefile", "agents"},
		},
		// A name that only starts like a directory is not in it.
		{"not a fragment", []string{"README.md.orig"}, []string{"update"}},
		{"something unclaimed", []string{"README.md", "logging.go"}, []string{"readme", "update"}},
		{
			"a workflow, a smoke test and a store",
			[]string{".github/workflows/smoke.yml", ".github/workflows/test.yml", "smoke/harness.js", "stores/pictures/store.go"},
			[]string{"workflow", "smoke", "stores"},
		},
		{"a web app's server", []string{"main.go", "app.go", "AGENTS.md"}, []string{"webapp", "agents"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := describeUpdate(tc.files); !slices.Equal(got, tc.want) {
				t.Errorf("describeUpdate(%v) = %v, want %v", tc.files, got, tc.want)
			}
		})
	}
}

// TestUpdateTaskDescribesItself: the runner only asks a task that says it can.
func TestUpdateTaskDescribesItself(t *testing.T) {
	if UpdateTask(nil, UpdateOptions{}).Describe == nil {
		t.Error("UpdateTask does not describe its commits")
	}
}

// TestTheBadgeShowsWhatThisRunMeasured: the README badge and devtool.json
// show the coverage of the code as the run found it, not the figure the run
// before recorded, which a pull request merged since may have moved.
func TestTheBadgeShowsWhatThisRunMeasured(t *testing.T) {
	repo := &fakeRepo{coverage: 88, private: true}
	writeFile(t, repo.Fs(), "go.mod", "module example.com/user/gorepo\n\ngo 1.27\n")
	writeFile(t, repo.Fs(), "lib.go", "package gorepo\n")

	seq := func(*engine.Runner, engine.Repo, engine.Spec) []engine.Task {
		return []engine.Task{UpdateTask(repo, UpdateOptions{Holder: "H", Coverage: 70})}
	}

	if res := (&engine.Runner{}).Update(t.Context(), repo, engine.Spec{Coverage: 70}, seq, nil); res.Err != nil {
		t.Fatal(res.Err)
	}

	if got := readFile(t, repo.Fs(), readmePath); !strings.Contains(got, "badge/coverage-88%25") {
		t.Errorf("the badge is not this run's 88%%:\n%s", got)
	}

	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		t.Fatal(err)
	}

	if def.Coverage != 88 {
		t.Errorf("devtool.json records %v, want this run's 88", def.Coverage)
	}
}

// TestARebuildKeepsTheRecordedFigure: a plain rebuild measures nothing, so the
// badge shows what was recorded.
func TestARebuildKeepsTheRecordedFigure(t *testing.T) {
	repo := &fakeRepo{private: true}
	writeFile(t, repo.Fs(), "go.mod", "module example.com/user/gorepo\n\ngo 1.27\n")
	writeFile(t, repo.Fs(), "lib.go", "package gorepo\n")

	if err := UpdateTask(repo, UpdateOptions{Holder: "H", Coverage: 70}).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, repo.Fs(), readmePath); !strings.Contains(got, "badge/coverage-70%25") {
		t.Errorf("the badge is not the recorded 70%%:\n%s", got)
	}
}
