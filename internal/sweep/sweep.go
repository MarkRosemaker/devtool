// Package sweep frees disk space taken by the clones under a
// github.com/OWNER/NAME folder: it removes those left alone for long that
// GitHub holds every commit of, and reports what keeps the others.
package sweep

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options say where the clones are and what to do with them.
type Options struct {
	// Root holds the clones as OWNER/NAME.
	Root string

	// Stale is how long a clone has to be left alone to be removed.
	Stale time.Duration

	// Remove removes the clones that are safe to remove; without it, they
	// are only listed.
	Remove bool

	// GC runs "git gc --prune=now --aggressive" in each clone kept.
	GC bool

	// MinSize is the size from which a .git folder, or an ignored file a
	// build makes again, is worth listing.
	MinSize int64

	// Now is the time the clones' last touch is measured against.
	Now time.Time
}

// Clone is what was found about one clone.
type Clone struct {
	// Dir is the clone's folder, and Name its OWNER/NAME.
	Dir, Name string

	// Touched is when it was last worked in: a file changed, or a commit,
	// checkout or pull made.
	Touched time.Time

	// GitSize is the size of its .git folder, Size of the whole folder.
	GitSize, Size int64

	// Problems are what would be lost were it removed, or what kept it from
	// being checked.
	Problems []string

	// Ignored are its files git ignores, each a file or a whole folder.
	Ignored []Ignored

	// Removed says it was removed, or would have been without dry run.
	Removed bool

	// GCBefore and GCAfter are .git's size around "git gc", where it ran.
	GCBefore, GCAfter int64
}

// Ignored is a file or folder git ignores.
type Ignored struct {
	Path string
	Size int64

	// Rebuilt says a build or a tool makes it again, such as node_modules;
	// anything else would be lost with the clone.
	Rebuilt bool
}

// Kept are the ignored files that would be lost with the clone.
func (c *Clone) Kept() []Ignored {
	var kept []Ignored

	for _, ig := range c.Ignored {
		if !ig.Rebuilt {
			kept = append(kept, ig)
		}
	}

	return kept
}

// Safe says removing it loses nothing: nothing uncommitted, no commit
// GitHub lacks, and no ignored file a build does not make again.
func (c *Clone) Safe() bool { return len(c.Problems) == 0 && len(c.Kept()) == 0 }

// parallel is how many clones are checked at once, mostly waiting on GitHub.
const parallel = 8

// Sweep checks each clone under the root, removes those left alone longer
// than Stale that are safe to remove, where Remove says so, and runs git gc
// in the others, where GC says so.
func Sweep(ctx context.Context, opts Options) ([]*Clone, error) {
	dirs, err := clones(opts.Root)
	if err != nil {
		return nil, err
	}

	found := make([]*Clone, len(dirs))

	var wg sync.WaitGroup

	sem := make(chan struct{}, parallel)

	for i, dir := range dirs {
		wg.Go(func() {
			sem <- struct{}{}
			defer func() { <-sem }()

			found[i] = Inspect(ctx, opts.Root, dir)
		})
	}

	wg.Wait()

	for _, c := range found {
		if err := ctx.Err(); err != nil {
			return found, err
		}

		if c.Safe() && opts.Now.Sub(c.Touched) >= opts.Stale {
			c.Removed = true

			if opts.Remove {
				if err := os.RemoveAll(c.Dir); err != nil {
					return found, fmt.Errorf("removing %s: %w", c.Name, err)
				}

				// The owner's folder goes with its last clone; it fails otherwise.
				_ = os.Remove(filepath.Dir(c.Dir))
			}

			continue
		}

		if opts.GC && c.GitSize > 0 {
			c.GCBefore = c.GitSize
			if _, err := git(ctx, c.Dir, "gc", "--quiet", "--prune=now", "--aggressive"); err != nil {
				c.Problems = append(c.Problems, fmt.Sprintf("git gc failed: %v", err))
			}

			c.GCAfter, _ = gitDirSize(ctx, c.Dir)
		}
	}

	return found, nil
}

// clones lists the folders two levels under root that are git clones.
func clones(root string) ([]string, error) {
	owners, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}

	var dirs []string

	for _, o := range owners {
		if !o.IsDir() {
			continue
		}

		repos, err := os.ReadDir(filepath.Join(root, o.Name()))
		if err != nil {
			return nil, err
		}

		for _, r := range repos {
			dir := filepath.Join(root, o.Name(), r.Name())
			if _, err := os.Stat(filepath.Join(dir, ".git")); r.IsDir() && err == nil {
				dirs = append(dirs, dir)
			}
		}
	}

	return dirs, nil
}

// Inspect finds out what removing the clone in dir would lose. It fetches
// from origin first, so it compares with what GitHub holds now.
func Inspect(ctx context.Context, root, dir string) *Clone {
	c := &Clone{Dir: dir}
	c.Name, _ = filepath.Rel(root, dir)
	c.Name = filepath.ToSlash(c.Name)

	problem := func(format string, a ...any) { c.Problems = append(c.Problems, fmt.Sprintf(format, a...)) }

	// Before any git command, which may touch the index.
	touched, size, err := lastTouched(dir)
	if err != nil {
		problem("reading it: %v", err)

		return c
	}

	c.Touched, c.Size = touched, size

	if c.GitSize, err = gitDirSize(ctx, dir); err != nil {
		problem("not a clone git can read: %v", err)

		return c
	}

	if reflog, ok := lastReflog(ctx, dir); ok && reflog.After(c.Touched) {
		c.Touched = reflog
	}

	url, err := git(ctx, dir, "config", "--get", "remote.origin.url")
	if err != nil || !onGitHub(url) {
		problem("its origin is not on github.com")
	} else if _, err := git(ctx, dir, "fetch", "--quiet", "--prune", "--no-recurse-submodules", "origin"); err != nil {
		problem("fetching from GitHub failed: %v", err)
	}

	status, err := gitRaw(ctx, dir, "status", "--porcelain=v1", "-z", "--ignored", "--untracked-files=normal")
	if err != nil {
		problem("git status failed: %v", err)

		return c
	}

	changed := 0
	entries := strings.Split(status, "\x00")

	for i := 0; i < len(entries); i++ {
		entry := entries[i]

		switch {
		case len(entry) < 4:
		case strings.HasPrefix(entry, "!! "):
			c.Ignored = append(c.Ignored, ignored(dir, entry[3:]))
		default:
			changed++

			if entry[0] == 'R' || entry[0] == 'C' {
				i++ // the old name
			}
		}
	}

	if changed > 0 {
		problem("%d uncommitted or untracked changes", changed)
	}

	slices.SortFunc(c.Ignored, func(a, b Ignored) int { return int(b.Size - a.Size) })

	for _, b := range unpushed(ctx, dir) {
		problem("%s", b)
	}

	if _, err := git(ctx, dir, "rev-parse", "--quiet", "--verify", "refs/stash"); err == nil {
		problem("it has stashed changes")
	}

	if out, err := git(ctx, dir, "worktree", "list", "--porcelain"); err == nil && strings.Count(out, "worktree ") > 1 {
		problem("it has other worktrees")
	}

	return c
}

// onGitHub says a remote's URL is on github.com.
func onGitHub(url string) bool {
	for _, prefix := range []string{"https://github.com/", "git@github.com:", "ssh://git@github.com/"} {
		if strings.HasPrefix(url, prefix) {
			return true
		}
	}

	return false
}

// unpushed describes each branch, and a detached HEAD, with commits GitHub
// lacks. A branch merged by squashing counts as pushed: its change is on the
// default branch, though its commits are not.
func unpushed(ctx context.Context, dir string) []string {
	out, err := git(ctx, dir, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return []string{fmt.Sprintf("listing its branches failed: %v", err)}
	}

	refs := strings.Fields(out)
	if head, err := git(ctx, dir, "symbolic-ref", "--quiet", "HEAD"); err != nil || head == "" {
		refs = append(refs, "HEAD")
	}

	base := defaultBranch(ctx, dir)

	var found []string

	for _, ref := range refs {
		n, err := git(ctx, dir, "rev-list", "--count", ref, "--not", "--remotes=origin")
		if err != nil {
			found = append(found, fmt.Sprintf("counting %s's commits failed: %v", ref, err))

			continue
		}

		if n == "0" || (base != "" && squashed(ctx, dir, base, ref)) {
			continue
		}

		found = append(found, fmt.Sprintf("%s has %s commits not on GitHub", ref, n))
	}

	return found
}

// defaultBranch is origin's default branch, such as origin/main, or "" where
// there is none.
func defaultBranch(ctx context.Context, dir string) string {
	if ref, err := git(ctx, dir, "rev-parse", "--abbrev-ref", "origin/HEAD"); err == nil && ref != "origin/HEAD" {
		return ref
	}

	for _, ref := range []string{"origin/main", "origin/master"} {
		if _, err := git(ctx, dir, "rev-parse", "--quiet", "--verify", ref); err == nil {
			return ref
		}
	}

	return ""
}

// squashed says ref's change, taken as one commit, is already on base, as it
// is once its pull request merged squashed.
func squashed(ctx context.Context, dir, base, ref string) bool {
	mb, err := git(ctx, dir, "merge-base", base, ref)
	if err != nil {
		return false
	}

	one, err := git(ctx, dir, "commit-tree", ref+"^{tree}", "-p", mb, "-m", "squashed")
	if err != nil {
		return false
	}

	out, err := git(ctx, dir, "cherry", base, one)

	return err == nil && strings.HasPrefix(out, "-")
}

// rebuilt are the names of ignored files and folders a build or a tool makes
// again, so they are not lost with the clone.
var rebuilt = []string{
	"node_modules", ".cache", "dist", "bin", "build", "target", "tmp",
	"public", "resources", ".hugo_build.lock", "_vendor",
	"coverage.out", "coverage.txt", "cover.out",
	".DS_Store", ".idea", ".vscode", "__pycache__", ".pytest_cache", ".venv",
}

// ignored sizes an ignored path, relative to dir, and says whether it is
// made again.
func ignored(dir, rel string) Ignored {
	rel = strings.TrimSuffix(rel, "/")
	ig := Ignored{Path: rel}
	ig.Size, _ = size(filepath.Join(dir, rel), nil)

	for part := range strings.SplitSeq(rel, "/") {
		if slices.Contains(rebuilt, part) || strings.HasSuffix(part, ".test") || strings.HasSuffix(part, ".prof") {
			ig.Rebuilt = true
		}
	}

	return ig
}

// lastTouched is when a file in dir, outside .git and what is rebuilt, last
// changed, and dir's whole size.
func lastTouched(dir string) (time.Time, int64, error) {
	var last time.Time

	total, err := size(dir, func(path string, d fs.DirEntry, info fs.FileInfo) bool {
		if d.IsDir() && (d.Name() == ".git" || slices.Contains(rebuilt, d.Name())) && path != dir {
			return false
		}

		if !d.IsDir() && info.ModTime().After(last) {
			last = info.ModTime()
		}

		return true
	})

	return last, total, err
}

// size adds up the files under path. visit, where given, sees each entry,
// and a folder it says false to is still counted but not visited.
func size(path string, visit func(string, fs.DirEntry, fs.FileInfo) bool) (int64, error) {
	var total int64

	err := filepath.WalkDir(path, func(p string, d fs.DirEntry, err error) error {
		var info fs.FileInfo
		if err == nil {
			info, err = d.Info()
		}

		switch {
		case errors.Is(err, fs.ErrNotExist) && p != path:
			return nil // gone since its folder was listed, as git's lock files come and go
		case err != nil:
			return err
		}

		if visit != nil && !visit(p, d, info) {
			n, err := size(p, nil)
			total += n

			if err != nil {
				return err
			}

			return filepath.SkipDir
		}

		if d.Type().IsRegular() {
			total += info.Size()
		}

		return nil
	})

	return total, err
}

// gitDirSize is the size of dir's git folder, wherever its .git points.
func gitDirSize(ctx context.Context, dir string) (int64, error) {
	gd, err := git(ctx, dir, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return 0, err
	}

	return size(gd, nil)
}

// lastReflog is the time of HEAD's latest reflog entry: the last commit,
// checkout or pull. Read from the entry rather than the file's time, which
// git gc changes.
func lastReflog(ctx context.Context, dir string) (time.Time, bool) {
	path, err := git(ctx, dir, "rev-parse", "--git-path", "logs/HEAD")
	if err != nil {
		return time.Time{}, false
	}

	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}

	f, err := os.Open(path)
	if err != nil {
		return time.Time{}, false
	}
	defer f.Close()

	var line string

	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)

	for sc.Scan() {
		line = sc.Text()
	}

	// OLD NEW NAME <EMAIL> UNIX ZONE\tMESSAGE
	head, _, _ := strings.Cut(line, "\t")

	fields := strings.Fields(head)
	if len(fields) < 2 {
		return time.Time{}, false
	}

	unix, err := strconv.ParseInt(fields[len(fields)-2], 10, 64)
	if err != nil {
		return time.Time{}, false
	}

	return time.Unix(unix, 0), true
}

// git runs git in dir and returns what it wrote, trimmed.
func git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := gitRaw(ctx, dir, args...)

	return strings.TrimSpace(out), err
}

// gitRaw runs git in dir and returns what it wrote. It never prompts: a fetch
// that needs a password fails instead.
func gitRaw(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return "", errors.New(firstLine(msg))
		}

		return "", err
	}

	return string(out), nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")

	return line
}
