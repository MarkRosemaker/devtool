package run

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// maxIssueBody is the longest body GitHub takes for an issue, in characters.
// A longer one is refused, and the failure it reports goes unfiled.
const maxIssueBody = 65536

// failureLine starts what a reader of a failed test run looks for: a failing
// test, a panic, a package that failed, or one that did not build.
var failureLine = regexp.MustCompile(`^(\s*--- FAIL: |panic: |FAIL\b|# )`)

// shortenOutput cuts a test run's output to at most limit characters, keeping
// what says what failed: each failing test's block, a panic's, every FAIL
// line, and as much of the end as is left room for, which is where go test
// sums up.
func shortenOutput(out string, limit int) string {
	if utf8.RuneCountInString(out) <= limit {
		return out
	}

	lines := strings.Split(out, "\n")
	keep := make([]bool, len(lines))

	for i := 0; i < len(lines); i++ {
		if !failureLine.MatchString(lines[i]) {
			continue
		}

		keep[i] = true

		// What follows indented belongs to it: a test's error trace, a
		// panic's goroutines, a package's compiler errors.
		for i+1 < len(lines) && (strings.HasPrefix(lines[i+1], " ") || strings.HasPrefix(lines[i+1], "\t")) {
			i++
			keep[i] = true
		}
	}

	// A note says what is missing; it is counted against limit.
	note := func(left int) string {
		return fmt.Sprintf("[%d of %d lines left out to fit an issue; the run's log has them all]", left, len(lines))
	}

	used := utf8.RuneCountInString(note(len(lines))) + 1

	for i, l := range lines {
		if keep[i] {
			used += utf8.RuneCountInString(l) + 1
		}
	}

	// The end, newest first, while there is room.
	for i := len(lines) - 1; i >= 0 && used < limit; i-- {
		if keep[i] {
			continue
		}

		if n := utf8.RuneCountInString(lines[i]) + 1; used+n <= limit {
			keep[i] = true
			used += n
		} else {
			break
		}
	}

	var b strings.Builder

	left, skipping := 0, false

	for i, l := range lines {
		if !keep[i] {
			left++

			if !skipping {
				b.WriteString("…\n")
			}

			skipping = true

			continue
		}

		skipping = false

		b.WriteString(l)
		b.WriteByte('\n')
	}

	kept := strings.TrimSuffix(b.String(), "\n")

	// The failure blocks alone may outgrow limit; then they are cut as well.
	if r := []rune(kept); len(r) > limit-utf8.RuneCountInString(note(left))-1 {
		kept = string(r[:max(0, limit-utf8.RuneCountInString(note(left))-2)]) + "…"
	}

	return note(left) + "\n" + kept
}
