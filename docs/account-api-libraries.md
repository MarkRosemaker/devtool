# Starting a library for an API behind an account

How to start a go-api-libs library for an API that needs an account: a
login, a session or a key that no recording may hold, little documentation,
and an existing client, such as an rclone backend or an official SDK, that
shows how it is called. go-api-libs/opendrive was made this way. For a public
API in freepublicapis.com's catalog, [api-libraries.md](api-libraries.md)
says how; its steps for names, downstream checks and publishing hold here too.

The work is split by who holds the credentials:

- **The agent** writes the specification and a record test, and never sees a
  password.
- **The owner** runs `make record` on their own machine, with their account,
  reads what it recorded, and pushes it.
- **The agent** reads the recording again, lets the pipeline type the
  library from it, and checks every inference.

## 1. Learn the calls from the client that makes them

Read the reference client's source: for rclone, `backend/NAME/NAME.go` and
`types.go`. Note each endpoint, its method, the exact names of its request
members, where the session goes (body, query or path), what it retries, and
any quirk, such as a chunk size or a call made after another.

The client's response types are not the truth. Names, casing and types come
from the recordings: rclone reads OpenDrive's `FileId` into a member it
tags `FileID`, and Go's decoder lets that pass.

## 2. Start the repository

The owner creates `go-api-libs/NAME`. Then:

```sh
devtool new go-api-libs/NAME --title "NAME API" --description "…" [--docs URL]
```

Give no `--request`: nothing can be recorded without the account. In
`devtool.json`, `"apilib": {"debug": true}` generates the client in debug
mode, with `WithRecording` and `WithDebugFile`, which the record test needs.

## 3. Write the specification by hand

In `api/openapi.json`, for each call the library is to make:

- the path and method, an `operationId` in camelCase, and a one-line summary;
- the request body as a schema of its own, with every member the reference
  client sends, under its exact name, and `required`;
- path and query parameters as components, so operations share them;
- a placeholder response, `{"type": "object"}` with a description, which
  the recording will type.

Run `make generate` and check that the client builds. Keep to the calls the
work needs now; more can follow in the next pull request.

## 4. Write the record test

`pkg/NAME/record_test.go` is written by hand and says so at its top.
`TestRecord` makes every call once, against the real API, and records each:

```go
// This file is written by hand, not by the generator.

package NAME

// recordings is the file the calls are recorded to, from this package's directory.
const recordings = "../../api/interactions.json"

func TestRecord(t *testing.T) {
	username, password := os.Getenv("NAME_USERNAME"), os.Getenv("NAME_PASSWORD")
	if username == "" || password == "" {
		t.Skip("NAME_USERNAME and NAME_PASSWORD are not set")
	}

	// each run starts afresh, so that the file holds each call once, as this run answered it
	if err := os.Remove(recordings); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}

	t.Cleanup(func() { maskAccount(t) })

	c, err := NewClient(WithRecording, WithDebugFile(recordings))
	// sign in; defer signing out first, so that it runs last
	// make a sandbox, such as a folder, and defer removing it
	// make each call, checking what matters with t.Errorf, so that the run goes on and records the rest
	// make one call that fails, such as for an ID that does not exist, so that the error is declared too
}
```

- **Sign out last.** A session that slips through masking, inside a link
  say, is then of no use to anyone who reads it.
- **Work in a sandbox** the test makes and removes, and touch nothing else in
  the account. Never list the account's own root: its names are personal.
- **Ask the API what the design needs.** A recording is the only place a
  question about the real API gets answered. opendrive's test sends a chunk
  twice at its offset, as a retry would, and checks the hash at close. It
  goes on with an upload in a new session, as a restart would, and sets a
  modification time and reads it back. Each check is a `t.Errorf`, so the
  owner sees the answer and the run still records everything.
- **Record what a type needs.** An empty array tells enrich nothing, so make
  the case where it has an item. opendrive's test makes a folder inside the
  one it lists.
- **Mask what cassette does not know.** `maskAccount` reads the recordings
  back and masks, with `cassette.MaskKeys`, whatever names the account:
  account and owner names, IDs, IP addresses, and links that carry a session
  or a token in their query. cassette already masks credentials by key, in
  headers, bodies and queries. A generated client masks a path parameter
  named as a credential, such as `session_id`.

Add the target in `mk/record.mk`:

```make
# Records the calls to api/interactions.json, signed in as NAME_USERNAME with NAME_PASSWORD.
.PHONY: record
record:
	go test -run '^TestRecord$$' -count=1 -v ./pkg/NAME/
```

And write `AGENTS/recording.md`: what `make record` records and why, the
variables it reads, what `maskAccount` masks, and that the account is the
owner's, so an agent asks the owner to run it.

Open the pull request now, and ask the owner to run `make record` on its
branch and push the recording.

## 5. Read the recording first

Before anything else reads it, read every value the recording holds. Do not
rely on the masking alone: list each key with a few of its values, and look
for emails, names, IP addresses, account IDs, and sessions or tokens in a
body, a query, a path or a link.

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

Where something slipped through, mask it in `maskAccount` and ask the owner
to record again. A pushed commit that holds a secret stays reachable on
GitHub by its hash after a force-push. With the owner's leave, drop it and
force-push, then have it purged, through GitHub's support or by making the
repository again, before `devtool publish` makes the repository public.

## 6. Let the pipeline type it, then check every inference

`make ready` runs enrich, which types each response from the recording and
draws examples from it. Read the diff of `api/openapi.json`:

- **A format inferred from a look-alike.** An MD5's 32 hex digits read as a
  UUID. Set the type back, with a description, in both the spec and anything
  that tested it.
- **A value of two shapes.** OpenDrive sends a folder's `DirUpdateTime` as an
  integer when it creates one and as a string when it lists one. Keep each as
  recorded: the library decodes what the API sends.
- **Names made from paths.** `devtool names` lists them. Rename each after
  what it holds.
- **The record test.** Move it onto the typed answers, and check them:
  that a listing holds the file uploaded, that a name nothing has finds
  nothing.

## 7. Keep the recordings to one of each

`api/interactions.json` holds one recording of each call and outcome, such as
a name found and a name not found. The record test empties it before it
records, so each run replaces it. When pruning by hand, keep the latest of
each, and delete any example in the spec that came from a recording that is
gone; `make ready` draws it again from those that remain.

## 8. Fix the tools, not the library

Where the pipeline cannot do what the API needs, fix it where it lives, in a
pull request there, and bump it here once merged. The chain runs cassette →
openapi-enrich and the other openapi tools → openapi-codegen → the library →
the code that uses it. Merge in that order, one pull request per repository.
Check a tool's change against every library with `devtool downstream` before
it merges. opendrive needed four such fixes:

| Repository | What it learned |
|---|---|
| openapi-codegen | `multipart/form-data` request bodies, for upload chunks |
| cassette | replaying a request whose multipart body was not recorded |
| cassette, openapi-codegen | masking a session carried in a URL's path (`MaskValues`), and generating clients that use it |
| cassette | a masked path segment matching any value on replay |

## 9. Use it, and prove it

Code that uses the library creates its client with
`NewClient(WithDebugFile("debug/NAME.json"))`. Its tests use the generated
fake: `NAMEtest.NewClient(t, fake)`, where `fake` embeds
`NAME.UnimplementedService`. Where the code makes several calls that depend
on each other, the fake keeps an account in memory, such as folders, files
and uploads, rather than canned answers.

Where the library replaces an existing client, prove they behave alike. Run
both against fakes of the same kind, have each fake log every call that
changes it, and compare the logs. Then read back through the old client what
the new code stored. A client whose address is fixed, as rclone's backends
are, reaches the fake through a proxy that answers `CONNECT`, with TLS left
unchecked: for rclone, `fs.AddConfig`'s `HTTPProxy` and
`InsecureSkipVerify`. Break the new code on purpose once to see the test
fail. private-file-vault's `TestMirrorsRclone` does this for OpenDrive.

## Handover

Hand each library to a session of its own, from this:

```markdown
# Handover: go-api-libs/NAME

## Scope
The calls the library makes, and what is out of scope.

## Reference client
Where the calls are made today (such as rclone's backend/NAME), and what it does
that the library must do alike.

## Account
The variables `make record` reads. What the sandbox is, and what the test must
not touch.

## Questions to record
What the design needs the real API to answer, such as whether a chunk may be
sent twice, or an upload go on in a new session.

## Decisions for the owner
What is theirs to decide; ask before settling it.

## Done means
- every call made by the record test, once each, and one that fails;
- the recording read for anything personal, and one recording of each call and
  outcome;
- every response typed from the recordings, `devtool names` listing nothing
  unmeant;
- coverage at or above the floor, `make ready` passing;
- a README that shows the main calls.
```
