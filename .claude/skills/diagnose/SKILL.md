---
name: diagnose
description: Find out why one of the owner's web apps misbehaves, or how it is doing before changing it, from `devtool diagnose` — its last deploys and what Render saw, or its local log files — then fix the cause with a test, and leave the app easier to diagnose next time. Use when the owner says an app is down, broken, slow or erroring, pastes its logs or a diagnosis, or asks how an app is doing. Ends with the pull request that fixes it, or what blocks one.
---

# Diagnosing a web app

`devtool diagnose`, run in a web app's repository, sums up how it is doing:
how it stands, its warnings and errors grouped by what they say (with how
often and when), and the lines leading up to the latest. Start there, not
from raw logs. The repository's own `AGENTS.md` wins over this file.

## 1. Get the diagnosis

`devtool.json` says where the app runs.

- **It names `render`: you run it yourself,** in the repository:

  ```sh
  go install github.com/MarkRosemaker/devtool@latest
  devtool diagnose              # the last 24 hours
  devtool diagnose --since 7d --lines 100
  ```

  It needs `RENDER_API_KEY`. Where your environment's network proxy adds the
  key to requests to `api.render.com`, the variable only has to be set:
  `RENDER_API_KEY=set-by-proxy devtool diagnose`. Where there is no key,
  ask for one the way your environment offers, as a secret for
  `api.render.com`: never in the conversation.

- **It names no `render` and the app has no `"auth"`: it runs on the owner's
  machine,** which you have no access to and never ask for. Ask the owner
  to run `devtool diagnose` in the app's folder and paste what it copies to
  the clipboard. Ask for more only as a command: `--since 7d` for further
  back, `--lines 200` for more of the lead-up.

- **A log file handed to you** is read with `devtool diagnose --log FILE`,
  whichever of the two it came from, rather than read whole.

## 2. Read it in order

1. **The deploys.** `build_failed` or `update_failed` on the latest means
   the running app is the one before it: the lead-up lines are the build's
   (`build` after the time). Fix the build first; everything else may be
   the old version's.
2. **What Render saw**, such as `server_failed` or a restart: a crash, a
   failed health check, or memory running out, which the app's own lines
   do not say.
3. **The groups**, the latest first. A group that began at a deploy came
   with it: compare with that commit (`git log`). One that ended is likely
   fixed already: check before fixing it again.
4. **The lead-up**, for what the app was doing when it went wrong.

Not answering locally, or no log files at all, means it did not start: the
first lines of the newest file, or `make run`'s output, say why.

## 3. Fix the cause

- **Reproduce it in a test first**, failing for the reason the logs give,
  then fix the code and watch it pass. A test that does not fail without
  the fix proves nothing.
- **A library's answer it could not decode** is the library's to learn:
  where the app keeps debug files, follow the
  [action-interactions skill](../action-interactions/SKILL.md).
- **A variable missing or wrong on the host** is the owner's to set: say
  exactly which, and what the app does without it.
- One pull request, as `AGENTS.md` says, saying what the diagnosis showed.

## 4. Leave it easier to diagnose

Each time, before finishing:

- **Where the logs did not say enough** to find the cause without guessing,
  make the line that would have: an error logged with what it was doing
  and with which input. Where every app shares the gap, such as errors not
  saying where in the code they happened, it belongs in
  `github.com/MarkRosemaker/webapp`, in a pull request of its own there.
- **Where `devtool diagnose` fell short**, such as two different errors
  grouped as one, a line it misread, or a status it did not show, say so in
  the chat, naming what it should have shown, or improve it in devtool.
- **Where this skill cost you time**, say what you would change in it.

## Ending

Say what the diagnosis showed, the cause, and the pull request that fixes it;
or what blocks one, such as a key or a log only the owner can give.
