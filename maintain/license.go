package maintain

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"text/template"
	"time"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
)

const licensePath = "LICENSE"

// licenseText is the Apache 2.0 text with the copyright line left open. The
// holder and years are the only parts that vary, so the rest is stored verbatim
// rather than assembled: a licence that does not match the canonical wording is
// one pkg.go.dev may decline to recognise.
//
//go:embed LICENSE.tmpl
var licenseText string

var licenseTmpl = template.Must(template.New(licensePath).Parse(licenseText))

// LicenseTask returns a task that gives the repository the Apache 2.0 licence,
// naming holder in the copyright line with the years running from the
// repository's first commit to now where advance is set, as on a maintained
// run. Otherwise an existing licence keeps the year it ends in: the clock
// differs between machines and days, and make verify, which regenerates
// everything, failed on every pull request from New Year until a maintained
// run had moved the year.
//
// Private repositories are skipped. A licence is what lets other people use the
// code, so it only means anything once they can see it — and a repository GitHub
// has told us nothing about reads as private, so an unknown one is left alone
// rather than published to.
func LicenseTask(repo engine.Repo, holder string, advance bool) engine.Task {
	return engine.Task{
		Name:  "license",
		Short: "license",
		Run: func(ctx context.Context) error {
			if repo.Private() {
				return nil
			}

			years, err := copyrightYears(ctx, repo, time.Now().Year(), advance)
			if err != nil {
				return fmt.Errorf("determining copyright years: %w", err)
			}

			buf := &bytes.Buffer{}
			data := struct{ Years, Holder string }{years, holder}

			if err := licenseTmpl.Execute(buf, data); err != nil {
				return fmt.Errorf("rendering licence: %w", err)
			}

			// Writing it unconditionally is what makes the task idempotent: an
			// unchanged file leaves the worktree clean, so no commit follows.
			return afero.WriteFile(repo.Fs(), licensePath, buf.Bytes(), 0o644)
		},
	}
}

// copyrightYears returns the range covered by the repository's work:
// "2025-2026" while it spans years, or a single "2026" while it does not. It
// ends in now where advance is set or there is no licence to keep the end of.
func copyrightYears(ctx context.Context, repo engine.Repo, now int, advance bool) (string, error) {
	first, err := firstCommitYear(ctx, repo)
	if err != nil {
		return "", err
	}

	existing, err := afero.ReadFile(repo.Fs(), licensePath)
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}

	end := now
	if recorded, ok := endYear(existing); ok && !advance {
		end = recorded
	}

	return yearRange(startYear(first, existing), end), nil
}

// licenseStart matches the first year on an existing copyright line.
var licenseStart = regexp.MustCompile(`(?m)^\s*Copyright (\d{4})\b`)

// licenseEnd matches an existing copyright line's years, the last of them the
// second group where it is a range.
var licenseEnd = regexp.MustCompile(`(?m)^\s*Copyright (\d{4})(?:-(\d{4}))?\b`)

// endYear is the year an existing licence's copyright line ends in.
func endYear(existing []byte) (int, bool) {
	m := licenseEnd.FindSubmatch(existing)
	if m == nil {
		return 0, false
	}

	last := m[1]
	if len(m[2]) > 0 {
		last = m[2]
	}

	year, err := strconv.Atoi(string(last))

	return year, err == nil
}

// startYear is the earlier of the first commit's year and the year the
// existing licence already starts from. History can only move the start
// earlier: a shallow clone reports its cut-off commit as the root, and a
// squashed or imported history forgets years the licence still remembers.
func startYear(firstCommit int, existing []byte) int {
	m := licenseStart.FindSubmatch(existing)
	if m == nil {
		return firstCommit
	}

	recorded, err := strconv.Atoi(string(m[1]))
	if err != nil {
		return firstCommit
	}

	return min(firstCommit, recorded)
}

// yearRange renders the copyright years: a range while the work spans more than
// one year, a single year while it does not. A first year later than the current
// one means a misdated commit, and is treated as the current year rather than
// rendered as a range running backwards.
func yearRange(first, now int) string {
	if first >= now {
		return strconv.Itoa(now)
	}

	return fmt.Sprintf("%d-%d", first, now)
}

// firstCommitYear reads the year of the repository's earliest commit.
//
// --max-parents=0 selects root commits, of which there is normally one; a
// repository that grew by merging separate histories has several, and the
// earliest of them is the one that dates the work.
func firstCommitYear(ctx context.Context, repo engine.Repo) (int, error) {
	out, err := repo.ExecCommand(ctx, "git", "log",
		"--max-parents=0", "--format=%ad", "--date=format:%Y")
	if err != nil {
		return 0, err
	}

	return earliestYear(out)
}

// earliestYear picks the smallest year out of git's output, one year per line.
func earliestYear(out []byte) (int, error) {
	earliest := 0

	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		year, err := strconv.Atoi(strings.TrimSpace(line))
		if err != nil {
			continue
		}

		if earliest == 0 || year < earliest {
			earliest = year
		}
	}

	if earliest == 0 {
		return 0, errors.New("no root commit found")
	}

	return earliest, nil
}
