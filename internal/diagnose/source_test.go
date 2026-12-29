package diagnose_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/diagnose"
	"github.com/go-api-libs/render/pkg/render"
	"github.com/go-api-libs/render/pkg/render/rendertest"
)

func writeLog(t *testing.T, path string, mod time.Time, lines ...string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Chtimes(path, mod, mod); err != nil {
		t.Fatal(err)
	}
}

func line(at time.Time, level, msg string) string {
	return fmt.Sprintf(`{"time":%q,"level":%q,"msg":%q}`, at.Format(time.RFC3339), level, msg)
}

func messages(r diagnose.Report) []string {
	var got []string
	for _, e := range r.Entries {
		got = append(got, e.Message)
	}

	return got
}

// TestLocal: the files written since, the newest whenever it was, and the
// lines in them since; and whether the app answers.
func TestLocal(t *testing.T) {
	dir := t.TempDir()
	since := t0.Add(-24 * time.Hour)

	writeLog(t, filepath.Join(dir, "logs", "20261201_090000.log"), t0.Add(-48*time.Hour), line(t0.Add(-48*time.Hour), "ERROR", "old file"))
	writeLog(t, filepath.Join(dir, "logs", "20261228_090000.log"), t0.Add(-2*time.Hour),
		line(t0.Add(-30*time.Hour), "ERROR", "before since"), line(t0.Add(-3*time.Hour), "INFO", "started"), "panic: plain")
	writeLog(t, filepath.Join(dir, "logs", "20261229_090000.log"), t0.Add(-time.Hour), line(t0.Add(-time.Hour), "ERROR", "saving"))

	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer ok.Close()

	r, err := diagnose.Local(t.Context(), dir, port(t, ok.URL), since, ok.Client())
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"started", "panic: plain", "saving"}; !slices.Equal(messages(r), want) {
		t.Errorf("read %q, want %q", messages(r), want)
	}

	if want := "logs/20261228_090000.log, " + filepath.Join(dir, "logs", "20261229_090000.log"); !strings.HasSuffix(r.Source, want) {
		t.Errorf("source %q, want the two files", r.Source)
	}

	if want := fmt.Sprintf("it answers at http://127.0.0.1:%d/health", port(t, ok.URL)); len(r.Status) != 1 || r.Status[0] != want {
		t.Errorf("status %q, want %q", r.Status, want)
	}

	// Only the newest, though it is older than since.
	old := t0.Add(-72 * time.Hour)
	if r, err = diagnose.Local(t.Context(), dir, 0, old.Add(72*time.Hour+time.Minute), nil); err != nil {
		t.Fatal(err)
	}

	if want := []string{}; len(r.Entries) != 0 || !strings.HasSuffix(r.Source, "20261229_090000.log") || len(r.Status) != 0 {
		t.Errorf("read %q from %q, status %q; want the newest file, nothing in it since, and no health asked: %v", messages(r), r.Source, r.Status, want)
	}
}

func port(t *testing.T, raw string) int {
	t.Helper()

	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}

	p, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}

	return p
}

func TestLocalHealth(t *testing.T) {
	dir := t.TempDir()
	writeLog(t, filepath.Join(dir, "logs", "1.log"), t0, line(t0, "INFO", "up"))

	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer failing.Close()

	r, err := diagnose.Local(t.Context(), dir, port(t, failing.URL), time.Time{}, failing.Client())
	if err != nil || len(r.Status) != 1 || !strings.HasSuffix(r.Status[0], "but with 503 Service Unavailable") {
		t.Errorf("status %q, %v; want the 503 said", r.Status, err)
	}

	l, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	closed := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()

	r, err = diagnose.Local(t.Context(), dir, closed, time.Time{}, http.DefaultClient)
	if err != nil || len(r.Status) != 1 || !strings.HasPrefix(r.Status[0], "it does not answer at") {
		t.Errorf("status %q, %v; want it said not to answer", r.Status, err)
	}
}

func TestLocalWithoutLogs(t *testing.T) {
	if _, err := diagnose.Local(t.Context(), t.TempDir(), 0, time.Time{}, nil); err == nil || !strings.Contains(err.Error(), "no log files") {
		t.Errorf("got %v, want no log files said", err)
	}
}

func TestFiles(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.log"), filepath.Join(dir, "b.log")
	writeLog(t, a, t0, line(t0.Add(-time.Hour), "INFO", "a1"), line(t0, "INFO", "a2"))
	writeLog(t, b, t0, line(t0, "INFO", "b1"))

	r, err := diagnose.Files([]string{a, b}, t0.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}

	if want := []string{"a2", "b1"}; !slices.Equal(messages(r), want) || r.Source != a+", "+b {
		t.Errorf("read %q from %q, want %q", messages(r), r.Source, want)
	}

	// A blank line is none, and a long line is read whole.
	long := strings.Repeat("y", 100<<10)
	writeLog(t, b, t0, "", line(t0, "INFO", long), "  ")

	if r, err := diagnose.Files([]string{b}, t0); err != nil || len(r.Entries) != 1 || r.Entries[0].Message != long {
		t.Errorf("read %d lines, %v; want the long one alone", len(r.Entries), err)
	}

	if _, err := diagnose.Files([]string{filepath.Join(dir, "missing.log")}, t0); err == nil {
		t.Error("read a file that is not there")
	}

	writeLog(t, a, t0, strings.Repeat("x", 5<<20))

	if _, err := diagnose.Files([]string{a}, t0); err == nil || !strings.Contains(err.Error(), "reading "+a) {
		t.Errorf("got %v, want a line too long said", err)
	}
}

// fakeRender is a service with deploys, events and logs, two pages of them.
type fakeRender struct {
	render.UnimplementedService

	suspended render.SuspendedItem
	logs      []render.Logs200Log // newest first
	empty     bool                // says there is more, and gives none
	asked     []render.ListLogsParams
}

func (f *fakeRender) RetrieveService(_ context.Context, id string) (*render.Service, error) {
	return &render.Service{ID: id, Name: "app", OwnerID: "tea-1", DashboardURL: "https://dashboard.render.com/web/" + id, Suspended: f.suspended}, nil
}

func (f *fakeRender) ListDeploys(_ context.Context, _ string, p *render.ListDeploysParams) (render.DeployList, error) {
	if p.Limit != 3 {
		return nil, fmt.Errorf("limit %d", p.Limit)
	}

	return render.DeployList{
		{Deploy: render.Deploy{ID: "dep-2", Status: render.DeployStatusBuildFailed, FinishedAt: t0.Add(-time.Hour), Commit: render.DeployCommit{ID: "abcdef1234", Message: "update dependencies\n\nmore"}}},
		{Deploy: render.Deploy{ID: "dep-3", Status: render.DeployStatusBuildInProgress, StartedAt: t0}},
		{Deploy: render.Deploy{ID: "dep-1", Status: render.DeployStatusLive}},
	}, nil
}

func (f *fakeRender) ListEvents(_ context.Context, _ string, p *render.ListEventsParams) (render.ServiceEventWithCursors, error) {
	if !p.StartTime.Equal(t0.Add(-24 * time.Hour)) {
		return nil, fmt.Errorf("since %v", p.StartTime)
	}

	return render.ServiceEventWithCursors{{Event: render.ServiceEventWithCursorEvent{Type: render.TypeAnyOfServerFailed, Timestamp: t0.Add(-time.Minute)}}}, nil
}

func (f *fakeRender) ListLogs(_ context.Context, p render.ListLogsParams) (*render.Logs200, error) {
	f.asked = append(f.asked, p)

	if f.empty {
		return &render.Logs200{HasMore: true}, nil
	}

	if p.OwnerID != "tea-1" || !slices.Equal(p.Resource, []string{"srv-1"}) || p.Direction != render.DirectionBackward {
		return nil, fmt.Errorf("asked %+v", p)
	}

	var page render.Logs200
	for _, l := range f.logs {
		if l.Timestamp.Before(p.EndTime) && !l.Timestamp.Before(p.StartTime) && len(page.Logs) < p.Limit {
			page.Logs = append(page.Logs, l)
		}
	}

	if n := len(page.Logs); n == p.Limit {
		page.HasMore, page.NextStartTime, page.NextEndTime = true, p.StartTime.Add(time.Second), page.Logs[n-1].Timestamp
	}

	// As Render does: the newest page first, and each page oldest first.
	slices.Reverse(page.Logs)

	return &page, nil
}

func renderLog(at time.Time, kind, level, msg string) render.Logs200Log {
	return render.Logs200Log{Timestamp: at, Message: msg, Labels: render.Logs200LogLabels{
		{Name: render.Logs200LogLabelNameType, Value: kind},
		{Name: render.Logs200LogLabelNameLevel, Value: level},
		{Name: render.Logs200LogLabelNameInstance, Value: "i-1"},
	}}
}

func TestRender(t *testing.T) {
	f := &fakeRender{suspended: render.SuspendedItemSuspended}
	for i := range 150 {
		f.logs = append(f.logs, renderLog(t0.Add(-time.Duration(i+1)*time.Second), "app", "info", fmt.Sprintf(`{"msg":"line %d"}`, i)))
	}

	f.logs[0] = renderLog(t0.Add(-time.Second), "build", "error", "==> Build failed")

	r, err := diagnose.Render(t.Context(), rendertest.NewClient(t, f), "srv-1", t0.Add(-24*time.Hour), t0)
	if err != nil {
		t.Fatal(err)
	}

	if r.Source != "app on Render (https://dashboard.render.com/web/srv-1)" {
		t.Errorf("source %q", r.Source)
	}

	want := []string{
		"it is suspended",
		`deploy dep-2: build_failed, finished 2026-12-29 09:00:00, of abcdef1 "update dependencies"`,
		"deploy dep-3: build_in_progress, started 2026-12-29 10:00:00",
		"deploy dep-1: live",
		"Render saw server_failed at 2026-12-29 09:59:00",
	}
	if !slices.Equal(r.Status, want) {
		t.Errorf("status\n%q\nwant\n%q", r.Status, want)
	}

	if len(r.Entries) != 150 || len(f.asked) != 2 {
		t.Fatalf("read %d lines in %d pages, want 150 in 2", len(r.Entries), len(f.asked))
	}

	if next := f.asked[1]; !next.StartTime.Equal(t0.Add(-24*time.Hour+time.Second)) || !next.EndTime.Equal(t0.Add(-100*time.Second)) {
		t.Errorf("asked next for %v to %v, want the window Render gave", next.StartTime, next.EndTime)
	}

	first, last := r.Entries[0], r.Entries[149]
	if first.Message != "line 149" || last.Message != "==> Build failed" || last.Level != "ERROR" ||
		last.Line != "2026-12-29 09:59:59 build ==> Build failed" {
		t.Errorf("first %+v, last %+v; want the oldest first, and the build's failure last", first, last)
	}

	if f.suspended = ""; true {
		if r, err = diagnose.Render(t.Context(), rendertest.NewClient(t, f), "srv-1", t0.Add(-24*time.Hour), t0); err != nil || r.Status[0] == "it is suspended" {
			t.Errorf("status %q, %v; want no suspension said", r.Status, err)
		}
	}
}

// TestRenderStopsReading: no more than 2000 lines are read.
func TestRenderStopsReading(t *testing.T) {
	f := &fakeRender{}
	for i := range 2500 {
		f.logs = append(f.logs, renderLog(t0.Add(-time.Duration(i+1)*time.Second), "app", "info", "x"))
	}

	r, err := diagnose.Render(t.Context(), rendertest.NewClient(t, f), "srv-1", t0.Add(-24*time.Hour), t0)
	if err != nil {
		t.Fatal(err)
	}

	if len(r.Entries) != 2000 || len(f.asked) != 20 {
		t.Errorf("read %d lines in %d pages, want 2000 in 20", len(r.Entries), len(f.asked))
	}
}

// TestRenderEmptyPage: a page with no lines ends the reading, whatever it
// says of more.
func TestRenderEmptyPage(t *testing.T) {
	f := &fakeRender{empty: true}

	if r, err := diagnose.Render(t.Context(), rendertest.NewClient(t, f), "srv-1", t0.Add(-24*time.Hour), t0); err != nil || len(r.Entries) != 0 || len(f.asked) != 1 {
		t.Errorf("read %d lines in %d pages, %v; want one empty page", len(r.Entries), len(f.asked), err)
	}
}

type refusingRender struct {
	fakeRender

	refuse string
}

func (f *refusingRender) ListDeploys(ctx context.Context, s string, p *render.ListDeploysParams) (render.DeployList, error) {
	if f.refuse == "deploys" {
		return nil, errors.New("no")
	}

	return f.fakeRender.ListDeploys(ctx, s, p)
}

func (f *refusingRender) ListEvents(ctx context.Context, s string, p *render.ListEventsParams) (render.ServiceEventWithCursors, error) {
	if f.refuse == "events" {
		return nil, errors.New("no")
	}

	return f.fakeRender.ListEvents(ctx, s, p)
}

func (f *refusingRender) ListLogs(ctx context.Context, p render.ListLogsParams) (*render.Logs200, error) {
	if f.refuse == "logs" {
		return nil, errors.New("no")
	}

	return f.fakeRender.ListLogs(ctx, p)
}

func (f *refusingRender) RetrieveService(ctx context.Context, id string) (*render.Service, error) {
	if f.refuse == "service" {
		return nil, errors.New("no")
	}

	return f.fakeRender.RetrieveService(ctx, id)
}

func TestRenderRefused(t *testing.T) {
	for refuse, want := range map[string]string{
		"service": "reading the service on Render",
		"deploys": "reading the service's deploys",
		"events":  "reading what Render saw of the service",
		"logs":    "reading the service's logs",
	} {
		_, err := diagnose.Render(t.Context(), rendertest.NewClient(t, &refusingRender{refuse: refuse}), "srv-1", t0.Add(-24*time.Hour), t0)
		if err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%s refused: got %v, want %q", refuse, err, want)
		}
	}
}
