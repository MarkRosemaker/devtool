package config

import (
	"slices"

	"github.com/MarkRosemaker/ordmap"
)

// Merge brings what a run changed in the list into theirs, the list as it was
// pushed while the run worked, and returns it. base is the list as the run
// read it, and ours as the run would write it back.
//
// Theirs stands wherever the run changed nothing: a repository added or
// removed there stays added or removed, and so does each value changed there.
// What ours changed since base goes on top: an owner or a repository the run
// added, and each value of a repository the run changed, such as the coverage
// it measured. Where both changed a value, the run's stands, since it measured
// it last.
func Merge(base, ours, theirs Config) Config {
	if theirs == nil {
		theirs = Config{}
	}

	for ownerName, o := range ours.ByIndex() {
		b, inBase := base[ownerName]
		t, inTheirs := theirs[ownerName]

		switch {
		case !inTheirs && !inBase:
			theirs.Set(ownerName, o)

			continue
		case !inTheirs:
			// Removed while the run worked.
			continue
		}

		if t.V.Repositories == nil {
			t.V.Repositories = ordmap.OrderedMap[string, *Repository]{}
			theirs.Set(ownerName, t.V)
		}

		for name, or := range o.Repositories.ByIndex() {
			var br *Repository
			if inBase {
				if v, ok := b.V.Repositories[name]; ok {
					br = v.V
				}
			}

			tr, inTheirs := t.V.Repositories[name]

			switch {
			case !inTheirs && br == nil:
				t.V.Repositories.Set(name, or)
			case !inTheirs:
				// Removed while the run worked.
			case br == nil:
				// Added on both sides: the run's values stand.
				mergeRepository(&Repository{}, or, tr.V)
			default:
				mergeRepository(br, or, tr.V)
			}
		}
	}

	return theirs
}

// mergeRepository sets each value of theirs that ours changed since base.
func mergeRepository(base, ours, theirs *Repository) {
	if ours.Description != base.Description {
		theirs.Description = ours.Description
	}

	if !slices.Equal(ours.Topics, base.Topics) {
		theirs.Topics = ours.Topics
	}

	if ours.Coverage != base.Coverage {
		theirs.Coverage = ours.Coverage
	}

	if !ours.Reviewed.Equal(base.Reviewed) {
		theirs.Reviewed = ours.Reviewed
	}

	if ours.LintInTests != base.LintInTests {
		theirs.LintInTests = ours.LintInTests
	}
}
