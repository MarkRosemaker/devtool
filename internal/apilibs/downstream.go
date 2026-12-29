package apilibs

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Run runs the command name with args in dir and returns what it wrote to stdout and stderr.
type Run func(ctx context.Context, dir, name string, args ...string) ([]byte, error)

// Replacement is a module and the local checkout that stands in for it, as MODULE=DIR.
type Replacement struct {
	Module, Dir string
}

// ParseReplacement parses MODULE=DIR, making DIR absolute, as go.mod's replace needs it from a worktree elsewhere.
func ParseReplacement(s string) (Replacement, error) {
	module, dir, ok := strings.Cut(s, "=")
	if !ok || module == "" || dir == "" {
		return Replacement{}, fmt.Errorf("%q is no MODULE=DIR", s)
	}

	abs, err := filepath.Abs(dir)
	if err != nil {
		return Replacement{}, err
	}

	if _, err := os.Stat(filepath.Join(abs, "go.mod")); err != nil {
		return Replacement{}, fmt.Errorf("%s holds no module: %w", abs, err)
	}

	return Replacement{Module: module, Dir: abs}, nil
}

// Check is the step that judges a regenerated library.
type Check []string

var (
	// Test runs the library's tests.
	Test = Check{"go", "test", "./..."}
	// Compile vets the library, which compiles its tests too without running them.
	Compile = Check{"go", "vet", "./..."}
)

// Result is how one library fared.
type Result struct {
	Repo string
	// Err is where it failed, nil if its tests passed; Output is what the step that failed wrote.
	Err    error
	Output []byte
}

// Libraries are the API libraries cloned in dir that depend on module: those whose devtool.json says they are an
// apilib and whose go.mod names module, sorted by name.
func Libraries(dir, module string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}

	var repos []string

	for _, e := range entries {
		if !e.IsDir() {
			continue
		}

		def, err := os.ReadFile(filepath.Join(dir, e.Name(), "devtool.json"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}

		if !bytes.Contains(def, []byte(`"kind": "apilib"`)) {
			continue
		}

		mod, err := os.ReadFile(filepath.Join(dir, e.Name(), "go.mod"))
		if err != nil {
			continue
		}

		if bytes.Contains(mod, []byte(module+" ")) {
			repos = append(repos, e.Name())
		}
	}

	slices.Sort(repos)

	return repos, nil
}

// Missing are the repositories of repos that have no clone in dir, in repos' order.
func Missing(dir string, repos []string) []string {
	var missing []string

	for _, repo := range repos {
		if fi, err := os.Stat(filepath.Join(dir, repo)); err != nil || !fi.IsDir() {
			missing = append(missing, repo)
		}
	}

	return missing
}

// Clone clones owner/repo from GitHub into dir/repo, its last commit only, as Downstream needs no more.
func Clone(ctx context.Context, run Run, dir, owner, repo string) ([]byte, error) {
	return run(ctx, dir, "git", "clone", "--quiet", "--depth", "1", "https://github.com/"+owner+"/"+repo+".git", repo)
}

// Downstream regenerates the library cloned at dir/repo with r standing in for its module, in a worktree of its
// HEAD under tmp that it removes afterwards, and judges it with check, so the clone is left as it is.
func Downstream(ctx context.Context, run Run, dir, repo, tmp string, r Replacement, check Check) Result {
	clone := filepath.Join(dir, repo)
	wt := filepath.Join(tmp, repo)

	if out, err := run(ctx, clone, "git", "worktree", "add", "--detach", wt, "HEAD"); err != nil {
		return Result{Repo: repo, Err: fmt.Errorf("git worktree add: %w", err), Output: out}
	}

	defer run(context.WithoutCancel(ctx), clone, "git", "worktree", "remove", "--force", wt) //nolint:errcheck

	steps := [][]string{
		{"go", "mod", "edit", "-replace", r.Module + "=" + r.Dir},
		{"go", "mod", "tidy"},
	}

	if _, err := os.Stat(filepath.Join(wt, "vendor")); err == nil {
		steps = append(steps, []string{"go", "mod", "vendor"})
	}

	steps = append(steps, []string{"go", "generate", "./..."}, check)

	for _, s := range steps {
		if out, err := run(ctx, wt, s[0], s[1:]...); err != nil {
			return Result{Repo: repo, Err: fmt.Errorf("%s: %w", strings.Join(s, " "), err), Output: out}
		}
	}

	return Result{Repo: repo}
}
