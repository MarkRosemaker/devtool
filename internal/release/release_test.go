package release_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/devtool/internal/release"
	"github.com/spf13/afero"
)

// checkout is a git repository in a directory of its own.
type checkout struct {
	dir string
}

func (c checkout) Owner() string        { return "alice" }
func (c checkout) Name() string         { return "game" }
func (c checkout) String() string       { return "alice/game" }
func (c checkout) Fs() afero.Fs         { return afero.NewBasePathFs(afero.NewOsFs(), c.dir) }
func (c checkout) path(p string) string { return filepath.Join(c.dir, p) }

func (c checkout) ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = c.dir

	return cmd.CombinedOutput()
}

// commit writes files and commits them.
func (c checkout) commit(t *testing.T, msg string, files map[string]string) {
	t.Helper()

	for name, body := range files {
		if err := os.WriteFile(c.path(name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, args := range [][]string{{"add", "-A"}, {"commit", "-q", "-m", msg}} {
		if out, err := c.ExecCommand(t.Context(), "git", args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
}

func (c checkout) head(t *testing.T) string {
	t.Helper()

	out, err := c.ExecCommand(t.Context(), "git", "rev-parse", "HEAD")
	if err != nil {
		t.Fatal(err)
	}

	return strings.TrimSpace(string(out))
}

const definition = `{"kind": "cli", "release": {"version": "0.1", "make": "app-release", "assets": {"game.apk": "bin/game.apk", "notes.txt": "bin/notes.txt"}}}`

// makefile's target writes both assets from what it is given.
const makefile = "app-release:\n\tmkdir -p bin\n\techo $(VERSION_CODE) $(VERSION_NAME) > bin/game.apk\n\techo notes > bin/notes.txt\n"

// game is a repository of three commits that declares a release.
func game(t *testing.T) checkout {
	t.Helper()

	c := checkout{dir: t.TempDir()}

	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"config", "user.email", "test@example.com"},
		{"config", "user.name", "Test"},
	} {
		if out, err := c.ExecCommand(t.Context(), "git", args...); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	c.commit(t, "start", map[string]string{"README.md": "game\n"})
	c.commit(t, "add the build", map[string]string{"Makefile": makefile, ".gitignore": "bin/\n"})
	c.commit(t, "declare the release", map[string]string{"devtool.json": definition})

	return c
}

// host is GitHub as the test needs it: a latest release, where set, and what
// was asked of it.
type host struct {
	latest  *release.Published
	fail    string // the step that fails, where set
	asked   []string
	drafts  []release.Draft
	uploads map[string]string
}

var errFailed = errors.New("failed")

func (h *host) do(step string) error {
	h.asked = append(h.asked, step)
	if h.fail == step {
		return errFailed
	}

	return nil
}

func (h *host) Latest(context.Context, string, string) (release.Published, bool, error) {
	if err := h.do("latest"); err != nil {
		return release.Published{}, false, err
	}

	if h.latest == nil {
		return release.Published{}, false, nil
	}

	return *h.latest, true, nil
}

func (h *host) Create(_ context.Context, _, _ string, d release.Draft) (int64, error) {
	h.drafts = append(h.drafts, d)

	return 7, h.do("create")
}

func (h *host) Upload(_ context.Context, _, _ string, id int64, asset string, r io.Reader, _ int64) error {
	b, err := io.ReadAll(r)
	if err != nil {
		return err
	}

	if h.uploads == nil {
		h.uploads = map[string]string{}
	}

	h.uploads[asset] = string(b)

	return h.do("upload " + asset)
}

func (h *host) Publish(context.Context, string, string, int64) (string, error) {
	return "https://github.com/alice/game/releases/tag/" + h.drafts[len(h.drafts)-1].Tag, h.do("publish")
}

func (h *host) Delete(context.Context, string, string, int64) error {
	return h.do("delete")
}

// recorded keeps the events of a release.
type recorded []event.Event

func (r *recorded) Emit(ev event.Event) { *r = append(*r, ev) }

func (r recorded) kinds() []string {
	var out []string

	for _, ev := range r {
		s := string(ev.Kind)
		if ev.Task != "" {
			s += " " + ev.Task
		}

		out = append(out, s)
	}

	return out
}

func TestDo(t *testing.T) {
	c := game(t)
	h := &host{}

	var events recorded
	if err := release.Do(t.Context(), c, h, release.System, &events); err != nil {
		t.Fatal(err)
	}

	// The version's last number is the count of commits, and the target is
	// given it.
	want := release.Draft{Tag: "v0.1.3", Commit: c.head(t), Notes: "The first release."}
	if len(h.drafts) != 1 || h.drafts[0] != want {
		t.Errorf("drafts %+v, want %+v", h.drafts, want)
	}

	if got := h.uploads["game.apk"]; got != "3 0.1.3\n" {
		t.Errorf("game.apk = %q", got)
	}

	// Published only once every asset is up.
	if want := []string{"latest", "create", "upload game.apk", "upload notes.txt", "publish"}; !slices.Equal(h.asked, want) {
		t.Errorf("asked %q, want %q", h.asked, want)
	}

	if want := []string{
		"repo_start", "task_start build", "task_done build", "task_start publish", "task_done publish", "released", "repo_done",
	}; !slices.Equal(events.kinds(), want) {
		t.Errorf("events %q, want %q", events.kinds(), want)
	}

	last := events[len(events)-2]
	if last.Repo != "alice/game" || last.Tag != "v0.1.3" || last.Release != "https://github.com/alice/game/releases/tag/v0.1.3" {
		t.Errorf("released %+v", last)
	}

	if events[1].TaskIndex != 1 || events[3].TaskIndex != 2 || events[3].TaskCount != 2 {
		t.Errorf("steps %+v, %+v", events[1], events[3])
	}
}

// TestDoSince: the notes list the commits since the latest release.
func TestDoSince(t *testing.T) {
	c := game(t)
	h := &host{latest: &release.Published{Tag: "v0.1.3", Commit: c.head(t)}}

	c.commit(t, "faster", map[string]string{"README.md": "a faster game\n"})
	c.commit(t, "prettier", map[string]string{"README.md": "a prettier game\n"})

	if err := release.Do(t.Context(), c, h, release.System, nil); err != nil {
		t.Fatal(err)
	}

	if d := h.drafts[0]; d.Tag != "v0.1.5" || d.Notes != "Since v0.1.3:\n\n- prettier\n- faster" {
		t.Errorf("draft %+v", d)
	}
}

// TestDoNothingNew: the commit released already is not released again.
func TestDoNothingNew(t *testing.T) {
	c := game(t)
	h := &host{latest: &release.Published{Tag: "v0.1.3", Commit: c.head(t), URL: "https://github.com/alice/game/releases/tag/v0.1.3"}}

	var events recorded

	err := release.Do(t.Context(), c, h, release.System, &events)
	if err == nil || !strings.Contains(err.Error(), "nothing to release: v0.1.3 is of the default branch as it stands") {
		t.Fatalf("got %v, want nothing to release", err)
	}

	if len(h.drafts) != 0 {
		t.Errorf("drafted %+v", h.drafts)
	}

	if got := events.kinds(); !slices.Equal(got, []string{"repo_start", "repo_done"}) || events[1].Err != err.Error() {
		t.Errorf("events %q, %+v", got, events)
	}
}

// TestDoFails: each failure is reported, and a draft that could not be
// finished is deleted.
func TestDoFails(t *testing.T) {
	for _, tc := range []struct {
		fail, want string
		asked      []string
	}{
		{"latest", "reading the latest release: failed", []string{"latest"}},
		{"create", "creating release v0.1.3: failed", []string{"latest", "create"}},
		{"upload game.apk", "uploading game.apk: failed", []string{"latest", "create", "upload game.apk", "delete"}},
		{"publish", "publishing the release: failed", []string{"latest", "create", "upload game.apk", "upload notes.txt", "publish", "delete"}},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			c := game(t)
			h := &host{fail: tc.fail}

			var events recorded

			err := release.Do(t.Context(), c, h, release.System, &events)
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %v, want %q", err, tc.want)
			}

			if !slices.Equal(h.asked, tc.asked) {
				t.Errorf("asked %q, want %q", h.asked, tc.asked)
			}

			if done := events[len(events)-1]; done.Kind != event.RepoDone || done.Err != tc.want {
				t.Errorf("last event %+v", done)
			}
		})
	}
}

// TestDoDeleteFails: a draft that could not be deleted is said too.
func TestDoDeleteFails(t *testing.T) {
	c := game(t)
	h := &deleteFails{fail: "publish"}

	err := release.Do(t.Context(), c, h, release.System, nil)
	if err == nil || !strings.Contains(err.Error(), "publishing the release: failed") || !strings.Contains(err.Error(), "deleting the draft of v0.1.3: gone") {
		t.Errorf("got %v", err)
	}
}

type deleteFails struct{ host }

func (*deleteFails) Delete(context.Context, string, string, int64) error { return errors.New("gone") }

// TestDoRefuses: a repository that declares no release, or one that cannot
// be built, is not released.
func TestDoRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, definition, makefile, want string
	}{
		{"no release", `{"kind": "cli"}`, makefile, `devtool.json declares no "release"`},
		{"no version", `{"release": {"make": "app-release", "assets": {"a": "b"}}}`, makefile, `the release in devtool.json names no "version"`},
		{"no target", `{"release": {"version": "1", "assets": {"a": "b"}}}`, makefile, `the release in devtool.json names neither a "make" target nor "android"`},
		{"no assets", `{"release": {"version": "1", "make": "app-release"}}`, makefile, `the release in devtool.json names no "assets"`},
		{"unreadable", `{`, makefile, "devtool.json"},
		{"the build fails", definition, "app-release:\n\techo broken; false\n", "make app-release: exit status 2\n"},
		{"an asset is missing", definition, "app-release:\n\tmkdir -p bin\n\ttouch bin/game.apk\n", "make app-release wrote no bin/notes.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := game(t)
			c.commit(t, "change", map[string]string{"devtool.json": tc.definition, "Makefile": tc.makefile})

			h := &host{}

			err := release.Do(t.Context(), c, h, release.System, nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}

			if len(h.drafts) != 0 {
				t.Errorf("drafted %+v", h.drafts)
			}
		})
	}
}

// TestDoNotAGitRepository: a count git cannot give is a failure.
func TestDoNotAGitRepository(t *testing.T) {
	c := checkout{dir: t.TempDir()}
	if err := os.WriteFile(c.path("devtool.json"), []byte(definition), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := release.Do(t.Context(), c, &host{}, release.System, nil); err == nil || !strings.Contains(err.Error(), "git rev-parse HEAD") {
		t.Errorf("got %v", err)
	}
}

// TestDoLeftOver: what an earlier build left is no asset of this one.
func TestDoLeftOver(t *testing.T) {
	c := game(t)
	c.commit(t, "build less", map[string]string{"Makefile": "app-release:\n\tmkdir -p bin\n\ttouch bin/game.apk\n"})

	if err := os.MkdirAll(c.path("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(c.path("bin/notes.txt"), []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	h := &host{}

	err := release.Do(t.Context(), c, h, release.System, nil)
	if err == nil || !strings.Contains(err.Error(), "make app-release wrote no bin/notes.txt") {
		t.Errorf("got %v, want the left-over asset refused", err)
	}

	if len(h.drafts) != 0 {
		t.Errorf("drafted %+v", h.drafts)
	}
}
