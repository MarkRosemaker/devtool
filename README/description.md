`devtool` brings Go repositories up to a standard and keeps them there, for an
owner with more of them than one person keeps tidy by hand. What is here is one
owner's taste; the machinery underneath is
[devtool-engine](https://github.com/MarkRosemaker/devtool-engine).

It writes the README, the Makefile, the `.gitignore`, the `AGENTS.md`, the
GitHub workflow that lints and tests each pull request, a web app's `main.go`,
and the code that opens and migrates its databases and keeps files in its
buckets. It updates the dependencies and the pinned tools, formats and lints,
and commits each kind of change on its own, so the history stays readable.
Hugo modules, themes and sites are maintained too.

```sh
go install github.com/MarkRosemaker/devtool@latest

devtool                 # rebuild the generated files of the repository you are in
devtool update --commit # the same, then test, commit each change and push
devtool update all --config config.json --commit # every repository on a list, unattended
```

Before `--commit`, commit and push your own work: it refuses to run over
anything that is not on the remote yet.

- **Starting a repository:** `devtool new` starts one under MarkRosemaker,
  faetools or go-api-libs, an API library under go-api-libs from its
  freepublicapis.com entry, or from a title and a description for an API the
  catalog does not list, as [docs/new-repository.md](docs/new-repository.md)
  describes, and [docs/new-webapp.md](docs/new-webapp.md) for a web app.
- **Many API libraries at once:** `devtool candidates`, `devtool names` and
  `devtool downstream` help start and keep them, and `devtool publish` makes
  one public once its tests cover enough of it, as
  [docs/api-libraries.md](docs/api-libraries.md) describes.
- **Reviews:** `devtool reviews` lists which repository is next to be gone
  over, as [docs/review.md](docs/review.md) describes.
- **Diagnosing a web app:** `devtool diagnose` sums up how one is doing,
  from Render or from the log files it writes locally: its warnings and errors
  grouped, and the lines leading up to the latest. The
  [diagnose skill](.claude/skills/diagnose/SKILL.md) is how an agent acts on
  it.
- **Releasing an app:** `devtool release NAME` builds a repository of the
  list and publishes what it builds, such as an Android app, as a GitHub
  release, as [docs/release.md](docs/release.md) describes. patchpal starts
  it from Telegram with `/release NAME`.
- **Disk space:** `devtool sweep` removes the clones under
  `$GOPATH/src/github.com` left alone for half a year that GitHub holds every
  commit of, once `--remove` says so. It lists what keeps the others, such as
  uncommitted changes, commits not pushed or ignored files like a `.env`, and
  the largest `.git` folders, which `--gc` shrinks.
