package run

import (
	"context"

	engine "github.com/MarkRosemaker/devtool-engine/maintain"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/MarkRosemaker/hugorepo"
)

// licenseHolder is who the copyright is asserted by: the legal person, with the
// GitHub handle after it so the notice connects to where the work lives. A
// notice naming only a pseudonym would leave the holder to establish that link
// later, if it ever mattered.
const licenseHolder = "Marco Rösler (MarkRosemaker)"

// tasks is the sequence applied to every repository, in order.
//
// The order is not arbitrary:
//
//   - Everything devtool owns comes first, as one task and so one commit —
//     licence, README, Makefile, .gitignore, AGENTS.md, the lint config and
//     devtool.json. First, so a repository is licensed, documented
//     and buildable even if a later task fails. One task, so devtool.json is
//     committed with the rest instead of being written after the push and
//     discarded by the next run.
//   - The go line is raised to the floor before the dependencies are updated,
//     so they update against the new language version and go fix can use it.
//   - Dependencies and tools are updated before the code is reformatted, so the
//     formatters see the code the new versions produce.
//   - Tools are updated before the dependencies, whose update generates: a
//     generate.go devtool just wrote can give a tool a flag only its latest
//     version knows, as -fake was to openapi-codegen. Updating them generates
//     too, so the tests after it see the code the new generators write: a
//     repository that tests its generated files against its generator, as
//     notion does, fails on the tools' update alone.
//   - Updating the dependencies generates again, so the tests after it see the
//     code the new versions generate: a repository that tests its generated
//     files against the generator fails on the update alone.
//   - Formatting runs after the fixers, so anything they rewrote is left tidy.
//   - The single-linter fixes come last, one task each, so every commit carries
//     exactly one kind of change and is easy to read later.
//
// Vetting, fixing, linting and generating are pure: on a repository as its last
// clean run left it, with the same Go and tool pins, they find what they found
// then, so they are skipped, as is the generating after an update that moved
// nothing that matters. Linting is skipped too where only generated code,
// vendored code or versions moved, which the linter reports nothing in.
//
// Updating tells its parts apart, the generating included, for a run's
// timings to say which of them the time goes to.
//
// A maintained run moves every tool pin to the latest release, which it
// has the network to ask about.
func tasks(
	r *engine.Runner, repo *repository, spec engine.Spec, version string, clean config.Clean,
) []engine.Task {
	return []engine.Task{
		maintain.UpdateTask(repo, updateOptions(spec, version)),
		maintain.GoDirectiveTask(repo, maintain.GoFloor()),
		{Name: "update tools", Short: "tools", Run: repo.updated(spec,
			part{"get", repo.GoGetTools}, part{"tidy", repo.GoModTidy}, part{"vendor", repo.GoModVendor})},
		{Name: "update dependencies", Short: "deps", Run: repo.updated(spec,
			part{"get", repo.GoGetAll}, part{"tidy", repo.GoModTidy}, part{"vendor", repo.GoModVendor})},
		{Name: "go fix", Short: "fix", Run: repo.GoFix, Pure: true},
		{Name: "go vet", Short: "vet", Run: repo.GoVet, Pure: true},
		{
			Name: "golang-ci lint fix", Short: "lintfix", Pure: true,
			Unchanged: func(ctx context.Context) bool {
				return lintUnchangedSince(ctx, repo, clean)
			},
			Run: func(ctx context.Context) error {
				return r.Serialise(repo.GolangCILintFix)(ctx)
			},
		},
		{Name: "go generate", Short: "generate", Run: repo.generate, Pure: true},
	}
}

// hugoTasks is the sequence applied to a Hugo module or theme: what Hugo
// deprecated, the templates formatted after that, what devtool owns, the go
// directive raised, then its modules, a lint of the templates and a vet of them with the modules as
// updated, and last the golden output of a repository that has none. A Fae Site is brought up to date with Notion before its
// modules, since faesite writes the configuration that imports them, and built and published on its deploy branch after
// everything else. Go's
// fixers, linters and generators have no Go code to work on.
//
// Formatting, linting and vetting are no repairs: they fix no build. A
// template that cannot be formatted without changing what it renders fails
// the run, as does any problem the lint or the vet finds, each named by its
// file and line.
//
// The fix and the modules are repairs: a repository a new Hugo broke gets
// both before the test going in is given up on, since a deprecated template
// and a stale npm lock each stop the build alone.
func hugoTasks(repo *repository, hugo *hugorepo.Repository, kind maintain.Kind, spec engine.Spec, version string) []engine.Task {
	tasks := []engine.Task{
		{Name: "hugo fix", Short: "fix", Run: func(context.Context) error { return hugo.Fix() }, Repair: true},
		{Name: "migrate sass", Short: "sass", Run: hugo.MigrateSass, Repair: true},
		{Name: "format templates", Short: "fmt", Run: hugo.Format, Pure: true},
		maintain.UpdateTask(repo, updateOptions(spec, version)),
		maintain.GoDirectiveTask(repo, maintain.GoFloor()),
	}

	if kind == maintain.KindFaesite {
		tasks = append(tasks, faesiteTask(hugo))
	}

	// The update task may have moved the pins since the entry test installed Hugo.
	withHugo := func(check func(context.Context, *hugorepo.Repository) error) func(context.Context) error {
		return func(ctx context.Context) error {
			if err := maintain.EnsureHugo(ctx, tools, repo.Fs()); err != nil {
				return err
			}

			return check(ctx, hugo)
		}
	}

	tasks = append(tasks,
		engine.Task{Name: "update dependencies", Short: "deps", Run: func(ctx context.Context) error {
			return maintain.UpdateHugoDependencies(ctx, repo.Fs(), hugo)
		}, Repair: true},
		engine.Task{Name: "lint templates", Short: "lint", Run: withHugo(maintain.LintHugo), Pure: true},
		engine.Task{Name: "vet templates", Short: "vet", Run: withHugo(maintain.VetHugo), Pure: true},
		goldenTask(repo, hugo),
	)

	if kind == maintain.KindFaesite {
		tasks = append(tasks, deployTask(repo, hugo))
	}

	return tasks
}

// faesiteTask keeps a Fae Site in step with its Notion workspace, with the
// faesite the update task installed at its pin. faesite decides what a
// maintained run does to the site, and reads its credentials from the run's
// environment.
func faesiteTask(hugo *hugorepo.Repository) engine.Task {
	return engine.Task{Name: "faesite maintain", Short: "site", Run: func(ctx context.Context) error {
		_, err := hugo.ExecCommand(ctx, "faesite", "maintain")
		return err
	}}
}

// updated runs the parts of an update, then generates with the new versions,
// so the generated code changes in the same commit as what changed it. An
// update that left the repository as its last clean run did has nothing new
// to generate.
func (repo *repository) updated(spec engine.Spec, update ...part) func(context.Context) error {
	return func(ctx context.Context) error {
		if err := runParts(ctx, update...); err != nil {
			return err
		}

		if spec.Unchanged != nil && spec.Unchanged(ctx) {
			return nil
		}

		return repo.generate(ctx)
	}
}

// part is one command of a task, timed apart from the rest.
type part struct {
	name string
	run  func(context.Context) error
}

// runParts runs parts in order, announcing each, and stops at the first to fail.
func runParts(ctx context.Context, parts ...part) error {
	for _, p := range parts {
		done := engine.Part(ctx, p.name)
		err := p.run(ctx)

		done()

		if err != nil {
			return err
		}
	}

	return nil
}

// generate runs the generators and settles the module files after them:
// generated code can import a package go.mod does not require or vendor/
// does not hold yet, as a generated test did on sec-edgar, and the tests
// after the task would fail over it.
func (repo *repository) generate(ctx context.Context) error {
	return runParts(ctx, part{"generate", repo.GoGenerate}, part{"settle", repo.SettleModules})
}

// sequence is the [engine.Sequence] the engine calls for this repository,
// carrying the build doing the work, which the repository cannot know.
//
// It ignores the [engine.Repo] the engine hands it, having the concrete
// repository already: [tasks] reaches for gorepo operations that
// engine.Repo deliberately does not name. A sequence cannot fail, so a kind
// that cannot be read becomes a task that fails with the reason.
func (repo *repository) sequence(version string, clean config.Clean) engine.Sequence {
	return func(r *engine.Runner, _ engine.Repo, spec engine.Spec) []engine.Task {
		hugo, kind, err := repo.hugoKind()
		switch {
		case err != nil:
			return []engine.Task{{Name: "read the kind", Short: "kind", Run: func(context.Context) error {
				return err
			}}}
		case hugo != nil:
			return hugoTasks(repo, hugo, kind, spec, version)
		default:
			return tasks(r, repo, spec, version, clean)
		}
	}
}

// tools is shared by every repository a run maintains, since they install
// into the same directory. A test swaps it for a fake.
var tools maintain.ToolOps = maintain.NewSharedTools(maintain.SystemTools{})

// hosts finds where a web app or a site runs, where the keys to Render and
// Neon are set; New sets it, and a test swaps it for a fake.
var hosts maintain.Hosts

// updateOptions is how a maintained run brings what devtool owns up to date:
// with what only a maintained run does, the network asked about the latest
// tools and the catalog, and LICENSE's years moved up to this one.
func updateOptions(spec engine.Spec, version string) maintain.UpdateOptions {
	return maintain.UpdateOptions{
		Holder:         licenseHolder,
		Coverage:       spec.Coverage,
		Version:        version,
		Description:    spec.Description,
		Topics:         spec.Topics,
		RecordPrivate:  true,
		Tools:          tools,
		CheckLatest:    true,
		RefreshCatalog: true,
		AdvanceYear:    true,
		Hosts:          hosts,
	}
}
