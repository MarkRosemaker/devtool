# Roadmap

See also:
- [What is left to take from devtool-legacy](roadmap/devtool-legacy.md)

Work not yet done. Entries about the event stream and the runner are on
`devtool-engine`'s roadmap, and entries about the chat are on `patchpal`'s.

## Starting API libraries in bulk: what is the owner's

devtool now lists candidates, flags names made from paths and tests a tool's
change against every library (see [api-libraries.md](api-libraries.md)). What
is left needs the owner:

- **A network for recording.** A cloud environment whose allowed hosts take in
  freepublicapis.com, for `devtool candidates`, and each API being recorded;
  recording otherwise happens on the owner's machine.
- **A token for `devtool new`.** `GITHUB_TOKEN`, allowed to create
  repositories under go-api-libs, wherever libraries are started.
- **The pilot.** Choosing the first three to five APIs from `devtool
  candidates`, after reading their documentation for authentication and
  content types.
- **Reviewing each library.** The naming pass of `devtool names` and the rest
  of the review list stay a person's, as does merging.
- **`devtool downstream` in CI.** Running it on each pull request of
  openapi-enrich and openapi-codegen needs a workflow with a token that can
  clone every go-api-libs repository, which is the owner's to grant; until
  then, it is run by hand before merging.

## An image atop every README

A README opens with an image where `README/description.md` names one in its
frontmatter (`logo:` with `alt`, `source` and `width`; see `readmeMeta`), as
the OpenAPI tools', errpath's, jsonutil's and ordmap's do: a gopher drawn
for what each one does. The owner wants one on every repository, for what a
visitor sees first, and for the profiles, which show them beside each
repository. Most have none: of the public ones, cassette, sharded, the
AsyncAPI tools, tmplkit, hugorepo, devtool and devtool-engine, and every
go-api-libs library. What it takes:

- **The images**, which are the owner's: one each, in the style of the
  existing gophers, committed beside the README with the frontmatter line.
  An API library's shows what its API is for rather than the provider's own
  logo, which is not ours to use.
- **Knowing which lack one.** A run, or the review in `docs/review.md`,
  could list the repositories whose README opens with no image, as `devtool
  names` lists names left to fix.
- **A new library started with one.** A library starts without a logo, as
  notion's `README/description.md` has none; the api-library skill could ask
  for one in its report.

## The icon renderer, generated

Five web apps carry the same `icons/render.js` and `mk/icons.mk`, copied by
hand from one another ([icons.md](icons.md)). devtool could write both where
`icons/icon.svg` exists, as it writes the smoke harness. It would also render
the favicon PNGs that `frontend/index.html` names, and take the maskable
icon's centre from an attribute on `#mark`, such as LifeFlow's waterline.
`make ready` could then fail where the icons are older than their source.

## A test's Postgres on Windows

`<name>test` starts Postgres on Linux and macOS only. zonky builds it for
Windows too; what is missing there is stopping the server when the test
binary ends, which a shell waiting on a pipe does elsewhere (a job object
would), and running it unprivileged where the test is an administrator.

## A test's temporary directory on macOS

`TestGenerateFails` in `internal/run` fails about every second run on macOS,
under `go test -race`: removing its temporary directory finds
`Library/Application Support/go/telemetry` inside it not empty. The `go`
command the test starts keeps its telemetry there, under the test's base
directory. A test that starts `go` needs that kept out of the directory it
removes.

## A build with no version at all is exempt from the staleness refusal

A build stamped `(devel)` carries nothing to order against the mark — no
commit, no time — so it is waved through. On a machine whose `go build`
produces those, the refusal does nothing for a locally built binary, which is
a good part of what it was written to prevent. `docs/architecture.md` has
what the toolchain stamps and when.

Refusing every unversioned build is the obvious answer and the wrong one: it
would lock whoever is working on devtool itself out of every maintained
repository, on exactly the machine where builds come out unstamped. Worth
revisiting if the stamping turns out to be fixable at the source — `go build
-buildvcs=true` names the reason it was omitted — since the exemption then
stops mattering.

## The tool PATH does not hold on make 3.81

The generated Makefile exports `PATH` with `$(TOOL_BIN)` in front so a recipe
runs the copy `make tools` installed rather than an older one earlier on
somebody's PATH. That works for any recipe line reaching a shell, and not for
one without shell metacharacters: GNU Make execs those directly, and 3.81 —
what Apple ships as `/usr/bin/make` — resolves them against its own PATH
instead of the exported one. `golangci-lint run` and `govulncheck ./...` are
exactly that shape, so on a Mac `make lint` can silently run a linter the
export was written to rule out.

Proven rather than guessed: `command -v housetool` inside the same Makefile
finds the installed copy while the bare recipe word runs the shadowed one.
`TestGenerateMakefileToolPathUnderMake` now asserts only the half that holds
everywhere, and says so.

Two ways out, neither free. Calling the house tools by absolute path —
`$(TOOL_BIN)/golangci-lint` — works on every make and says what it means, but
a machine that never ran `make tools` gets "no such file" rather than falling
back to its own copy. Requiring GNU Make 4.x pushes a setup step onto every
machine and every agent. Left as it is until one of those costs less than the
shadowing does.

## Per-repository task sequences

A Hugo repository has a sequence of its own; every other kind gets Go's.
Letting a repository's definition carry an opt-in list would let the rest
differ too. `devtool-legacy`'s `required:` predicates — `repo.UsesGo`,
`repo.IsMicroservice`, `always` — are the design for it.

A repository with no `go.mod` still takes the bootstrap branch — `go mod
init`, an initial commit, a push — so one that is no Go module at all, not
even a Hugo one, cannot be maintained yet.

## Hugo sites

A Fae Site is the one site devtool maintains, and it is tested and given its
minify setting as a module is: through an example site it does not have. It
is built only by its last task, for its deploy branch, so the test going in
and the test after the run build nothing, and it has no
`config/production/minify.yaml` at its root.


## Dart Sass and the Sass migrator on Windows

devtool installs Dart Sass and the Sass migrator on Linux and macOS only.
The Windows package of Dart Sass runs through `sass.bat`, and the migrator
is a script Windows does not run by its first line, so a symlink in GOBIN
cannot stand in for either: each needs a shim of its own.



## README/examples.md written from source

`README/examples.md` is, for now, a fragment like any other: prose a human
writes. A repository with an `examples/examples_test.go` already has this
written twice — once as runnable, verified code, once as README prose that
quietly drifts from it. The README task could parse the former (an `ExampleXxx`
function's doc comment and body are exactly a README example's prose and code)
and write `examples.md` itself, the same way it already writes `LICENSE`.
Worth doing once drift between the two has actually been seen, not before —
parsing Go source for this is a distinct, self-contained piece of work.

## Cap a repository's outside dependencies

Check `go.mod` against a maximum number of dependencies outside this owner's
own modules. A repository that has
grown past it is worth knowing about, and a task that reports rather than
enforces is the place to start.

## Organisation detection for a wholly new owner

`RunOne` bootstraps an unknown repository under a *known* owner correctly — it
reuses that owner's existing `Organization` flag. A repository under an owner
the portfolio has never seen at all is assumed personal, because there is no
cheap way to ask GitHub which kind of account a name belongs to without listing
every one of its repositories. Fine for the common case; a new organisation
still needs one manual edit to `config.json` the first time.
