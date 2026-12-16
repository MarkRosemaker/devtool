package maintain

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"os/exec"

	"golang.org/x/mod/semver"
)

// dartSassTool compiles a Hugo site's Sass: Hugo runs the Dart Sass it finds
// on PATH as sass. npm publishes each platform's standalone build as a
// package of its own.
var dartSassTool = Tool{Name: "sass", Package: "sass-embedded"}

// dartSassBuild is the standalone build: the sass script, and the Dart
// runtime and snapshot it runs, in the package's dart-sass folder.
var dartSassBuild = npmBuild{
	pkg:       dartSassPackage,
	payload:   "package/dart-sass/",
	entry:     dartSassTool.Name,
	dir:       "dart-sass",
	installed: installedDartSass,
}

// dartSassPackage is the npm package holding the standalone Dart Sass for
// goos and goarch, such as sass-embedded-linux-x64. Linux is taken to be
// glibc's, for which the packages without "musl" are built.
func dartSassPackage(goos, goarch string) (string, error) {
	cpu, ok := map[string]string{"amd64": "x64", "arm64": "arm64", "arm": "arm", "riscv64": "riscv64"}[goarch]
	if !ok || (goos != "linux" && goos != "darwin") {
		return "", fmt.Errorf("devtool installs no Dart Sass on %s/%s: put a sass of 1.63 or later on PATH", goos, goarch)
	}

	return dartSassTool.Package + "-" + goos + "-" + cpu, nil
}

// installedDartSass is the version of the Dart Sass at path, or "" where it
// cannot run embedded, as Hugo runs it: the sass of the JavaScript package
// cannot.
func installedDartSass(ctx context.Context, path string) string {
	out, err := exec.CommandContext(ctx, path, "--embedded", "--version").Output()
	if err != nil {
		return ""
	}

	var v struct {
		CompilerVersion string `json:"compilerVersion"`
	}

	if json.Unmarshal(out, &v) != nil || !semver.IsValid("v"+v.CompilerVersion) {
		return ""
	}

	return "v" + v.CompilerVersion
}
