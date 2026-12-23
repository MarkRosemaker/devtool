# Reviewing a repository

For any agent asked to review a repository the portfolio maintains, or to
"review the next repo". A review goes over the whole repository once: its
documents first, then anything small that is plainly wrong. It ends with the
time recorded in `devtool.json`. Every maintained run copies that time into the
portfolio's `config.json`, so the next to review can be picked there and
none is neglected.

## Picking the next repository

Asked to review the next repository, without one named:

1. Get `MarkRosemaker/portfolio` at its latest `main`, and devtool with
   `make tools` in it.
2. Run `devtool reviews --config config.json` there. Those never reviewed
   come first, then the one reviewed longest ago. Take the first line.
3. Get that repository with push access. In a cloud session, attach it
   (`add_repo`), then clone it.
4. Skip it and take the next line if it has an open pull request titled
   "Review OWNER/NAME", or if its `devtool.json` on `main` has a `reviewed`
   newer than the list says. The list lags a merged review by up to one
   scheduled run, which is six hours.

Say which repository you took, then review it.

## What to go over

Read the repository's `AGENTS.md` first: it wins over this where they differ.
Then check everything below against the code as it stands, and fix what is
wrong.

- **`devtool.json`'s `description`.** One or two sentences that say what
  the repository is for, in plain words for someone who has never seen it.
  It becomes the GitHub description, and the portfolio's showcase on the
  owner's profile and site is written from it. Fill it in where it is
  missing.
- **`README/`.** The README is assembled from these fragments.
  `description.md` opens the page: what the repository does, for whom, and
  why it is worth using. Add an example of real use where the repository is
  used from code and has none.
- **`AGENTS/`.** True, worth reading, and no repetition of the generated
  half.
- **`docs/`.** `architecture.md` describes what is. `roadmap.md` is work not
  yet done: delete an entry that is built, or that the owner has discarded.
- **Doc comments.** Every exported name has one that says what it is, and
  the package comment says what the package is for.
- **Small fixes found on the way.** A wrong comment, a misleading name, a
  dead branch, a missing test for something the docs promise. Keep each one
  to what a reviewer can check at a glance.

**Lose no idea.** An idea or a goal you take out of a document goes into
`docs/roadmap.md`, unless it is built or the owner has discarded it. That holds
for `README/`, `TODO.md` and notes as for `docs/`, and for ideas in comments and
code you delete. A README that claims what the code does not do may be saying
what it was meant to do: correct the claim, and keep the goal. Whether an idea
is still wanted is the owner's to say. Before you commit, read every line the
review removes, with `git diff` against `main`, and find where its idea went.

Anything larger, such as a redesign, a new feature or a dependency to drop,
goes into `docs/roadmap.md` instead of into the pull request. Ask before a
decision that is the owner's.

## Finishing

1. Run `devtool reviewed`, which writes the current time into `devtool.json` as
   `reviewed`.
2. Run `make ready`.
3. Commit, and open one pull request titled "Review OWNER/NAME". Its
   description lists what changed and what went into the roadmap.

The time lands when the pull request merges, and reaches `config.json` with
the next run. A review left unmerged does not count.
