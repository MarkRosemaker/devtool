---
name: api-library
description: Start one go-api-libs library from a freepublicapis.com catalog entry, end to end, in one session — judge whether the API suits the pipeline, lay out the repository with devtool new, record a call per method, generate, review the specification, and open the pull request. Use when asked to start, build or add an API library from the catalog, given a catalog ID or asked for the next candidate. Ends by saying what became of it: a pull request, a skip, or what blocks it.
---

# One API library from the catalog

You start one library under `github.com/go-api-libs`, from one entry in
freepublicapis.com's catalog, and finish with a pull request or a reason
not to. The how is in two documents of this repository; read them first,
and follow them where this file is silent:

- `docs/api-libraries.md`: the catalog route, and the review list.
- `docs/new-api-library.md`: one library in depth: what done means,
  recording, reading the recording, typing, the pull request, fixing the
  tools rather than the library.

Once the library's repository exists, its own `AGENTS.md` wins over both.

## Input

A catalog ID, from whoever started you. Given none, run
`devtool candidates --limit 50` and take the first whose repository does not
exist yet (`gh api repos/go-api-libs/NAME` answers 404).

That check holds only where the token reads the whole organisation. A
session whose GitHub access is scoped to the repositories attached to it is
answered 403 for any other, there or not: say then that the check told
nothing. A library started long ago may also carry another name than the
one `devtool candidates` prints, which is made from the catalog's title.

## 1. Set up

```sh
export GOPRIVATE='github.com/MarkRosemaker/*,github.com/go-api-libs/*'
go install github.com/MarkRosemaker/devtool@latest
```

The session needs network to freepublicapis.com and to the API's own hosts.
Where the network refuses one, stop: `blocked`, naming the host. `make all`
also needs vuln.go.dev, for govulncheck: without it, run `make ready` and say
that govulncheck did not run.

## 2. Judge the API before building anything

Read the catalog entry and the API's own documentation. Skip it, and say
why, where:

- it needs OAuth, a browser session, or a credential nobody has given you;
- it answers in something the pipeline does not decode yet (not JSON), or
  carries its data in a page rather than an answer;
- it is down, gone, or answers every call with bot protection;
- it is a duplicate of a library go-api-libs has.

A key-based API is not a skip, but you cannot record it: say so, and which
variable and where to get a key, as `blocked`.

## 3. Lay it out and record

Choose the requests first: one GET per method the catalog counts, with
inputs that work any day, and one that fails, such as an unknown ID. Then,
from an empty working directory:

```sh
devtool new go-api-libs/NAME --freepublicapis=ID --request URL --request URL …
cd go-api-libs/NAME && make generate
```

`devtool new` writes the requests down; `make generate` sends them, and
drafts `api/openapi.json` from the answers. What it would draft wrong, write
there by hand before generating:

- **A path with an ID in it**: `make generate` drafts one path per URL, so
  `/items/1` and `/items/unknown` are two paths, and openapi-codegen refuses
  the one whose only answer fails ("single response must be a successful
  response"). Write the path as a template, `/items/{id}`.
- **An ID or a code that looks like a number**: drafted as an integer, it
  refuses the failing call's `abc`. Declare the parameter a string.

What else to know of recording:

- **Write a URL as the client sends it**, or the generated replay test does
  not find the recording: a space in the query is `+`, not `%20`, and `*` and
  `?` in a value are `%2A` and `%3F`, as a comma in a path is `%2C`.
- **An API that turns the session away for the day**, as one that limits each
  address does with 429: the address is shared, so do not wait for it. Record
  what the rest allows, and put the missing call on `docs/roadmap.md`.
- **No call that fails**: where no operation takes an input, as with files
  served as they are, there is none to record. An unknown path answers with
  the host's own page, which is not the API's error: leave it unrecorded,
  and say so in the pull request.
- **A method `--request` cannot record**, which sends only GETs: record it
  with `make record`, as `docs/new-api-library.md` § 4 says, or leave it out
  of scope and say so. The catalog also counts endpoints that are no REST
  call, such as an MCP server: those are out of scope.
- **A specification the API publishes**: record all the same, and read it as
  documentation, for names, enums and what may be null. List in the pull
  request what came from it and no recording shows. Operations it has
  beyond the catalog's go on the library's `docs/roadmap.md`.

NAME is a judgement, and has to make sense beside the API's domain:

- the one `devtool candidates` prints in its START WITH column, made from the
  catalog's title, where that names the whole API and fits the domain;
- the publisher's, as the domain says, where the title names less than the
  API, such as one year's file or one of a host's several tools: `planomy`,
  not `2026-tax-figures`. `"name"` in `devtool.json` then titles the README
  in the catalog title's place;
- the subdomain's, where the domain above it is about something else:
  `ai-visibility`, not `lastminutedealshq-ai-visibility`.

Settle it before the repository exists: one is not renamed from a session.

With `GITHUB_TOKEN` set, `devtool new` creates the repository on GitHub and
pushes the layout. Without it, or where creating fails, stop: `blocked`,
saying the repository could not be created. Never `gh repo create`. Once it
exists, the session needs push access to it before the first push.

A session whose GitHub access is scoped to attached repositories cannot
create one this way. Judge the API and choose NAME first, then ask whoever
started you for `go-api-libs/NAME`, empty and private, and attach it. Run
`devtool new` with `GITHUB_TOKEN` unset, which lays it out with `origin` set,
and push `main` yourself. Where the repository holds commits already, `main`
refuses that push: put the layout on the `feat/` branch, in the pull request.

## 4. Review it

Work on a `feat/` branch. Then the review list of `docs/api-libraries.md`
§ 4, and `docs/new-api-library.md` § 5 and § 6, every item:

- read every value the recording holds for anything personal. Where it names
  people beyond their public role, or an operation serves something the
  owner may not want a library for, such as a market in resold accounts, say
  so first in the report: whether to keep it is the owner's;
- `devtool names` lists nothing, or only what is meant;
- every inference enrich made checked against the recordings;
- an `Error() string` method, written by hand beside the generated code, on
  the type of each error response declared, without which the client does
  not compile; and `x-pagination` where a list's pages are not found by
  themselves: both in openapi-codegen's README;
- `README/usage.md` with an example per operation, and no `## Usage` heading,
  which devtool writes above it. Compile each example. Two things they get
  wrong: an optional number or boolean, or one that may be null, is often a
  pointer (`Limit: new(10)`, and a check for nil before reading one), and the
  API's error is returned as a pointer (`errors.AsType[*NAME.Error]`), so
  asking for the value compiles and never matches;
- `go mod tidy`, which `make ready` does not run, once code written by hand
  imports a module, then `make ready` passing.

A quirk of this one specification, in its shapes or names, is yours to
transform, as section 8 of `docs/new-api-library.md` says. Where the pipeline
cannot do what the API needs, do not work around it in the library: stop,
`blocked`, naming the tool (openapi-enrich, openapi-codegen, cassette, …),
what it lacks, and the smallest recording that shows it. Fixing the tools is one session's at a time, not yours. To go
on once a tool is fixed, run `go get tool && go mod tidy`: a library pins the
`openapi-*` tools in its `go.mod`, which `make tools` leaves alone.

Where another input records the same operation without meeting the gap, as
one category where the generator cannot send a list of them in a path, that
is no workaround: record that one, open the pull request, and name the gap
and its smallest recording there and in the library's `docs/roadmap.md`.
Block only where no input avoids it.

## 5. Open the pull request

As `docs/new-api-library.md` § 7 says: Covers, Built, Evidence, Checks.
Watch it until CI is green, fixing what fails. A library that vendors
nothing is laid out without a workflow: say then that no check ran, and
what `make ready` showed. Do not merge it: that is the owner's, or the
session's that started you. Publishing the library is the owner's alone.

## 6. Report

End by saying, first, which it is, to whoever started you; another session
is sent it as a message:

- **opened**: the pull request's link, and what the owner has to do: review,
  merge, a recording only they can make;
- **skipped**: the catalog ID, NAME, and why the API does not suit the
  pipeline;
- **blocked**: the catalog ID, NAME, what is missing, and whose it is to give:
  a key, the repository, a fix to a tool.
