// Package cmd is devtool's command line: the commands commands.yaml describes,
// which devtool generates cmds.gen.go from, and what each of them runs.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/MarkRosemaker/devtool-engine/event"
	"github.com/MarkRosemaker/devtool-engine/selfupdate"
	"github.com/MarkRosemaker/devtool/internal/config"
	"github.com/MarkRosemaker/devtool/internal/console"
	"github.com/MarkRosemaker/devtool/internal/local"
	"github.com/MarkRosemaker/devtool/internal/run"
	"github.com/MarkRosemaker/devtool/maintain"
	"github.com/spf13/cobra"
)

// allTarget is what to name instead of a repository to maintain every one the
// list holds.
const allTarget = "all"

// licenseHolder is who the copyright is asserted by: the legal person, with the
// GitHub handle after it so the notice connects to where the work lives. A
// notice naming only a pseudonym would leave the holder to establish that link
// later, if it ever mattered.
const licenseHolder = "Marco Rösler (MarkRosemaker)"

// Main runs devtool with the command line's arguments and returns the status
// to exit with.
func Main() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	return exitCode(ctx, devtoolCmd.ExecuteContext(ctx))
}

// exitCode reports err, where there is one, the way the run was asked to
// report, and returns the status to exit with.
func exitCode(ctx context.Context, err error) int {
	if err == nil {
		return 0
	}

	// The build this one handed over to has reported for itself.
	if status, ok := errors.AsType[exitStatus](err); ok {
		return int(status)
	}

	if jsonLogs {
		slog.ErrorContext(ctx, name+" failed", "error", err)
	} else {
		fmt.Fprintf(os.Stderr, "❌ %s: %v\n", name, err)
	}

	return 1
}

// runDevtoolCmd is devtool with no command: --version, or "devtool update"
// with nothing after it, which is the common case.
func runDevtoolCmd(cmd *cobra.Command, _ []string) error {
	if show, _ := cmd.Flags().GetBool("version"); show {
		fmt.Println(buildVersion())

		return nil
	}

	return update(cmd.Context(), nil, updateOptions{})
}

// runVersionCmd reports which build this is.
//
// The same answer as --version, which stays. A flag is what somebody reaches
// for beside other flags; a command is what they reach for beside
// self-update, which is the question this usually follows — and it is what
// anybody who has used another tool will try first.
func runVersionCmd(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("version takes no arguments, got %q", args[0])
	}

	fmt.Println(buildVersion())

	return nil
}

// updateOptions are update's flags.
type updateOptions struct {
	cfgPath                              string
	asJSON, verbose, commit, checkLatest bool
}

func runUpdateCmd(cmd *cobra.Command, args []string) error {
	f := cmd.Flags()

	var o updateOptions

	o.cfgPath, _ = f.GetString("config")
	o.asJSON = jsonFlag(cmd)
	o.verbose, _ = f.GetBool("verbose")
	o.commit, _ = f.GetBool("commit")
	o.checkLatest, _ = f.GetBool("check-latest")

	return update(cmd.Context(), args, o)
}

// update runs either shape, depending on whether a list was named.
func update(ctx context.Context, positional []string, o updateOptions) error {
	// Settled first, so a command line refused below is reported the way the
	// caller asked to read it.
	events := emitter(o.asJSON)

	// The pinned tools, installed where go install writes, have to be the
	// ones a run's lint and go generate find.
	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	if len(positional) > 1 {
		return fmt.Errorf("%s update takes one repository or %q, got %q",
			name, allTarget, positional)
	}

	if o.checkLatest {
		if done, err := requireLatest(ctx); done || err != nil {
			return err
		}
	}

	var target string
	if len(positional) == 1 {
		target = positional[0]
	}

	if o.cfgPath == "" {
		if target != "" {
			return errors.New("naming a repository needs --config; without one, " +
				"the repository you are standing in is the only one there is")
		}

		// "devtool update" with nothing after it is "devtool": rebuild the
		// generated files of the repository you are standing in.
		current := selfupdate.Version()

		return local.Update(ctx, ".", local.Options{
			Holder:     licenseHolder,
			Commit:     o.commit,
			Version:    current,
			SelfUpdate: selfUpdater(current, true).Update,
			Restart:    restarter(),
			Tools:      maintain.NewSharedTools(maintain.SystemTools{}),
			// Asked for, it covers the tools as well as devtool itself.
			CheckLatest: o.checkLatest,
		}, events)
	}

	// With a list, say which. Maintaining thirty repositories unattended is
	// not what somebody who typed two words and forgot the third meant.
	if target == "" {
		return errors.New(`with --config, name what to maintain: "all", or one "owner/name"`)
	}

	return reported(o.asJSON, maintained(ctx, o.cfgPath, target, o.commit, o.verbose, events))
}

// reported is err, except for a repository's own failure where the run streams
// events: the reader has it there, on its repo_done and in the issue filed,
// and a second copy as the exit status would only repeat it, buried in logs.
// At a terminal it stays the exit status, for whoever is waiting on that.
func reported(asJSON bool, err error) error {
	if _, ok := errors.AsType[*run.RepoFailed](err); ok && asJSON {
		return nil
	}

	return err
}

// requireLatest hands the run to the latest published build where this is not
// it, installing it first, and fails the run where it cannot; done says the
// run has happened there.
//
// The one place devtool asks the network about itself, and only when asked to:
// a run already notices it is behind by reading what the repository records,
// which costs nothing and needs nothing. This covers the gap that leaves — a
// build published since the last run anywhere, which nothing has recorded yet.
//
// Direct, because the proxy's answer to "what is the latest" is cached for
// minutes after a push, and a check that reports yesterday is worse than none.
//
// Only a definite answer is a failure. Where the question could not be put —
// no toolchain, no network, no credentials for a private module — the run
// carries on, since that is a fact about this machine rather than about this
// build.
func requireLatest(ctx context.Context) (done bool, err error) {
	current := selfupdate.Version()

	latest, err := (&selfupdate.Updater{Module: modulePath, Direct: true}).Latest(ctx)
	if err != nil {
		slog.WarnContext(ctx, "could not ask which build is the latest",
			"error", err, "running", current)

		return false, nil
	}

	if !maintain.Newer(latest, current) {
		return false, nil
	}

	restart := restarter()
	if restart == nil || !maintain.Installable(current) {
		return false, fmt.Errorf("%s %s is behind %s: run %s self-update",
			name, current, latest, name)
	}

	out, err := selfUpdater(current, true).Update(ctx)
	if err != nil {
		return false, fmt.Errorf("%s %s is behind %s, and could not update: %w",
			name, current, latest, err)
	}

	if !out.Updated || out.Installed == "" {
		return false, fmt.Errorf("%s %s is behind %s: %s", name, current, latest, out)
	}

	return true, restart(ctx, out.Installed)
}

// maintained is the unattended shape: a list, and everything in it or one of
// them.
func maintained(
	ctx context.Context, cfgPath, target string, commit, verbose bool, events event.Emitter,
) error {
	// A maintained run commits and pushes to every repository on the list, so
	// it says so out loud rather than being what happens by default.
	if !commit {
		return errors.New("maintaining a list means committing and pushing to " +
			"every repository on it, so say --commit")
	}

	// What was asked for is checked before anything is opened or cloned: a
	// mistyped repository should not first cost a token check and a pass over
	// the list.
	var owner, repoName string

	if target != allTarget {
		var ok bool

		owner, repoName, ok = strings.Cut(target, "/")
		if !ok || owner == "" || repoName == "" || strings.Contains(repoName, "/") {
			return fmt.Errorf(`invalid repository %q, want "owner/name" or %q`,
				target, allTarget)
		}
	}

	cfg, err := run.OpenConfigFile(ctx, cfgPath, config.StateName)
	if err != nil {
		return err
	}

	svc, err := run.New(ctx, cfg, events, verbose, selfupdate.Version())
	if err != nil {
		return err
	}

	if target == allTarget {
		return svc.Run(ctx)
	}

	return svc.RunOne(ctx, owner, repoName)
}

// jsonFlag reads --json and its alias --jsonl; a caller can use either.
func jsonFlag(cmd *cobra.Command) bool {
	asJSON, _ := cmd.Flags().GetBool("json")
	jsonl, _ := cmd.Flags().GetBool("jsonl")

	return asJSON || jsonl
}

// emitter is where a run's events go: onto stdout as JSON Lines for something
// parsing them, and otherwise onto stdout in words, for whoever ran it.
func emitter(asJSON bool) event.Emitter {
	if asJSON {
		useJSONLogs()

		return event.Write(os.Stdout)
	}

	return console.New(os.Stdout)
}

// selfUpdater builds the updater that fetches a newer build of this binary.
//
// One constructor, because an Updater is easy to build wrong in a way nothing
// notices: without Current it declines every update it is asked for, saying
// it has nothing to compare. That shipped once, and it made the staleness
// refusal unreachable for exactly the builds that could have been replaced.
//
// direct asks the repository rather than the module proxy, whose answer to
// "what is the latest version" is cached for minutes after a push — worth it
// wherever a change is meant to take effect promptly.
func selfUpdater(current string, direct bool) *selfupdate.Updater {
	return &selfupdate.Updater{Module: modulePath, Current: current, Direct: direct}
}

// runSelfUpdateCmd updates this binary, not any repository's dependencies.
// See the command's package comment.
func runSelfUpdateCmd(cmd *cobra.Command, _ []string) error {
	direct, _ := cmd.Flags().GetBool("direct")

	out, err := selfUpdater(selfupdate.Version(), direct).Update(cmd.Context())
	if err != nil {
		return err
	}

	fmt.Println(out)

	return nil
}

// runTestCmd measures this repository's coverage and records it where the
// README reads it from.
func runTestCmd(cmd *cobra.Command, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s test takes no arguments, got %q", name, args[0])
	}

	ctx := cmd.Context()

	// The Hugo a Hugo repository's build installs has to be the one it finds.
	if err := maintain.UseToolBin(ctx); err != nil {
		return err
	}

	return local.Test(ctx, ".", local.Options{
		Holder: licenseHolder,
		Tools:  maintain.NewSharedTools(maintain.SystemTools{}),
	}, emitter(jsonFlag(cmd)))
}
