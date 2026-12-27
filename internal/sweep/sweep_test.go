package sweep_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MarkRosemaker/devtool/internal/sweep"
)

// world is a folder of clones whose github.com is a folder of bare
// repositories, as git's insteadOf rewrites it.
type world struct {
	t            *testing.T
	root, remote string
}

func newWorld(t *testing.T) *world {
	t.Helper()

	w := &world{t: t, root: t.TempDir(), remote: t.TempDir()}

	for i, kv := range [][2]string{
		{"url." + w.remote + "/.insteadOf", "https://github.com/"},
		{"user.name", "t"},
		{"user.email", "t@example.com"},
		{"init.defaultBranch", "main"},
		{"commit.gpgSign", "false"},
	} {
		t.Setenv("GIT_CONFIG_KEY_"+string(rune('0'+i)), kv[0])
		t.Setenv("GIT_CONFIG_VALUE_"+string(rune('0'+i)), kv[1])
		t.Setenv("GIT_CONFIG_COUNT", string(rune('0'+i+1)))
	}

	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	return w
}

func (w *world) git(dir string, args ...string) {
	w.t.Helper()

	out, err := exec.CommandContext(w.t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		w.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func (w *world) write(dir, name, content string) {
	w.t.Helper()

	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.t.Fatal(err)
	}

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// clone makes OWNER/NAME on GitHub, with a first commit, and clones it.
func (w *world) clone(name string, files map[string]string) string {
	w.t.Helper()

	bare := filepath.Join(w.remote, name+".git")
	w.git(w.remote, "init", "-q", "--bare", bare)

	seed := w.t.TempDir()
	w.git(seed, "init", "-q")

	files["README.md"] = "# " + name

	for f, content := range files {
		w.write(seed, f, content)
	}

	w.git(seed, "add", ".")
	w.git(seed, "commit", "-qm", "first")
	w.git(seed, "push", "-q", bare, "main")

	dir := filepath.Join(w.root, name)
	w.git(w.root, "clone", "-q", "https://github.com/"+name, dir)

	return dir
}

func (w *world) sweep(opts sweep.Options) map[string]*sweep.Clone {
	w.t.Helper()

	opts.Root = w.root
	if opts.Now.IsZero() {
		opts.Now = time.Now().Add(400 * 24 * time.Hour)
	}

	if opts.Stale == 0 {
		opts.Stale = 180 * 24 * time.Hour
	}

	clones, err := sweep.Sweep(w.t.Context(), opts)
	if err != nil {
		w.t.Fatal(err)
	}

	found := map[string]*sweep.Clone{}
	for _, c := range clones {
		found[c.Name] = c
	}

	return found
}

func exists(path string) bool {
	_, err := os.Stat(path)

	return err == nil
}

// TestAnOldPushedCloneIsRemoved: a clone left alone for long, with nothing
// GitHub lacks, is listed, and removed with --remove, its owner's folder too.
func TestAnOldPushedCloneIsRemoved(t *testing.T) {
	w := newWorld(t)
	dir := w.clone("alice/old", map[string]string{})

	if c := w.sweep(sweep.Options{})["alice/old"]; !c.Removed || len(c.Problems) > 0 {
		t.Fatalf("got %+v, want it listed as safe to remove", c)
	}

	if !exists(dir) {
		t.Fatal("removed without --remove")
	}

	w.sweep(sweep.Options{Remove: true})

	if exists(filepath.Dir(dir)) {
		t.Error("the clone or its owner's folder is still there")
	}
}

// TestARecentCloneStays: a clone worked in lately stays, though it is safe.
func TestARecentCloneStays(t *testing.T) {
	w := newWorld(t)
	dir := w.clone("alice/app", map[string]string{})

	now := time.Now().Add(400 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "README.md"), now, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}

	c := w.sweep(sweep.Options{Now: now, Remove: true})["alice/app"]
	if c.Removed || !c.Safe() || !exists(dir) {
		t.Errorf("got %+v, want it kept, and safe", c)
	}

	if !c.Touched.Equal(now.Add(-24 * time.Hour)) {
		t.Errorf("touched %v, want when README.md changed", c.Touched)
	}
}

// TestACommitTouchesAClone: a commit, as the reflog has it, is a touch.
func TestACommitTouchesAClone(t *testing.T) {
	w := newWorld(t)
	dir := w.clone("alice/app", map[string]string{})

	now := time.Now().Add(400 * 24 * time.Hour)
	old := now.Add(-300 * 24 * time.Hour)

	if err := os.Chtimes(filepath.Join(dir, "README.md"), old, old); err != nil {
		t.Fatal(err)
	}

	t.Setenv("GIT_COMMITTER_DATE", now.Add(-time.Hour).Format(time.RFC3339))
	w.git(dir, "commit", "-q", "--allow-empty", "-m", "late")
	w.git(dir, "push", "-q")

	c := w.sweep(sweep.Options{Now: now})["alice/app"]
	if c.Removed || !c.Touched.Equal(now.Add(-time.Hour).Truncate(time.Second)) {
		t.Errorf("touched %v, removed %v; want touched by the commit, and kept", c.Touched, c.Removed)
	}
}

// TestWhatWouldBeLostKeepsAClone: each thing that would be lost with a
// clone keeps it and is named.
func TestWhatWouldBeLostKeepsAClone(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		change     func(w *world, dir string)
	}{
		{"a changed file", "1 uncommitted or untracked changes", func(w *world, dir string) {
			w.write(dir, "README.md", "changed")
		}},
		{"an untracked file", "1 uncommitted or untracked changes", func(w *world, dir string) {
			w.write(dir, "notes.txt", "mine")
		}},
		{"a staged rename", "1 uncommitted or untracked changes", func(w *world, dir string) {
			w.git(dir, "mv", "README.md", "READ.md")
		}},
		{"a commit not pushed", "main has 1 commits not on GitHub", func(w *world, dir string) {
			w.git(dir, "commit", "-q", "--allow-empty", "-m", "mine")
		}},
		{"a branch not pushed", "feat/x has 1 commits not on GitHub", func(w *world, dir string) {
			w.git(dir, "switch", "-q", "-c", "feat/x")
			w.write(dir, "x.go", "package x")
			w.git(dir, "add", ".")
			w.git(dir, "commit", "-qm", "x")
			w.git(dir, "switch", "-q", "main")
		}},
		{"a detached commit", "HEAD has 1 commits not on GitHub", func(w *world, dir string) {
			w.git(dir, "switch", "-q", "--detach")
			w.git(dir, "commit", "-q", "--allow-empty", "-m", "mine")
		}},
		{"a stash", "it has stashed changes", func(w *world, dir string) {
			w.write(dir, "README.md", "changed")
			w.git(dir, "stash", "-q")
		}},
		{"another worktree", "it has other worktrees", func(w *world, dir string) {
			w.git(dir, "worktree", "add", "-q", "--detach", filepath.Join(w.t.TempDir(), "wt"))
		}},
		{"an origin elsewhere", "its origin is not on github.com", func(w *world, dir string) {
			w.git(dir, "remote", "set-url", "origin", w.remote+"/alice/app.git")
		}},
		{"an origin GitHub does not have", "fetching from GitHub failed", func(w *world, dir string) {
			w.git(dir, "remote", "set-url", "origin", "https://github.com/alice/gone")
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t)
			dir := w.clone("alice/app", map[string]string{})
			tc.change(w, dir)

			c := w.sweep(sweep.Options{Remove: true})["alice/app"]
			if c.Removed || !exists(dir) {
				t.Error("removed")
			}

			if !slices.ContainsFunc(c.Problems, func(p string) bool { return strings.HasPrefix(p, tc.want) }) {
				t.Errorf("problems = %q, want %q", c.Problems, tc.want)
			}
		})
	}
}

// TestASquashMergedBranchIsOnGitHub: a branch whose pull request merged
// squashed has commits GitHub lacks, but not its change.
func TestASquashMergedBranchIsOnGitHub(t *testing.T) {
	w := newWorld(t)
	dir := w.clone("alice/app", map[string]string{})

	w.git(dir, "switch", "-q", "-c", "feat/x")
	w.write(dir, "x.go", "package x")
	w.git(dir, "add", ".")
	w.git(dir, "commit", "-qm", "x")
	w.write(dir, "y.go", "package x")
	w.git(dir, "add", ".")
	w.git(dir, "commit", "-qm", "y")
	w.git(dir, "switch", "-q", "main")

	// GitHub's squash merge, made elsewhere.
	other := t.TempDir()
	w.git(other, "clone", "-q", "https://github.com/alice/app", ".")
	w.write(other, "x.go", "package x")
	w.write(other, "y.go", "package x")
	w.git(other, "add", ".")
	w.git(other, "commit", "-qm", "x and y (#1)")
	w.git(other, "push", "-q")

	if c := w.sweep(sweep.Options{})["alice/app"]; !c.Removed {
		t.Errorf("problems = %q, want none", c.Problems)
	}
}

// TestIgnoredFiles: an ignored file a build makes again is no loss, any
// other is, and both are listed with their size.
func TestIgnoredFiles(t *testing.T) {
	w := newWorld(t)
	dir := w.clone("alice/app", map[string]string{".gitignore": ".env\nnode_modules/\n"})
	w.write(dir, ".env", "TOKEN=x")
	w.write(dir, "node_modules/a/index.js", strings.Repeat("x", 3000))

	c := w.sweep(sweep.Options{})["alice/app"]

	want := []sweep.Ignored{{Path: "node_modules", Size: 3000, Rebuilt: true}, {Path: ".env", Size: 7}}
	if !slices.Equal(c.Ignored, want) {
		t.Errorf("ignored = %+v, want %+v", c.Ignored, want)
	}

	if c.Removed || c.Safe() {
		t.Error("would lose .env")
	}

	if err := os.Remove(filepath.Join(dir, ".env")); err != nil {
		t.Fatal(err)
	}

	if c := w.sweep(sweep.Options{})["alice/app"]; !c.Removed {
		t.Errorf("got %+v, want node_modules no reason to keep it", c)
	}
}

// TestGC: a clone kept has git gc run in it, and its .git measured again.
func TestGC(t *testing.T) {
	w := newWorld(t)
	dir := w.clone("alice/app", map[string]string{})
	w.write(dir, "notes.txt", "mine")

	c := w.sweep(sweep.Options{GC: true})["alice/app"]
	if c.GCBefore == 0 || c.GCAfter == 0 || c.GCBefore != c.GitSize {
		t.Errorf("gc %d → %d, .git %d; want both measured", c.GCBefore, c.GCAfter, c.GitSize)
	}

	if !exists(filepath.Join(dir, ".git", "packed-refs")) {
		t.Error("git gc did not run")
	}
}

// TestOnlyClonesAreLookedAt: what is not OWNER/NAME with a .git is left out.
func TestOnlyClonesAreLookedAt(t *testing.T) {
	w := newWorld(t)
	w.clone("alice/app", map[string]string{})
	w.write(w.root, "notes.txt", "x")
	w.write(w.root, "alice/plain/file.txt", "x")

	got := w.sweep(sweep.Options{})
	if len(got) != 1 || got["alice/app"] == nil {
		t.Errorf("looked at %v", got)
	}
}

// TestWhatTouchesAClone: only a file's change or the reflog's last entry
// touch a clone; not git's own files, nor what a build makes, nor a folder.
func TestWhatTouchesAClone(t *testing.T) {
	w := newWorld(t)
	old := time.Now().Add(-300 * 24 * time.Hour).Truncate(time.Second)

	t.Setenv("GIT_COMMITTER_DATE", old.Format(time.RFC3339))

	dir := w.clone("alice/app", map[string]string{".gitignore": "node_modules/\n"})
	w.write(dir, "node_modules/a.js", "built just now")

	for _, f := range []string{"README.md", ".gitignore"} {
		if err := os.Chtimes(filepath.Join(dir, f), old, old); err != nil {
			t.Fatal(err)
		}
	}

	c := w.sweep(sweep.Options{Now: time.Now()})["alice/app"]
	if !c.Touched.Equal(old) || !c.Removed {
		t.Errorf("touched %v, removed %v; want touched %v, when the clone was made, and removed", c.Touched, c.Removed, old)
	}

	if want := c.GitSize + int64(len("built just now")); c.Size <= want {
		t.Errorf("size %d, want more than .git and node_modules, %d", c.Size, want)
	}
}
