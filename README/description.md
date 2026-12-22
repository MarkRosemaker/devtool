Brings Go repositories up to a standard and keeps them there: it writes the
README, the Makefile, the `.gitignore`, the `AGENTS.md`, the GitHub workflow
that lints and tests each pull request, a web app's `main.go`, and the code
that opens and migrates its databases and keeps files in its buckets,
updates the
dependencies and the pinned tools, formats and lints, and commits each kind of change on its own
so the history stays readable.

Run it in a repository to rebuild that one's generated files, or give it a list
to maintain every repository on it unattended. `devtool new` starts a
repository under MarkRosemaker, faetools or go-api-libs, an API library under
go-api-libs from its freepublicapis.com entry, or from a title and a description
for an API the catalog does not list, as [docs/new-repository.md](docs/new-repository.md) describes, and
[docs/new-webapp.md](docs/new-webapp.md) for a web app; `devtool candidates`, `devtool names`
and `devtool downstream` help start and keep many at once, and `devtool publish`
makes one public once its tests cover enough of it, as
[docs/api-libraries.md](docs/api-libraries.md) describes. The machinery underneath is
[devtool-engine](https://github.com/MarkRosemaker/devtool-engine); what is here
is one owner's taste.
