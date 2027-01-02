package release

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/MarkRosemaker/devtool/maintain"
	"golang.org/x/mod/semver"
)

// The environment an Android release is built and signed with. The passwords
// reach apksigner by name, never on a command line.
const (
	envAndroidHome   = "ANDROID_HOME"
	envKeystore      = "ANDROID_KEYSTORE"
	envKeystorePass  = "ANDROID_KEYSTORE_PASSWORD"
	envKeyAlias      = "ANDROID_KEY_ALIAS"
	envKeyPass       = "ANDROID_KEY_PASSWORD"
	ebitenModule     = "github.com/hajimehoshi/ebiten/v2"
	ebitenmobile     = ebitenModule + "/cmd/ebitenmobile"
	androidProject   = "android"
	androidOut       = "bin/android"
	bindTarget       = "android/arm64"
	versionCodeParam = "android.injected.version.code"
	versionNameParam = "android.injected.version.name"
)

var androidEnv = []string{envAndroidHome, envKeystore, envKeystorePass, envKeyAlias, envKeyPass}

// Tools is how a release runs what it builds with, and reads its environment.
type Tools struct {
	// Run runs name in dir, with env added to the process's environment,
	// and returns what it wrote to stdout and stderr.
	Run func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error)

	Getenv func(key string) string
}

// System is this machine's.
var System = Tools{Run: runCommand, Getenv: os.Getenv}

func runCommand(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir

	cmd.Env = append(os.Environ(), env...)

	return cmd.CombinedOutput()
}

// run runs a step of the build, failing with the end of what it wrote.
func (t Tools) run(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	out, err := t.Run(ctx, dir, env, name, args...)
	if err != nil {
		return out, fmt.Errorf("%s %s: %w\n%s", filepath.Base(name), strings.Join(args, " "), err, tail(out))
	}

	return out, nil
}

// buildAndroid builds the app in the checkout at dir, signs it and returns
// the asset the release carries: the game bound into an AAR, the app android/
// builds around it with its Gradle wrapper, then aligned, signed and checked.
func buildAndroid(ctx context.Context, t Tools, dir, name string, a *maintain.Android, code, version string) (map[string]string, error) {
	if err := androidReady(t, dir); err != nil {
		return nil, err
	}

	asset := name + ".apk"
	apk := path.Join(androidOut, asset)

	// An APK an earlier build left would pass for this one's.
	if err := os.Remove(filepath.Join(dir, apk)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	ndk, err := installSDK(ctx, t, dir)
	if err != nil {
		return nil, err
	}

	if err := bind(ctx, t, dir, name, a, ndk); err != nil {
		return nil, err
	}

	if _, err := t.run(ctx, filepath.Join(dir, androidProject), nil, "./gradlew", "--no-daemon",
		"clean", "assembleRelease", "-P"+versionCodeParam+"="+code, "-P"+versionNameParam+"="+version); err != nil {
		return nil, err
	}

	unsigned, err := releaseAPK(dir)
	if err != nil {
		return nil, err
	}

	if err := sign(ctx, t, dir, unsigned, apk); err != nil {
		return nil, err
	}

	if err := checkVersion(ctx, t, dir, apk, code, version); err != nil {
		return nil, err
	}

	return map[string]string{asset: apk}, nil
}

// androidReady refuses to start a build that could not finish.
func androidReady(t Tools, dir string) error {
	var missing []string

	for _, key := range androidEnv {
		if t.Getenv(key) == "" {
			missing = append(missing, key)
		}
	}

	if len(missing) > 0 {
		return fmt.Errorf("an Android release needs %s set", strings.Join(missing, ", "))
	}

	if _, err := os.Stat(filepath.Join(dir, androidProject, "gradlew")); err != nil {
		return fmt.Errorf("an Android release builds with the Gradle wrapper, and %s/gradlew is missing: add it with gradle wrapper", androidProject)
	}

	return nil
}

// hostCgoFlags clears the cgo flags the environment sets, so Go uses its own.
var hostCgoFlags = []string{"CGO_CFLAGS=", "CGO_CPPFLAGS=", "CGO_CXXFLAGS=", "CGO_LDFLAGS="}

// bind binds the game into bin/android/<name>.aar, where android/ reads it.
// From a module of its own that requires this one: gomobile does not find its
// packages under vendor/. ebitenmobile is the one of the Ebiten the game
// requires, so it binds for the Ebiten the game is built with.
func bind(ctx context.Context, t Tools, dir, name string, a *maintain.Android, ndk string) error {
	out, err := t.run(ctx, dir, nil, "go", "list", "-m")
	if err != nil {
		return err
	}

	module := strings.TrimSpace(string(out))

	out, err = t.run(ctx, dir, nil, "go", "list", "-m", "-f", "{{.Version}}", ebitenModule)
	if err != nil {
		return fmt.Errorf("an Android release binds with the ebitenmobile of the Ebiten the game requires: %w", err)
	}

	ebiten := strings.TrimSpace(string(out))

	scratch := filepath.Join(dir, androidOut, "bind")
	if err := os.RemoveAll(scratch); err != nil {
		return err
	}

	if err := os.MkdirAll(scratch, 0o755); err != nil {
		return err
	}

	mod, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return err
	}

	mod = regexp.MustCompile(`(?m)^module .*$`).ReplaceAll(mod, []byte("module androidbind"))
	if err := os.WriteFile(filepath.Join(scratch, "go.mod"), mod, 0o644); err != nil {
		return err
	}

	if sum, err := os.ReadFile(filepath.Join(dir, "go.sum")); err == nil {
		if err := os.WriteFile(filepath.Join(scratch, "go.sum"), sum, 0o644); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	if _, err := t.run(ctx, scratch, nil, "go", "mod", "edit",
		"-require="+module+"@v0.0.0", "-replace="+module+"="+dir); err != nil {
		return err
	}

	// gomobile takes ANDROID_NDK_HOME before any NDK it finds itself. The
	// machine's own cgo flags are for its compiler, not the NDK's: an -I
	// there puts the JDK's jni.h before Android's.
	env := append([]string{"ANDROID_NDK_HOME=" + ndk}, hostCgoFlags...)

	// The owner's private modules are in no public checksum database.
	if t.Getenv("GOPRIVATE") == "" && t.Getenv("GONOSUMDB") == "" {
		env = append(env, "GONOSUMDB="+path.Dir(module))
	}

	pkg := module
	if rel := path.Clean(a.Package); rel != "." {
		pkg += "/" + strings.TrimPrefix(rel, "./")
	}

	_, err = t.run(ctx, scratch, env, "go", "run", ebitenmobile+"@"+ebiten, "bind",
		"-target", bindTarget, "-javapkg", a.JavaPkg, "-ldflags", "-s -w",
		"-o", filepath.Join(dir, androidOut, name+".aar"), pkg)

	return err
}

// What app/build.gradle names, of what the binding needs before Gradle runs.
var (
	ndkVersion = regexp.MustCompile(`(?m)^\s*ndkVersion\s*=?\s*['"]([0-9.]+)['"]`)
	compileSdk = regexp.MustCompile(`(?m)^\s*compileSdk(?:Version)?\s*=?\s*([0-9]+)\s*$`)
)

// installSDK installs the NDK and the platform android/app/build.gradle names,
// where they are missing, and returns where the NDK is. The binding needs
// both before Gradle runs, so the Gradle plugin, which downloads the rest,
// comes too late for them.
func installSDK(ctx context.Context, t Tools, dir string) (string, error) {
	gradle := filepath.Join(androidProject, "app", "build.gradle")

	b, err := os.ReadFile(filepath.Join(dir, gradle))
	if err != nil {
		return "", fmt.Errorf("an Android release binds with the NDK and the platform %s names: %w", gradle, err)
	}

	ndk, platform := ndkVersion.FindSubmatch(b), compileSdk.FindSubmatch(b)
	if ndk == nil || platform == nil {
		return "", fmt.Errorf("an Android release binds with the NDK and the platform %s names, and it names no ndkVersion or no compileSdk", gradle)
	}

	sdk := t.Getenv(envAndroidHome)

	var missing []string

	for _, pkg := range []string{"ndk/" + string(ndk[1]), "platforms/android-" + string(platform[1])} {
		if _, err := os.Stat(filepath.Join(sdk, filepath.FromSlash(pkg))); err != nil {
			missing = append(missing, pkg)
		}
	}

	if len(missing) > 0 {
		args := append([]string{"--no-metrics", "--sdk=" + sdk, "sdk", "install"}, missing...)
		if _, err := t.run(ctx, dir, nil, filepath.Join(sdk, "cmdline-tools", "latest", "bin", "android"), args...); err != nil {
			return "", err
		}
	}

	return filepath.Join(sdk, "ndk", string(ndk[1])), nil
}

// releaseAPK is the one APK the release build wrote in the checkout at dir,
// wherever the project keeps its build directory: Worldweaver's is under bin/.
func releaseAPK(dir string) (string, error) {
	var found []string

	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if d.IsDir() && slices.Contains([]string{".git", ".gradle", "vendor", "node_modules", "bind"}, d.Name()) {
			return filepath.SkipDir
		}

		if !d.IsDir() && strings.HasSuffix(p, ".apk") &&
			strings.Contains(filepath.ToSlash(p), "/outputs/apk/release/") {
			found = append(found, p)
		}

		return nil
	})
	if err != nil {
		return "", err
	}

	if len(found) != 1 {
		return "", fmt.Errorf("the release build wrote %d APKs, want one: %q", len(found), found)
	}

	return found[0], nil
}

// sign aligns the unsigned APK and signs it into apk with the keystore the
// environment names. The Gradle plugin downloads the build tools
// build.gradle names; the newest installed does.
func sign(ctx context.Context, t Tools, dir, unsigned, apk string) error {
	tools, err := buildTools(t.Getenv(envAndroidHome))
	if err != nil {
		return err
	}

	aligned := filepath.Join(dir, androidOut, "aligned.apk")
	defer os.Remove(aligned) //nolint:errcheck // a leftover is removed by the next build

	if _, err := t.run(ctx, dir, nil, filepath.Join(tools, "zipalign"), "-P", "16", "-f", "4", unsigned, aligned); err != nil {
		return err
	}

	if _, err := t.run(ctx, dir, nil, filepath.Join(tools, "apksigner"), "sign",
		"--ks", t.Getenv(envKeystore), "--ks-key-alias", t.Getenv(envKeyAlias),
		"--ks-pass", "env:"+envKeystorePass, "--key-pass", "env:"+envKeyPass,
		"--out", apk, aligned); err != nil {
		return err
	}

	_, err = t.run(ctx, dir, nil, filepath.Join(tools, "apksigner"), "verify", apk)

	return err
}

// checkVersion refuses an APK that does not carry the version released:
// Android refuses an update whose version code is not higher.
func checkVersion(ctx context.Context, t Tools, dir, apk, code, version string) error {
	tools, err := buildTools(t.Getenv(envAndroidHome))
	if err != nil {
		return err
	}

	out, err := t.run(ctx, dir, nil, filepath.Join(tools, "aapt2"), "dump", "badging", apk)
	if err != nil {
		return err
	}

	line, _, _ := bytes.Cut(out, []byte("\n"))

	for _, want := range []string{"versionCode='" + code + "'", "versionName='" + version + "'"} {
		if !bytes.Contains(line, []byte(want)) {
			return fmt.Errorf("the APK carries no %s, but %s", want, line)
		}
	}

	return nil
}

// buildTools is the newest build tools in the SDK.
func buildTools(sdk string) (string, error) {
	entries, err := os.ReadDir(filepath.Join(sdk, "build-tools"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}

	var versions []string

	for _, e := range entries {
		if e.IsDir() && semver.IsValid("v"+e.Name()) {
			versions = append(versions, e.Name())
		}
	}

	if len(versions) == 0 {
		return "", fmt.Errorf("no build tools in %s/build-tools", sdk)
	}

	slices.SortFunc(versions, func(a, b string) int { return semver.Compare("v"+a, "v"+b) })

	return filepath.Join(sdk, "build-tools", versions[len(versions)-1]), nil
}
