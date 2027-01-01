package maintain

import (
	"context"
	"fmt"
	"go/version"
	"os"
	"runtime"
	"strconv"
	"strings"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// GoFloor is the lowest go directive a maintained repository keeps: the
// language version of the toolchain this build of devtool was made with, as
// "1.27". Every machine that maintains the portfolio has at least that Go,
// as it built devtool. A development toolchain gives none, "".
func GoFloor() string {
	return strings.TrimPrefix(version.Lang(runtime.Version()), "go")
}

// previousGo is the release before floor, "1.26" for "1.27": the oldest Go
// still supported upstream, which a public library is raised to at most, as
// what it requires every module that imports it requires too.
func previousGo(floor string) string {
	major, minor, ok := strings.Cut(floor, ".")
	if !ok {
		return floor
	}

	n, err := strconv.Atoi(minor)
	if err != nil || n == 0 {
		return floor
	}

	return major + "." + strconv.Itoa(n-1)
}

// goFloorFor is the floor for this repository: floor, but the release before
// it for a public library or API library.
func goFloorFor(repo engine.Repo, def Definition, floor string) string {
	if !repo.Private() && (def.Kind == KindLibrary || def.Kind == KindAPILib) {
		return previousGo(floor)
	}

	return floor
}

// GoDirectiveTask raises go.mod's go line to floor where it is lower, see
// [goFloorFor], so a repository with few dependencies, which they would
// otherwise never raise, gets the language features the rest of the
// portfolio has, and a Hugo repository's workflow, which sets up the Go its
// go.mod names, a Go that can fetch the toolchain devtool needs. A line
// already there or higher is left alone, as is a repository with no go.mod.
func GoDirectiveTask(repo engine.Repo, floor string) engine.Task {
	return engine.Task{
		Name:  "raise the go directive",
		Short: "go",
		Run: func(ctx context.Context) error {
			if floor == "" {
				return nil
			}

			src, err := afero.ReadFile(repo.Fs(), "go.mod")
			if os.IsNotExist(err) {
				return nil
			} else if err != nil {
				return err
			}

			mod, err := modfile.ParseLax("go.mod", src, nil)
			if err != nil {
				return fmt.Errorf("reading go.mod: %w", err)
			}

			def, _, err := LoadDefinition(repo.Fs())
			if err != nil {
				return err
			}

			want := goFloorFor(repo, def, floor)
			if mod.Go != nil && version.Compare("go"+mod.Go.Version, "go"+want) >= 0 {
				return nil
			}

			// The go command's own edit, which keeps go.mod as the go command
			// would write it.
			if _, err := repo.ExecCommand(ctx, "go", "mod", "edit", "-go="+want); err != nil {
				return err
			}

			// A Hugo repository requires Hugo modules, which no Go code
			// imports: tidying would drop them all.
			if def.Kind.Hugo() {
				return nil
			}

			// What the new version changes in the module files and vendor/.
			if _, err := repo.ExecCommand(ctx, "go", "mod", "tidy"); err != nil {
				return err
			}

			if ok, err := afero.DirExists(repo.Fs(), "vendor"); err != nil {
				return err
			} else if ok {
				if _, err := repo.ExecCommand(ctx, "go", "mod", "vendor"); err != nil {
					return err
				}
			}

			return nil
		},
	}
}
