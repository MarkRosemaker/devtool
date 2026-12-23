package maintain

import (
	"context"
	"fmt"
	"strings"

	"github.com/MarkRosemaker/hugorepo"
	"github.com/MarkRosemaker/tmplkit"
)

// VetHugo vets the templates of a Hugo repository with hugorepo's Vet, and
// fails on any problem, naming each by its file and line.
func VetHugo(ctx context.Context, hugo *hugorepo.Repository) error {
	problems, err := hugo.Vet(ctx)
	if err != nil {
		return err
	}

	return templateProblems("vet", problems)
}

// LintHugo lints the templates of a Hugo repository with hugorepo's Lint, and
// fails on any problem, such as a partial without its contract, naming each
// by its file and line.
func LintHugo(ctx context.Context, hugo *hugorepo.Repository) error {
	problems, err := hugo.Lint(ctx)
	if err != nil {
		return err
	}

	return templateProblems("lint", problems)
}

// templateProblems is an error listing what check found in the templates, or
// nil where it found nothing.
func templateProblems(check string, problems []tmplkit.Problem) error {
	if len(problems) == 0 {
		return nil
	}

	lines := make([]string, len(problems))
	for i, p := range problems {
		lines[i] = p.String()
	}

	noun := "problems"
	if len(problems) == 1 {
		noun = "problem"
	}

	return fmt.Errorf("%s found %d %s in the templates:\n%s", check, len(problems), noun, strings.Join(lines, "\n"))
}
