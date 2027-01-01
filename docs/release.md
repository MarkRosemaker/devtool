# Releasing an app

`devtool release NAME` builds a repository of the list from its default
branch and publishes what it builds as a GitHub release on the same
repository. patchpal starts it from Telegram with `/release NAME`, so a
release needs no CI: the machine patchpal runs on builds it.

NAME is `owner/name`, or the repository's name alone where one owner in
`config.json` holds it.

## What the repository declares

The repository says how it is released, in `devtool.json`:

```json
{
  "release": {
    "version": "0.1",
    "make": "android-release",
    "assets": {"worldweaver.apk": "bin/worldweaver.apk"}
  }
}
```

- `version` is the release's version but its last number. The last number
  is how many commits the default branch holds (`git rev-list --count
  HEAD`), so it only rises: release `v0.1.123` is of the 123rd commit, and
  an Android `versionCode` can be that number.
- `make` is the target that builds it, given `VERSION_CODE`, that last
  number, and `VERSION_NAME`, the whole version: here `make android-release
  VERSION_CODE=123 VERSION_NAME=0.1.123`.
- `assets` are the files the release carries, each by the name it is
  published under, from where the target writes it. The name stays the same
  from one release to the next, so an app can always download
  `releases/latest` by it.

## What a release does

1. Clones the repository with its whole history where it is not cloned yet,
   discards whatever an earlier build left and pulls the default branch.
2. Stops where the latest release is of that commit already: there is
   nothing new to release.
3. Runs the make target, and checks that every asset is where it should be.
4. Creates the release as a draft, tagged `v<version>` on the commit built,
   with the subjects of the commits since the latest release as its notes.
5. Uploads the assets, then publishes the release. It is never published
   without them, so the latest release always has them; a draft that could
   not be finished is deleted.

In Telegram, patchpal posts the build and the publishing as they happen, and
the release's address once it is out, or what failed.

## Setting up the machine that builds

Once, on the VPS patchpal runs on. devtool does not install any of this: it
runs the make target, and the target says what it is missing.

- **The toolchain the target needs.** For an Android app built with
  `ebitenmobile`: the Android SDK at `ANDROID_HOME` with the platform,
  build tools and NDK its `build.gradle` pins, a JDK 17 or later, Gradle on
  `PATH`, Go, and `ebitenmobile` (`make android-tools`). The repository's
  README lists the versions.
- **Access to the modules it requires.** devtool lets the build read the
  private modules of every owner in `config.json`, with `GITHUB_TOKEN`, as a
  maintained run does.
- **Whatever the target reads from the environment,** such as a signing key.
  patchpal starts devtool with its own environment, which `example_run.sh`
  reads from `~/.bashrc`.

### An Android signing key

Android installs an update only over an app signed with the same key, so the
key is made once and kept:

1. On the VPS, make it with `keytool -genkeypair -keystore
   ~/keys/<app>.jks -alias <app> -keyalg RSA -keysize 4096 -validity
   10000`, and type the passwords at its prompts: never on a command line,
   where they stay in the shell's history.
2. Back the keystore and its passwords up somewhere off the VPS. A lost key
   means every phone uninstalls the app before the next update installs.
3. Write the variables the make target reads into a file of their own,
   readable only by you (`chmod 600`), with an editor, and source it from
   `~/.bashrc`.

No key or password goes into a repository, a log or a command line.

## Trying it

```sh
devtool release worldweaver --config ~/go/src/github.com/MarkRosemaker/portfolio/config.json
```

At a terminal it prints the release's address; with `--json` it writes the
events patchpal reads.
