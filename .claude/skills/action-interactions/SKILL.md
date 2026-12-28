---
name: action-interactions
description: Act on debug interactions — the answers a go-api-libs client in debug mode wrote to debug/<library>.json because its specification does not describe them — end to end. Teach the library each answer, in a pull request on its repository, then adapt the repository the file came from (an app such as lso, or stockdata) to the updated responses. Use when the owner uploads or points at a debug file and says to action, act on, handle or learn from these interactions. Ends with the pull requests, or why one was not needed.
---

# Actioning debug interactions

A go-api-libs client created with `WithDebugFile("debug/<library>.json")`
writes to that file each answer it could not decode as its specification
says: a status it does not list, a field or enum value it does not know, a
type wider than declared. The owner hands you such a file and says "action
these". That means two things, in this order:

1. **Teach the library** every answer, in a pull request on
   `github.com/go-api-libs/<library>`, so it decodes them as typed values
   and stops writing them down.
2. **Adapt the repository the file came from** to the updated responses: what
   it should do differently now that the answer is typed.

[`docs/new-api-library.md`](../../../docs/new-api-library.md) is how a
library is built and typed; read its sections 6 to 9 before the first
change. Each repository's own `AGENTS.md` wins over this file and that one.

## 0. Read the file

- **Which library:** the file name, as `debug/finnhub.json` is
  `go-api-libs/finnhub`. One with a suffix, as lso's `ibkr-5000.json` for
  the gateway on port 5000, is the library before it.
- **It may not close:** a file written while the app ran can end in a
  comma. Close it with `]` to read it; never write it back that way.
- **A large one** (megabytes, as SEC EDGAR's company facts) is read with a
  script that lists, for each interaction, the method, the URL, the status
  and the size of the body. Never read it whole.
- **Clone the library and the consumer** if the session lacks them, and pull
  `main` in each.

## 1. Keep private what is private

Before anything is written to a repository, replace in each interaction:

- a person's name or email, as in a `User-Agent` some APIs ask for, with the
  library's generic one, as `go-api-libs sec-edgar recorder
  admin@example.com`;
- account IDs, as IBKR's, with `U12345678` and `U34567890`;
- any token or key the client did not mask already.

Do the same where an earlier recording in `api/interactions.json` still
carries one, and say so in the pull request.

## 2. Find what each answer teaches

For each interaction, against the library's `api/openapi.json`:

- **A status not listed** for the operation, as Finnhub's 403 for a plan
  without price targets;
- **a field, an enum value or a taxonomy not known**, as Yahoo's
  `STOCK_DIVIDEND`;
- **a type too narrow**, as an integer that came as `2.5`, or a field
  required that is absent;
- **nothing new**: the answer is decoded by a newer version of the library
  than the consumer uses. Say so, and that the scheduled bump brings it.

Several answers teaching the same thing are one: keep the clearest.

## 3. The library's pull request

On a branch of its own, as its `AGENTS.md` says:

1. **Append** each interaction kept to the end of `api/interactions.json`,
   as text: the file's own indentation, one tab, and its own ending, with or
   without a final newline. Never load and dump the whole file, which
   rewrites its numbers (`0.00001` as `1e-05`).
2. **Keep the repository small.** A debug interaction is a real answer, so it
   is never edited, but a large one may be trimmed to the part that teaches
   the specification: whole array items and object keys dropped, no value
   changed. Keep at least one example of everything new, and of everything
   whose absence would change the specification, such as a field
   `required` because every item had it.
3. **`make generate`**, then read the diff of `api/openapi.json` and correct
   what enrich drafts wrong, as the guide's section 6 says. What it drafts
   wrong for debug interactions in particular:
   - a new set of the same shape, as SEC EDGAR's `ffd` taxonomy beside
     `us-gaap`, drafted as a schema per member: point it at the existing
     schema instead, and delete the drafted ones;
   - enum constants named from the values, as `ItemFormFourTwoFourB2`:
     name them with `x-enum-varnames`, by what each is;
   - a new response, field or enum value without a description: write one,
     saying when the API sends it.
4. **Prove the trim lost nothing:** append the untrimmed answers instead,
   run `go generate ./...`, and compare `types.gen.go` and `client.gen.go`
   with the trimmed run's. They must be the same. Put the trimmed files back.
5. **`make ready`**, commit, push, open the pull request, and subscribe to
   its activity. The body says, for each thing learned, the answer that
   showed it; how the recording was kept small and that the full answers
   generate the same code; and what the consumer needs, the next step.

## 4. Adapt the repository the file came from

Read how the consumer uses the operation, and decide what the typed answer
changes there:

- **A new error type:** does its handling still see it? A check of
  `*api.Error`'s status still holds, as the typed error carries the
  response. A new kind of failure the consumer should treat as such, as
  "the plan does not include this" being unavailable rather than broken,
  stops being logged as a failure and is not asked again too soon.
- **A new field or value:** whether the consumer should use it, show it, or
  handle it in a `switch` that would otherwise fall to its default.
- **A type widened:** whether the consumer's arithmetic or storage still
  holds, as a market cap in millions held as `float32`.

Where something changes, it is a pull request on the consumer, opened once
the library's has merged, with the library bumped there: the one bump its
`AGENTS.md` allows, as the work needs it. Where nothing changes, say so in
the library's pull request and to the owner, with why, and leave the bump to
the scheduled run.

## 5. Report

One line per pull request, each a link: what it teaches or changes, and its
checks. Then what was not done and why: an answer that taught nothing, a
consumer change not needed, CI that never started for the account's billing
(not re-run or commented on; `make ready`, run locally, stands in).
