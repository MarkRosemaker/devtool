package release_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MarkRosemaker/devtool/internal/release"
)

const androidDefinition = `{"release": {"version": "0.1", "android": {"package": "./mobile", "javapkg": "com.example.game"}}}`

// The signing passwords, which must appear in no command line.
const (
	storePass = "store-secret"
	keyPass   = "key-secret"
)

// android is a game that declares an Android release, with a Gradle wrapper.
func android(t *testing.T) checkout {
	t.Helper()

	c := game(t)

	if err := os.MkdirAll(c.path("android/app"), 0o755); err != nil {
		t.Fatal(err)
	}

	c.commit(t, "android", map[string]string{
		"devtool.json":             androidDefinition,
		"go.mod":                   "module example.com/game\n\ngo 1.27\n",
		"go.sum":                   "example.org/dep v1.0.0 h1:x\n",
		"android/gradlew":          "#!/bin/sh\n",
		"android/app/build.gradle": "android {\n    compileSdk = 35\n    ndkVersion = '27.2.12479018'\n}\n",
	})

	return c
}

// command is one the build ran: where, with what added to its environment.
type command struct {
	dir  string
	env  []string
	args []string
}

// toolchain stands in for go, Gradle and the build tools, doing to the
// checkout what each would, and keeps what it was asked.
type toolchain struct {
	t        *testing.T
	root     string // the checkout
	sdk      string
	env      map[string]string
	fail     string // the tool that fails, where set
	badging  string // what aapt2 says, where not the right version
	apks     int    // how many release APKs Gradle writes, where not one
	commands []command
}

func newToolchain(t *testing.T, root string) *toolchain {
	t.Helper()

	sdk := t.TempDir()
	for _, v := range []string{"34.0.0", "35.0.0", "preview"} {
		if err := os.MkdirAll(filepath.Join(sdk, "build-tools", v), 0o755); err != nil {
			t.Fatal(err)
		}
	}

	return &toolchain{t: t, root: root, sdk: sdk, env: map[string]string{
		"ANDROID_HOME":              sdk,
		"ANDROID_KEYSTORE":          "/keys/game.jks",
		"ANDROID_KEYSTORE_PASSWORD": storePass,
		"ANDROID_KEY_ALIAS":         "game",
		"ANDROID_KEY_PASSWORD":      keyPass,
	}, apks: 1}
}

func (tc *toolchain) tools() release.Tools {
	return release.Tools{Run: tc.run, Getenv: func(key string) string { return tc.env[key] }}
}

var errTool = errors.New("exit status 1")

func (tc *toolchain) run(_ context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
	rel, err := filepath.Rel(tc.root, dir)
	if err != nil {
		tc.t.Fatal(err)
	}

	tool := filepath.Base(name)
	if strings.HasPrefix(name, tc.sdk) {
		tool = filepath.ToSlash(strings.TrimPrefix(name, tc.sdk+"/"))
	}

	tc.commands = append(tc.commands, command{dir: rel, env: env, args: append([]string{tool}, args...)})

	if tool == tc.fail || len(args) > 1 && tool+" "+args[0] == tc.fail {
		return []byte("it broke"), errTool
	}

	write := func(p, body string) {
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}

		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			tc.t.Fatal(err)
		}

		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			tc.t.Fatal(err)
		}
	}

	switch {
	case slices.Equal(args, []string{"list", "-m"}):
		return []byte("example.com/game\n"), nil
	case tool == "go" && args[0] == "list":
		return []byte("v2.10.7\n"), nil
	case tool == "go" && args[0] == "run":
		write(args[slices.Index(args, "-o")+1], "aar")
	case tool == "cmdline-tools/latest/bin/android":
		for _, pkg := range args[slices.Index(args, "install")+1:] {
			if err := os.MkdirAll(filepath.Join(tc.sdk, pkg), 0o755); err != nil {
				tc.t.Fatal(err)
			}
		}
	case tool == "gradlew":
		for i := range tc.apks {
			// Where Worldweaver's build.gradle puts it, outside android/.
			write(filepath.Join(tc.root, "bin", "android", "gradle", "app", "outputs", "apk", "release", "app"+strings.Repeat("-x", i)+"-release-unsigned.apk"), "unsigned")
		}
	case tool == "build-tools/35.0.0/zipalign":
		b, err := os.ReadFile(args[len(args)-2])
		if err != nil {
			tc.t.Fatal(err)
		}

		write(args[len(args)-1], string(b)+" aligned")
	case tool == "build-tools/35.0.0/apksigner" && args[0] == "sign":
		b, err := os.ReadFile(args[len(args)-1])
		if err != nil {
			tc.t.Fatal(err)
		}

		write(args[slices.Index(args, "--out")+1], string(b)+" signed")
	case tool == "build-tools/35.0.0/aapt2":
		if tc.badging != "" {
			return []byte(tc.badging), nil
		}

		return []byte("package: name='com.example.game' versionCode='4' versionName='0.1.4' platformBuildVersionName='15'\nsdkVersion:'21'\n"), nil
	}

	return nil, nil
}

// lines is each command as a line: where it ran, then the command.
func (tc *toolchain) lines() []string {
	var out []string

	for _, c := range tc.commands {
		out = append(out, c.dir+": "+strings.Join(c.args, " "))
	}

	return out
}

func TestAndroid(t *testing.T) {
	c := android(t)
	tc := newToolchain(t, c.dir)
	h := &host{}

	if err := release.Do(t.Context(), c, h, tc.tools(), nil); err != nil {
		t.Fatal(err)
	}

	// Bound, built with the wrapper, aligned and signed with the newest build
	// tools, then checked: the passwords by name only.
	aar := filepath.Join(c.dir, "bin/android/game.aar")

	ndk := filepath.Join(tc.sdk, "ndk", "27.2.12479018")
	want := []string{
		".: cmdline-tools/latest/bin/android --no-metrics --sdk=" + tc.sdk + " sdk install ndk/27.2.12479018 platforms/android-35",
		".: go list -m",
		".: go list -m -f {{.Version}} github.com/hajimehoshi/ebiten/v2",
		"bin/android/bind: go mod edit -require=example.com/game@v0.0.0 -replace=example.com/game=" + c.dir,
		"bin/android/bind: go run github.com/hajimehoshi/ebiten/v2/cmd/ebitenmobile@v2.10.7 bind -target android/arm64 -javapkg com.example.game -ldflags -s -w -o " + aar + " example.com/game/mobile",
		"android: gradlew --no-daemon clean assembleRelease -Pandroid.injected.version.code=4 -Pandroid.injected.version.name=0.1.4",
		".: build-tools/35.0.0/zipalign -P 16 -f 4 " + filepath.Join(c.dir, "bin/android/gradle/app/outputs/apk/release/app-release-unsigned.apk") + " " + filepath.Join(c.dir, "bin/android/aligned.apk"),
		".: build-tools/35.0.0/apksigner sign --ks /keys/game.jks --ks-key-alias game --ks-pass env:ANDROID_KEYSTORE_PASSWORD --key-pass env:ANDROID_KEY_PASSWORD --out bin/android/game.apk " + filepath.Join(c.dir, "bin/android/aligned.apk"),
		".: build-tools/35.0.0/apksigner verify bin/android/game.apk",
		".: build-tools/35.0.0/aapt2 dump badging bin/android/game.apk",
	}
	if got := tc.lines(); !slices.Equal(got, want) {
		t.Errorf("ran\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	for _, cmd := range tc.commands {
		if line := strings.Join(cmd.args, " "); strings.Contains(line, storePass) || strings.Contains(line, keyPass) {
			t.Errorf("a password is on the command line: %s", line)
		}
	}

	// The NDK named, the machine's own cgo flags cleared, and GOPRIVATE unset,
	// the owner's modules kept from the checksum database.
	if env := tc.commands[4].env; !slices.Equal(env, []string{
		"ANDROID_NDK_HOME=" + ndk,
		"CGO_CFLAGS=", "CGO_CPPFLAGS=", "CGO_CXXFLAGS=", "CGO_LDFLAGS=",
		"GONOSUMDB=example.com",
	}) {
		t.Errorf("bind env %q", env)
	}

	if got := h.uploads; len(got) != 1 || got["game.apk"] != "unsigned aligned signed" {
		t.Errorf("uploaded %q, want game.apk, signed", got)
	}

	// The scratch module is the game's, renamed, with its sums.
	mod, err := os.ReadFile(c.path("bin/android/bind/go.mod"))
	if err != nil || !strings.HasPrefix(string(mod), "module androidbind\n") {
		t.Errorf("scratch go.mod %q, %v", mod, err)
	}

	if sum, err := os.ReadFile(c.path("bin/android/bind/go.sum")); err != nil || string(sum) != "example.org/dep v1.0.0 h1:x\n" {
		t.Errorf("scratch go.sum %q, %v", sum, err)
	}

	if _, err := os.Stat(c.path("bin/android/aligned.apk")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the aligned APK is left: %v", err)
	}
}

// TestAndroidGoprivate: with GOPRIVATE set, the build leaves the checksum
// database to it.
func TestAndroidGoprivate(t *testing.T) {
	c := android(t)
	tc := newToolchain(t, c.dir)
	tc.env["GOPRIVATE"] = "example.com/*"

	if err := release.Do(t.Context(), c, &host{}, tc.tools(), nil); err != nil {
		t.Fatal(err)
	}

	if env := tc.commands[4].env; slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "GONOSUMDB=") }) {
		t.Errorf("bind env %q, want no GONOSUMDB", env)
	}
}

// TestAndroidFails: each tool that fails stops the release, with its output,
// and nothing is drafted.
func TestAndroidFails(t *testing.T) {
	for _, tc := range []struct{ fail, want string }{
		{"cmdline-tools/latest/bin/android", "android --no-metrics"},
		{"go", "go list -m: exit status 1\nit broke"},
		{"gradlew", "gradlew --no-daemon clean assembleRelease"},
		{"build-tools/35.0.0/zipalign", "zipalign -P 16 -f 4"},
		{"build-tools/35.0.0/apksigner sign", "apksigner sign"},
		{"build-tools/35.0.0/apksigner verify", "apksigner verify"},
		{"build-tools/35.0.0/aapt2", "aapt2 dump badging"},
	} {
		t.Run(tc.fail, func(t *testing.T) {
			c := android(t)
			chain := newToolchain(t, c.dir)
			chain.fail = tc.fail
			h := &host{}

			err := release.Do(t.Context(), c, h, chain.tools(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}

			if len(h.drafts) != 0 {
				t.Errorf("drafted %+v", h.drafts)
			}
		})
	}
}

// TestAndroidRefuses: a build that could not finish, or an APK that is not
// the one released, is not published.
func TestAndroidRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(c checkout, chain *toolchain)
		want  string
	}{
		{"no signing key", func(_ checkout, chain *toolchain) {
			delete(chain.env, "ANDROID_KEYSTORE")
			delete(chain.env, "ANDROID_KEY_PASSWORD")
		}, "an Android release needs ANDROID_KEYSTORE, ANDROID_KEY_PASSWORD set"},
		{"no NDK named", func(c checkout, _ *toolchain) {
			if err := os.WriteFile(c.path("android/app/build.gradle"), []byte("android {\n}\n"), 0o644); err != nil {
				panic(err)
			}
		}, "android/app/build.gradle names, and it names no ndkVersion or no compileSdk"},
		{"no build.gradle", func(c checkout, _ *toolchain) {
			if err := os.Remove(c.path("android/app/build.gradle")); err != nil {
				panic(err)
			}
		}, "an Android release binds with the NDK and the platform android/app/build.gradle names"},
		{"no Gradle wrapper", func(c checkout, _ *toolchain) {
			if err := os.Remove(c.path("android/gradlew")); err != nil {
				panic(err)
			}
		}, "android/gradlew is missing: add it with gradle wrapper"},
		{"no build tools", func(_ checkout, chain *toolchain) {
			if err := os.RemoveAll(filepath.Join(chain.sdk, "build-tools")); err != nil {
				panic(err)
			}
		}, "no build tools in"},
		{"two APKs", func(_ checkout, chain *toolchain) { chain.apks = 2 }, "the release build wrote 2 APKs, want one"},
		{"no APK", func(_ checkout, chain *toolchain) { chain.apks = 0 }, "the release build wrote 0 APKs"},
		{"the version ignored", func(_ checkout, chain *toolchain) {
			chain.badging = "package: name='com.example.game' versionCode='1' versionName='0.1'\n"
		}, "the APK carries no versionCode='4'"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := android(t)
			chain := newToolchain(t, c.dir)
			tc.setup(c, chain)

			h := &host{}

			err := release.Do(t.Context(), c, h, chain.tools(), nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}

			if len(h.drafts) != 0 {
				t.Errorf("drafted %+v", h.drafts)
			}
		})
	}
}

// TestAndroidLeftOver: an APK an earlier build left is not published when
// this one fails.
func TestAndroidLeftOver(t *testing.T) {
	c := android(t)
	chain := newToolchain(t, c.dir)
	chain.fail = "gradlew"

	if err := os.MkdirAll(c.path("bin/android"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(c.path("bin/android/game.apk"), []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := release.Do(t.Context(), c, &host{}, chain.tools(), nil); err == nil {
		t.Fatal("released")
	}

	if _, err := os.Stat(c.path("bin/android/game.apk")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the old APK is left: %v", err)
	}
}

// TestAndroidSDKInstalled: what is in place already is not installed again.
func TestAndroidSDKInstalled(t *testing.T) {
	for _, tc := range []struct {
		name, have, want string
	}{
		{"the NDK", "ndk/27.2.12479018", " sdk install platforms/android-35"},
		{"the platform", "platforms/android-35", " sdk install ndk/27.2.12479018"},
		{"both", "", ".: go list -m"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := android(t)
			chain := newToolchain(t, c.dir)

			have := []string{tc.have}
			if tc.have == "" {
				have = []string{"ndk/27.2.12479018", "platforms/android-35"}
			}

			for _, pkg := range have {
				if err := os.MkdirAll(filepath.Join(chain.sdk, pkg), 0o755); err != nil {
					t.Fatal(err)
				}
			}

			if err := release.Do(t.Context(), c, &host{}, chain.tools(), nil); err != nil {
				t.Fatal(err)
			}

			if got := chain.lines()[0]; !strings.HasSuffix(got, tc.want) {
				t.Errorf("first ran %q, want it to end %q", got, tc.want)
			}
		})
	}
}
