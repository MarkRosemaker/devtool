package maintain

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestYearRange(t *testing.T) {
	for _, tc := range []struct {
		name       string
		first, now int
		want       string
	}{
		{"spans years", 2024, 2026, "2024-2026"},
		{"same year", 2026, 2026, "2026"},
		{"adjacent years", 2025, 2026, "2025-2026"},
		// A commit dated ahead of the clock would otherwise render backwards.
		{"first year in the future", 2027, 2026, "2026"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := yearRange(tc.first, tc.now); got != tc.want {
				t.Errorf("yearRange(%d, %d) = %q, want %q", tc.first, tc.now, got, tc.want)
			}
		})
	}
}

func TestEarliestYear(t *testing.T) {
	for _, tc := range []struct {
		name    string
		out     string
		want    int
		wantErr bool
	}{
		{"single root", "2026\n", 2026, false},
		{"trailing newline absent", "2026", 2026, false},
		// Several roots mean histories were merged; the oldest dates the work.
		{"several roots, oldest wins", "2026\n2024\n2025\n", 2024, false},
		{"blank lines ignored", "\n2025\n\n", 2025, false},
		{"no output", "", 0, true},
		{"unparseable", "not a year\n", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := earliestYear([]byte(tc.out))
			if tc.wantErr {
				if err == nil {
					t.Fatalf("earliestYear(%q) = %d, want an error", tc.out, got)
				}
				return
			}

			if err != nil {
				t.Fatalf("earliestYear(%q): %v", tc.out, err)
			}

			if got != tc.want {
				t.Errorf("earliestYear(%q) = %d, want %d", tc.out, got, tc.want)
			}
		})
	}
}

// TestLicenseTemplate checks the rendered licence against the canonical Apache
// text: pkg.go.dev decides whether to show documentation by recognising the
// wording, so a stray edit to the template costs every repository its docs.
func TestLicenseTemplate(t *testing.T) {
	const holder = "Ada Lovelace (ada)"

	buf := &bytes.Buffer{}
	data := struct{ Years, Holder string }{"2025-2026", holder}
	if err := licenseTmpl.Execute(buf, data); err != nil {
		t.Fatal(err)
	}

	got := buf.String()

	if !strings.Contains(got, "   Copyright 2025-2026 "+holder+"\n") {
		t.Error("rendered licence does not carry the copyright line")
	}

	for _, want := range []string{
		"                                 Apache License\n",
		"                           Version 2.0, January 2004\n",
		"   1. Definitions.\n",
		"   END OF TERMS AND CONDITIONS\n",
		"       http://www.apache.org/licenses/LICENSE-2.0\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("rendered licence is missing %q", want)
		}
	}

	if strings.Contains(got, "{{") {
		t.Error("rendered licence still contains template syntax")
	}

	// The template must not leave a placeholder name behind anywhere.
	for _, field := range []string{"Years", "Holder"} {
		if strings.Contains(got, field) {
			t.Errorf("rendered licence mentions the template field %q", field)
		}
	}
}

func TestStartYear(t *testing.T) {
	for _, tc := range []struct {
		name     string
		first    int
		existing string
		want     int
	}{
		{"no licence yet", 2026, "", 2026},
		// A shallow clone's cut-off commit reads as the root.
		{"licence older than the history", 2026, "   Copyright 2024-2026 Ada\n", 2024},
		{"licence older, single year", 2026, "   Copyright 2024 Ada\n", 2024},
		{"history older than the licence", 2023, "   Copyright 2024-2026 Ada\n", 2023},
		{"no copyright line", 2026, "MIT License\n", 2026},
		// The grant clause says Copyright too, but not as a copyright line.
		{"grant clause only", 2026, "   2. Grant of Copyright License. Subject\n", 2026},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := startYear(tc.first, []byte(tc.existing)); got != tc.want {
				t.Errorf("startYear(%d, %q) = %d, want %d", tc.first, tc.existing, got, tc.want)
			}
		})
	}
}

// TestLicenseKeepsTheYearItStartedIn is the case that bit: in a shallow clone
// git dates the root this year, and the licence lost the year the repository
// began.
func TestLicenseKeepsTheYearItStartedIn(t *testing.T) {
	now := time.Now().Year()

	repo := &fakeRepo{output: []byte(strconv.Itoa(now) + "\n")}
	writeFile(t, repo.Fs(), licensePath, fmt.Sprintf("   Copyright 2024-%d Ada\n", now-1))

	if err := LicenseTask(repo, "Ada", true).Run(t.Context()); err != nil {
		t.Fatal(err)
	}

	want := fmt.Sprintf("   Copyright 2024-%d Ada\n", now)
	if got := readFile(t, repo.Fs(), licensePath); !strings.Contains(got, want) {
		t.Errorf("the licence no longer carries %q", want)
	}
}

func TestEndYear(t *testing.T) {
	for _, tc := range []struct {
		licence string
		want    int
		ok      bool
	}{
		{"   Copyright 2024-2025 Ada\n", 2025, true},
		{"   Copyright 2025 Ada\n", 2025, true},
		{"Apache License\n\n   Copyright 2023-2026 Ada Lovelace\n", 2026, true},
		{"no copyright line\n", 0, false},
		{"", 0, false},
	} {
		got, ok := endYear([]byte(tc.licence))
		if got != tc.want || ok != tc.ok {
			t.Errorf("endYear(%q) = %d, %v, want %d, %v", tc.licence, got, ok, tc.want, tc.ok)
		}
	}
}

// TestLicenseYearsMoveOnlyOnAMaintainedRun: make verify regenerates LICENSE
// on every pull request, and a year from the clock failed it from New Year
// until a maintained run had moved the year. Only a maintained run moves it,
// so everyone else writes what the licence already says.
func TestLicenseYearsMoveOnlyOnAMaintainedRun(t *testing.T) {
	const newYear = 2027

	for _, tc := range []struct {
		name, first, licence string
		advance              bool
		want                 string
	}{
		{"kept", "2024", "   Copyright 2024-2026 Ada\n", false, "2024-2026"},
		{"kept, one year", "2026", "   Copyright 2026 Ada\n", false, "2026"},
		{"advanced", "2024", "   Copyright 2024-2026 Ada\n", true, "2024-2027"},
		{"advanced, one year", "2026", "   Copyright 2026 Ada\n", true, "2026-2027"},
		// Nothing to keep the end of: a new licence ends this year.
		{"a new licence", "2024", "", false, "2024-2027"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &fakeRepo{output: []byte(tc.first + "\n")}
			if tc.licence != "" {
				writeFile(t, repo.Fs(), licensePath, tc.licence)
			}

			got, err := copyrightYears(t.Context(), repo, newYear, tc.advance)
			if err != nil {
				t.Fatal(err)
			}

			if got != tc.want {
				t.Errorf("years = %q, want %q", got, tc.want)
			}
		})
	}
}
