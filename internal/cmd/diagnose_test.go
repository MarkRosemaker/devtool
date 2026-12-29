package cmd

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/hosting"
)

func TestParseSince(t *testing.T) {
	for s, want := range map[string]time.Duration{"2h": 2 * time.Hour, "90m": 90 * time.Minute, "7d": 7 * 24 * time.Hour} {
		if got, err := parseSince(s); err != nil || got != want {
			t.Errorf("%s: %v, %v; want %v", s, got, err, want)
		}
	}

	for _, s := range []string{"", "x", "0d", "-1d", "xd", "-2h", "0s"} {
		if _, err := parseSince(s); err == nil {
			t.Errorf("%q: no error", s)
		}
	}
}

// diagnoseIn runs devtool diagnose in dir, with what it puts on the
// clipboard caught, and returns what it wrote and copied.
func diagnoseIn(t *testing.T, dir string, args ...string) (string, string, error) {
	t.Helper()
	t.Chdir(dir)

	var copied string

	prev := clipboard
	clipboard = func(_ context.Context, s string) string { copied = s; return "pbcopy" }

	t.Cleanup(func() { clipboard = prev })

	var out strings.Builder

	devtoolCmd.SetOut(&out)
	t.Cleanup(func() { devtoolCmd.SetOut(nil) })

	err := dispatch(t.Context(), append([]string{"diagnose"}, args...))

	return out.String(), copied, err
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDiagnoseALocalApp(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "devtool.json"), `{"kind": "webapp"}`)
	writeTestFile(t, filepath.Join(dir, "logs", "1.log"),
		`{"time":"`+time.Now().Add(-time.Hour).Format(time.RFC3339)+`","level":"ERROR","msg":"saving","error":"disk full"}`+"\n")

	out, copied, err := diagnoseIn(t, dir, "--since", "2h")
	if err != nil {
		t.Fatal(err)
	}

	if !strings.Contains(copied, "- ERROR saving: disk full (once,") {
		t.Errorf("copied\n%s\nwant the error grouped", copied)
	}

	if want := "On the clipboard (pbcopy), to paste where it is needed:\n\n" + copied; out != want {
		t.Errorf("wrote\n%s\nwant\n%s", out, want)
	}

	if _, copied, err = diagnoseIn(t, dir, "--since", "30m"); err != nil || strings.Contains(copied, "saving") {
		t.Errorf("copied\n%s\n%v; want nothing from before --since", copied, err)
	}
}

// TestDiagnoseAsksTheApp: a local app is asked at its port.
func TestDiagnoseAsksTheApp(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()

	port := srv.Listener.Addr().(*net.TCPAddr).Port

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "devtool.json"), fmt.Sprintf(`{"kind": "webapp", "webapp": {"port": %d}}`, port))
	writeTestFile(t, filepath.Join(dir, "logs", "1.log"), `{"msg":"up"}`+"\n")

	if _, copied, err := diagnoseIn(t, dir); err != nil || !strings.Contains(copied, fmt.Sprintf("- it answers at http://127.0.0.1:%d/health\n", port)) {
		t.Errorf("copied\n%s\n%v; want the app said to answer", copied, err)
	}
}

func TestDiagnoseAFile(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "app.log")
	writeTestFile(t, log, `{"level":"WARN","msg":"slow"}`+"\n"+`{"level":"INFO","msg":"after"}`+"\n")

	out, copied, err := diagnoseIn(t, dir, "--log", log, "--lines", "1")
	if err != nil {
		t.Fatal(err)
	}

	if want := "Diagnosis of " + log + "\n\nWarnings and errors in 2 lines, the latest first:\n- WARN slow (once)\n\nThe lines up to the latest:\n{\"level\":\"WARN\",\"msg\":\"slow\"}\n"; out != want || copied != "" {
		t.Errorf("wrote\n%s\ncopied %q; want\n%s", out, copied, want)
	}
}

func TestDiagnoseRefuses(t *testing.T) {
	for _, tc := range []struct{ def, args, want string }{
		{`{"kind": "library"}`, "", "no web app"},
		{`{"kind": "webapp", "render": {"service": "srv-1", "dashboard": "d"}}`, "", hosting.RenderKeyEnv + " is not set"},
		{`{"kind": "webapp"}`, "--since 1y", "--since"},
		{`{"kind": "webapp"}`, "", "no log files"},
		{`{"kind": "nonsense"}`, "", "unknown kind"},
	} {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "devtool.json"), tc.def)
		t.Setenv(hosting.RenderKeyEnv, "")

		if _, _, err := diagnoseIn(t, dir, strings.Fields(tc.args)...); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s %s: got %v, want %q", tc.def, tc.args, err, tc.want)
		}
	}
}
