# Releasing an app

`devtool release NAME` builds a repository of the list from its default
branch and publishes what it builds as a GitHub release on the same
repository. patchpal starts it from Telegram with `/release NAME`, so a
release needs no CI: the machine patchpal runs on builds it.

NAME is `owner/name`, or the repository's name alone where one owner in
`config.json` holds it.

## What the repository declares

The repository says how it is released, under `release` in `devtool.json`.
`version` is the release's version but its last number. The last number is
how many commits the default branch holds (`git rev-list --count HEAD`), so
it only rises: release `v0.1.123` is of the 123rd commit. The rest says how
the release is built, in one of two ways.

### An Ebiten game for Android

devtool builds it itself:

```json
{
  "release": {
    "version": "0.1",
    "android": {"package": "./mobile", "javapkg": "com.markrosemaker.worldweaver"}
  }
}
```

- `package` is the Go package bound into the app, and `javapkg` the Java
  package the binding is generated under, which the app imports it from.
- The app is the Gradle project in `android/`, with its Gradle wrapper
  (`android/gradlew`, made with `gradle wrapper`). It reads the binding from
  `bin/android/<repository>.aar`, and its `build.gradle` names the platform,
  build tools and NDK. It needs no signing configuration: devtool signs the
  APK.
- The release carries one asset, `<repository>.apk`. Its name stays the same
  from one release to the next, so the app can always download
  `releases/latest` by it.

The build:

1. Installs the NDK and the platform `android/app/build.gradle` names as
   `ndkVersion` and `compileSdk`, where they are missing, with the SDK's
   `android sdk install`. The binding needs both before Gradle runs, so they
   can't wait for the Gradle plugin.
2. Binds the package into `bin/android/<repository>.aar` for
   `android/arm64`, with that NDK. It runs from a scratch module in `bin/android/bind` that
   requires the repository, because gomobile finds no packages under
   `vendor/`. It binds with `go run` of the `ebitenmobile` of the Ebiten
   version in `go.mod`, so the binding always matches the game's Ebiten and
   nothing is installed for it. It clears the machine's own `CGO_*FLAGS`,
   which are for its compiler, not the NDK's: an `-I` there would put the
   desktop JDK's `jni.h` before Android's. Where `GOPRIVATE` is unset, it keeps the
   owner's modules from the public checksum database.
3. Runs `android/gradlew --no-daemon clean assembleRelease`, giving Android's
   Gradle plugin the version code, the last number, and the version name,
   the whole version. The plugin downloads the build tools `build.gradle`
   names where they are missing.
4. Aligns the one unsigned release APK the build wrote with `zipalign`.
   It then signs it into `bin/android/<repository>.apk` with `apksigner`,
   from the newest build tools in the SDK, and verifies the signature. The
   passwords reach `apksigner` by the names of their environment variables,
   never on a command line.
5. Reads the APK with `aapt2` and refuses it if it doesn't carry the version
   code and name released: Android refuses an update whose version code is
   not higher.

### Anything else, with a make target

```json
{
  "release": {
    "version": "1.0",
    "make": "release",
    "assets": {"tool-linux-amd64": "bin/tool-linux-amd64"}
  }
}
```

- `make` is the target that builds it, given `VERSION_CODE`, that last
  number, and `VERSION_NAME`, the whole version: here `make release
  VERSION_CODE=123 VERSION_NAME=1.0.123`.
- `assets` are the files the release carries, each by the name it is
  published under, from where the target writes it. devtool removes them
  before the build, so none an earlier build left passes for this one's.

## What a release does

1. Clones the repository with its whole history where it is not cloned yet,
   discards whatever an earlier build left and pulls the default branch.
2. Stops where the latest release is of that commit already: there is
   nothing new to release.
3. Builds it, as above, and checks that every asset is where it should be.
4. Creates the release as a draft, tagged `v<version>` on the commit built,
   with the subjects of the commits since the latest release as its notes.
5. Uploads the assets, then publishes the release. It is never published
   without them, so the latest release always has them; a draft that could
   not be finished is deleted.

In Telegram, patchpal posts the build and the publishing as they happen, and
the release's address once it is out, or what failed.

## Setting up the machine that builds

Once, on the VPS patchpal runs on, whose setup is
[MarkRosemaker/vps](https://github.com/MarkRosemaker/vps). devtool installs
none of it, and an Android build refuses to start, naming what is missing.

- **Go,** and access to the modules the repository requires: devtool lets
  the build read the private modules of every owner in `config.json`, with
  `GITHUB_TOKEN`, as a maintained run does.
- **For an Android app:** a JDK 17 or later, and the Android SDK at
  `ANDROID_HOME` with its command-line tools and the licence accepted, so
  that devtool can install the NDK and platform, and the Gradle plugin the
  build tools. The Gradle wrapper brings
  Gradle. vps's `setup_android.sh` installs these, and its `brew_update.sh`
  keeps them up to date.
- **The signing key, for an Android app,** in four variables:
  `ANDROID_KEYSTORE` (the keystore's path), `ANDROID_KEYSTORE_PASSWORD`,
  `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD`. patchpal starts devtool
  with its own environment, which `example_run.sh` reads from `~/.bashrc`.
- **For a make target,** whatever it needs.

### An Android signing key

Android installs an update only over an app signed with the same key, so the
key is made once and kept:

1. On the VPS, make it with `keytool -genkeypair -keystore
   ~/keys/<app>.jks -alias <app> -keyalg RSA -keysize 4096 -validity
   10000`, and type the passwords at its prompts: never on a command line,
   where they stay in the shell's history.
2. Back the keystore and its passwords up somewhere off the VPS. A lost key
   means every phone uninstalls the app before the next update installs.
3. Set the four variables in `~/.bashrc`, with an editor, and make it
   readable only by you (`chmod 600 ~/.bashrc`).

No key or password goes into a repository, a log or a command line.

## Trying it

```sh
devtool release worldweaver --config ~/go/src/github.com/MarkRosemaker/portfolio/config.json
```

At a terminal it prints the release's address; with `--json` it writes the
events patchpal reads.
