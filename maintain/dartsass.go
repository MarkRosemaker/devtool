package maintain

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"golang.org/x/mod/semver"
)

// dartSassTool compiles a Hugo site's Sass: Hugo runs the Dart Sass it finds
// on PATH as sass. It is not Go, so go install cannot build it. npm
// publishes each platform's standalone build as a package of its own, with
// the checksum npm checks, so devtool takes it from there, unpacks it beside
// the module cache and links it into the directory go install writes to.
var dartSassTool = Tool{Name: "sass", Package: "sass-embedded"}

// dartSassPayload is the folder of the npm package holding the standalone
// build: the sass script, and the Dart runtime and snapshot it runs.
const dartSassPayload = "package/dart-sass/"

// maxDartSassTarball bounds what is read of a download, which is some 11 MB.
const maxDartSassTarball = 100 << 20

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

// installedDartSass is the version of the Dart Sass on PATH, or "" where
// there is none or it cannot run embedded, as Hugo runs it: the sass of the
// JavaScript package cannot.
func installedDartSass(ctx context.Context) string {
	path, err := exec.LookPath(dartSassTool.Name)
	if err != nil {
		return ""
	}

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

// latestDartSass is the latest standalone Dart Sass for this machine.
func latestDartSass(ctx context.Context) (string, error) {
	pkg, err := dartSassPackage(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}

	v, err := latestNPM(ctx, pkg)
	if err != nil {
		return "", err
	}

	return "v" + v, nil
}

// installDartSass downloads the standalone Dart Sass at version, which may
// be "latest", checks it against the integrity the registry gives, unpacks it
// into GOPATH's pkg/dart-sass/<version> and links GOBIN's sass to it.
func installDartSass(ctx context.Context, version string) error {
	pkg, err := dartSassPackage(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return err
	}

	var meta struct {
		Version string `json:"version"`
		Dist    struct {
			Tarball   string `json:"tarball"`
			Integrity string `json:"integrity"`
		} `json:"dist"`
	}

	if err := getNPM(ctx, npmRegistry+"/"+pkg+"/"+strings.TrimPrefix(version, "v"), func(r io.Reader) error {
		return json.UnmarshalRead(r, &meta)
	}); err != nil {
		return err
	}

	if !semver.IsValid("v"+meta.Version) || meta.Dist.Tarball == "" {
		return fmt.Errorf("the npm registry described %s@%s without a version or a tarball", pkg, version)
	}

	var tarball []byte
	if err := getNPM(ctx, meta.Dist.Tarball, func(r io.Reader) (err error) {
		tarball, err = io.ReadAll(io.LimitReader(r, maxDartSassTarball))
		return err
	}); err != nil {
		return err
	}

	sum := sha512.Sum512(tarball)
	if got := "sha512-" + base64.StdEncoding.EncodeToString(sum[:]); got != meta.Dist.Integrity {
		return fmt.Errorf("%s@%s is %s, but the npm registry gives %q", pkg, meta.Version, got, meta.Dist.Integrity)
	}

	gopath, err := goEnv(ctx, "GOPATH")
	if err != nil {
		return err
	}

	dir := filepath.Join(filepath.SplitList(gopath)[0], "pkg", "dart-sass", "v"+meta.Version)
	if err := unpackDartSass(tarball, dir); err != nil {
		return fmt.Errorf("unpacking %s@%s: %w", pkg, meta.Version, err)
	}

	bin, err := toolBin(ctx)
	if err != nil {
		return err
	}

	return replaceLink(filepath.Join(dir, dartSassTool.Name), filepath.Join(bin, dartSassTool.Name))
}

// getNPM fetches url from the npm registry and hands read the body.
func getNPM(ctx context.Context, url string, read func(io.Reader) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()

	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("the npm registry answered %s for %s", res.Status, url)
	}

	if err := read(res.Body); err != nil {
		return fmt.Errorf("reading %s: %w", url, err)
	}

	return nil
}

// unpackDartSass writes the standalone build in tarball to dir, replacing
// what is there. It unpacks into a folder beside dir and renames that, so a
// failure leaves no half-written build to be linked to.
func unpackDartSass(tarball []byte, dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}

	tmp, err := os.MkdirTemp(filepath.Dir(dir), filepath.Base(dir)+".*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	gz, err := gzip.NewReader(bytes.NewReader(tarball))
	if err != nil {
		return err
	}

	found := false

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return err
		}

		rel, ok := strings.CutPrefix(hdr.Name, dartSassPayload)
		if !ok || hdr.Typeflag != tar.TypeReg {
			continue
		}

		if !filepath.IsLocal(rel) {
			return fmt.Errorf("the tarball holds %q, outside its folder", hdr.Name)
		}

		found = found || rel == dartSassTool.Name

		if err := writeTarFile(tr, filepath.Join(tmp, rel), hdr.FileInfo().Mode().Perm()); err != nil {
			return err
		}
	}

	if !found {
		return fmt.Errorf("the tarball holds no %s%s", dartSassPayload, dartSassTool.Name)
	}

	if err := os.RemoveAll(dir); err != nil {
		return err
	}

	return os.Rename(tmp, dir)
}

func writeTarFile(r io.Reader, name string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}

	f, err := os.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_EXCL, perm)
	if err != nil {
		return err
	}

	if _, err := io.Copy(f, r); err != nil {
		_ = f.Close()
		return err
	}

	return f.Close()
}

// replaceLink points link at target, swapping the link in one rename so
// nothing ever finds it missing.
func replaceLink(target, link string) error {
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		return err
	}

	tmp := link + ".new"
	_ = os.Remove(tmp)

	if err := os.Symlink(target, tmp); err != nil {
		return err
	}

	return os.Rename(tmp, link)
}
