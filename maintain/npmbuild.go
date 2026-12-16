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

// An npmBuild is a tool that is not Go, so go install cannot build it, and
// that npm publishes ready to run. devtool fetches its package from the
// registry, checks it against the integrity the registry gives, unpacks the
// folder holding the tool beside the module cache and links the tool's
// command into the directory go install writes to.
type npmBuild struct {
	// pkg is the npm package holding the tool for goos and goarch.
	pkg func(goos, goarch string) (string, error)

	// payload is the folder of the package that is unpacked, entry the file
	// in it the command runs, and dir the folder under GOPATH's pkg the
	// versions are unpacked into.
	payload, entry, dir string

	// installed is the version of the command at path, or "" where it is not
	// the build devtool installs or does not run.
	installed func(ctx context.Context, path string) string
}

// npmBuilds are the tools devtool installs from npm's registry.
var npmBuilds = map[Tool]npmBuild{
	dartSassTool:     dartSassBuild,
	sassMigratorTool: sassMigratorBuild,
}

// maxNPMTarball bounds what is read of a download: Dart Sass's is some 11 MB.
const maxNPMTarball = 100 << 20

// installedNPMBuild is the version of t's command on PATH, or "" where there
// is none or it is not b's.
func installedNPMBuild(ctx context.Context, t Tool, b npmBuild) string {
	path, err := exec.LookPath(t.Name)
	if err != nil {
		return ""
	}

	return b.installed(ctx, path)
}

// latestNPMBuild is the latest version of b for this machine.
func latestNPMBuild(ctx context.Context, b npmBuild) (string, error) {
	pkg, err := b.pkg(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return "", err
	}

	v, err := latestNPM(ctx, pkg)
	if err != nil {
		return "", err
	}

	return "v" + v, nil
}

// installNPMBuild downloads b at version, which may be "latest", checks it
// against the integrity the registry gives, unpacks it into GOPATH's
// pkg/<dir>/<version> and links GOBIN's command for t to its entry.
func installNPMBuild(ctx context.Context, t Tool, b npmBuild, version string) error {
	pkg, err := b.pkg(runtime.GOOS, runtime.GOARCH)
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
		tarball, err = io.ReadAll(io.LimitReader(r, maxNPMTarball))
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

	dir := filepath.Join(filepath.SplitList(gopath)[0], "pkg", b.dir, "v"+meta.Version)
	if err := unpackNPMBuild(tarball, dir, b.payload, b.entry); err != nil {
		return fmt.Errorf("unpacking %s@%s: %w", pkg, meta.Version, err)
	}

	bin, err := toolBin(ctx)
	if err != nil {
		return err
	}

	return replaceLink(filepath.Join(dir, b.entry), filepath.Join(bin, t.Name))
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

// unpackNPMBuild writes the files of tarball under payload to dir, replacing
// what is there, and makes entry executable. It unpacks into a folder beside
// dir and renames that, so a failure leaves no half-written build to be
// linked to.
func unpackNPMBuild(tarball []byte, dir, payload, entry string) error {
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

		rel, ok := strings.CutPrefix(hdr.Name, payload)
		if !ok || hdr.Typeflag != tar.TypeReg {
			continue
		}

		if !filepath.IsLocal(rel) {
			return fmt.Errorf("the tarball holds %q, outside its folder", hdr.Name)
		}

		found = found || rel == entry

		if err := writeTarFile(tr, filepath.Join(tmp, rel), hdr.FileInfo().Mode().Perm()); err != nil {
			return err
		}
	}

	if !found {
		return fmt.Errorf("the tarball holds no %s%s", payload, entry)
	}

	if err := os.Chmod(filepath.Join(tmp, entry), 0o755); err != nil {
		return err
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
