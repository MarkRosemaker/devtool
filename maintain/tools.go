package maintain

import (
	"bytes"
	"context"
	"debug/buildinfo"
	"encoding/json/v2"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/afero"
	"golang.org/x/mod/semver"
)

// Tool is a binary the Makefile shells out to, installed with go install
// at the version the repository's definition pins.
type Tool struct {
	// Name is the binary's, and the key it is pinned under.
	Name string

	// Package is what go install builds; Module is what it is versioned by.
	Package, Module string

	// NPM marks a package from npm instead, which make tools installs into
	// the repository's own directory: devtool pins its version, as Default
	// until a maintained run has asked npm for the latest.
	NPM     bool
	Default string
}

// houseTools are the tools every repository gets.
//
// Pinned rather than installed at whatever is latest, so every machine
// lints with the same rules and a new one arrives as a commit of its own —
// one that can be read, and reverted, rather than a failure nobody changed
// anything to cause. Maintained runs move the pins to the latest release.
//
// devtool is not among them: it pins itself, as devtoolVersion.
var houseTools = []Tool{
	{Name: "golangci-lint", Package: "github.com/golangci/golangci-lint/v2/cmd/golangci-lint", Module: "github.com/golangci/golangci-lint/v2"},
	{Name: "govulncheck", Package: "golang.org/x/vuln/cmd/govulncheck", Module: "golang.org/x/vuln"},
	{Name: "pkgsite", Package: "golang.org/x/pkgsite/cmd/pkgsite", Module: "golang.org/x/pkgsite"},
}

// sqlcTool generates the query code of a repository that declares databases.
var sqlcTool = Tool{Name: "sqlc", Package: "github.com/sqlc-dev/sqlc/cmd/sqlc", Module: "github.com/sqlc-dev/sqlc"}

// playwrightTool runs a web app's smoke test, from smoke/package.json.
var playwrightTool = Tool{Name: "playwright", Package: "playwright", NPM: true, Default: "1.63.0"}

// hugoTool builds a Hugo repository. go install builds a complete Hugo, WebP
// encoding included, on every platform devtool runs on; Hugo's own release
// archives cover Linux only.
var hugoTool = Tool{Name: "hugo", Package: "github.com/gohugoio/hugo", Module: "github.com/gohugoio/hugo"}

// gotmplfmtTool formats a Hugo repository's templates, for hugorepo's Format.
var gotmplfmtTool = Tool{Name: "gotmplfmt", Package: "github.com/gohugoio/gotmplfmt", Module: "github.com/gohugoio/gotmplfmt"}

// hugoTools are what a Hugo repository's build, repairs and formatting run:
// Hugo, the Dart Sass Hugo compiles Sass with, the Sass migrator and
// gotmplfmt.
var hugoTools = []Tool{hugoTool, dartSassTool, sassMigratorTool, gotmplfmtTool}

// hugoToolsFor are the tools a Hugo repository of this kind runs: a Fae
// Site's add faesite.
func hugoToolsFor(kind Kind) []Tool {
	tools := slices.Clone(hugoTools)
	if kind == KindFaesite {
		tools = append(tools, faesiteTool)
	}

	return tools
}

// toolsFor are the tools a repository with this definition needs. A Hugo
// repository needs only what its build runs: there is no Go code to lint,
// scan or document.
func toolsFor(def Definition) []Tool {
	if def.Kind.Hugo() {
		return hugoToolsFor(def.Kind)
	}

	tools := slices.Clone(houseTools)
	if len(def.Resources.Databases) > 0 {
		tools = append(tools, sqlcTool)
	}

	return tools
}

// npmToolsFor are the npm packages a repository with this definition pins.
func npmToolsFor(def Definition) []Tool {
	if hasSmoke(def) {
		return []Tool{playwrightTool}
	}

	return nil
}

// npmPin is the version of t the definition pins, or its default.
func npmPin(def Definition, t Tool) string {
	if v := def.Tools[t.Name]; v != "" {
		return v
	}

	return t.Default
}

// ToolOps is what pinning tools does on the machine: a test replaces it.
type ToolOps interface {
	// Installed is the version of the tool on PATH, or "" where there is
	// none or it was not built by go install.
	Installed(t Tool) string

	// Install builds the tool at version, which may be "latest".
	Install(ctx context.Context, t Tool, version string) error

	// Latest is the newest published version of the tool.
	Latest(ctx context.Context, t Tool) (string, error)
}

// pinTools brings the definition's pins and the installed tools into line,
// the way devtoolVersion and the running devtool are: a pin only moves
// forward, and an installed tool behind its pin is replaced.
//
//   - Installed newer than the pin: the pin moves up to it.
//   - Installed older, or missing: the pinned version is installed.
//   - checkLatest, on a maintained run: a newer release is installed, and so
//     pinned.
//
// Equal costs nothing and needs no network, so a sandboxed make ci passes
// where the tools are current. A pin for a tool no longer needed goes.
func pinTools(ctx context.Context, ops ToolOps, def Definition, checkLatest bool) (map[string]string, error) {
	pins := map[string]string{}

	for _, t := range toolsFor(def) {
		want := def.Tools[t.Name]

		if checkLatest {
			latest, err := ops.Latest(ctx, t)
			if err != nil {
				return nil, fmt.Errorf("asking for the latest %s: %w", t.Name, err)
			}

			want = newest(want, latest)
		}

		installed := ops.Installed(t)
		want = newest(want, installed)

		if installed != want || want == "" {
			version := want
			if version == "" {
				version = "latest"
			}

			if err := ops.Install(ctx, t, version); err != nil {
				return nil, fmt.Errorf("installing %s@%s: %w", t.Name, version, err)
			}

			// Another copy earlier on PATH would otherwise be pinned instead.
			got := ops.Installed(t)
			if got == "" || (version != "latest" && got != version) {
				return nil, fmt.Errorf("installed %s@%s, but the %s on PATH is not it",
					t.Name, version, t.Name)
			}

			want = got
		}

		pins[t.Name] = want
	}

	// An npm package is installed in the repository, by make tools, so only
	// its pin moves here: up, to the latest release on a maintained run.
	for _, t := range npmToolsFor(def) {
		want := npmPin(def, t)

		if checkLatest {
			latest, err := ops.Latest(ctx, t)
			if err != nil {
				return nil, fmt.Errorf("asking for the latest %s: %w", t.Name, err)
			}

			if newerNPM(latest, want) {
				want = latest
			}
		}

		pins[t.Name] = want
	}

	return pins, nil
}

// EnsureHugo installs the Hugo tools at the versions the repository's
// definition pins, or the latest where it pins none, unless the one on PATH is
// at least that. A Hugo repository's test is a build, and the first one runs
// before the update task has pinned or installed anything, on a machine that
// may have none of them yet.
func EnsureHugo(ctx context.Context, ops ToolOps, fs afero.Fs) error {
	def, _, err := LoadDefinition(fs)
	if err != nil {
		return err
	}

	for _, t := range hugoTools {
		pin := def.Tools[t.Name]

		installed := ops.Installed(t)
		if installed != "" && newest(pin, installed) == installed {
			continue
		}

		version := pin
		if !usable(version) {
			version = "latest"
		}

		if err := ops.Install(ctx, t, version); err != nil {
			return fmt.Errorf("installing %s@%s: %w", t.Name, version, err)
		}
	}

	return nil
}

// newerNPM reports whether npm version a is later than b. npm writes them
// without semver's leading "v"; anything unrecognised is not newer.
func newerNPM(a, b string) bool {
	va, vb := "v"+a, "v"+b

	return semver.IsValid(va) && (!semver.IsValid(vb) || semver.Compare(va, vb) > 0)
}

// newest is the later of two versions, either of which may be unknown.
func newest(a, b string) string {
	if !usable(b) {
		return a
	}

	if !usable(a) || Newer(b, a) {
		return b
	}

	return a
}

// SystemTools pins tools on this machine with the go command.
type SystemTools struct{}

// Installed reads the version go install stamped into the binary on PATH,
// or the one a tool from npm reports.
func (SystemTools) Installed(t Tool) string {
	if b, ok := npmBuilds[t]; ok {
		return installedNPMBuild(context.Background(), t, b)
	}

	path, err := exec.LookPath(t.Name)
	if err != nil {
		return ""
	}

	info, err := buildinfo.ReadFile(path)
	if err != nil || info.Main.Path != t.Module {
		return ""
	}

	return info.Main.Version
}

// Install runs go install with this machine's Go as the oldest toolchain: a
// tool built with an older Go than the module it analyses targets refuses to
// run. "+auto" lets go switch to a newer one where the tool needs it, as
// Hugo v0.173.1 needs Go 1.27 where a Hugo module's go.mod says 1.23.2 and a
// runner set up from it has that. A tool that is not Go it takes from the
// npm registry.
func (SystemTools) Install(ctx context.Context, t Tool, version string) error {
	if b, ok := npmBuilds[t]; ok {
		return installNPMBuild(ctx, t, b, version)
	}

	goVersion, err := goEnv(ctx, "GOVERSION")
	if err != nil {
		return err
	}

	cmd := exec.CommandContext(ctx, "go", "install", t.Package+"@"+version)

	cmd.Env = append(os.Environ(), "GOTOOLCHAIN="+goVersion+"+auto")

	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, bytes.TrimSpace(out))
	}

	return nil
}

// Latest asks the module proxy, from outside any module: inside one with a
// vendor directory, go list refuses to query versions at all. An npm package
// it asks the npm registry, which needs no npm on the machine, and so does
// a tool devtool installs from there.
func (SystemTools) Latest(ctx context.Context, t Tool) (string, error) {
	if b, ok := npmBuilds[t]; ok {
		return latestNPMBuild(ctx, b)
	}

	if t.NPM {
		return latestNPM(ctx, t.Package)
	}

	cmd := exec.CommandContext(ctx, "go", "list", "-m", "-f", "{{.Version}}", t.Module+"@latest")
	cmd.Dir = os.TempDir()

	cmd.Env = append(os.Environ(), "GO111MODULE=on", "GOFLAGS=")

	var stderr bytes.Buffer

	cmd.Stderr = &stderr

	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("%w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}

	return strings.TrimSpace(string(out)), nil
}

// UseToolBin puts the directory go install writes to at the front of PATH,
// for this process and everything it starts, so the tools it pins are the
// ones that run — the Makefile does the same for itself.
func UseToolBin(ctx context.Context) error {
	dir, err := toolBin(ctx)
	if err != nil {
		return err
	}

	return os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// toolBin is the directory go install writes to: GOBIN, or GOPATH's bin.
func toolBin(ctx context.Context) (string, error) {
	dir, err := goEnv(ctx, "GOBIN")
	if err != nil || dir != "" {
		return dir, err
	}

	gopath, err := goEnv(ctx, "GOPATH")
	if err != nil {
		return "", err
	}

	return filepath.Join(filepath.SplitList(gopath)[0], "bin"), nil
}

func goEnv(ctx context.Context, name string) (string, error) {
	out, err := exec.CommandContext(ctx, "go", "env", name).Output()
	if err != nil {
		return "", fmt.Errorf("go env %s: %w", name, err)
	}

	return strings.TrimSpace(string(out)), nil
}

// SharedTools is one run's [ToolOps], for repositories maintained side by
// side: each latest version is asked for once, and installs take turns, so
// two repositories never write the same binary at the same time.
type SharedTools struct {
	ops ToolOps

	mu     sync.Mutex
	latest map[string]string
}

// NewSharedTools shares ops among the repositories of one run.
func NewSharedTools(ops ToolOps) *SharedTools {
	return &SharedTools{ops: ops, latest: map[string]string{}}
}

// Installed is ops' answer, read under the lock an install holds.
func (s *SharedTools) Installed(t Tool) string {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.ops.Installed(t)
}

// Install installs once: a repository that asks for what another has just
// installed finds it there.
func (s *SharedTools) Install(ctx context.Context, t Tool, version string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if version != "latest" && s.ops.Installed(t) == version {
		return nil
	}

	return s.ops.Install(ctx, t, version)
}

// Latest asks once per tool.
func (s *SharedTools) Latest(ctx context.Context, t Tool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if v, ok := s.latest[t.Name]; ok {
		return v, nil
	}

	v, err := s.ops.Latest(ctx, t)
	if err != nil {
		return "", err
	}

	s.latest[t.Name] = v

	return v, nil
}

// npmRegistry is where npm's packages are published; a test points it at a
// server of its own.
var npmRegistry = "https://registry.npmjs.org"

// latestNPM is the version npm's "latest" tag names for pkg.
func latestNPM(ctx context.Context, pkg string) (string, error) {
	var latest struct {
		Version string `json:"version"`
	}

	if err := getNPM(ctx, npmRegistry+"/"+pkg+"/latest", func(r io.Reader) error {
		return json.UnmarshalRead(r, &latest)
	}); err != nil {
		return "", err
	}

	if !semver.IsValid("v" + latest.Version) {
		return "", fmt.Errorf("the npm registry gave %s the version %q", pkg, latest.Version)
	}

	return latest.Version, nil
}
