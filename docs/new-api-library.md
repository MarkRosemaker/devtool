# Starting a go-api-libs library

For any agent asked to add a library to `github.com/go-api-libs`, one at a
time. Several at once from freepublicapis.com's catalog are
[api-libraries.md](api-libraries.md)'s; its steps for names, downstream checks
and publishing hold here too. This follows how these were built:
`go-api-libs/notion` and `go-api-libs/pixellab`, from an official
specification fetched anew and fixed by rules; `go-api-libs/alpaca`, from
one trimmed to what is needed; `go-api-libs/cboe`, from recorded calls alone;
and `go-api-libs/opendrive`, from what rclone's backend calls, recorded with
the owner's account. Read the new repository's `AGENTS.md` once it exists: it is
generated, and it wins over this where they differ.

## Done means

- A private repository `go-api-libs/NAME` whose `pkg/NAME` holds the client,
  its types and generated tests, and a fake for its users' tests
  (`fake.gen.go`, and `pkg/NAME/NAMEtest`).
- `api/openapi.json`, the specification the client is generated from.
- `api/interactions.json`, real calls recorded by the client, never written
  by hand. The generated `TestClient_Interactions` replays them through the
  client.
- `make record`, one command that records every call the library makes, run
  by whoever holds the credentials: until the recordings are made, and no
  longer (see [After recording](#after-recording)).
- `README/usage.md`: installing, authenticating (the variables `NewClient`
  reads), and one example per operation.
- `make ready` passing, in one pull request the owner merges.

## 1. Agree the scope

Ask the owner before starting:

- which operations the code that will use the library needs, as stockdata
  needs quotes and chains, and nothing more: operations can be added later,
  with recordings of their own;
- which authentication scheme, one only;
- the variables credentials come from, named after the API, as
  `ALPACA_API_USERNAME` and `ALPACA_API_PASSWORD`. Code that uses the library
  never passes them.

## 2. Create the repository

- Ask the owner to create it, or offer it with the session's tool for a new
  repository where there is one (owner `go-api-libs`, private). Never with
  `gh repo create`.
- Lay it out with `devtool new go-api-libs/NAME`: from a catalog entry
  (`--freepublicapis`), or from `--title`, `--description` and `--docs` for an
  API the catalog does not list. It writes `devtool.json` (`"kind": "apilib"`,
  `"apilib": {"debug": true}`), the Makefile, `AGENTS.md`, `README.md` and
  `generate.go`. Debug mode gives the client `WithRecording` and
  `WithDebugFile`, which recording needs.
- Edit `README/`, `AGENTS/` and `mk/`, never the `README.md`, `AGENTS.md` or
  `Makefile` generated from them.
- Branch `feat/…`, and push each commit as it is made.

## 3. The specification

### A. The API publishes one (notion, pixellab)

Set `"ownGenerate": true` in `devtool.json`. `generate.go` then holds only
`//go:generate go run ./cmd/generate`, and `cmd/generate` builds the
specification and the library; pixellab's is the one to copy, and notion's
`api/fetch.go` does the same in one file. In order:

1. **Fetch upstream** (`fetch.go`): the specification into
   `api/<upstream>.json`, indented, so that a diff shows what changed
   upstream, and the API's `llms.txt` where it has one into `api/llms.txt`,
   the documentation an agent reads. Where `CLAUDECODE` or `CI` is set it
   uses the committed copies, so that a sandbox need not reach the host and
   `make verify` does not fail a pull request on a change upstream.
2. **Trim, where only part of a large API is needed** (alpaca's `trim.go`):
   keep the operations agreed, their success responses, the components they
   reach, one security scheme and the production server, each named in a
   constant, so that `go generate` fails, saying which, where upstream
   renames or moves one.
3. **Fix upstream by rules**: name the operations, bodies and models, declare
   the enums a string is held to, type the objects upstream leaves free-form
   and the strings it leaves bare, consolidate errors and enums alike. What
   no rule can know goes in a table, one per kind, such as pixellab's
   `operationNames`, `declaredEnums`, `freeForms` and `formats`. An entry
   names its evidence, a recording or the documentation, in its comment; one
   that no longer matches anything upstream fails the run, naming its table.
   `AGENTS/generate.md` lists the tables, and what the passes changed that a
   user would notice, such as a parameter become `[]string` or two schemas
   merged.
4. **Pass and generate**: run `openapi-enrich`, `openapi-flatten` and
   `openapi-compress` as libraries, with the recordings, then
   `openapi-codegen` with `Debug`, `Interactions`, `Types`, `Client`,
   `ClientTest` and `Fake`.
5. **Test it**: each pass has a unit test of its own, and `TestRun` runs the
   whole offline, on copies of the committed upstream files and recordings in
   a temporary directory, and finds what it writes as committed: nothing
   generated was edited by hand.

### B. It publishes none (cboe, opendrive)

`generate.go` runs `openapi-enrich`, `openapi-flatten`, `openapi-compress`
and `openapi-codegen -client -fake -debug` over an `api/openapi.json`
written by hand. Lay out each operation: path and method, an `operationId`
in camelCase, a one-line summary, parameters as components so operations
share them, the request body as a schema of its own with `required`, and a
placeholder response, `{"type": "object"}` with a description, for the
recording to type.

Where the calls are documented nowhere, learn them from a client that makes
them: for an rclone backend, `backend/NAME/NAME.go` and `types.go`. Take from
it each endpoint, the exact names of its request members, where a session or
key goes (body, query or path), what it retries, and what it calls after
what. Not its response types: names, casing and types come from the
recordings. rclone reads OpenDrive's `FileId` into a member it tags `FileID`,
and Go's decoder lets that pass.

## 4. Recording

`make record` runs `TestRecord`, in `pkg/NAME/record_test.go`, written by
hand, which makes each call the library covers against the real API. devtool
writes the target into the Makefile once that file is there:

```go
// This file is written by hand, not by the generator.

package NAME

func TestRecord(t *testing.T) {
	// skips unless run by itself, as make record runs it; then wants the key
	recordings, cli := apitest.Recording(t, "NAME_API_KEY")

	// masks the file the run records into, before it takes api/interactions.json's place
	t.Cleanup(func() { maskAccount(t, recordings) })

	// cli answers a call the file has a recording of, and sends only the others
	c, err := NewClient(WithRecording, WithDebugFile(recordings), WithHTTPClient(cli))
	// sign in where the API has sessions, deferring signing out first, so that it runs last
	// make a sandbox where calls change the account, such as a folder, deferring its removal
	// make each call; t.Fatal where the rest cannot go on, t.Errorf where it can
	// make the calls worth evidence: a second page from a page token, a filter, an error the API answers
}
```

- **Only when asked.** `apitest.Recording`, of `go-api-libs/api`, skips the
  test unless `go test -run` names it by itself, which is how `make record`
  runs it. `make ready` runs every test, so a test that recorded whenever its
  key was set would call the API, and spend its quota, on every run of
  whoever has the key exported. Asked for, it fails where a variable it is
  given is not set.
- **Only what is not recorded yet.** The HTTP client it returns answers a
  request from the recording that matches it, by cassette's `MatchRequest`
  (method, URL and body), and sends only a request without one. So
  recording again, while a test is worked on, costs what is new. Once one
  call has been sent, every call after it is sent too, since an answer may
  depend on the calls before it: put a new call last where the others need
  not be made again. A recording answered 401, 403, 429 or by a server's
  error is made anew, as is one whose request body was left out. To record
  everything anew, remove `api/interactions.json` first. A request with a
  credential in its body is masked in the recording, so it matches none and
  is sent each time.
- **Every call once, and one that fails**, such as an unknown ID or an
  unlisted symbol, so that the error is declared and recorded too. `-v`
  shows each call's line as it is made.
- **The file holds this run's calls.** `WithRecording` adds each call once,
  with credentials masked and long strings cut, whether or not the client
  decodes the answer. The client records into a file of the run's own, the
  one `apitest.Recording` returns. Where the test passes, it takes the place
  of `api/interactions.json`, so recordings never pile up from run to run
  and a call the test no longer makes is gone. Where the test fails,
  `api/interactions.json` keeps what it had and gains what the run recorded.
  Never write, edit or delete an interaction by hand, and never change one
  to make a type hold.
- **Inputs that work any day.** Real, liquid symbols; dates computed, such as
  the next expiry, never hard-coded.
- **Ask the API what the design needs.** A recording is the one place a
  question about the real API is answered. opendrive's test sends a chunk
  twice at its offset, as a retry would, and checks the hash at close; goes
  on with an upload in a new session, as a restart would; and sets a
  modification time and reads it back. Each check is a `t.Errorf`, so the
  answer shows and the rest is recorded still.
- **Record what a type needs.** An empty array tells enrich nothing: make the
  case where it has an item, as opendrive's test makes a folder in the one it
  lists.
- **Where calls change the account, work in a sandbox** the test makes and
  removes, and touch nothing else. Never list the account's own root: its
  names are personal. Sign out last, so that a session that slips through
  masking, in a link say, is of no use to anyone who reads it.
- **Mask in code, not by hand.** cassette masks credentials by key in headers,
  bodies and queries, and a generated client masks a path parameter named as
  a credential, such as `session_id`. `maskAccount` reads back the file the
  run recorded into, the one `apitest.Recording` returned, and masks, with
  `cassette.MaskKeys`, whatever names the account: account and owner names,
  IDs, emails, IP addresses, and links carrying a session or a token. Not
  `api/interactions.json`: the run's file takes its place only afterwards,
  so masking it would leave what was just recorded as it came.

Write `AGENTS/recording.md`: what is recorded and why, the variables read,
what `maskAccount` masks, and who runs it.

**Who runs it.** A call that needs credentials the session lacks is the
owner's to run. Never ask for a key in chat; where the session needs one
itself, use its tool for credentials. An API that needs none, such as
cboe's unofficial endpoints, may be recorded from the session where its
network reaches the host; say in the pull request when and where. For the
owner, say exactly what to run, in the pull request:

```sh
export NAME_API_KEY=…
make record
git add api/interactions.json && git commit -m "make record" && git push
```

Say whether a paper or sandbox account is enough, as it was for Alpaca, and
when to run it: during market hours for live quotes, since a recording after
the close shows frozen data, as IBKR's did.

### After recording

The recording test is scaffolding. Which state a library is in decides what
it holds:

- **Not recorded yet.** `docs/roadmap.md` has an entry saying so: which
  operations to record, with which key, and what to tidy up in the account
  afterwards. A library whose calls nobody can make yet, for want of an
  account, has the entry and no test.
- **Recorded.** Once a recording is made, the test passing, the recordings
  masked and read for anything personal, and the library generated from
  them, `record_test.go` and `AGENTS/recording.md` are deleted, the roadmap
  entry with them, and devtool drops `make record` from the Makefile. Do it
  then, without asking: the owner's rule. The recordings stay, and
  `TestClient_Interactions` goes on replaying them. A test that calls the
  real API serves nothing once its answers are committed, and it is written
  again, from this guide, the day an operation is added.

## 5. Read the recording first

Before anything else reads it, read every value the recording holds; do not
rely on masking. List each key with a few of its values, and look for emails,
names, IP addresses, account IDs, and sessions or tokens in a body, a query, a
path or a link:

```sh
python3 - <<'EOF'
import json
seen = {}
def walk(v, key=''):
    if isinstance(v, dict):
        for k, x in v.items(): walk(x, k)
    elif isinstance(v, list):
        for x in v: walk(x, key)
    elif str(v).strip('*'):
        seen.setdefault(key, set()).add(str(v)[:90])
for ia in json.load(open('api/interactions.json')):
    walk(ia['request'].get('body')); walk(ia['response'].get('body'))
    print(ia['request']['method'], ia['request']['url'])
for k in sorted(seen): print(k, sorted(seen[k])[:4])
EOF
```

Where something slipped through, mask it in `maskAccount` and record again. A
pushed commit that holds a secret stays reachable on GitHub by its hash after
a force-push: with the owner's leave, drop it and force-push, then have it
purged, through GitHub's support or by making the repository again, before
`devtool publish` makes it public.

## 6. Type it, then check every inference

`make ready` runs enrich, which types the responses and draws examples from
the recordings. Read the diff of `api/openapi.json` after every run:

- **An interaction that contradicts a type** means the type is wrong.
- **A format inferred from a look-alike**, as an MD5's 32 hex digits read as a
  UUID: set it back, with a description.
- **A value of two shapes**: OpenDrive sends a folder's `DirUpdateTime` as an
  integer when it makes one and as a string when it lists one. Keep each as
  recorded.
- **Times**: IBKR sends Unix milliseconds, Cboe New York time with no zone.
  Model them as `time.Time` in the specification (`date-time-ms` for
  milliseconds), or add a helper in `methods.go`, with tests.
- **Names made from paths**: `devtool names` lists them; rename each after
  what it holds. Document on top: descriptions, and Go names where a member's
  reads badly, as `ImpliedVolatility`.
- **What enrich undid**: put back any edit it reverted, and drop any example
  drawn from an interaction no longer recorded.
- **The record test**: move it onto the typed answers and check them, such as
  that a listing holds the file uploaded and a name nothing has finds nothing.

Behaviour the API has that no specification says, such as a 403 with an XML
body instead of a 404, or `Referer` and `Origin` headers it requires, goes in
the specification, as `const` header parameters or typed errors, and in the
README.

## 7. The pull request

It merges squashed, so its title and body are the commit on `main`; write
them for the log:

- **Covers:** each operation, with its path and parameters.
- **Built:** from the official specification (A), with what the passes
  changed, or documented from recordings (B), and from what client.
- **Evidence:** each recorded call, one line each, and what it shows.
- **Checks:** `make ready`'s result, and whether `make all`, which adds
  govulncheck, ran.

The owner records on the pull request's branch, so it is opened before the
first recording, and says what to run.

## 8. Transform the specification, or fix the tool

First decide where a fix lives:

- **How one specification says something**, its shapes or its names, is
  transformed in the library: in `cmd/generate` where the API publishes the
  specification (3A), by editing `api/openapi.json` where it is ours (3B).
- **What the client does on the wire**, such as sending a file as it is,
  telling null from left out or following a `Link` header, is the tool's: no
  specification can say it to a generator that cannot do it.
- **A quirk several libraries share** is the tool's too. Count first, in the
  specifications there are, and say the counts in the pull request.

Where it is the tool's, fix it there, in a pull request of its own that holds
only what a library needs now, and bump it here once merged; working around it
in a library is a fix not made. The chain runs cassette, the `openapi-*`
tools, openapi-codegen, the library, then the code that uses it: merge in that
order, one pull request per repository, and check a tool's change against
every library with `devtool downstream --clone-missing` before it merges.
Where another agent owns the tool, write it a handover. opendrive needed four:

| Repository | What it learned |
|---|---|
| openapi-codegen | `multipart/form-data` request bodies, for upload chunks |
| cassette | replaying a request whose multipart body was not recorded |
| cassette, openapi-codegen | masking a session carried in a URL's path (`MaskValues`), and clients generated to use it |
| cassette | a masked path segment matching any value on replay |

## 9. Pitfalls

- **Private modules**: set
  `GOPRIVATE=github.com/MarkRosemaker/*,github.com/go-api-libs/*`. The
  wildcard is needed as the proxy lags behind new versions.
- **A test of your own that creates a client in debug mode** calls
  `t.Chdir(t.TempDir())` first, so that a debug file it writes does not land
  in the repository.
- **CI that never started** for the account's billing is ignored: not re-run,
  commented on or reported. `make ready`, run locally, stands in for it.

## 10. Use it, and prove it

Code that uses the library creates its client with
`NewClient(WithDebugFile("debug/NAME.json"))`, credentials from the
environment, and takes a `*NAME.Client`, never an interface of its own. Its
tests use the generated fake: `NAMEtest.NewClient(t, fake)`, where `fake`
embeds `NAME.UnimplementedService`. Where the code makes calls that depend on
each other, the fake keeps an account in memory, such as folders, files and
uploads, rather than canned answers. Leave the version bump to the six-hourly
dependency run, unless the work that uses it cannot go on without it.

What the client writes to that file later, answers the specification does
not describe, is actioned as the
[action-interactions skill](../.claude/skills/action-interactions/SKILL.md)
says: the library learns each answer, then the code that uses it adapts.

Where the library replaces a client already in use, prove they behave alike:
run both against fakes of the same kind, have each fake log every call that
changes it, and compare the logs; then read back through the old client what
the new code stored. A client whose address is fixed, as rclone's backends
are, reaches its fake through a proxy that answers `CONNECT`, with TLS left
unchecked: for rclone, `fs.AddConfig`'s `HTTPProxy` and `InsecureSkipVerify`.
Break the new code on purpose once to see the test fail. private-file-vault's
`TestMirrorsRclone` does this for OpenDrive.

## Handover

Hand each library to a session of its own, from this:

```markdown
# Handover: go-api-libs/NAME

## Scope
The operations the library covers, and what is out of scope.

## Source
An official specification and llms.txt (their URLs), documentation, or a client
that makes the calls (such as rclone's backend/NAME), and what it does that the
library must do alike.

## Authentication
None, a key, or an account: the variables `make record` reads, whether a sandbox
or paper account is enough, and what the record test must not touch.

## Questions to record
What the design needs the real API to answer, such as whether a chunk may be sent
twice, or an upload go on in a new session.

## Known quirks
Bot protection and what gets past it, a content type that lies, times without a
zone, a trailing slash.

## Decisions for the owner
What is theirs to decide; ask before settling it.

## Done means
- every operation recorded by `make record`, once each, and one that fails,
  or a roadmap entry for what is not recorded yet;
- the recording read for anything personal;
- every response typed from the recordings, `devtool names` listing nothing
  unmeant;
- `README/usage.md` with an example per operation;
- coverage at or above the floor, `make ready` passing.
```
