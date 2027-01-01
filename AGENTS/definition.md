# Changing devtool.json's schema

`maintain.Definition` is encoded with `encoding/json/v2`, whose `omitempty`
drops only empty JSON — `""`, `null`, `[]`, `{}`. It does not drop `false` or
`0`, so a boolean tagged `omitempty` writes `"private": false` into every
public repository's file. Use `omitzero` for anything that is not a string,
slice or map.

A new field also goes into `Definition.equal`, or a run that changes only that
field leaves the file as it was.

A field that takes only certain values, as `kind`, a database's `type` and a
tool pin do, is checked in `LoadDefinition`, so a typo is refused before
anything is written rather than part-way through an update.

`kind` is inferred once and never again, so a change to `inferKind` reaches
only repositories that have no `kind` yet. Every repository maintained since
it existed has one.

`resources.databases` names the repository's databases, each with its
`"type"`, `"sqlite"` or `"postgres"`, laid out as `docs/architecture.md`
describes. Each name is also its
package's name, so it is lower-case letters only. `"encrypted": true` gives
it an `Open` that takes a key, and needs the ncruces driver. A Postgres database is on a server instead,
opened at a URL given at run time, and allows neither of these. `"per": "world"`
is for a database with a copy per world: `Path(world)` is
`~/.<repo>/<world>/<name>.db`. It names a Go parameter, so it is lower-case
letters, and neither a keyword nor a name `Path` uses itself. `tools` pins the
Makefile's tools. A run moves the pins itself and only forward, so a pin
lowered by hand is raised again by the next run on a machine with a newer
copy installed.

`name` and `webapp` are what a web app's `main.go` is generated from, as
`docs/architecture.md` describes. `webapp` is a pointer so that a section
written as `{}` still counts as there, and is refused for want of a port
rather than ignored.

`googleFont` names the family on Google Fonts that a Hugo font module serves,
as Google names it: the API tells "PT Sans" from "Pt Sans", so the
repository's name cannot give it. It is refused on any kind but `hugo`, so a
font module records its kind beside it.

`release` is how `devtool release` builds and publishes the repository:
`version`, the release's version but its last number, which is the count of
the default branch's commits. Then either `android`, an Ebiten game devtool
builds as an Android app (`package` bound, under `javapkg`), or `make`, the
target that builds it, given `VERSION_CODE` and `VERSION_NAME`, with
`assets`, each file the release carries by the name it is published under.
`docs/release.md` says how.

`apilib` is an API library's say in its `generate.go`: `"debug": true` adds
`-debug`, which `devtool new` sets and the owner deletes once the library is
stable; `"agent"` adds `-agent`; `"generate"` lists further commands; and
`"ownGenerate": true` leaves the file to the library. Taking over a
hand-written `generate.go` fills these in from it. The section is refused on
any other kind. It holds a slice, so it is compared with `APILib.equal`.
