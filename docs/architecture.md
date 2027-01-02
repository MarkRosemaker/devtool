# Architecture

How this repository is put together, and the parts of it that are easy to get
wrong.

## What it is

`devtool` brings Go repositories up to a standard and keeps them there. It
writes the files an owner would otherwise write by hand — `LICENSE`,
`README.md`, `Makefile`, `.gitignore`, `AGENTS.md`, the golangci-lint config,
the workflow that tests a pull request — and, when asked to, tests, commits and pushes them.
It maintains Hugo modules and themes too, as the `hugo` kind, and Fae Sites,
which faesite writes from Notion, as the `faesite` kind
([Hugo repositories](#hugo-repositories)).

It is one of three:

| | |
| --- | --- |
| `devtool-engine` | the machinery nobody else would want changed: the task, the repository interface, the runner that applies a sequence of tasks, the event stream, the dependency graph, self-update |
| `devtool` | this repository — one owner's opinions, written as generators, plus the executable |
| `patchpal` | a long-running process that starts `devtool` for every run and renders its events into a Telegram chat |

The split exists so a merged change reaches the next run rather than the next
restart: `patchpal` invokes the binary fresh each time.

## Two ways in

devtool's commands are in `commands.yaml`, and devtool generates them into
`internal/cmd/cmds.gen.go` as it does for any repository with one
([Commands](#commands)); what each runs is beside them in `internal/cmd`. The
root `main.go` only calls `cmd.Main`, so `go install
github.com/MarkRosemaker/devtool@latest`, which every build updates itself
with, keeps finding the command. Flags are cobra's, so a long one takes two
dashes (`--commit`), and a flag may come before or after a repository. No
command means `update`, which is the common case.

**`internal/local`** is the repository you are standing in. No GitHub, no
network, no commits: it writes the files and leaves the worktree dirty for
whoever ran it to read. With `--commit` it becomes a maintained run instead —
test, commit each task that changed something, push once — and refuses a
dirty worktree or a commit not pushed yet, because the engine's runner starts
by discarding whatever it finds uncommitted and from the remote's branch. That
is correct for a checkout it owns on a server and catastrophic for the one
somebody is working in.

**`internal/run`** is the list. It pulls the repository holding
`config.json` before reading it, since the list is not on itself and nothing
else would. At the end of the run it commits the coverage it measured there
and pushes. Where the branch moved during the run, it takes the list as
pushed and brings its own changes into it entry by entry (`config.Merge`):
a repository added or removed meanwhile stays so, and the run adds the
owners and repositories it added and the values it changed, such as the
coverage it measured. Then it pushes again, up to three times. It opens every repository the list names, eight at a time since
opening is mostly waiting on GitHub. Opening pulls each, so the engine does
not pull it again (`Spec.Pulled`) unless that pull failed. It reads each
`go.mod`, and a Hugo repository's configured imports, to work out which of
them depend on which others, orders them with the engine's dependency graph,
and maintains them as parallel as that order allows. Progress through the
opening is reported in the list's order, naming the repository waited on. A required repository of an owner in
`config.json` that is not in it is a gap, reported as an `unmaintained` event
on every run. It reaches GitHub only through `repoSource`, which opens a
repository and lists an owner's, so its tests stand in local repositories for
GitHub's.

**`internal/hosting`** finds where a web app or a Fae Site runs, for a
maintained run with `RENDER_API_KEY` or `NEON_API_KEY` set, each asking its
own host alone: the update records it in `devtool.json` once (`render`, with
the service's ID and dashboard, and `neon`, with the project), and asks no
more once it is there. The README links both. The service is the one Render
builds from the repository, matched on `Service.Repo` from one listing of the
services per run. The project, for a web app with a Postgres database, is the
one on Neon named as the repository is, in any case, from one listing per run
of the projects in every organization the key sees; two named alike are
warned of, and neither is recorded. A web app Render does not build, or no
project named as it, stays unrecorded and is asked about on the next run. So
does what a host refuses the key for (`maintain.ErrRefused`, a 401 or 403):
the run warns of it and goes on, keeping what it found before, as it does the
service where any other failure stops it at the database.

**`internal/release`** is `devtool release`: it builds a repository of the
list from its default branch and publishes it as a GitHub release, as
`release` in its `devtool.json` says (`docs/release.md`). `run.Service.Release`
looks the repository up by "owner/name" or a name one owner holds, lets the
build read private modules, clones it with its whole history, resets and
pulls it, then hands it to `release.Do`. The version's last number is `git
rev-list --count HEAD`, so it only rises and needs no file. A commit the
latest release is of is not released again. A make target builds, and each
asset must then be where `devtool.json` says; or `android.go` builds an Ebiten
game as an Android app: it installs the NDK and platform `build.gradle`
names, which the binding needs before Gradle runs, binds the game with the `ebitenmobile` of
the Ebiten in `go.mod`, builds `android/` with its Gradle wrapper, aligns and
signs the APK with the SDK's build tools, then reads its version back.
`release.Tools` runs those commands and reads the environment, so the tests
stand in for go, Gradle and the build tools. The release is created as a
draft, gets its assets and only then is published, so the latest release
always has them; a draft that could not be finished is deleted. GitHub stands
behind `release.Host`, so the tests build real repositories and fake GitHub.
The events are a run's over one repository, with the steps `build` and
`publish` and a `released` event, before `repo_done`, giving the tag and the
release's address, which patchpal posts.

**`internal/diagnose`** is `devtool diagnose`: how a web app is doing, for
whoever corrects it. Where `devtool.json` names its service on Render, it
reads the last three deploys, the events Render recorded and up to 2000 lines
of the logs, newest first in pages of 100 (each page oldest first, whatever
Render's documentation says), then sorts them by time.
Otherwise the app runs on its owner's machine: it reads the files the app
wrote under `logs/` (`MarkRosemaker/logutil`), those changed since `--since`
and the newest always, asks the app's `/health` at the port in `devtool.json`,
and copies the summary to the clipboard. An agent has no access to that
machine, so the owner runs it and pastes what it copied. Each line is read
as slog's JSON, or as a message where it is not. Warnings and errors are
grouped by level, message and error with every run of digits taken as one,
so an error naming a port or an ID groups with the same one naming another.
The generated `AGENTS.md` of a web app says who runs it, and devtool's
`diagnose` skill how to act on it.

**`internal/sweep`** is the clones on the owner's own machine, under
`$GOPATH/src/github.com/OWNER/NAME`, which it removes to free disk space. It
removes only a clone that loses nothing: it fetches origin, which has to be on
github.com, and finds no uncommitted or untracked change, stash, other
worktree, or commit on a branch or a detached HEAD that origin lacks. A branch
whose commits origin lacks counts as merged where its change, squashed into
one commit (`git commit-tree`), is already on origin's default branch
(`git cherry`), as it is once its pull request merged squashed. An ignored
file keeps the clone unless its path names something a build or a tool makes
again, such as `node_modules`, `dist` or `.DS_Store` (`rebuilt`). A clone is
left alone since its newest file outside `.git` and what is rebuilt changed,
or since HEAD's last reflog entry, read from the entry since `git gc`
rewrites the file. The files are read before any git command runs, since `git
status` can rewrite the index. Its tests stand a folder of bare repositories
in for github.com, through git's `insteadOf`.

A run times each repository's steps from its own events, a step inside
another counted as part of it (`steps.go`), and records them in
`last_run.json` beside `config.json`, which is not committed, for each
repository it got through: one that failed part of the way keeps the last
timing. A step's `seconds` are its work: what it spent waiting for the
linter's lock or a test slot, which the engine reports on `task_done`, is
recorded apart as `waited`, and a step that did not run as `skipped`. A
step's `parts` are timed the same way: updating the tools or the
dependencies tells apart getting them, tidying, vendoring, generating and
settling the modules after it (`tasks.go`). The next run sends them on
`run_start` as `expected`, for patchpal to estimate progress by what each
repository cost last time. A run over every repository also records how
long opening them took, as `opening`.

A run that got through a repository also records in `last_run.json`
where it left it (`clean`): the commit, and the Go that `go version`
reports. The next run then skips what nothing since could change
(`unchanged.go`): the test going in, whose recorded coverage stands, and
the pure tasks, vetting, fixing, linting and generating. It asks again
before each, so once a task changes something that matters, everything
after it runs as usual. What does not matter:

- what `maintain.Inert` names, such as the README, AGENTS.md and the
  Makefile;
- devtool.json, where the tools it pins have not moved;
- go.sum;
- in a repository that vendors its dependencies, go.mod where only the
  versions it requires moved, vendor/modules.txt where only the versions it
  lists moved, and a dependency's own documents under vendor/: its
  Markdown, make fragments, devtool.json, LICENSE, Makefile and lint
  configuration. A dependency update that brings
  in nothing but those leaves nothing to test.

Anything else does, the linter's configuration included, as does a commit
git cannot find or another Go. A run that does not get through a
repository forgets where the last one left it.

The lint fix brings a check of its own (`lintUnchangedSince`), since the
linter reports nothing in generated code: it is skipped too where only
generated Go files (those headed "Code generated … DO NOT EDIT"), vendored
code, versions in go.mod or files that are not Go changed. A regenerated
library, the most common change in a run, is then not linted over. What its
new API means for the code by hand is linted the next time that code changes.

A Hugo site is skipped the same way, by its own rule (`hugoUnchangedSince`).
Its test going in is the build of its example site, and its pure tasks are
formatting, linting and vetting the templates. Fixing them and migrating
the Sass are repairs, and faesite's maintain reads Notion, so those always
run. What builds a site is Hugo and the tools devtool.json pins, so another Go
is no change to it. Only go.sum, devtool.json with the same pins, and what
`maintain.Inert` names do not matter. Hugo modules are not vendored, so a
moved module version in go.mod matters, as do package.json and its lock.

What a run starts reads its owners' private modules with the run's token
(`auth.go`). Once `config.json` is read, the run adds `github.com/<owner>`,
for each of its owners and the one `RunOne` is given, to `GOPRIVATE`,
keeping what `go env` already holds, so `go` fetches those modules from
GitHub and asks no public proxy or checksum database about them. It adds
them to `GONOPROXY` and `GONOSUMDB` only where the machine sets those
(`go env -changed`): unset, they follow `GOPRIVATE`, and Hugo, which builds
an example site through `go`, relies on that when it sets `GOPRIVATE` to
`*.*`. `go` fetches with git, and git would
answer GitHub with whatever credentials the machine has, so the run also
appends two entries to the git configuration passed in the environment
(`GIT_CONFIG_COUNT`): an empty `credential.https://github.com.helper`, which
clears the machine's helpers for GitHub, and a helper that answers with
`GITHUB_TOKEN`, read when git asks. Other hosts keep the machine's helpers.
Hugo gives what it runs only the variables its `security.exec.osEnv` accepts,
so the run sets `HUGO_SECURITY_EXEC_OSENV`, which replaces that pattern, to
the machine's own or Hugo's default, widened to accept `GIT_CONFIG_*` and
`GITHUB_TOKEN`. The default is copied from Hugo v0.172.0.

A repository whose run fails gets an issue (`issue.go`). Where its tests fail,
on `main` or after one of the run's tasks, or its coverage slips below its
floor, the issue is written from `issue_tests.md.tmpl` or
`issue_coverage.md.tmpl`: what failed, the commit, Go
version and command to reproduce it, the change that broke it, and how to
resolve it, for an agent to pick up. GitHub refuses a body over 65,536
characters, so a test run that said more is cut to fit (`issue_body.go`):
each failing test's block, every `FAIL`, `panic:` and `# package` line, and as
much of the end as there is room for, with a note of how many lines were left
out. A Hugo repository's example site failing its strict build is filed as
a build failure of its own, from `issue_site.md.tmpl`: the repository's
files and the calls Hugo deprecated that its `WARN` and `ERROR` lines name,
the lines themselves, what the repairs left where the run tried them, and
`devtool hugo test` to build it again. Its marker leaves out the directory
the run copied the repository to, which differs every run. Pages that differ
from their golden output, a `hugorepo.GoldenError`, are filed from
`issue_golden.md.tmpl`, titled `Golden output differs on main` or `after`
the task, with the pages, each one's first differing line, and how to see
the whole difference: `make deps` where the dependency update changed them,
then `make golden` and `git diff`. It says to commit the new golden output
where the change is meant, and to fix the cause where it is not. Its
marker is the task and the pages, so lines that change again refresh the
same issue. Any other failure is filed from
`issue_failure.md.tmpl` with the whole error, shortened the same way. A run stops at its first failure, so a repository
has one such issue at most, refreshed with whatever failed last. Every such issue carries the label
`devtool`, and one of `coverage`, `failing on main`, `dependency update breaks
build` or `tests`, `devtool breaks build` or `tests`, or `run fails`, which the run creates
where a repository lacks it. A comment at its top identifies the problem (for
failing tests, by task and failing tests), and a later run that finds an open
issue with it refreshes that issue rather than filing another. A run that
finds the problem gone closes the issue with a comment: a build or tests a
task's change broke, once the change goes in (a run that succeeds, or fails
only on coverage, which is measured after the tests), a build that failed on
main once it builds, golden output main differed from once it matches, since
the golden build is the same every time, coverage once it is back at its
floor, and any other failure once a run succeeds. Tests failing
on main are left for a person to close, since one run passing does not show
that a test failing now and then is fixed. A run that fails files nothing
where `main` has moved on GitHub since it pulled: the commit there now may
not fail the same way, as when a fix merges while the run is under way, and
the next run tests it and files what is left. Each issue filed or closed
is told to the stream as `issue_filed` or `issue_closed`, for patchpal to link. `GITHUB_TOKEN`
needs permission to write issues and labels for this; a failure to file is
logged, never the run's.

Both emit the same event stream, so one repository reports exactly like one
row of a full run. Who reads it is the caller's choice. By default
`internal/console` renders it for a person — a line per change, push and
failure, with plain-text logs at warning and above. With `--json` it goes onto
stdout as JSON Lines and the logs to stderr as JSON, which is what `patchpal`
asks for. `--jsonl` is an alias for `--json`, and a caller can use either.

## The generators

`maintain` holds them, one per file devtool owns, and `UpdateTask` runs them
all as a single `engine.Task` named `devtool update` — `devtool.json` first,
then licence, README, the roadmap's links, Makefile, `.gitignore`, a web
app's `main.go`, the test workflow (only where a runner can build the repository: it
reads no private module, so Go code vendors, and a Hugo repository vendors
any module of `MarkRosemaker`'s or `go-api-libs`' it requires; faetools'
modules are public), `AGENTS.md` (removing any `CLAUDE.md` link to it; its
branch is `main`, or `master` where the clone's remote has that and no
`main`), the lint config, and the files that go with any
declared databases and stores last. That one task is the whole of a local rebuild and
the first task of a maintained run, so the two paths cannot disagree about what
devtool owns, and a maintained run commits all of it as one commit.

A few things only a maintained run moves, through `UpdateOptions`: the tool
pins to the latest releases (`CheckLatest`), an API library's catalog entry
(`RefreshCatalog`), and the year `LICENSE`'s copyright line ends in
(`AdvanceYear`). Anywhere else the licence keeps the year it ends in, and a
new one ends in the current year. A year from the clock differs between
machines and days, and `make verify`, which regenerates everything, would
fail on every pull request from New Year until a maintained run had moved it.

Like the `.gitignore` block, the roadmap's links go into a file a person
keeps: where `docs/roadmap/` holds Markdown files, `docs/roadmap.md` lists under
"See also:" after its title each file it does not already link, named by the
file's first heading, and drops a listed link whose file has gone. The rest
of the file is left as it is.

The test workflow runs on pull requests only. What a maintained run pushes
to `main` has passed the same checks on the way: golangci-lint is one of its
tasks, the engine runs the tests with the race detector before it commits any
change they could see, and it pushes only once every task has passed, never
forcing, so the push fails where `main` has moved since. A run also tests
before it changes anything, so a merge that broke `main` is reported by the
next one.

Beside the lint and the tests, the workflow's `verify` job runs `make
verify`, which generates again and fails on any difference. Without it, a
generated file edited by hand in a pull request would be overwritten,
unremarked, by the next maintained run. Which devtool generates:

- **The one `devtool.json` pins,** read as the job runs rather than written
  into the workflow: `UpdateTask` records its own version last, and only
  where it changed something, so a workflow that named the version would
  name the one before. A repository that records none fails the job, since
  nothing says which devtool wrote its files.
- **In devtool's own repository, devtool built from the checkout.** A pull
  request there changes the templates its own files are written from, and is
  regenerated with a `go install .` build, which never records its version
  while the worktree is dirty: the pin would write those files with the
  templates from before the change.

The tools `make verify` installs are kept between runs in `~/go/bin`, under a
key of the pins alone, so a pin that moves installs afresh and a coverage
figure that moves does not.

`devtool.json` goes first because the generators read it. It says what kind of
repository this is — `library`, `cli` (a command, library or not), `webapp`,
`apilib`, `hugo` or `faesite` — inferred once from the owner `go-api-libs`, a
Fae Site's or a Hugo repository's shape, `frontend/`, `cmd/` or a root `main` package where it
does not say yet, and authoritative from then
on. It also says whether the repository is private: a maintained run records
GitHub's answer, and a local run, which has nobody to ask, reads it back. So
the generated Makefile runs plain `devtool update`, and a local rebuild of a
private repository still writes a private one's README. A private repository
no maintained run has reached yet says so with `"private": true` in
`devtool.json`; there is no flag for it.

A module with no Go file of its own, outside `vendor/`, `testdata/` and
dotted directories, such as `portfolio`, which holds only data, gets the
Makefile's bundles under the same names, with only what has something to work
on: `ready` regenerates, `ci` adds `verify`, `all` is `ci`, beside `tidy`,
`tools` (devtool alone) and `clean`. Every go command given `./...` fails
there for want of a package. Its `AGENTS.md` says that `make ready` only
regenerates, and leaves out `govulncheck`.

An API library with a `pkg/<name>/record_test.go` gets `make record`, which
runs that file's `TestRecord` by itself against the real API, with the keys in
the environment. Run with every other test, as `make ready` runs it, the test
skips, through `apitest.Recording` of `go-api-libs/api`, so a key that is set
is never spent on a recording nobody asked for. Run by itself, it sends only
the calls `api/interactions.json` has no recording of yet.

A web app's `make run` shows its log in loggo where the app runs locally. One
that runs in the cloud, as `auth` says, starts by itself, and its Makefile does
not mention loggo.

A web app's Makefile builds its root `main` package as `bin/<repo>`, and
`make ready` runs its smoke test, which every web app has. `SmokeTask`
(`maintain/smoke.go`) runs before the Makefile and handles four files:

- **`smoke/harness.js`:** rewritten every run, from `smoke_harness.js`. It
  serves `frontend/`, answers `/api` from `api/interactions.json` and opens
  the app in a headless Chromium. The page, `frontend/`'s or one the app's
  `serve` gives, gets the webapp library's scripts before `</head>`, as the
  library adds them, from the copy of it under `vendor/`: `notify.js`,
  `server.js`, whose `/health` the harness answers, `socket.js` without its
  client, which `app.say` stands in for, `toasts.js` and `actions.js`. The
  test fails on anything a page throws or logs as an error, on a request with
  no recorded answer, on a missing file, and on two of the page's classic
  scripts, the library's or those `frontend/index.html` loads not as modules,
  declaring the same name at the start of a line (`clashes`): they share one
  global scope, where the later replaces the earlier, silently for two
  functions. It fails, too, on a disabled button or switch with no title
  near it, its own, its label's or its row's, which hovering would show
  (`unexplained`): a script every page runs before its own, through
  Playwright's `addInitScript`, so it watches a page the app's `serve` gives
  as well, and a button disabled after the page loaded.

  A recorded answer is the one to the same path and query, failing that to
  the same path, and failing that to one of its shape (`/api/wants/3` for
  any want). A recording made against a running app, with
  `http://localhost:8081` before the path, counts by its path and query.
  The harness runs without a network (`outside`): a script from unpkg.com
  comes from `smoke/node_modules`, at the version the page asks for, Google's
  fonts get an empty answer, a request to the app's own address,
  `http://localhost` with a port, as a frontend that names its API's server
  asks, is answered as one to the harness and let in from the page's, and a
  request to any other host fails the test.
  Every tab, the first and those the app opens, is watched alike, through
  the browser context, which `app.context` gives.
- **`smoke/package.json`:** Playwright at the version `devtool.json` pins
  under `tools`, below, and each package `frontend/index.html` loads from
  unpkg.com at the version it loads (`unpkgScripts`), which the harness
  serves from `smoke/node_modules`. The file is merged, so whatever else the
  test depends on stays.
- **`smoke/smoke.js`:** the app's own, written once from
  `smoke_starter.js` where there is none. It opens the app, and the app adds
  its screens and checks.
- **`.github/workflows/smoke.yml`:** runs the test on every pull request. A
  smoke workflow somebody wrote is left alone, as `test.yml` is.

`make tools` installs Playwright and its Chromium, and the `.gitignore`
block ignores what npm installs.

A web app whose `devtool.json` has a `webapp` section gets its `main.go`
generated from it and from the root `name` and `description`: a call to
`webapp.Main` from
[`MarkRosemaker/webapp`](https://github.com/MarkRosemaker/webapp), which
serves the embedded `frontend/` as an installable app, with sign-in in the
cloud where `auth` is set. Its `go:generate` lines follow the specs under
`api/`: `openapi.json`, enriched where `interactions.json` exists, and
`asyncapi.json`, enriched where `sessions.json` exists, each with its
JavaScript client in `frontend/src` and its server in `pkg/api` or `pkg/ws`.
The first `main.go` comes with `app.go`, where the app's `setup` starts, and
`app.go` is the app's from then on. A `main.go` without the generated header
is refused rather than overwritten, as is a section without a `name`, a
`port`, `frontend/` or the library in `go.mod`. A browser installs the app
only with the icons `frontend/android-chrome-192x192.png` and
`android-chrome-512x512.png` and both colours, so the task sets `"pwa": true`
once all four are there and refuses to go on while it is set and one is
missing, naming which. With `"notifications": true`, it keeps the standard
`notification` message in `api/asyncapi.json`, from `notification.json`, an
AsyncAPI document of its own: its schemas and message, set over whatever the
app had under those names, in their place; the message on the spec's one
channel; and a `sendNotification` operation, unless one sends it already. It
reads and writes the spec with the `asyncapi` library, as `asyncapi-flatten`
does after it in `go generate`, so the two write it the same and neither
rewrites the other's; all else in the spec stays as it was. It writes
`pkg/ws/notification.gen.go` beside the code `asyncapi-codegen` generates:
constructors for each level, `WithTag`, `WithURL`, and `Hub.Notify`, which
sends the notification to every page and pushes it with the library's
`push.Pusher`. Unset, it removes that file. A spec with no channel or more
than one, and a `notification.gen.go` of the app's own, are refused. The
switch is the app's, for the code its own helpers would clash with to move
over first. It comes before `AGENTS.md`, which reads its `go:generate` lines.

The generated Makefile runs on Windows as well, in `cmd.exe` or Git Bash:
the binary takes `go env GOEXE` as its extension, the PATH it extends keeps
its own separator, `GOTOOLCHAIN` is exported rather than set on a command,
and `clean` removes with PowerShell there. Its recipes hold to commands both
shells run the same.

One commit, but not one name. The task tells the runner which of its parts a
commit came from, by the files it changed, so a run's table reads
`definition, readme → pushed` rather than `update → pushed`. The map is
`owners` in `maintain/update.go`: a generator that writes a new file needs an
entry there, or its changes are reported only as `update`.

They are deterministic: running one twice produces the same bytes, which is
what lets an unchanged worktree mean "nothing to commit".

**Anything a run writes into a repository has to be written inside a task.**
The engine commits a task's changes as it goes and pushes at the end; a file
written after that is left in the worktree, and the next run's `prepare`
discards it before pulling, and nothing reports the loss. That is why
`devtool.json` is written inside `UpdateTask` and not by the service after
the engine returns.

Every generated file opens with a marker naming the generator, matched by a
regular expression rather than an exact string, so the name can change
without every file already written reading as hand-written and being adopted
instead of regenerated.

`internal/lintgen` writes `maintain/lint.yaml` from a Go value, through
`go generate`. Never hand-edited.

## Databases

A repository declares its databases in `devtool.json`, under
`resources.databases`, by name and `"type"`: `"sqlite"`, or `"postgres"`,
below. A database declared without a type is SQLite, and the next update
writes `"type": "sqlite"` into the file. A database named `foo` is package `foo` in
`databases/foo`:

| | |
| --- | --- |
| `migrations/<version>_<title>.up.sql` | the schema, written by hand; the first is the initial state |
| `queries/*.sql` | sqlc queries, written by hand |
| `sqlc.yaml`, `generate.go` | written by devtool: sqlc's configuration, and the directive that runs it there |
| `migrate.go` | written by devtool: the migrations embedded, and `Migrate` to apply them, through the webapp library |
| `open.go` | written by devtool: `DB`, which is every query plus `WithTx` and `Close`; `Open`, which has the webapp library create, configure and migrate a database file and returns one; and `Path`, `~/.<repo>/<name>.db`, or for a database declared `"per": "world"`, `Path(world)`, `~/.<repo>/<world>/<name>.db` |
| `db.go`, `models.go`, `*.sql.go` | written by sqlc, through `go generate` |

A database declared with no migrations gets an example: a first migration
creating a `notes` table and `queries/notes.sql` with a query of each kind,
both saying they are to be replaced, so that declaring a database is all it
takes for `make generate` to build it. The table has a column of each type
that maps cleanly to Go, commented with the Go type: a date is `civil.Date`,
and `*civil.Date` where NULL is allowed, in SQLite as in Postgres. Where
`go.mod` requires no driver, devtool runs `go get` for one, modernc's for
SQLite, ncruces' for an encrypted one, pgx for Postgres. After either, and
after a Postgres `open.go` written anew, whose imports may name a package of
pgx's that `vendor/` has yet to hold, it runs sqlc, whose code imports what
the example's types need, then `go mod tidy`, and `go mod vendor` where the
repository vendors, so this is the one part of a run that reaches the
network.

`open.go` and `migrate.go` are a few lines each. What they do is the webapp
library's, in its `database/sqlite` and `database/postgres` packages, tested
there once: they hand it the database's name, its driver, path or address,
and its embedded migrations. So a fix to opening, migrating or logging a
database reaches every app with the next dependency bump, as the rest of the
library does. devtool requires the webapp library at least at
`webappDatabase`, the first release with those packages, running `go get`
for it where `go.mod` has an older one, and settles the module whenever it
writes either file anew.

Everything sits in one package directory because `go:embed` cannot reach
outside it, and because `go generate` runs a directive in its own package's
directory: there, sqlc finds `sqlc.yaml` unasked, with paths relative to it.

Every query a database runs is logged through `slog`, a transaction's too:
its name, as sqlc writes it at the head of the query (`-- name: ListItems
:many`), or for a statement sqlc did not write, such as `begin`, its first
word; the database; and how long it took. Never its arguments, which are the
data the database holds. A query is logged at debug level, and at warning
level where it failed or took longer than `slowQuery`, 250ms; a row that is
not there is an answer, not a failure. A SQLite database's `open.go` hands
sqlc's `Queries` the webapp library's `sqlite.Logged` around the `*sql.DB` or
the transaction; `postgres.Open` sets pgx's `Tracer` on the pool. Migrations, on a
connection of their own, are not logged.

sqlc is a tool like golangci-lint. devtool pins it in `tools` wherever a
database is declared, and `make tools` installs it. Do not link it into
devtool: its CLI links every engine's parser, which triples devtool's
binary and its `vendor/`, and it exits the process on a failed generate.

**`make generate` runs `devtool update` first, then `go generate`**, in the
same order as a maintained run. sqlc reads the config devtool writes, so
in the other order a changed `devtool.json` would take two runs to settle,
and `make ci` would fail in between.

sqlc never deletes what it wrote, so devtool removes a `*.sql.go` whose
`// source:` query file has gone, and nothing else. devtool can run where
sqlc does not follow, and must not leave a package without the code of a
query file that is still there.

`Migrate` keeps its version in golang-migrate's own table,
`schema_migrations(version, dirty)`. A database that golang-migrate brought
to some version carries on from there.

`Open` uses the driver the repository's `go.mod` requires directly,
`modernc.org/sqlite` or ncruces, and devtool adds one where there is
neither, as above. Tests open a real database in
`t.TempDir()`, so a test and production differ only in where the file is.

Every connection `Open` makes has foreign keys on, waits up to five seconds
for a lock, uses WAL, and begins its transactions immediately. Both drivers
take these as `_pragma` and `_txlock` in a `file:` URI, and apply them to
every connection in the pool. Immediate transactions are what make
read-modify-write safe: two of them wait for each other rather than one
failing after it has read.

A database declared `"encrypted": true` is opened with a key, through
ncruces's Adiantum VFS; modernc cannot encrypt, so devtool refuses it there.
The key goes in the URI (`?vfs=adiantum&textkey=…`), escaped, so every
connection in the pool opens the file with it. A `PRAGMA textkey` would key
only the connection that ran it, and a file keyed that way opens the same
with the key in the URI.

Each connection derives the key from the text with Argon2id, 64 MiB and 3
passes, as it opens: tens of milliseconds idle, over a second on a busy
machine. `database/sql` keeps 2 connections idle by default and closes the
rest, so three queries at once paid that again and again; in lso, the
smallest queries were logged as taking up to 1.4 seconds. So an encrypted
database's pool is fixed at 8 connections, all kept open for good: each
derives the key once. One not encrypted keeps `database/sql`'s pool.

### Postgres

A database declared `"type": "postgres"` lives on a server, reached at a
`postgres://` URL read at run time from an environment variable: nothing in
`devtool.json` says where. The variable is named after the repository,
`LIFEFLOW_DATABASE_URL`, and after the database too where a repository has
more than one, `LIFEFLOW_TASKS_DATABASE_URL`; `open.go` has it as `EnvURL`.
A test never reads a URL. `<name>test/`, generated beside the package, is
how it opens the database: `Open(t)` has the webapp library's
`postgrestest.URL(t)` start the test binary's own Postgres the first time,
give the test a schema of its own
(`TestSchemaPrefix` and a hash of its name) and drop it when the test ends,
and migrates it through `search_path`. It opens the schema with
the package's `OpenURL`, at its address, rather than by setting `EnvURL`,
which is the whole process's: `t.Setenv` would keep every test that opens
the database from running in parallel. The server is zonky's build
of Postgres 17 (the major version Neon runs, pinned in the webapp library) from
Maven Central, checked against its SHA-256, unpacked once into the user's
cache, and started on a free port of `127.0.0.1` in a temporary folder. It
allows ten connections for each test that may run in parallel
(`-test.parallel`, `GOMAXPROCS` unless set), and never fewer than Postgres's
default of 100: each holds a pool of up to five and a connection or two
more while it migrates and makes or drops its schema.
Postgres refuses to run as root, so where a test does, as in a cloud session,
it runs as `nobody`, with its cache under the system's temporary folder,
which `nobody` can read. A shell between the test binary and the server waits
on a pipe only the binary holds, so when the binary ends, however it ends,
the server stops and its folder goes. Inside a test binary
(`testing.Testing()`), the package's own `Open` refuses any address but such
a schema on `127.0.0.1`, so no test reaches the live database, whatever the
environment says. The builds cover Linux and macOS, on amd64 and arm64.
The files are the same, with three differences. `sqlc.yaml` has sqlc
generate for `pgx/v5`, emitting an interface and pointers for null columns,
and gives a `date` column `civil.Date`, a `timestamptz` one `time.Time` and
a `uuid` one the standard library's `uuid.UUID`, rather than pgx's own
`pgtype` wrappers, as the SQLite configuration gives `DATE`; pgx reads and
writes all three. `open.go`'s `Open(ctx)` migrates first,
over one connection of its own straight to the server, closed after: a URL
whose host is a pooler, as Neon names one with `-pooler` after its first
label, is migrated without it, as a migration wants a session to itself.
So one variable is set, holding the pooled URL, and the direct one is
derived from it. Then it opens a `pgxpool` of at most five connections,
which a hosted free tier allows, sends statements unprepared, so a pooler
that hands each transaction its own connection, as Neon's does, never meets
one prepared on another, and pings, so a pooler that cannot be reached
fails `Open` rather than the first query. `Pool()` is that pool, and `DB()`
the same pool as `database/sql` has it (`stdlib.OpenDBFromPool`), as the
SQLite `DB()` is, for a library that takes one, such as the webapp
library's `push.SQLStore`. It has no `Path`, no `"per"` and no
`"encrypted"`. `migrate.go`'s `Migrate` takes that connection and keeps
the version in the same `schema_migrations(version, dirty)` table. It
applies each migration in a transaction that first takes an advisory lock
and creates the table under it: two servers starting together otherwise
collide creating it, even with `IF NOT EXISTS`. The lock is per transaction,
let go of with it however it ends. A test's schema, one with
`TestSchemaPrefix`, has a lock of its own (`lockOf`), so that tests running
in parallel, each migrating its own schema, do not wait on one another;
every other schema takes `migrateLock`. A migration's body is sent over the
simple protocol, so it may hold several statements. Migrating on every
`Open` costs one read of `schema_migrations` when there is nothing to apply,
the same read a check that the database is not behind the code would make.

devtool refuses to write one where `go.mod` does not require
`github.com/jackc/pgx/v5`. An indirect requirement counts: `go get` marks it
so until the code devtool writes imports it.

## Stores

A repository declares its stores of files in `devtool.json`, under
`resources.stores`, by name. Each is a bucket of object storage that speaks
S3, kept in by the package `stores/<name>` of the same name, which `StoresTask` (`maintain/stores.go`) rewrites
every run from `store.go.tmpl` and `storetest.go.tmpl`:

- **`store.go`**: `Open`, which reaches the bucket with the endpoint,
  region and key pair from the environment and refuses to start without them
  or without the bucket; `Reach`, the same for a client of the caller's; and
  `Has`, `Get`, `Read`, `Put` and `List` on the files, `List` paging through
  the bucket for every name. The client addresses the bucket
  by path and computes only the checksums the API requires, since services
  that speak S3 do not all take the streamed ones the SDK sends by default.
- **`<name>test/`**: `Open(t)`, a store on a bucket the test serves itself,
  which keeps what was put, with its headers, for the test to read back, and
  answers a listing of it on one page.

The variables are named after the repository, and the store where there is
more than one, as a database's URL is: `ATELIER_STORAGE_ENDPOINT`, or
`ATELIER_PICTURES_STORAGE_ENDPOINT` among several. What is particular to a
repository's files, such as naming them by their contents, goes in a file of
its own beside the generated ones. Where `go.mod` requires no S3 client, the
task adds it and tidies the module.

## Commands

A repository with a `commands.yaml` gets its cobra commands written to
`internal/cmd/cmds.gen.go` by `CommandsTask` (`maintain/commands.go`). Each
top-level key is an app, with `Execute<App>()` for its `main` to call; under
it, `short`, `long`, `description`, `aliases`, `hidden`, `flags` and
`commands`, nested to any depth. A flag's type is its default's: a string,
bool, integer, float or list, a list being given once per value and never
split at its commas, since a URL may hold one. A command that fails prints
its error, not its usage. Every flag is persistent and bound to viper,
which also reads the environment. An app's own subcommands are named alone
(`runFormatCmd`), deeper ones after their parent (`runFormatGofilesCmd`).

A command whose `run…Cmd` is not declared in `internal/cmd` gets a stub at
`internal/cmd/<name>.go` that returns an error, `<name>_cmd.go` where the name
ends in `_test`, which would make it a file only `go test` compiles. The run fails, writing
nothing, on a key it does not know, a flag whose default tells no type, a
shorthand that is not one character, or a hand-written file in
`internal/cmd` that declares what `cmds.gen.go` declares.

## API libraries

An `apilib` with a `freepublicapis.json`, its entry in freepublicapis.com's
catalog, is laid out from that entry by `FreePublicAPIsTask`
(`maintain/freepublicapis.go`), ahead of the README, which reads the
specification for its badge, and refuses one that openapi's `ValidateStrict`
finds wanting, as it refuses an invalid one:

- **`api/openapi.json`:** started where there is none, with `openapi: 3.1.0`,
  the entry's title and description, version `0.0.1`, and the documentation
  link as `externalDocs`. Where it exists, only what is empty is filled in,
  and it is written only where something was. `openapi-enrich` owns the rest:
  it builds the paths from the calls `api/interactions.json` records, and
  rewrites the file every `make generate`. The run that starts it warns
  that each of the catalog's methods wants a request recorded, once.
- **`generate.go`:** runs `openapi-enrich`, `openapi-flatten`,
  `openapi-compress` and `openapi-codegen -client`, in the library's own
  package, since a `package main` without `main` fails `go build ./...`. The
  package is the module's last element in lower-case letters and digits,
  less a suffix that says what the library is rather than what it is for
  (`-unofficial`): `snapchat-unofficial` is `snapchat`. Where that is not
  the package `openapi-codegen` names after the directory, it gets `-pkg`.
  The rest comes from `devtool.json`'s `apilib`: `"debug": true` adds
  `-debug`, the client generated in debug mode, which records its calls:
  every new library, until it has proven itself and the line is deleted;
  `"agent"` adds `-agent`, the User-Agent the API wants; `"generate"` lists
  commands run after the standard ones, such as finnhub's WebSocket client;
  and `"ownGenerate": true` leaves `generate.go` to the library, which
  builds its specification otherwise. The four tools are added to `go.mod`
  as `go tool` dependencies where they are missing.

  Every `apilib` with a specification gets it, a catalog entry or not; a
  support library without `api/openapi.json`, as `go-api-libs/api`, gets
  none. A `generate.go` without devtool's marker is taken over, its say
  recorded in `devtool.json` first, where `devtool.json` does not say so
  already: `-debug` and `-agent` on `openapi-codegen`, and any further
  command under `generate`. One running no `openapi-codegen`, or giving it a
  flag devtool does not write, is recorded as the library's own and left.
  The standard commands trim the recorded examples (`-trim-examples`), so
  the first `make generate` after a takeover shrinks `api/interactions.json`
  and `api/openapi.json`, not the client.

The README of such a library is titled with the entry's emoji and title, or
with `name` from `devtool.json` in the title's place where the catalog's
names less than the library, such as one file of the API. Its Additional
Information links the entry's page on freepublicapis.com, and it carries two badges more: Official Documentation, linked to the entry's
documentation, and API Health, coloured on the coverage badge's scale. The
entry is a cache, read without the network. A maintained run
(`RefreshCatalog`) asks the catalog for it again on the API's day of the
week, its ID modulo 7, so once a week without a record of when it last did,
which would be a commit of its own. The answer is written only where the
entry changed. A catalog that does not answer within 30 seconds, or answers
with another API's entry or one without a title or documentation link,
leaves the entry as it is.

The entry also gives the library's GitHub metadata, written to
`devtool.json` where it has none, since a value there is the owner's:

- **`description`:** "Go library for the <title>.", without the emoji, then
  as many whole sentences of the entry's description as fit within GitHub's
  350 characters, counted as characters. A sentence's leading
  `Description: ` and the catalog's "FreePublicAPIs now has a free public
  API!" are left out.
- **`topics`:** the repository's name, its package name, `<name>-api`, and
  `go`, `golang`, `api`, `openapi`, `openapi3`, `integration`, `api-client`
  and `api-library`, as GitHub topics, sorted, each once.

A maintained run pushes them to GitHub as it starts, from `devtool.json` as it
stands then. So a library `devtool new` starts has them from its first
maintained run, and an existing library from the run after the one that
first writes them.

The skeleton describes no operations, which an OpenAPI document must, until
`make generate` has run. The README takes such a document beside a
`freepublicapis.json` for one not built yet, with no badge, where any other
invalid document stops the run.

A repository still holding go-vcr cassettes, YAML files that start with
`version:` and then `interactions:`, outside `vendor/` and `node_modules/`,
fails `devtool update` before anything is written: nothing reads them any
more, so `make generate` would build the specification without the calls
they record. The error names each one, and the fix is moving the calls into
`api/interactions.json`.

`devtool new go-api-libs/NAME --freepublicapis=ID --request URL …`
(`internal/newrepo`) starts such a library where the clones are kept: at
`./NAME` in a directory named `go-api-libs`, at `./go-api-libs/NAME`
elsewhere, never over an existing directory or inside a git repository. It
asks the catalog for the entry, refusing an ID it has no entry for, then
creates the directory as a git repository on `main` with `origin` set and,
where `GITHUB_TOKEN` is set, the repository on GitHub, private. It writes
`go.mod`, `devtool.json` (`apilib`, private, debug), `freepublicapis.json` and
`api/interactions.json` with a GET for each request, and lays the rest out
as `devtool update` does. It commits all of it as the first commit, pushed
where the repository is on GitHub. `--commit=false` leaves it uncommitted,
and a repository it created on GitHub then gets an empty first commit on
`main`, pushed before anything is laid out: GitHub makes the first branch
pushed the default, and a session that pushed its own branch first would
leave that branch the default. It warns where fewer requests were given than
the catalog counts methods; `make generate` is next.

It starts any other repository too, under the owners it knows, with `--kind`
(`library`, `cli`, `webapp`, `hugo` or `faesite`): `faetools`, an organisation whose
repositories are Hugo modules unless `--kind` says otherwise, and
`MarkRosemaker`, a user rather than an organisation, where it is required. Such a repository gets `go.mod` and `devtool.json`
(its kind, private, and `--description` if given), and the rest is laid out
and committed as for a library; the catalog and the requests are refused.
Every start ends by printing the patchpal `/run OWNER/NAME` that adds the
repository to the portfolio, which `new` leaves alone.

`devtool publish go-api-libs/NAME` (`internal/publish`) makes such a library
public on GitHub. It reads `devtool.json`, `freepublicapis.json` and
`api/openapi.json` from the default branch, and refuses a repository that is
no API library, has no specification, or whose recorded coverage is below
`maintain.CoverageFloor`. A repository public already is left as it is. It
prints the two showcase links, the library and its specification, and the
post, titled as the README is and copied to the clipboard by the first of `pbcopy`, `wl-copy`, `xclip`,
`xsel` and `clip.exe` the machine has. The next maintained run records the
new visibility in `devtool.json`.

## Reviews

An agent reviews a repository as [review.md](review.md) says, started by
the owner one at a time, with a repository named or as "the next".
`devtool reviewed` (`internal/review`) ends a review by writing the time, in
UTC, into `devtool.json` as `reviewed`, which lands when the review's pull
request merges. It is written below `kind`, a line away from the version and
the pins, so that a run on `main` meanwhile does not make the review
conflict. A run keeps it as it keeps every field it does not own, and
after each repository copies it into that repository's entry in
`config.json`, as it does the coverage. `devtool reviews --config
config.json` lists the entries never reviewed first, then longest ago, in
the list's order where they tie: the top is the next to review. It reads
nothing else, so an agent needs the portfolio alone to pick, and access
only to the repository it picks.

## Versions, and how a stale build does damage

Each repository's `devtool.json` records the newest devtool build known to
have maintained it. A run compares itself against that mark and **refuses**
if it is behind.

Where the build is a published one, the refusal comes after an attempt to
put it right. The run installs the newer build and starts it as a child
with the same arguments and streams, and that child's exit status becomes
the run's. It is marked by `DEVTOOL_RESTARTED`, so a build still behind
after one handover refuses instead of updating again. `--check-latest` hands
over the same way. Only a local build, a failed update, or one that cannot
say where it installed ends in "run the command again".

This is a refusal rather than a warning because behind is not a worse
opinion, it is a different one: the older generators rewrite what the newer
ones wrote, undoing merged changes, and the repository goes backwards. A
warning in a log stops none of that.

Three things about it are easy to get wrong.

### Reading the mark and writing it are different questions

`Newer` decides whether a build should *become* the mark, and exempts
anything carrying build metadata: a `+dirty` binary is one nobody else can
install, so recording it would tell every other machine it is behind
something unobtainable.

`Outdated` decides whether a build is too old to *write*, and does not
exempt it: the commit a dirty build came from orders it perfectly well, and
semver ignores the metadata when comparing anyway.

Conflating the two lets a stale `+dirty` build write. `Installable` is the
third piece — a local build cannot
be replaced by self-update, so it is refused with the remedy that suits it.

### The refusal has a branch that carries on, by design

A mark naming a build nobody published — a local version that leaked into the
file — must not lock the repository on every machine. So when the update
reports there is nothing newer to fetch, the run warns and proceeds.

That branch is correct and it is also a trap for tests: a test that records a
fictional future version and expects a refusal is asserting against the
branch that carries on. It passes only on a machine whose build happens to be
`+dirty` and takes the other path.

### The mark is a passenger

A run that changed nothing leaves it alone. A newer build with no different
opinion about a repository has nothing to say about it, and recording it
anyway would produce a commit whose only content is the mark — which in *this*
repository publishes a version for the next run to record, and so on without
end.

"Changed anything" is the paths that differ from `HEAD`, read before and
after the generators run inside `UpdateTask`. The engine commits only after
the task returns, so within it `HEAD` never moves: a run that starts clean —
every maintained run, and a local one with `--commit` — is judged exactly. A
plain rebuild can start dirty, and there a generator rewriting a file it had
already left dirty would not register; that would mean the generators are not
deterministic, which is a fault of its own.

Description and topics come from the definition where it has them, and from
the portfolio's list where it has none. They are read from the worktree as
the repository's maintenance begins, and the engine pushes them to GitHub
ahead of any task.

A clone the run cannot work in is removed as the repository is opened, and
cloned afresh (`internal/run/broken_clone.go`). That's a clone whose `HEAD` does
not resolve, or whose `HEAD` commit or a tree under it is missing, as an
interrupted pull, a disk that filled or a clone removed under a run leaves
it. Only trees are read, not blobs, so the check takes well under two seconds
even on a repository with a large `vendor/`. A repository with no branch on
GitHub has no `HEAD` to read yet, and its clone is kept.

The default branch is set too, as a repository is opened
(`internal/run/default_branch.go`). The first branch pushed to an empty
repository becomes its default, so a session that pushes its own branch
before `main` leaves that branch the default, and a run would pull and push
it. Where the default is neither `main` nor `master` and there is a `main`,
the run makes `main` the default. If the clone is on the old branch, it is
removed and cloned afresh, which puts it on `main`.

So is the merge policy (`internal/run/settings.go`): pull requests merge
squashed only, as one commit titled and described as the pull request was,
the branch deleted once merged, auto-merge and the "Update branch" button
on, and no wiki or projects, since `docs/` holds what they would. The run
reads the repository on its own, since a listing of an owner's
repositories leaves the merge settings out, and edits it only where it
differs. Visibility is never set: it is read and recorded.

A push go-git refuses because the remote's branch moved, as when a pull
request is merged while the run works, is marked `engine.ErrRemoteMoved`
(`remoteMoved` in `internal/run/repository.go`). go-git says so only in
prose, so the mark matches its words: "non-fast-forward", or the server's
"fetch first". The engine then starts the repository again from the branch
as the remote has it.

Coverage is recorded alongside, and there the portfolio's list wins over the
definition: the list holds what the last run measured, written back after
every run, while `devtool.json` holds a copy. Preferring the copy would freeze
every badge at the first figure recorded.

The README badge and `devtool.json` show the coverage of the code as the run
found it: a maintained run measures it before its first task, and
`devtool update` takes that measurement (`engine.MeasuredCoverage`) over the
recorded figure, so a pull request merged since shows on this run's badge. A
plain rebuild measures nothing and keeps the recorded figure. What the run's
own later tasks change shows on the next run.

Coverage has a floor, `maintain.CoverageFloor`, 80%. A run that takes a
repository from at or above it to below fails, through the engine's
`Spec.CoverageFloor`, with the two figures: a regression, worth interrupting
somebody for. The figure is recorded all the same, so the next run finds the
repository below already, and a private repository below the floor is a log
line, not a failure. Failing every run on it would teach the reader to ignore
the failure.

A public repository is held to the floor on every run, through the engine's
`Spec.PublicCoverage`: a repository is made public only once its coverage is
good enough, so one below it is wrong until it is fixed or made private.

## Tool versions are pinned too

`devtool.json`'s `tools` pins each tool the Makefile shells out to:
golangci-lint, govulncheck and pkgsite in every Go repository, and sqlc where
a database is declared. A Hugo repository pins Hugo alone. devtool is not among them, because it pins itself as
`devtoolVersion`. Pinning means every machine lints by the same rules,
and a new release arrives as a commit that can be read and reverted.

`make tools` installs the latest release of each tool, like `make deps`,
not the pins. Installing a pin would take a machine with a newer copy back
to an older one. The next `devtool update` moves the pins up to what is
installed.

A pin moves the way the mark does, only forward. `pinTools` in
`maintain/tools.go` compares each pin with the binary on `PATH`, using the
version `go install` stamped into it:

- **Installed version newer than the pin:** the pin moves up.
- **Installed version older, or missing:** the pinned version is installed.
- **Equal:** nothing happens and no network is needed, so a sandboxed
  `make ci` passes on a current machine.
- **Maintained run:** it also asks the proxy for each latest release (a local
  run asks only with `--check-latest`), so a newer release gets installed and
  pinned.

Two details are easy to get wrong:

- **`PATH`.** devtool puts the directory `go install` writes to at the front
  of its own `PATH`, as the Makefile does for itself. Otherwise an older copy
  elsewhere on `PATH` would be the one that runs, and the one that gets
  pinned. An install that still does not reach `PATH` is an error, not a
  silent pin of the old copy.
- **The proxy query.** `go list -m …@latest` refuses to query versions inside
  a module that has a `vendor/` directory, which devtool itself does. So it
  runs from outside any module.

A run maintains repositories side by side, so they share one `SharedTools`.
It asks for each latest release once and installs one tool at a time, so two
repositories never write the same binary at once.

A web app also pins Playwright, an npm package rather than a binary.
`make tools` installs it into `smoke/` from the `smoke/package.json` devtool
writes, so here only the pin moves. It starts at `playwrightTool`'s default,
moves only forward, and on a maintained run moves to what the npm registry
tags `latest`. devtool asks the registry over HTTP, so a machine needs no npm
to maintain a web app.

## The go directive has a floor

A repository with few dependencies keeps the `go` line it was created with,
as only a dependency that requires a newer one raises it, and so misses
language features the rest of the portfolio has. A maintained run raises it
(`GoDirectiveTask` in `maintain/godirective.go`) right after `devtool update`
and before the dependencies, so they update against the new version and `go
fix` can use it. It runs `go mod edit -go=`, then `go mod tidy`, and `go mod
vendor` where the module vendors. A Hugo repository gets the edit alone: its
requires are Hugo modules, which no Go code imports, so `go mod tidy` would
drop them all. Its test workflow sets up the Go its go.mod names, and a Go
older than 1.21 cannot fetch the newer toolchain devtool needs, so without
the raise a Hugo repository created on an old Go could never run it.

The floor is the language version of the Go that built devtool (`GoFloor`),
as every machine that maintains the portfolio has at least that Go; a
development toolchain gives none. A public library or API library is raised
only to the release before, the oldest Go still supported upstream, since
what it requires every module that imports it requires too. A line at or
above the floor is left alone.

## Hugo repositories

A Hugo module or theme is the `hugo` kind: a go.mod, no Go code, and a Hugo
configuration or one of the folders Hugo mounts (`layouts/`, `assets/`, …) at
the root, as `hugorepo.IsHugo` tells. It is inferred before anything but the
owner, since a repository with no Go code can be nothing else here. A module
of data with a `config.json` or `data/` at its root, as `portfolio` has,
looks the same: one with no kind recorded yet is inferred as Hugo, and put
right by editing the kind.

A Fae Site is the `faesite` kind: a Hugo repository whose root `config.yaml`
has a `notion` section, which is faesite's configuration. It is inferred
before Hugo, and is maintained as one with what follows, besides:

- **Sequence.** `faesite maintain` runs after `devtool update` and before
  `update dependencies`, since faesite writes the configuration that imports
  the modules. faesite decides what a maintained run does to the site, and
  reads Notion's and the other services' credentials from the run's
  environment.
- **Tools.** faesite, pinned and installed like Hugo, by the update task
  that runs before it.
- **Deploy.** The last task, `deploy the build`, builds the site with
  hugorepo's `BuildSite`, in a copy and with the Hugo the repository pins,
  and makes the build the whole of the branch `deploy`: one commit with no
  parent, force-pushed over the last, since a build's files change at every
  run and their history would outgrow the site's own. A host serves the
  branch as it is and builds nothing. The commit is made with git's
  plumbing, an index of its own and the build as the work tree, so the
  checkout stays as it is. The clone keeps the commit it pushed as
  `refs/devtool/deploy`, and pushes nothing where the remote's branch is
  that commit and the build's files are its files. A site that fails any
  task before, or does not build, keeps the build it had.

`internal/run` reads the kind with `maintain.KindOf` each time it needs it,
not once at opening: a run opens a repository before it pulls it, and a new
one has no kind recorded until its first update task. A kind that cannot be
read gives a sequence of one task, which fails saying why.

What differs from Go:

- **Generators.** The licence, the Makefile and the example site's
  `config/production/minify.yaml`, which turns on Hugo's minifier in
  production, the environment `hugo` builds for and `hugo server` does not:
  the indentation `fmt` gives the templates stays out of the built pages, and
  the served ones stay readable. Hugo merges the file over the site's own
  settings, so it wins over a site's `minifyOutput` and keeps the minifier
  options a site sets in `config/_default/minify.yaml`. A Hugo module or
  theme, not a Fae Site, whose templates no one else calls, also gets
  `docs/reference.md`: tmplkit's `Doc` of the partials, shortcodes and render
  hooks in `layouts/`, each with what its contract says, takes and returns, and a
  link to its file, under devtool's marker. A repository with none has no
  reference, and one devtool wrote before is removed. A reference without
  the marker fails the task rather than being written over. A Hugo module or
  theme gets the README a Go repository does, written after the reference,
  with a badge and a footer link to the reference where a Go repository
  links pkg.go.dev, which documents no Hugo module. The link is to a file
  beside the README, so a private repository has it too. A README named in
  another case, as a module's `ReadMe.md`, is adopted as a hand-written
  `README.md` is and goes: Go cannot zip a module holding both, and every
  site and module that imports it fails to update. Where adopting it would
  lose what one of them says, beside a hand-written `README.md` or the
  fragments in `README/`, the task fails instead. So every README is
  `README.md`: a Fae Site's too, which faesite writes, or renames where the
  site is migrated and its README its own. Its coverage badge reads
  "Template Coverage", the share of its templates the example site used. It
  also gets a `.gitignore` block of Hugo's own rules (`gitignore_hugo.rules`):
  what Hugo writes as it builds, `public/`, `resources/_gen/` and
  `.hugo_build.lock`, what npm installs, and the editor droppings, with none
  of Go's build products. Its `AGENTS.md` swaps Go's checks for what
  `make ready` does to templates and a Templates section: contracts, the
  example site kept small and offline, golden output written with
  `make golden` only for a change meant, and golden tests. The other
  generators write for Go code.
- **Workflow.** `.github/workflows/test.yml` runs `make ci` on every pull
  request, with the devtool `devtool.json` pins, which installs Hugo, Dart
  Sass and the rest at their pins, kept between runs in `~/go/bin` as the Go
  workflow keeps its tools. Only where a runner, which reads no private
  module, can build the repository (`runnerBuildsSite`): each module under
  the owners' accounts (MarkRosemaker, faetools, go-api-libs) that a Hugo
  project's `go.mod` requires is replaced with a folder of the repository or
  listed in a `_vendor/modules.txt` of it. Any other module is fetched, as
  public; one of the owners' is taken for private, since only GitHub knows.
  A repository that stops meeting this loses the workflow.
- **Makefile.** `ready` is `generate`, `fix`, `fmt`, `lint`, `vet` and `test`, `ci` adds
  `verify`, and `all` is `ci`. `fix` runs `devtool hugo fix`, hugorepo's
  rewrite of what Hugo deprecated in the templates and the YAML
  configuration, and its Sass migration of the stylesheets. A deprecated
  setting it cannot rewrite, in TOML or JSON or with no direct replacement,
  fails it, naming the file and the setting, and with it a maintained run. `fmt` runs `devtool hugo fmt`, hugorepo's `Format`:
  gotmplfmt through tmplkit, which keeps what each template renders and, in
  HTML and XML, removes trailing whitespace, runs of blank lines and blank
  lines right inside a block. `lint` runs `devtool hugo lint`, hugorepo's
  `Lint`, which fails on each partial or render hook of the repository and
  its example site that does not start with its contract. `vet` runs
  `devtool hugo vet`, hugorepo's `Vet`, which fails on any problem tmplkit's
  vet finds in the templates of the repository and its example site, with
  the modules Hugo resolves for each. `test` runs `devtool hugo test`, the maintained
  run's build of a copy, which records nothing: the example sites commit the
  `hugo_stats.json` a build in place would rewrite. `deps` runs
  `devtool hugo deps`, hugorepo's update, which keeps a local replacement's
  version where `hugo mod get` alone moves it to the last commit pushed.
  `golden` runs `devtool hugo golden`, hugorepo's `WriteGolden`, after a
  change meant to change what the example site or a golden test renders; it
  is in no bundle, since it writes what `test` compares with.
  `tools` installs Hugo, gotmplfmt and devtool. There is no `clean`: nothing
  writes into the repository.
- **Sequence.** `hugo fix`, then `migrate sass`, then `format templates`, then
  `devtool update`, then `raise the go directive`, then `update dependencies`,
  then `lint templates`, then `vet templates`, then `write golden output`.
  `update dependencies` is hugorepo's `hugo mod get -u ./...`, then `hugo mod
  tidy`, `hugo mod vendor` where a project vendors, and `npm update
  --package-lock-only` where one has a lock. In a font module whose
  `devtool.json` names a `googleFont`, it is then hugorepo's
  `UpdateGoogleFont`, which brings the module's WOFF2 files and its
  stylesheet to that family's latest on Google Fonts. `migrate sass` is hugorepo's
  `MigrateSass`, the Sass migrator's `division` and `if-function` over the
  repository's own stylesheets. `format templates` is hugorepo's `Format`,
  after the rewrites so that it formats what they wrote. A template it cannot
  format without changing what it renders fails the run, naming its file and
  line, and nothing of that run is pushed until the template is rewritten.
  `lint templates` is hugorepo's `Lint`, and `vet templates` its `Vet`,
  last so that it reads the modules as the run updated them; each installs
  the Hugo the run pins first. Any problem either finds fails the run, each
  named by its file and line, and nothing of that run is pushed until it is
  fixed. `write golden output` is hugorepo's `WriteGolden`, run only where
  the example site has no `golden/` folder and there is no golden test in
  `testdata/`: last, so the first golden output is what the updated modules
  render, and the test after the run compares the build with it. Golden
  output already there is never written by a run, since a golden test's
  would take in whatever the update changed; a difference fails the test,
  for a person to review and write with `make golden`.
  No go vet, golangci-lint, tool update or go generate. All but `format
  templates`, `lint templates`, `vet templates` and `devtool update` are the
  engine's repairs: where a new Hugo or Dart Sass breaks the build going in, they run before it is tested again, since a
  deprecated template, a deprecated stylesheet and a stale npm lock each stop
  the build alone, and what they changed is committed only if it then passes.
- **Test.** `engine.Spec.Test` stands in for the Go tests with hugorepo's
  `BuildCover`: a strict build of `exampleSite/`, whose figure is the share of
  the repository's own templates the build used. The coverage floors apply
  to it as they do to Go's. It also builds the example site unminified and
  each golden test in `testdata/*.txtar`, and fails, as a
  `hugorepo.GoldenError` naming each page and its first differing line,
  where a page differs from its golden output. The run files that as an
  issue of its own, from `issue_golden.md.tmpl`.
- **Order.** `Dependencies` is go.mod's requires and then the modules the
  configuration imports and go.mod lacks, since Hugo builds with the
  configuration.
- **Tools.** Hugo, Dart Sass, which Hugo compiles SCSS with, the Sass
  migrator, which `migrate sass` runs, and gotmplfmt, which `format templates`
  runs. `go install github.com/gohugoio/hugo@<version>` builds a complete Hugo,
  WebP encoding included, on Linux and macOS, and stamps the version
  `pinTools` reads; Hugo's release archives cover Linux only. gotmplfmt is
  installed with `go install` too. Dart Sass and the migrator are not Go,
  and npm publishes them ready to run: `maintain/npmbuild.go` downloads a
  package from the registry, checks it against the sha512 integrity the
  registry gives, unpacks the folder holding the tool into GOPATH's
  `pkg/<tool>/<version>` and links the command in GOBIN to it. Dart Sass's
  package is each platform's standalone build, `sass-embedded-<os>-<cpu>`,
  and its folder `dart-sass/`. Its installed version is what `sass
  --embedded --version` reports, so the JavaScript package's `sass`, which
  Hugo cannot run, counts as none. The migrator's package, `sass-migrator`,
  is one JavaScript program for every platform, which runs on the Node a
  repository's PostCSS needs already; its version is the first word of
  `sass-migrator --version`. Both are pinned under their command's name,
  with semver's `v`, like the Go tools. The build that
  tests a repository runs before the update task pins anything, so it calls
  `EnsureHugo` first, which installs each pinned tool, or the latest, where
  the one on `PATH` is missing or behind. `devtool hugo test`, `fix`, `fmt`,
  `vet` and `deps` do the same. `make tools` installs Hugo, gotmplfmt and devtool
  with `go install`, and leaves Dart Sass and the migrator to `devtool hugo
  test`.

`devtool hugo test`, `golden`, `fix`, `fmt`, `vet` and `deps` (`internal/local/hugo.go`) work on the
checkout they stand in, through hugorepo's `Checkout` interface, and
refuse one whose kind is neither `hugo` nor `faesite`. An example site that is not there is
reported, and passes, as a Go package with no tests does: `test` has
nothing to build and `golden` nothing to write.

`devtool test` and `devtool update --commit` test a Hugo checkout the same
way, by building its example site where they would run its Go tests, and
record the share of the templates the build used as its coverage, as a
maintained run does. With no example site nothing is built, and the
coverage recorded is 0.

## What the toolchain stamps, and why it differs per machine

Everything above rests on a binary knowing what it is, and that is decided by
how it was built:

| built by | reports |
| --- | --- |
| `go install …@latest` | the module version it fetched |
| `go build`, worktree clean | `v0.0.0-<time>-<commit>`, synthesised from the VCS stamp |
| `go build`, worktree dirty | the same, plus `+dirty` |
| `go build`, no VCS stamp | `(devel)` — no commit, no time, nothing to order |

The last row is not a choice. The toolchain omits the stamp **silently**
wherever it cannot read git; `go build -buildvcs=true` names the reason
instead of staying quiet.

The consequence worth remembering: **a test that drives a built binary
inherits whichever row that machine lands on.** Assertions about version
behaviour belong in `internal/local` and `maintain`, where the version is a
parameter and the updater is injected; a test at the binary level should
assert only what holds on every row.

One row installs. From a clean checkout behind the mark, the run self-updates
for real: `go install` of the latest published devtool, into GOBIN. So the
tests run the binary through `command` (`stdout_test.go`), which gives each
run a GOBIN of its own; with the real one, `make ready` would replace the
devtool installed on the machine with the published build. The same covers
the tools a run installs where PATH has none.
