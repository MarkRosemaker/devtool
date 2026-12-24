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

## 1. Set up

```sh
export GOPRIVATE='github.com/MarkRosemaker/*,github.com/go-api-libs/*'
go install github.com/MarkRosemaker/devtool@latest
```

The session needs network to freepublicapis.com and to the API's own hosts.
Where the network refuses one, stop: `blocked`, naming the host.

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
cd NAME && make generate
```

NAME is the one `devtool candidates` prints in its START WITH column, unless
the catalog's title names less than the API, such as one year's file of it.
Then NAME is the publisher's, as the API's host says, and `"name"` in
`devtool.json` titles the README in the catalog title's place. With
`GITHUB_TOKEN` set, `devtool new` creates the repository on GitHub and
pushes the layout. Without it, or where creating fails, stop: `blocked`,
saying the repository could not be created. Never `gh repo create`. Once it
exists, the session needs push access to it before the first push.

## 4. Review it

Work on a `feat/` branch. Then the review list of `docs/api-libraries.md`
§ 4, and `docs/new-api-library.md` § 5 and § 6, every item:

- read every value the recording holds for anything personal;
- `devtool names` lists nothing, or only what is meant;
- every inference enrich made checked against the recordings;
- `README/usage.md` with an example per operation;
- `make ready` passing.

Where the pipeline cannot do what the API needs, do not work around it in
the library: stop, `blocked`, naming the tool (openapi-enrich,
openapi-codegen, cassette, …), what it lacks, and the smallest recording
that shows it. Fixing the tools is one session's at a time, not yours.

## 5. Open the pull request

As `docs/new-api-library.md` § 7 says: Covers, Built, Evidence, Checks.
Watch it until CI is green, fixing what fails. Do not merge it, and do not
publish the library: both are the owner's.

## 6. Report

End by saying, first, which it is:

- **opened**: the pull request's link, and what the owner has to do: review,
  merge, a recording only they can make;
- **skipped**: the catalog ID, NAME, and why the API does not suit the
  pipeline;
- **blocked**: the catalog ID, NAME, what is missing, and whose it is to give:
  a key, the repository, a fix to a tool.
