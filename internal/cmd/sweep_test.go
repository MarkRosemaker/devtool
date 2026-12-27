package cmd

import (
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/sweep"
)

func TestReportSweep(t *testing.T) {
	day := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	clones := []*sweep.Clone{
		{Name: "alice/old", Touched: day, Size: 3 << 20, GitSize: 20 << 20, Removed: true, Ignored: []sweep.Ignored{{Path: "dist", Size: 50 << 20, Rebuilt: true}}},
		{Name: "alice/small", GitSize: 1 << 20},
		{
			Name: "alice/app", GitSize: 1 << 30, GCBefore: 1 << 30, GCAfter: 512 << 20,
			Problems: []string{"main has 1 commits not on GitHub"},
			Ignored: []sweep.Ignored{
				{Path: "node_modules", Size: 20 << 20, Rebuilt: true},
				{Path: ".env", Size: 2048},
				{Path: "dist", Size: 40 << 20, Rebuilt: true},
				{Path: "bin", Size: 1 << 10, Rebuilt: true},
			},
		},
		{Name: "alice/web", GitSize: 30 << 20},
	}

	for _, tc := range []struct {
		name string
		opts sweep.Options
		want string
	}{
		{"listed", sweep.Options{Stale: 180 * 24 * time.Hour, MinSize: 10 << 20}, `Safe to remove, 1 clone, 3.0M (run again with --remove):
  alice/old  last touched 2026-01-02  3.0M

Kept, since removing them would lose something:
  alice/app
    - main has 1 commits not on GitHub
    - ignored by git, so only here: .env (2K)

Ignored files a build makes again, safe to delete (from 10.0M):
  40.0M  alice/app/dist
  20.0M  alice/app/node_modules

Largest .git folders (from 10.0M):
  1.0G   alice/app
  30.0M  alice/web
`},
		{"removed, with gc", sweep.Options{Remove: true, GC: true, MinSize: 10 << 20}, `Removed 1 clone, 3.0M:
  alice/old  last touched 2026-01-02  3.0M

Kept, since removing them would lose something:
  alice/app
    - main has 1 commits not on GitHub
    - ignored by git, so only here: .env (2K)

Ignored files a build makes again, safe to delete (from 10.0M):
  40.0M  alice/app/dist
  20.0M  alice/app/node_modules

Largest .git folders, before and after git gc (from 10.0M):
  1.0G → 512.0M  alice/app
  30.0M          alice/web
`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var b strings.Builder
			reportSweep(&b, tc.opts, clones)

			if got := b.String(); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}

	var b strings.Builder
	reportSweep(&b, sweep.Options{Stale: 90 * 24 * time.Hour}, nil)

	if want := "Nothing is safe to remove: no clone left alone for 90 days that GitHub holds all of.\n"; b.String() != want {
		t.Errorf("got %q, want %q", b.String(), want)
	}
}
