package maintain

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"

	"golang.org/x/mod/semver"
)

// sassMigratorTool rewrites what Dart Sass deprecates in a Hugo repository's
// stylesheets, for hugorepo's MigrateSass. npm publishes it as one
// JavaScript program that needs nothing but Node, which a Hugo repository's
// PostCSS needs already.
var sassMigratorTool = Tool{Name: "sass-migrator", Package: "sass-migrator"}

// sassMigratorBuild is the whole package, run through its sass-migrator.js.
var sassMigratorBuild = npmBuild{
	pkg:       sassMigratorPackage,
	payload:   "package/",
	entry:     "sass-migrator.js",
	dir:       "sass-migrator",
	installed: installedSassMigrator,
}

// sassMigratorPackage is the migrator's package, the same on every platform
// but Windows, which cannot run a script through the link.
func sassMigratorPackage(goos, _ string) (string, error) {
	if goos == "windows" {
		return "", fmt.Errorf("devtool installs no %s on Windows: put one on PATH", sassMigratorTool.Name)
	}

	return sassMigratorTool.Package, nil
}

// installedSassMigrator is the version of the migrator at path, as it
// reports it first: "2.7.0 compiled with dart2js 3.14.0".
func installedSassMigrator(ctx context.Context, path string) string {
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return ""
	}

	fields := bytes.Fields(out)
	if len(fields) == 0 || !semver.IsValid("v"+string(fields[0])) {
		return ""
	}

	return "v" + string(fields[0])
}
