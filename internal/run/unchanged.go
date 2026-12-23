package run

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
)

// cleanState is the commit a repository's run ended clean at, and the Go
// toolchain it built with, for the next run to tell whether anything that
// could change what its tests, vet, linter and generators find has moved.
func cleanState(ctx context.Context, repo engine.Repo) (config.Clean, error) {
	head, err := repo.ExecCommand(ctx, "git", "rev-parse", "HEAD")
	if err != nil {
		return config.Clean{}, err
	}

	goVersion, err := repo.ExecCommand(ctx, "go", "version")
	if err != nil {
		return config.Clean{}, err
	}

	return config.Clean{
		Commit: strings.TrimSpace(string(head)),
		Go:     strings.TrimSpace(string(goVersion)),
	}, nil
}

// withUnchanged has spec skip what nothing since clean changed: by the rules
// for Go code, or for a Hugo site where the repository brings its own test.
func withUnchanged(spec engine.Spec, repo engine.Repo, clean config.Clean) engine.Spec {
	if spec.Test != nil {
		spec.Unchanged = func(ctx context.Context) bool { return hugoUnchangedSince(ctx, repo, clean) }
	} else {
		spec.Unchanged = func(ctx context.Context) bool { return unchangedSince(ctx, repo, clean) }
	}

	return spec
}

// unchangedSince reports that nothing in the repository since clean, committed
// or not, could change what its tests, vet, linter or generators find: the
// same toolchain, and a difference of nothing but [ignorable] files. Anything
// it cannot tell is a change.
func unchangedSince(ctx context.Context, repo engine.Repo, clean config.Clean) bool {
	_, err := repo.Fs().Stat("vendor/modules.txt")
	vendored := err == nil

	return changedOnly(ctx, repo, clean, true, func(p string) bool {
		return ignorable(ctx, repo, clean.Commit, p, vendored)
	})
}

// hugoUnchangedSince reports that nothing since clean could change what a Hugo
// site's build or a pure task on its templates finds. What builds it is Hugo
// and the tools devtool.json pins, not the Go installed, so only the files
// count: a module version moved in go.mod is a change, since Hugo modules are
// not vendored, and so are package.json and its lock.
func hugoUnchangedSince(ctx context.Context, repo engine.Repo, clean config.Clean) bool {
	return changedOnly(ctx, repo, clean, false, func(p string) bool {
		return hugoIgnorable(ctx, repo, clean.Commit, p)
	})
}

// hugoIgnorable reports that a change to p since commit cannot change what a
// Hugo site's build or its template checks find: go.sum, which only checks the
// modules, devtool.json where its pins have not moved, and what is inert.
func hugoIgnorable(ctx context.Context, repo engine.Repo, commit, p string) bool {
	switch p {
	case "go.sum":
		return true
	case maintain.DefinitionPath:
		return compare(ctx, repo, commit, p, samePins)
	default:
		return maintain.Inert(p)
	}
}

// lintUnchangedSince reports that nothing since clean could change what the
// linter finds: the same toolchain, linter pin and configuration, and no
// hand-written Go code changed. The linter reports nothing in generated code,
// so a regenerated library, its vendored dependencies and the versions in its
// go.mod are left to the next change to hand-written code to lint over.
func lintUnchangedSince(ctx context.Context, repo engine.Repo, clean config.Clean) bool {
	return changedOnly(ctx, repo, clean, true, func(p string) bool {
		return lintIgnorable(ctx, repo, clean.Commit, p)
	})
}

// changedOnly reports that every path changed since clean, committed or not,
// is one ignore lets pass, and where sameGo, that Go is clean's too. Anything
// it cannot tell is a change.
func changedOnly(ctx context.Context, repo engine.Repo, clean config.Clean, sameGo bool, ignore func(p string) bool) bool {
	if clean.Commit == "" {
		return false
	}

	if now, err := cleanState(ctx, repo); err != nil || sameGo && now.Go != clean.Go {
		return false
	}

	// Renames as a deletion and an addition, so neither side goes unseen,
	// and files git does not track yet, such as a task's new ones.
	out, err := repo.ExecCommand(ctx, "git", "diff", "--name-only", "--no-renames", clean.Commit)
	if err != nil {
		return false
	}

	untracked, err := repo.ExecCommand(ctx, "git", "ls-files", "--others", "--exclude-standard")
	if err != nil {
		return false
	}

	for p := range strings.Lines(string(out) + string(untracked)) {
		if p = strings.TrimSpace(p); p != "" && !ignore(p) {
			return false
		}
	}

	return true
}

// lintIgnorable reports that a change to p since commit cannot change what the
// linter finds: anything but the linter's configuration and pin, the
// language go.mod asks for, and Go code by hand outside vendor/.
func lintIgnorable(ctx context.Context, repo engine.Repo, commit, p string) bool {
	switch {
	case p == ".golangci.yaml":
		return false
	case p == maintain.DefinitionPath:
		return compare(ctx, repo, commit, p, samePins)
	case p == "go.mod":
		return compare(ctx, repo, commit, p, onlyVersionsMoved)
	case strings.HasPrefix(p, "vendor/"):
		return true
	case path.Ext(p) == ".go":
		return generated(ctx, repo, commit, p)
	default:
		return true
	}
}

// generated reports that the Go file p is generated code, as it was at commit
// and as it is now, wherever it exists.
func generated(ctx context.Context, repo engine.Repo, commit, p string) bool {
	var versions [][]byte

	if before, err := repo.ExecCommand(ctx, "git", "show", commit+":"+p); err == nil {
		versions = append(versions, before)
	}

	if after, err := afero.ReadFile(repo.Fs(), p); err == nil {
		versions = append(versions, after)
	}

	for _, src := range versions {
		f, err := parser.ParseFile(token.NewFileSet(), p, src, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil || !ast.IsGenerated(f) {
			return false
		}
	}

	return len(versions) > 0
}

// ignorable reports that a change to p since commit cannot change what the
// tests, vet, linter or generators find.
//
// devtool.json only where the tools it pins have not moved, and never the
// linter's configuration. go.mod and vendor/modules.txt where only the
// versions required moved, and only in a repository that vendors them, where
// vendor/ holds the code those versions build with. go.sum, which only checks
// it.
func ignorable(ctx context.Context, repo engine.Repo, commit, p string, vendored bool) bool {
	switch {
	case p == "go.sum":
		return true
	case p == "vendor/modules.txt":
		return vendored && compare(ctx, repo, commit, p, sameModules)
	case p == "go.mod":
		return vendored && compare(ctx, repo, commit, p, onlyVersionsMoved)
	case p == maintain.DefinitionPath:
		return compare(ctx, repo, commit, p, samePins)
	case p == ".golangci.yaml":
		return false
	case strings.HasPrefix(p, "vendor/"):
		return vendoredDocument(p)
	default:
		return maintain.Inert(p)
	}
}

// vendoredDocuments are the files of a dependency that a build of it never
// reads: what devtool writes there, by name.
var vendoredDocuments = []string{
	maintain.DefinitionPath, "LICENSE", "Makefile", ".golangci.yaml", ".gitignore", ".gitattributes",
}

// vendoredDocument reports that p, under vendor/, is documentation or
// configuration of a dependency rather than its code: what devtool writes in
// it, Markdown and make fragments.
func vendoredDocument(p string) bool {
	switch path.Ext(p) {
	case ".md", ".mk":
		return true
	}

	return slices.Contains(vendoredDocuments, path.Base(p))
}

// compare reports whether same holds for p as it was at commit and as it is now.
func compare(ctx context.Context, repo engine.Repo, commit, p string, same func(before, after []byte) bool) bool {
	before, err := repo.ExecCommand(ctx, "git", "show", commit+":"+p)
	if err != nil {
		return false
	}

	after, err := afero.ReadFile(repo.Fs(), p)
	if err != nil {
		return false
	}

	return same(before, after)
}

// samePins reports that two devtool.json pin the same tools.
func samePins(before, after []byte) bool {
	a, okA := definition(before)
	b, okB := definition(after)

	return okA && okB && maps.Equal(a.Tools, b.Tools)
}

func definition(b []byte) (maintain.Definition, bool) {
	fs := afero.NewMemMapFs()
	if afero.WriteFile(fs, maintain.DefinitionPath, b, 0o644) != nil {
		return maintain.Definition{}, false
	}

	def, _, err := maintain.LoadDefinition(fs)

	return def, err == nil
}

// onlyVersionsMoved reports that two go.mod differ in nothing but the versions
// they require: the same module, language, toolchain, requirements, tools,
// replacements and exclusions.
func onlyVersionsMoved(before, after []byte) bool {
	a, errA := modfile.ParseLax("go.mod", before, nil)
	b, errB := modfile.ParseLax("go.mod", after, nil)

	return errA == nil && errB == nil && bytes.Equal(shape(a), shape(b))
}

// sameModules reports that two vendor/modules.txt differ in nothing but the
// versions of the modules they list: the same modules, packages, and Go
// language versions, which change how a module's code compiles.
func sameModules(before, after []byte) bool {
	return slices.Equal(modulesShape(before), modulesShape(after))
}

// modulesShape is a vendor/modules.txt with the module versions left out.
func modulesShape(b []byte) []string {
	var lines []string

	for line := range strings.Lines(string(b)) {
		if fields := strings.Fields(line); len(fields) > 2 && fields[0] == "#" {
			line = "# " + fields[1] + " " + strings.Join(fields[3:], " ")
		}

		lines = append(lines, strings.TrimSpace(line))
	}

	return lines
}

// shape is a go.mod with its required versions left out.
func shape(f *modfile.File) []byte {
	var b bytes.Buffer

	if f.Module != nil {
		b.WriteString("module " + f.Module.Mod.Path + "\n")
	}

	if f.Go != nil {
		b.WriteString("go " + f.Go.Version + "\n")
	}

	if f.Toolchain != nil {
		b.WriteString("toolchain " + f.Toolchain.Name + "\n")
	}

	for _, d := range f.Godebug {
		b.WriteString("godebug " + d.Key + "=" + d.Value + "\n")
	}

	for _, r := range f.Require {
		b.WriteString("require " + r.Mod.Path)

		if r.Indirect {
			b.WriteString(" indirect")
		}

		b.WriteString("\n")
	}

	for _, t := range f.Tool {
		b.WriteString("tool " + t.Path + "\n")
	}

	for _, r := range f.Replace {
		b.WriteString("replace " + r.Old.String() + " => " + r.New.String() + "\n")
	}

	for _, e := range f.Exclude {
		b.WriteString("exclude " + e.Mod.String() + "\n")
	}

	return b.Bytes()
}
