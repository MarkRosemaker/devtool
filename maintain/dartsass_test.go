package maintain

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDartSassPackage(t *testing.T) {
	for _, tc := range []struct{ goos, goarch, want string }{
		{"linux", "amd64", "sass-embedded-linux-x64"},
		{"linux", "arm64", "sass-embedded-linux-arm64"},
		{"darwin", "arm64", "sass-embedded-darwin-arm64"},
		{"darwin", "amd64", "sass-embedded-darwin-x64"},
		{"windows", "amd64", ""},
		{"linux", "386", ""},
	} {
		got, err := dartSassPackage(tc.goos, tc.goarch)
		if got != tc.want || (err == nil) != (tc.want != "") {
			t.Errorf("%s/%s: %q, %v; want %q", tc.goos, tc.goarch, got, err, tc.want)
		}
	}
}

// fakeDartSass is a standalone build's sass, reporting version as Dart Sass
// does: as JSON when Hugo asks it embedded, and bare otherwise.
func fakeDartSass(version string) string {
	return "#!/bin/sh\nif [ \"$1\" = --embedded ]; then\n" +
		"\tprintf '{\"protocolVersion\": \"3.4.0\", \"compilerVersion\": \"" + version + "\"}'\n" +
		"else\n\techo " + version + "\nfi\n"
}

// tarball packs files as npm packs a package, with their modes.
func tarball(t *testing.T, files map[string]string) []byte {
	t.Helper()

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	for name, content := range files {
		mode := int64(0o644)
		if strings.HasSuffix(name, "/sass") || strings.HasSuffix(name, "/dart") {
			mode = 0o755
		}

		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(content)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}

		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}

	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}

	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	return buf.Bytes()
}

func integrity(data []byte) string {
	sum := sha512.Sum512(data)
	return "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
}

// dartSassRegistry serves this platform's Dart Sass package at 1.2.3, also
// as latest, with the integrity given, or the tarball's own where it is "".
// It sets up GOPATH, GOBIN and PATH as a machine has them, and returns GOPATH
// and GOBIN.
func dartSassRegistry(t *testing.T, tgz []byte, sum string) (gopath, gobin string) {
	t.Helper()

	if runtime.GOOS == "windows" {
		t.Skip("devtool installs no Dart Sass on Windows")
	}

	pkg, err := dartSassPackage(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		t.Skip(err)
	}

	if sum == "" {
		sum = integrity(tgz)
	}

	var srv *httptest.Server

	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/" + pkg + "/1.2.3", "/" + pkg + "/latest":
			_, _ = w.Write([]byte(`{"version": "1.2.3", "dist": {"tarball": "` + srv.URL + `/sass.tgz", "integrity": "` + sum + `"}}`))
		case "/sass.tgz":
			_, _ = w.Write(tgz)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	was := npmRegistry
	npmRegistry = srv.URL
	t.Cleanup(func() { npmRegistry = was })

	gopath, gobin = t.TempDir(), t.TempDir()
	t.Setenv("GOPATH", gopath)
	t.Setenv("GOBIN", gobin)
	t.Setenv("PATH", gobin+string(os.PathListSeparator)+os.Getenv("PATH"))

	return gopath, gobin
}

// standalone is the files of a standalone build at version, as npm packs it.
func standalone(version string) map[string]string {
	return map[string]string{
		"package/package.json":                `{"name": "sass-embedded-x"}`,
		"package/dart-sass/sass":              fakeDartSass(version),
		"package/dart-sass/src/dart":          "#!/bin/sh\n",
		"package/dart-sass/src/sass.snapshot": "snapshot",
	}
}

// TestInstallDartSass: the standalone build is unpacked beside the module
// cache and linked into GOBIN, where Hugo finds it as sass, and a second
// install replaces the first.
func TestInstallDartSass(t *testing.T) {
	gopath, gobin := dartSassRegistry(t, tarball(t, standalone("1.2.3")), "")

	for _, version := range []string{"v1.2.3", "latest"} {
		if err := (SystemTools{}).Install(t.Context(), dartSassTool, version); err != nil {
			t.Fatalf("installing %s: %v", version, err)
		}

		if got := (SystemTools{}).Installed(dartSassTool); got != "v1.2.3" {
			t.Errorf("after installing %s, the sass on PATH is %q, want v1.2.3", version, got)
		}
	}

	dir := filepath.Join(gopath, "pkg", "dart-sass", "v1.2.3")

	if info, err := os.Stat(filepath.Join(dir, "src", "dart")); err != nil || info.Mode().Perm()&0o100 == 0 {
		t.Errorf("the Dart runtime is %v, %v; want it unpacked and executable", info, err)
	}

	if _, err := os.Stat(filepath.Join(dir, "package.json")); err == nil {
		t.Error("unpacked the npm package's own files beside the build")
	}

	if target, err := os.Readlink(filepath.Join(gobin, "sass")); err != nil || target != filepath.Join(dir, "sass") {
		t.Errorf("GOBIN's sass links to %q, %v; want %s", target, err, filepath.Join(dir, "sass"))
	}

	if got, err := (SystemTools{}).Latest(t.Context(), dartSassTool); err != nil || got != "v1.2.3" {
		t.Errorf("latest = %q, %v; want v1.2.3", got, err)
	}
}

// TestInstallDartSassRefuses: a download that is not what the registry
// describes, or that would write outside its folder, is never linked.
func TestInstallDartSassRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, sum, want string
		files           map[string]string
	}{
		{"another checksum", integrity([]byte("other")), "but the npm registry gives", standalone("1.2.3")},
		{"a path outside its folder", "", "outside its folder", map[string]string{
			"package/dart-sass/sass": fakeDartSass("1.2.3"), "package/dart-sass/../../../evil": "x",
		}},
		{"no sass", "", "holds no package/dart-sass/sass", map[string]string{"package/dart-sass/src/dart": "x"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, gobin := dartSassRegistry(t, tarball(t, tc.files), tc.sum)

			err := (SystemTools{}).Install(t.Context(), dartSassTool, "v1.2.3")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one saying %q", err, tc.want)
			}

			if _, err := os.Lstat(filepath.Join(gobin, "sass")); err == nil {
				t.Error("linked sass all the same")
			}
		})
	}
}

// TestInstalledDartSass: only a sass that runs embedded, as Hugo runs it,
// counts. The JavaScript package's sass cannot.
func TestInstalledDartSass(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fakes are shell scripts")
	}

	for _, tc := range []struct{ name, script, want string }{
		{"Dart Sass", fakeDartSass("1.109.0"), "v1.109.0"},
		{"the JavaScript package's", "#!/bin/sh\necho 'Unknown option: --embedded' >&2\nexit 64\n", ""},
		{"an unreadable answer", "#!/bin/sh\necho 1.109.0\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sass"), []byte(tc.script), 0o755); err != nil {
				t.Fatal(err)
			}

			t.Setenv("PATH", dir)

			if got := installedDartSass(t.Context()); got != tc.want {
				t.Errorf("installed = %q, want %q", got, tc.want)
			}
		})
	}
}
