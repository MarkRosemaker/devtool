package gorepo

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/MarkRosemaker/ghrepo"
)

var reCover = regexp.MustCompile(`^total:\t+\(statements\)\t+([0-9]+.[0-9])%$`)

// GoTestCover runs the tests with the race detector, shuffled, and returns
// the total coverage in percent of every package a test reaches. It is 0
// where there are no tests. Where a test fails, the [ghrepo.ExecError]'s
// output holds only what failed.
func (r *Repository) GoTestCover(ctx context.Context) (float64, error) {
	const coverFile = "cover.out"
	defer func() { _ = r.Remove(coverFile) }() // always clean up, even on early errors

	// run go test with coverage
	if _, err := r.ExecCommand(
		ctx, "go", "test", "./...",
		"-race", // enable race detection
		// coverage of every package a test reaches, not only its own, written to cover.out
		"-cover", "-covermode=atomic", "-coverpkg=./...", "-coverprofile="+coverFile,
		"-shuffle=on", // shuffle tests
	); err != nil {
		const noTestPackagesMsg = "go: warning: \"./...\" matched no packages\nno packages to test"

		execErr, ok := errors.AsType[ghrepo.ExecError](err)
		if !ok {
			return 0, err
		}

		if execErr.Out == noTestPackagesMsg {
			return 0, nil
		}

		execErr.Out = failures(execErr.Out)

		return 0, execErr
	}

	// get coverage from the go test
	out, err := r.ExecCommand(ctx, "go", "tool", "cover", "-func="+coverFile)
	if err != nil {
		return 0, fmt.Errorf("getting go test coverage: %w", err)
	}

	sc := bufio.NewScanner(bytes.NewReader(out))

	// scan until we find the total coverage line
	totalLine, err := getTotalLine(sc)
	if err != nil {
		return 0, err
	}

	match := reCover.FindStringSubmatch(totalLine)
	if match == nil {
		return 0, fmt.Errorf("failed to parse go coverage line %q", totalLine)
	}

	coverage, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0, fmt.Errorf("parsing coverage %q", match[1])
	}

	return coverage, nil
}

func getTotalLine(sc *bufio.Scanner) (string, error) {
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "total:") {
			return sc.Text(), nil
		}
	}

	if err := sc.Err(); err != nil {
		return "", fmt.Errorf("scanning coverage output: %w", err)
	}

	return "", errors.New("no 'total:' line found in coverage report")
}

// failures is go test's output without what passed, so a failure reads as only
// what failed.
//
// A package that does not compile fails every package that imports it, each
// with a line of its own. Where the output names the broken packages under
// their "# package" header, those lines say nothing more and collapse into
// one per reason, in the place of the first.
func failures(out string) string {
	explained := strings.HasPrefix(out, "# ") || strings.Contains(out, "\n# ")

	var (
		kept  []string
		count = map[int]int{} // packages collapsed into the kept line at that index
		at    = map[string]int{}
	)

	for line := range strings.Lines(out) {
		line = strings.TrimSuffix(line, "\n")
		if passed(line) {
			continue
		}

		if m := notBuilt.FindStringSubmatch(line); explained && m != nil {
			i, ok := at[m[1]]
			if !ok {
				i = len(kept)
				at[m[1]] = i
				kept = append(kept, m[1])
			}

			count[i]++

			continue
		}

		kept = append(kept, line)
	}

	for i, n := range count {
		packages := "packages"
		if n == 1 {
			packages = "package"
		}

		kept[i] = fmt.Sprintf("FAIL: %d %s %s", n, packages, kept[i])
	}

	return strings.Join(kept, "\n")
}

// notBuilt is go test's line for a package that did not build, its reason in
// brackets.
var notBuilt = regexp.MustCompile(`^FAIL\t\S+ (\[(?:build|setup) failed\])$`)

// passed reports whether line is go test's word on a package with nothing to
// look at: one that passed, has no tests, or only states its coverage.
func passed(line string) bool {
	return strings.HasPrefix(line, "ok  \t") ||
		strings.HasPrefix(line, "?   \t") ||
		strings.HasPrefix(line, "coverage: ") ||
		strings.HasPrefix(line, "\t") && strings.Contains(line, "\tcoverage: ")
}
