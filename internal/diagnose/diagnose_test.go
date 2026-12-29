package diagnose_test

import (
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/diagnose"
)

var t0 = time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)

func TestParse(t *testing.T) {
	for _, tc := range []struct {
		name, line, level string
		want              diagnose.Entry
	}{
		{
			name: "slog's JSON",
			line: `{"time":"2026-12-29T09:00:00Z","level":"ERROR","msg":"saving","error":"disk full"}`,
			want: diagnose.Entry{Time: t0.Add(-time.Hour), Level: "ERROR", Message: "saving", Error: "disk full"},
		},
		{
			name: "an error that is an object",
			line: `{"level":"warn","msg":"slow","error":{"took":3}}`,
			want: diagnose.Entry{Time: t0, Level: "WARN", Message: "slow", Error: `{"took":3}`},
		},
		{
			name:  "a plain line, at the level given",
			line:  "==> Build failed",
			level: "warning",
			want:  diagnose.Entry{Time: t0, Level: "WARN", Message: "==> Build failed"},
		},
		{
			name:  "JSON that is no log line",
			line:  `{"a":1}`,
			level: "info",
			want:  diagnose.Entry{Time: t0, Level: "INFO", Message: `{"a":1}`},
		},
		{
			name: "a line without a level, at the level given",
			line: `{"msg":"down"}`, level: "error",
			want: diagnose.Entry{Time: t0, Level: "ERROR", Message: "down"},
		},
		{
			name: "a line with a level of its own",
			line: `{"msg":"up","level":"INFO"}`, level: "error",
			want: diagnose.Entry{Time: t0, Level: "INFO", Message: "up"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.want.Line = tc.line
			if got := diagnose.Parse(tc.line, t0, tc.level); got != tc.want {
				t.Errorf("got %+v\nwant %+v", got, tc.want)
			}
		})
	}
}

func entry(at time.Duration, level, msg, err string) diagnose.Entry {
	return diagnose.Entry{Time: t0.Add(at), Level: level, Message: msg, Error: err, Line: level + " " + msg + " " + err}
}

func TestGroups(t *testing.T) {
	r := diagnose.Report{Entries: []diagnose.Entry{
		entry(1*time.Minute, "ERROR", "connecting", "dial tcp 10.0.0.1:5432: refused"),
		entry(2*time.Minute, "INFO", "request", ""),
		entry(3*time.Minute, "WARN", "slow request", "took 3012ms"),
		entry(4*time.Minute, "ERROR", "connecting", "dial tcp 10.0.0.2:5433: refused"),
		entry(5*time.Minute, "ERROR", "connecting", "dial tcp: lookup db: no such host"),
		entry(6*time.Minute, "WARN", "slow request", "took 41ms"),
		entry(7*time.Minute, "INFO", "x", ""),
	}}
	r.Entries = append(r.Entries,
		entry(-2*time.Minute, "ERROR", "user 7 and 8", ""),
		entry(-1*time.Minute, "ERROR", "user 12 and", ""),
		entry(-3*time.Minute, "ERROR", "user 3 and 9", ""),
		entry(-5*time.Minute, "ERROR", "v1x2", ""),
		entry(-4*time.Minute, "ERROR", "v7x", ""),
	)

	want := []diagnose.Group{
		{Level: "WARN", Message: "slow request", Error: "took 41ms", Count: 2, First: t0.Add(3 * time.Minute), Last: t0.Add(6 * time.Minute)},
		{Level: "ERROR", Message: "connecting", Error: "dial tcp: lookup db: no such host", Count: 1, First: t0.Add(5 * time.Minute), Last: t0.Add(5 * time.Minute)},
		{Level: "ERROR", Message: "connecting", Error: "dial tcp 10.0.0.2:5433: refused", Count: 2, First: t0.Add(1 * time.Minute), Last: t0.Add(4 * time.Minute)},
		{Level: "ERROR", Message: "user 12 and", Count: 1, First: t0.Add(-time.Minute), Last: t0.Add(-time.Minute)},
		{Level: "ERROR", Message: "user 3 and 9", Count: 2, First: t0.Add(-2 * time.Minute), Last: t0.Add(-3 * time.Minute)},
		{Level: "ERROR", Message: "v7x", Count: 1, First: t0.Add(-4 * time.Minute), Last: t0.Add(-4 * time.Minute)},
		{Level: "ERROR", Message: "v1x2", Count: 1, First: t0.Add(-5 * time.Minute), Last: t0.Add(-5 * time.Minute)},
	}

	got := r.Groups()
	if len(got) != len(want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}

	for i := range want {
		if got[i] != want[i] {
			t.Errorf("group %d = %+v\nwant %+v", i, got[i], want[i])
		}
	}
}

func TestTail(t *testing.T) {
	var r diagnose.Report
	for i := range 10 {
		r.Entries = append(r.Entries, entry(time.Duration(i)*time.Minute, "INFO", "line", ""))
	}

	if got := r.Tail(3); len(got) != 3 || got[2] != r.Entries[9] {
		t.Errorf("without errors, got %+v, want the last 3", got)
	}

	r.Entries[5].Level = "ERROR"

	if got := r.Tail(3); len(got) != 3 || got[0] != r.Entries[3] || got[2] != r.Entries[5] {
		t.Errorf("got %+v, want the 3 up to the error", got)
	}

	if got := r.Tail(30); len(got) != 6 {
		t.Errorf("got %d lines, want the 6 up to the error", len(got))
	}
}

func TestWrite(t *testing.T) {
	r := diagnose.Report{
		Source: "app on Render (https://dashboard.render.com/web/srv-1)",
		Status: []string{"deploy dep-1: live"},
		Entries: []diagnose.Entry{
			entry(0, "INFO", "started", ""),
			entry(time.Minute, "ERROR", "saving", "disk full"),
			entry(2*time.Minute, "ERROR", "saving", "disk full"),
			entry(3*time.Minute, "WARN", "slow", ""),
			{Level: "ERROR", Message: "undated", Line: "undated"},
			entry(4*time.Minute, "INFO", "after", ""),
		},
	}

	var b strings.Builder
	if err := r.Write(&b, 2); err != nil {
		t.Fatal(err)
	}

	const want = `Diagnosis of app on Render (https://dashboard.render.com/web/srv-1)
- deploy dep-1: live

Warnings and errors in 6 lines, the latest first:
- WARN slow (once, 2026-12-29 10:03:00)
- ERROR saving: disk full (2 times, 2026-12-29 10:01:00 to 2026-12-29 10:02:00)
- ERROR undated (once)

The lines up to the latest:
WARN slow 
undated
`
	if got := b.String(); got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}

	b.Reset()

	r = diagnose.Report{Source: "logs/a.log", Entries: []diagnose.Entry{entry(0, "INFO", "started", ""), {Level: "ERROR", Message: "x", Line: "x"}, {Level: "ERROR", Message: "x", Line: "x"}}}
	r.Entries = r.Entries[:1]

	if err := r.Write(&b, 5); err != nil {
		t.Fatal(err)
	}

	if want := "Diagnosis of logs/a.log\n\nNo warnings or errors in 1 lines.\n\nThe last lines:\nINFO started \n"; b.String() != want {
		t.Errorf("got %q\nwant %q", b.String(), want)
	}

	b.Reset()

	r.Entries = []diagnose.Entry{{Level: "ERROR", Message: "x", Line: "x"}, {Level: "ERROR", Message: "x", Line: "x"}}
	if err := r.Write(&b, 5); err != nil || !strings.Contains(b.String(), "- ERROR x (2 times)\n") {
		t.Errorf("got %q, %v; want an undated group counted", b.String(), err)
	}
}
