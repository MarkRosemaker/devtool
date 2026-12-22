// Package review records when an agent last went over a repository, as
// docs/review.md says, and lists a portfolio's repositories by how long ago
// that was, so that none is left out. The list is read from the portfolio's
// config.json, where every run copies when each repository was reviewed.
package review

import (
	"fmt"
	"slices"
	"time"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
)

// Stamp records now, in UTC to the second, as when the repository in fs was
// last reviewed, and returns it as devtool.json now says it.
func Stamp(fs afero.Fs, now time.Time) (time.Time, error) {
	def, ok, err := maintain.LoadDefinition(fs)
	if err != nil {
		return time.Time{}, err
	} else if !ok {
		return time.Time{}, fmt.Errorf("there is no %s here: run this at the root of a repository devtool maintains", maintain.DefinitionPath)
	}

	def.Reviewed = now.UTC().Truncate(time.Second)

	return def.Reviewed, maintain.SaveDefinition(fs, def)
}

// Entry is a repository and when it was last reviewed, zero for never.
type Entry struct {
	Repo     string
	Reviewed time.Time
}

// List is every repository cfg holds, those never reviewed first and then the
// one reviewed longest ago, each in cfg's order where they tie.
func List(cfg config.Config) []Entry {
	var entries []Entry

	for owner, o := range cfg.ByIndex() {
		for name, r := range o.Repositories.ByIndex() {
			entries = append(entries, Entry{Repo: event.Key(owner, name), Reviewed: r.Reviewed})
		}
	}

	slices.SortStableFunc(entries, func(a, b Entry) int { return a.Reviewed.Compare(b.Reviewed) })

	return entries
}
