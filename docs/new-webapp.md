# Building a web app

For any agent asked to build a web app like the Atelier, the Playhouse or the
Scriptorium: a Go server with a frontend, a database, sign-in for its one
owner, installed as an app and able to notify. Start the repository as
[new-repository.md](new-repository.md) says, with `--kind=webapp`. This is
what comes after, in the order that cost those three the least.

The new repository's `AGENTS.md` is generated and says how each part works:
the web app, its notifications, its smoke test, its databases and stores,
calling an API and the debug files. It wins over this where they differ, and
nothing it says is said again here. How devtool generates each part is
[architecture.md](architecture.md)'s.

## Done means

- The app runs locally with `make run`, and `make ready` passes with a smoke
  test that opens every screen.
- `docs/architecture.md` says what the app is, and `README/` what it offers
  and every variable it is set up with.
- It is deployed, the owner can sign in, install it and switch its
  notifications on, and each program that calls it has a key of its own.

## 1. Declare everything at once

Write the whole of `devtool.json` before any code, then `make generate`:

```json
"resources": { "databases": [{ "name": "runs", "type": "postgres" }] },
"webapp": {
	"port": 8086, "themeColor": "#0d1016", "backgroundColor": "#171c26",
	"auth": true, "notifications": true
}
```

- **`port`:** one no other of the owner's apps listens on locally, so that
  two run side by side. Ask which are taken.
- **`auth` and `notifications`:** on from the start. Each added later was a
  pull request of its own in the Playhouse and the Scriptorium, and
  notifications a change to the schema as well.
- **`pwa`:** not yours to write. devtool sets it once the icons and both
  colours are there (step 4).
- **A store,** under `resources.stores`, only where the app keeps files, as
  the Atelier keeps pictures.

The generators run as `go tool`, and devtool does not add them to `go.mod`.
Where `make generate` cannot find one, add it and run it again:

```sh
go get -tool github.com/MarkRosemaker/openapi-flatten/cmd/openapi-flatten \
	github.com/MarkRosemaker/openapi-compress/cmd/openapi-compress \
	github.com/MarkRosemaker/openapi-enrich/cmd/openapi-enrich \
	github.com/MarkRosemaker/openapi-codegen/cmd/openapi-codegen \
	github.com/MarkRosemaker/asyncapi-flatten/cmd/asyncapi-flatten \
	github.com/MarkRosemaker/asyncapi-codegen/cmd/asyncapi-codegen
```

`MarkRosemaker` and `go-api-libs` are private: set
`GOPRIVATE='github.com/MarkRosemaker/*,github.com/go-api-libs/*'` for any
`go get` or `make tidy`.

## 2. The database

Replace the example migration and queries with the app's own before anything
relies on them.

- **One migration until launch.** Keep the schema in `001`, edited in place,
  and have the owner reset the deployed database when it changes, until the
  owner says the app is launched. From then on a merged migration is never
  edited. Ask the owner which holds; a new app starts unlaunched.
- **Put the library's tables in it at once:** `push_subscriptions` for
  notifications, and `actions` where writes are applied once. The generated
  `AGENTS.md` and the
  [webapp library](https://github.com/MarkRosemaker/webapp/blob/main/docs/architecture.md)
  give their columns.

## 3. The API, the socket and the screens

- **`api/openapi.json` first.** The server's handlers and the frontend's
  client are generated from it, so a screen is written against an API that
  exists.
- **Gate every caller by name.** The owner, and each program with its key:
  say in one place what each may reach, and refuse the rest. An agent that
  only reads gets `GET` and nothing else.
- **`api/asyncapi.json`: one channel, at `/api/ws`.** A message says what
  changed and carries its id, never the content. The page reads again over
  the API, so there is one way to read and nothing is shown that the gate
  would have refused.
- **A screen reads when told, and when the socket opens,** not by the clock.
- **Open every screen in `smoke/smoke.js`** as it is written, in each state
  it has.

## 4. Installed, and notifying

- **Icons.** Draw one mark as `icons/icon.svg`; devtool then adds
  `make icons`, which renders the files the generated `AGENTS.md` names.
  [icons.md](icons.md) gives the style the owner's apps share, the files, and
  how to find the mark with the owner: show candidates beside the family
  before any pull request.
- **Notifications reach the owner alone.** The generated `AGENTS.md` says why
  `hub.Notify` does not do where a program may connect, and what to do
  instead. The Playhouse's `internal/listeners` is that, with a test double
  beside it: follow its shape.
- **Agree with the owner what notifies,** before writing it. A thing the
  owner did themselves notifies nobody.

## 5. Calling an API

Through its library, as the generated `AGENTS.md` says; where there is none,
[new-api-library.md](new-api-library.md) starts one. Serve the debug files
from the start, so that the first answer a library does not know can be
acted on.

Never spend the owner's money or tokens to test: tests and the smoke test
use the library's fake, and a real call is the owner's to start.

## 6. Deploying

The owner deploys; say exactly what to set. What the three apps use:

- **A host for the server and a Postgres of its own for each app,** not one
  shared: the Atelier, the Playhouse and the Scriptorium each have a service
  on Render and a project on Neon.
- **Variables.** List every one in `README/`, required or optional, and what
  a missing one does:
  - `<REPO>_DATABASE_URL`, as the generated `open.go` names it;
  - `AUTH_USER` and `AUTH_PASSWORD`;
  - `AUTH_API_KEY_<NAME>` for each program that calls, at least 32
    characters;
  - `WEBAPP_VAPID_PRIVATE_KEY` for pushes, from the app's `vapid-keys`
    command; without it pages are still told, and no device is pushed to;
  - a store's four, where there is one;
  - the app's own, named plainly, without the app's name in front.
- **Fail at startup,** on a variable that is missing and on anything the app
  cannot work without, checked there: the Scriptorium lists its models as it
  starts, and stops where none answers.
- **Two apps that call each other** each need the other's address and a key.
  Deploy both, then set each one's address in the other.
- **Never ask for a key in the conversation.** The owner sets it on the host,
  and gives a session one through its environment's secrets.

Name its project on Neon as the repository is. Once it is up, the next
maintained run with `RENDER_API_KEY` and `NEON_API_KEY` records its service
and that project in `devtool.json`, and the README links both.

After it is up, check it as a caller would: `/health`, then a `GET` with the
key you were given.
