package maintain

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fakeSassMigrator reports version as the migrator does.
func fakeSassMigrator(version string) string {
	return "#!/bin/sh\necho '" + version + " compiled with dart2js 3.14.0'\n"
}

// TestInstallSassMigrator: the whole package is unpacked beside the module
// cache and its script linked into GOBIN as sass-migrator, executable even
// where the tarball does not say so.
func TestInstallSassMigrator(t *testing.T) {
	gopath, gobin := buildRegistry(t, sassMigratorBuild, tarball(t, map[string]string{
		"package/package.json":          `{"name": "sass-migrator"}`,
		"package/sass-migrator.js":      fakeSassMigrator("1.2.3"),
		"package/sass-migrator.dart.js": "program",
	}), "")

	if err := (SystemTools{}).Install(t.Context(), sassMigratorTool, "latest"); err != nil {
		t.Fatal(err)
	}

	if got := (SystemTools{}).Installed(sassMigratorTool); got != "v1.2.3" {
		t.Errorf("the sass-migrator on PATH is %q, want v1.2.3", got)
	}

	dir := filepath.Join(gopath, "pkg", "sass-migrator", "v1.2.3")

	if _, err := os.Stat(filepath.Join(dir, "sass-migrator.dart.js")); err != nil {
		t.Errorf("the program the script loads is not unpacked: %v", err)
	}

	if target, err := os.Readlink(filepath.Join(gobin, "sass-migrator")); err != nil || target != filepath.Join(dir, "sass-migrator.js") {
		t.Errorf("GOBIN's sass-migrator links to %q, %v; want %s", target, err, filepath.Join(dir, "sass-migrator.js"))
	}

	if got, err := (SystemTools{}).Latest(t.Context(), sassMigratorTool); err != nil || got != "v1.2.3" {
		t.Errorf("latest = %q, %v; want v1.2.3", got, err)
	}
}

// TestInstalledSassMigrator: the version is the first word the migrator
// reports, and anything else on PATH under its name counts as none.
func TestInstalledSassMigrator(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fakes are shell scripts")
	}

	for _, tc := range []struct{ name, script, want string }{
		{"the migrator", fakeSassMigrator("2.7.0"), "v2.7.0"},
		{"one that fails", "#!/bin/sh\nexit 1\n", ""},
		{"an unreadable answer", "#!/bin/sh\necho sass-migrator\n", ""},
		{"no answer", "#!/bin/sh\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "sass-migrator"), []byte(tc.script), 0o755); err != nil {
				t.Fatal(err)
			}

			t.Setenv("PATH", dir)

			if got := (SystemTools{}).Installed(sassMigratorTool); got != tc.want {
				t.Errorf("installed = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSassMigratorPackage(t *testing.T) {
	if got, err := sassMigratorPackage("darwin", "arm64"); err != nil || got != "sass-migrator" {
		t.Errorf("darwin: %q, %v; want sass-migrator", got, err)
	}

	if _, err := sassMigratorPackage("windows", "amd64"); err == nil {
		t.Error("windows: no error")
	}
}
