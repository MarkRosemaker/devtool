package gorepo

import (
	"context"
	"errors"
	"io"
	"os"
	"reflect"

	"github.com/MarkRosemaker/ghrepo"
	golangcijson "github.com/MarkRosemaker/golangci-json"
	"github.com/golangci/golangci-lint/v2/pkg/config"
	"github.com/golangci/golangci-lint/v2/pkg/fsutils"
)

// GolangCILint runs golangci-lint with the repository's own config. A
// repository with no Go files to lint passes.
func (r Repository) GolangCILint(ctx context.Context) error {
	return r.golangCILint(ctx, false, nil)
}

// GolangCILintFix is GolangCILint with --fix, which applies the fixes
// golangci-lint can make itself.
func (r Repository) GolangCILintFix(ctx context.Context) error {
	return r.golangCILint(ctx, true, nil)
}

// GolangCILintWithLinters runs golangci-lint with these linters only; a setting left at its zero value keeps
// golangci-lint's default, so a default of true cannot be turned off. Paths in an exclusion are relative to the
// repository.
func (r Repository) GolangCILintWithLinters(ctx context.Context, fix bool, settings config.Linters) error {
	return r.golangCILint(ctx, fix, &settings)
}

func (r Repository) golangCILint(ctx context.Context, fix bool, linters *config.Linters) error {
	// waits for another golangci-lint on this machine rather than giving up after five seconds
	args := []string{"run", "--allow-serial-runners"}
	if fix {
		args = append(args, "--fix")
	}

	if linters != nil {
		tmp, err := os.CreateTemp("", "golangci-*.json")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name()) //nolint:errcheck

		// close before golangci-lint reads it, and before the deferred remove, which Windows refuses on an open file
		if err := errors.Join(writeConfig(tmp, *linters), tmp.Close()); err != nil {
			return err
		}

		args = append(args, "-c", tmp.Name())
	}

	if _, err := r.ExecCommand(ctx, "golangci-lint", args...); err != nil {
		const noPackagesMsg = "level=error msg=\"Running error: context loading failed: no go files to analyze: running `go mod tidy` may solve the problem\""
		if execErr := (ghrepo.ExecError{}); errors.As(err, &execErr) &&
			execErr.Out == noPackagesMsg {
			return nil
		}

		return err
	}

	return nil
}

// writeConfig writes a golangci-lint configuration that runs linters, through golangci-json, which writes it as
// golangci-lint reads it. A setting left at its zero value takes golangci-lint's default first: golangci-json writes a
// zero as meant, so godot's period, true by default, would otherwise be turned off.
func writeConfig(w io.Writer, linters config.Linters) error {
	withDefaults(reflect.ValueOf(&linters).Elem(), reflect.ValueOf(config.NewDefault().Linters))

	return golangcijson.MarshalWrite(w, config.Config{
		Version: "2",
		// from the repository, not from the temporary directory that holds the config
		Run:     config.Run{RelativePathMode: fsutils.RelativePathModeWd},
		Linters: linters,
	})
}

// withDefaults sets each field of v left at its zero value to the one def holds, field by field through structs, so
// what a caller set stays.
func withDefaults(v, def reflect.Value) {
	switch {
	case v.Kind() == reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				withDefaults(v.Field(i), def.Field(i))
			}
		}
	case v.IsZero() && !def.IsZero():
		v.Set(def)
	}
}
