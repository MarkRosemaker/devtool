package maintain

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
)

// UpdateOptions are what the generators cannot work out from the repository.
type UpdateOptions struct {
	// Holder is the copyright holder written into LICENSE.
	Holder string

	// Coverage is the figure the README badge shows and devtool.json records,
	// as recorded before the run. A run that measured coverage first, as a
	// maintained one does, uses its own measurement instead. Zero means
	// nothing was measured: the recorded figure stays, and the README
	// generator falls back to it.
	Coverage float64

	// Version is the devtool build doing the work, recorded only where the
	// run changed something else.
	Version string

	// Description and Topics come off the portfolio's list, and are recorded
	// only where the definition has none of its own: once it has, the
	// repository is where they live.
	Description string
	Topics      []string

	// RecordPrivate says the repository's Private is an answer — GitHub's,
	// on a maintained run — and so is recorded in devtool.json. Otherwise
	// there was nobody to ask, and the recorded answer stands.
	RecordPrivate bool

	// Tools installs and inspects the tools devtool.json pins. Nil leaves
	// the pins and the machine alone.
	Tools ToolOps

	// CheckLatest moves the pins to the latest releases, which needs the
	// network: a maintained run, or a local one asked to.
	CheckLatest bool

	// RefreshCatalog asks freepublicapis.com again for an API library's
	// catalog entry on its day of the week: a maintained run.
	RefreshCatalog bool

	// AdvanceYear moves LICENSE's years up to the current one: a maintained
	// run. Elsewhere the licence keeps the year it ends in, so that make
	// verify writes the same on every machine, whatever the date.
	AdvanceYear bool

	// Hosts finds where a web app or a site runs, where devtool.json does not
	// say yet; nil leaves it unsaid.
	Hosts Hosts
}

// UpdateTask returns the one task that brings everything devtool owns up to
// date — LICENSE, README.md, the Makefile, .gitignore, AGENTS.md, the lint
// config and devtool.json — as one commit.
//
// devtool.json is written inside the task, and that is the point of it being
// one. A maintained run commits a task's changes and pushes; a definition
// written after that is left uncommitted, and the next run discards it before
// pulling, and nothing reports it.
//
// The same task is the whole of a local rebuild, so the two paths cannot
// disagree about what devtool owns.
func UpdateTask(repo engine.Repo, opts UpdateOptions) engine.Task {
	return engine.Task{
		Name:  "devtool update",
		Short: "update",
		Run: func(ctx context.Context) error {
			return runUpdate(ctx, repo, opts)
		},
		Describe: describeUpdate,
	}
}

// owners maps what devtool writes to the name of the part that writes it, in
// the order the parts run. A path ending in "/" covers what is beneath it.
var owners = []struct{ path, part string }{
	{DefinitionPath, "definition"},
	{licensePath, "license"},
	{freePublicAPIsPath, "freepublicapis"},
	{openAPIPath, "freepublicapis"},
	{"generate.go", "freepublicapis"},
	{readmePath, "readme"},
	{readmeDir + "/", "readme"},
	{roadmapPath, "roadmap"},
	{makefilePath, "makefile"},
	{makefileDir + "/", "makefile"},
	{gitignorePath, "gitignore"},
	{webappMain, "webapp"},
	{webappApp, "webapp"},
	{asyncapiPath, "webapp"},
	{notificationGo, "webapp"},
	{commandsGen, "commands"},
	{commandsDir + "/", "commands"},
	{agentsPath, "agents"},
	{agentsDir + "/", "agents"},
	{claudePath, "claude"},
	{lintfilePath, "lintgen"},
	{workflowPath, "workflow"},
	{smokeWorkflow, "smoke"},
	{smokeDir + "/", "smoke"},
	{referencePath, "reference"},
	{minifyPath, "minify"},
	{storesDir + "/", "stores"},
	{databasesDir + "/", "databases"},
	// What adding a database's driver changes.
	{"go.mod", "databases"},
	{"go.sum", "databases"},
	{"vendor/", "databases"},
}

// describeUpdate names the parts of [UpdateTask] a commit's files came from,
// so a run reports "readme, makefile" rather than only that the task ran. A
// file no part claims is reported as "update", so nothing goes unmentioned.
func describeUpdate(files []string) []string {
	touched := map[string]bool{}
	unclaimed := false

	for _, f := range files {
		part, ok := ownerOf(f)
		if !ok {
			unclaimed = true

			continue
		}

		touched[part] = true
	}

	var parts []string

	for _, o := range owners {
		if touched[o.part] {
			parts = append(parts, o.part)
			delete(touched, o.part)
		}
	}

	if unclaimed {
		parts = append(parts, "update")
	}

	return parts
}

func ownerOf(file string) (string, bool) {
	for _, o := range owners {
		if file == o.path || (strings.HasSuffix(o.path, "/") && strings.HasPrefix(file, o.path)) {
			return o.part, true
		}
	}

	return "", false
}

func runUpdate(ctx context.Context, repo engine.Repo, opts UpdateOptions) error {
	if err := checkOldRecordings(repo.Fs()); err != nil {
		return err
	}

	// What this run measured, where it has, over what the run before recorded:
	// the badge and devtool.json then describe the code as it is now.
	if measured, ok := engine.MeasuredCoverage(ctx); ok {
		opts.Coverage = measured
	}

	before, err := changedPaths(repo)
	if err != nil {
		return err
	}

	// Before the generators, which read what kind of repository this is
	// from the definition rather than working it out again.
	if err := recordDefinition(repo, opts); err != nil {
		return err
	}

	if opts.Tools != nil {
		if err := recordTools(ctx, repo, opts); err != nil {
			return err
		}
	}

	if opts.Hosts != nil {
		if err := recordHosting(ctx, repo, opts.Hosts); err != nil {
			return err
		}
	}

	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		return err
	}

	for _, t := range generators(repo, opts, def.Kind) {
		if err := t.Run(ctx); err != nil {
			return fmt.Errorf("%s: %w", t.Name, err)
		}
	}

	after, err := changedPaths(repo)
	if err != nil {
		return err
	}

	// The version is a passenger. A newer build with no different opinion
	// about this repository has nothing to say about it, and recording it
	// anyway is a commit whose only content is the mark — which, in devtool's
	// own repository, publishes a version for the next run to record, and so
	// on without end.
	if slices.Equal(before, after) {
		return nil
	}

	return RecordVersion(repo.Fs(), opts.Version)
}

// generators are the files devtool owns, in the order they have to be
// written:
//
//   - An API library's specification from its catalog entry before the README,
//     whose OpenAPI badge reads it.
//   - A web app's smoke test before the Makefile, whose smoke target runs it.
//   - The licence, README and Makefile first, so a repository is licensed,
//     documented and buildable even if a later generator fails — and so the
//     make targets AGENTS.md points an agent at exist before it is written.
//   - The roadmap's links before AGENTS.md, which has rules for a roadmap
//     only once there is one.
//   - .gitignore after the Makefile, whose targets settle what there is to
//     ignore, and before AGENTS.md, which says so only once the block is
//     really there.
//   - A web app's main.go before AGENTS.md, which reads its go:generate
//     lines.
//   - The test workflow before AGENTS.md, which mentions it only where it
//     was written.
//   - The databases and stores last: the parts that reach the network,
//     adding a driver or a client where go.mod has none, and can refuse a
//     declaration they cannot lay out, and the files above are worth having
//     regardless.
//
// A Hugo repository gets its licence, its Makefile, its example site's
// minify setting and its pull request workflow. A Hugo module or theme gets
// its template reference too, then its README, which links it, its
// .gitignore with Hugo's rules, and AGENTS.md with rules for its templates,
// last since it says what the others wrote; a Fae Site's README.md is
// faesite's. The others write for Go code, and have no Hugo variants yet.
func generators(repo engine.Repo, opts UpdateOptions, kind Kind) []engine.Task {
	license := LicenseTask(repo, opts.Holder, opts.AdvanceYear)
	if kind == KindHugo {
		return []engine.Task{
			license, MakefileTask(repo), MinifyTask(repo), ReferenceTask(repo), ReadmeTask(repo, opts.Coverage),
			WorkflowTask(repo, kind), GitignoreTask(repo, kind), AgentsTask(repo),
		}
	} else if kind.Hugo() {
		return []engine.Task{license, MakefileTask(repo), MinifyTask(repo), WorkflowTask(repo, kind)}
	}

	return []engine.Task{
		license,
		FreePublicAPIsTask(repo, opts.RefreshCatalog),
		ReadmeTask(repo, opts.Coverage),
		RoadmapTask(repo),
		SmokeTask(repo),
		MakefileTask(repo),
		GitignoreTask(repo, kind),
		WebappTask(repo),
		CommandsTask(repo),
		WorkflowTask(repo, kind),
		AgentsTask(repo),
		ClaudeTask(repo),
		GenLintfile(repo),
		DatabasesTask(repo),
		StoresTask(repo),
	}
}

// changedPaths is what differs from HEAD, sorted so two readings compare.
//
// Paths rather than contents. A run that starts clean — every maintained run,
// and a local one with -commit — is judged exactly. A plain local rebuild may
// start dirty, and there a generator rewriting a file it had already left
// dirty would not register; that would mean the generators are not
// deterministic, which is a fault of its own.
func changedPaths(repo engine.Repo) ([]string, error) {
	files, err := repo.GetChangedFiles()
	if err != nil {
		return nil, fmt.Errorf("reading the worktree: %w", err)
	}

	slices.Sort(files)

	return files, nil
}

// recordTools pins the tools in devtool.json, installing what is behind.
func recordTools(ctx context.Context, repo engine.Repo, opts UpdateOptions) error {
	def, _, err := LoadDefinition(repo.Fs())
	if err != nil {
		return err
	}

	pins, err := pinTools(ctx, opts.Tools, def, opts.CheckLatest)
	if err != nil {
		return err
	}

	if maps.Equal(pins, def.Tools) {
		return nil
	}

	def.Tools = pins

	return SaveDefinition(repo.Fs(), def)
}

// recordDefinition writes what this run knows into devtool.json, leaving the
// file untouched where nothing moved: a byte-identical file is what tells the
// runner there is nothing to commit.
func recordDefinition(repo engine.Repo, opts UpdateOptions) error {
	fs := repo.Fs()

	def, _, err := LoadDefinition(fs)
	if err != nil {
		return err
	}

	next := def

	if next.Kind == "" {
		if next.Kind, err = inferKind(fs, repo.Owner()); err != nil {
			return err
		}
	}

	if opts.RecordPrivate {
		next.Private = repo.Private()
	}

	if opts.Coverage != 0 {
		next.Coverage = opts.Coverage
	}

	if next.Description == "" {
		next.Description = opts.Description
	}

	if len(next.Topics) == 0 {
		next.Topics = opts.Topics
	}

	if next.equal(def) && !def.untyped {
		return nil
	}

	return SaveDefinition(fs, next)
}
