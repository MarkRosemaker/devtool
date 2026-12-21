package maintain

import (
	"context"
	"fmt"
	"strings"

	"github.com/MarkRosemaker/hugorepo"
)

// VetHugo vets the templates of a Hugo repository with hugorepo's Vet, and
// fails on any problem, naming each by its file and line.
func VetHugo(ctx context.Context, hugo *hugorepo.Repository) error {
	problems, err := hugo.Vet(ctx)
	if err != nil || len(problems) == 0 {
		return err
	}

	lines := make([]string, len(problems))
	for i, p := range problems {
		lines[i] = p.String()
	}

	noun := "problems"
	if len(problems) == 1 {
		noun = "problem"
	}

	return fmt.Errorf("vet found %d %s in the templates:\n%s", len(problems), noun, strings.Join(lines, "\n"))
}
