package run

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/MarkRosemaker/devtool-engine/event"
	engine "github.com/MarkRosemaker/devtool-engine/maintain"
)

// verbose is a failing test run as atelier's was: a failing test's block in
// the middle of n log lines a side, and go test's summing up at the end.
func verbose(n int) string {
	var b strings.Builder

	for i := range n {
		fmt.Fprintf(&b, "2026/12/07 16:52:%02d ERROR a drawing did not come call=%d error=\"starting the effect: 503 Service Unavailable ü\"\n", i%60, i)
	}

	b.WriteString("--- FAIL: TestBroken_WhatOutlastsItsPatienceIsBroughtHomeLater (5.90s)\n")
	b.WriteString("    broken_test.go:249: \n")
	b.WriteString("         Error:       Condition never satisfied\n")

	for i := range n {
		fmt.Fprintf(&b, "2026/12/07 16:53:%02d INFO a call left in flight was taken up again call=%d\n", i%60, i)
	}

	b.WriteString("FAIL\n")
	b.WriteString("FAIL\tgithub.com/MarkRosemaker/atelier/internal/easel\t60.1s")

	return b.String()
}

func TestShortenOutput(t *testing.T) {
	if short := verbose(3); shortenOutput(short, 1000) != short {
		t.Error("shortened output that fits")
	}

	out := verbose(2000)
	got := shortenOutput(out, 5000)

	if n := utf8.RuneCountInString(got); n > 5000 {
		t.Errorf("%d characters, want at most 5000", n)
	}

	for _, want := range []string{
		"--- FAIL: TestBroken_WhatOutlastsItsPatienceIsBroughtHomeLater (5.90s)",
		"    broken_test.go:249: ",
		"Error:       Condition never satisfied",
		"FAIL\tgithub.com/MarkRosemaker/atelier/internal/easel",
		"lines left out to fit an issue",
		"call=1999\n",
		"…",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("lacks %q:\n%s", want, got)
		}
	}

	if strings.Contains(got, "call=0 error") {
		t.Errorf("kept the start over the end:\n%s", got)
	}
}

// TestShortenOutputOfFailuresAlone: failures that alone outgrow the limit are
// cut too, rather than leaving the issue too long to file.
func TestShortenOutputOfFailuresAlone(t *testing.T) {
	out := strings.Repeat("--- FAIL: TestX (0.00s)\n    a long trace line ü\n", 500)

	if n := utf8.RuneCountInString(shortenOutput(out, 1000)); n > 1000 {
		t.Errorf("%d characters, want at most 1000", n)
	}
}

// TestAVerboseFailureIsStillFiled: GitHub refuses a body over its limit, so a
// test run that said too much is shortened to fit, and the issue is filed.
func TestAVerboseFailureIsStillFiled(t *testing.T) {
	failure := fmt.Errorf("testing before any changes: %w", testsFail(verbose(5000)))

	r, ok, err := reportOf(event.Result{Err: failure}, engine.Spec{}, facts{Owner: "MarkRosemaker", Name: "atelier"})
	if err != nil || !ok {
		t.Fatalf("not filed: %v", err)
	}

	if n := utf8.RuneCountInString(r.body); n > maxIssueBody {
		t.Errorf("body is %d characters, over GitHub's %d", n, maxIssueBody)
	}

	for _, want := range []string{"TestBroken_WhatOutlastsItsPatienceIsBroughtHomeLater", "lines left out to fit an issue", "## Resolving it"} {
		if !strings.Contains(r.body, want) {
			t.Errorf("body lacks %q", want)
		}
	}

	if !strings.Contains(r.title, "TestBroken_WhatOutlastsItsPatienceIsBroughtHomeLater") {
		t.Errorf("title %q", r.title)
	}

	short, _, _ := reportOf(event.Result{Err: fmt.Errorf("testing before any changes: %w", testsFail(verbose(3)))},
		engine.Spec{}, facts{})
	if strings.Contains(short.body, "lines left out to fit an issue") {
		t.Error("shortened a body that fits")
	}
}
