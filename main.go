// Command devtool brings Go repositories up to a standard and keeps them
// there.
//
// It is the opinionated half of the tool: the generators that write a README,
// a Makefile, a .gitignore and an AGENTS.md, and the order they run in. The
// machinery they plug into is github.com/MarkRosemaker/devtool-engine, which
// anybody's devtool can import unchanged.
//
// Its commands are described in commands.yaml, which devtool generates
// internal/cmd/cmds.gen.go from as it does for any repository with one. The
// command stays at the module's root so that "go install
// github.com/MarkRosemaker/devtool@latest", which every installed build
// updates itself with, keeps finding it.
//
// # Two ways to run it
//
// With no list, it rebuilds the generated files of the repository you are
// standing in and leaves them uncommitted for you to read. No GitHub, no
// network, no commits — a person at a terminal asking for their README to be
// brought up to date.
//
//	devtool
//	update
//
// With a list, it maintains every repository the list names, unattended:
// testing, committing each task separately, and pushing. The coverage it
// measures is written back into the list and committed to whichever repository
// holds it.
//
//	devtool update all --config=../portfolio/config.json --commit
//	devtool update MarkRosemaker/openapi --config=../portfolio/config.json --commit
//
// Each says what it did in plain words. --json on any of them writes the run
// as JSON Lines on stdout instead, and logs as JSON, which is how patchpal
// follows a run it did not perform.
//
// # Two different updates
//
// "devtool self-update" updates the devtool binary on this machine, and
// nothing else. It is about which build of this tool runs next.
//
// Updating the dependencies of a repository — its go.mod, go.sum and vendor
// directory, including its devtool-engine dependency if it has one — is a
// task within a run, applied to whatever repository is being maintained. The
// two are unrelated: a current binary can maintain a repository whose
// dependencies are stale, and a stale binary can bring a repository's
// dependencies right up to date.
package main

import (
	"os"

	"github.com/MarkRosemaker/devtool/internal/cmd"
)

//go:generate go run ./internal/lintgen

func main() {
	os.Exit(cmd.Main())
}
