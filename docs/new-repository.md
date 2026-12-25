# Starting a repository

For any agent asked to start a repository under `MarkRosemaker`, `faetools`
or `go-api-libs`. An API library under `go-api-libs` has a guide of its own,
[new-api-library.md](new-api-library.md); this is every other repository,
and a web app has more to follow in [new-webapp.md](new-webapp.md).

Start it with `devtool new`, never by hand: it creates the repository on
GitHub, private, lays it out as a maintained run would, and pushes the first
commit on `main`.

```sh
GITHUB_TOKEN=… devtool new MarkRosemaker/NAME --kind=KIND --description "What it offers."
GITHUB_TOKEN=… devtool new faetools/NAME --description "What it offers."
```

- **`--kind`** is `library`, `cli`, `webapp`, `hugo` or `faesite`. It is
  required under `MarkRosemaker`, and `hugo` by default under `faetools`.
  Every repository under `go-api-libs` is an API library, so it is left
  out there. Ask the owner when the task does not make the kind plain.
- **The name** is lower-case words of letters and digits joined by single
  dashes, at most 45 characters. A Hugo module under `faetools` is named `module-…`.
- **`--description`** is optional, recorded in `devtool.json` and pushed to
  GitHub by the first maintained run.
- **Where:** at `./NAME` in a directory named after the owner, at
  `./OWNER/NAME` elsewhere, never over an existing directory or inside a git
  repository.
- **Without `GITHUB_TOKEN`** it is started locally only, and the output says
  how to finish.

Then read the new repository's `AGENTS.md`, which is generated for its kind
and says how each part of it works, and write the repository. A web app goes
on with [new-webapp.md](new-webapp.md). Once `make ready` passes, have the
owner send patchpal `/run OWNER/NAME`, which adds it to the portfolio and
maintains it from then on. `devtool new` prints that line.
