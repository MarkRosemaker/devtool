# Reviewing a repository

For any agent asked to review a repository the portfolio maintains. A review
goes over the whole repository once: its documents first, then anything small
that is plainly wrong. It ends with the day recorded in `devtool.json`, so
`devtool reviews --config config.json` lists the repositories never reviewed
first, then the one reviewed longest ago, and none is neglected.

To start one, the owner says: "Review OWNER/NAME as devtool's
docs/review.md says."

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
  yet done: delete an entry that is done, or no longer wanted.
- **Doc comments.** Every exported name has one that says what it is, and
  the package comment says what the package is for.
- **Small fixes found on the way.** A wrong comment, a misleading name, a
  dead branch, a missing test for something the docs promise. Keep each one
  to what a reviewer can check at a glance.

Anything larger, such as a redesign, a new feature or a dependency to drop,
goes into `docs/roadmap.md` instead of into the pull request. Ask before a
decision that is the owner's.

## Finishing

1. Run `devtool reviewed`, which writes today's date into `devtool.json` as
   `reviewed`.
2. Run `make ready`.
3. Commit, and open one pull request titled "Review OWNER/NAME". Its
   description lists what changed and what went into the roadmap.

The date lands when the pull request merges. A review left unmerged does not
count.
