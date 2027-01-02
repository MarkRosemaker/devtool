package hugorepo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/spf13/afero"
	"golang.org/x/mod/modfile"
	"golang.org/x/tools/txtar"
)

// GoldenDir holds what the example site renders: each page, normalized, at
// its path in the built site. It is in the example site's Go module, so it
// stays out of the zip a site downloads the repository's module as.
var GoldenDir = path.Join(ExampleSite, "golden")

// TestData holds the repository's golden tests: each a txtar archive of a
// small site, which imports the repository, and of what it renders, under
// golden/ in the archive.
const TestData = "testdata"

// goldenPrefix is where an archive in [TestData] holds what its site renders.
const goldenPrefix = "golden/"

// goldenClock is the time every golden build takes for now, so a page that
// shows the year renders the same in every year.
const goldenClock = "2000-01-01T00:00:00Z"

var (
	reIntegrity = regexp.MustCompile(`sha(?:256|384|512)-(?:[A-Za-z0-9+/=]|&#[0-9]+;|&#x[0-9a-fA-F]+;)+`)
	// reImageHash is a processed image's hash, which Hugo writes without its leading zeros: one in sixteen is
	// shorter than reHash matches.
	reImageHash = regexp.MustCompile(`_hu_[0-9a-f]+`)
	reHash      = regexp.MustCompile(`[0-9a-f]{16,}`)
	reHugo      = regexp.MustCompile(`Hugo \d+\.\d+\.\d+`)
)

// GoldenError is where what the example site or a golden test renders is not
// its golden output: one line for each page that differs, is new or is gone.
type GoldenError struct {
	Diffs []string
}

func (e GoldenError) Error() string {
	return fmt.Sprintf("%d %s the golden output:\n%s",
		len(e.Diffs), plural(len(e.Diffs), "page differs from", "pages differ from"),
		strings.Join(e.Diffs, "\n"))
}

// WriteGolden builds the example site and each golden test, and writes what
// they render as their golden output: the example site's to [GoldenDir],
// in place of what is there, and each test's into its archive.
func (r Repository) WriteGolden(ctx context.Context) error {
	ws, err := r.workspace(ctx)
	if err != nil || ws == nil {
		return err
	}
	defer ws.remove()

	pages, _, err := r.renderGolden(ctx, ws, ws.site, "example")
	if err != nil {
		return err
	}

	if err := writeGoldenDir(r, pages); err != nil {
		return err
	}

	return r.eachGoldenTest(ctx, ws, func(name string, a *txtar.Archive, pages map[string][]byte, _ []byte) error {
		files := slices.DeleteFunc(a.Files, func(f txtar.File) bool { return strings.HasPrefix(f.Name, goldenPrefix) })

		for _, p := range sortedKeys(pages) {
			files = append(files, txtar.File{Name: goldenPrefix + p, Data: pages[p]})
		}

		a.Files = files

		return afero.WriteFile(r, name, txtar.Format(a), 0o644)
	})
}

// checkGolden builds the example site and each golden test in ws, and fails
// with a [GoldenError] where what one renders is not its golden output. An
// example site with no [GoldenDir] has none to compare with; a golden test
// with none fails. unused holds what each golden test's first build said of
// the templates no page used, for [templateCover].
func (r Repository) checkGolden(ctx context.Context, ws *workspace) (unused [][]byte, err error) {
	var diffs []string

	if ok, err := afero.DirExists(r, GoldenDir); err != nil {
		return nil, err
	} else if ok {
		want, err := readGoldenDir(r)
		if err != nil {
			return nil, err
		}

		got, _, err := r.renderGolden(ctx, ws, ws.site, "example")
		if err != nil {
			return nil, err
		}

		diffs = compareGolden(GoldenDir+"/", want, got)
	}

	if err := r.eachGoldenTest(ctx, ws, func(name string, a *txtar.Archive, got map[string][]byte, out []byte) error {
		unused = append(unused, out)
		want := map[string][]byte{}

		for _, f := range a.Files {
			if p, ok := strings.CutPrefix(f.Name, goldenPrefix); ok {
				want[p] = f.Data
			}
		}

		if len(want) == 0 {
			diffs = append(diffs, name+": no golden output")
			return nil
		}

		diffs = append(diffs, compareGolden(name+": "+goldenPrefix, want, got)...)

		return nil
	}); err != nil {
		return unused, err
	}

	if len(diffs) > 0 {
		return unused, GoldenError{Diffs: diffs}
	}

	return unused, nil
}

// eachGoldenTest builds the site of each archive in [TestData], in the order
// of their names, and hands do the archive, what its site renders and what
// the build said of the templates no page used.
func (r Repository) eachGoldenTest(ctx context.Context, ws *workspace,
	do func(name string, a *txtar.Archive, pages map[string][]byte, unused []byte) error,
) error {
	names, err := afero.Glob(r, path.Join(TestData, "*.txtar"))
	if err != nil || len(names) == 0 {
		return err
	}

	slices.Sort(names)

	for _, name := range names {
		data, err := afero.ReadFile(r, name)
		if err != nil {
			return err
		}

		a := txtar.Parse(data)

		dir := filepath.Join(ws.tmp, "tests", strings.TrimSuffix(path.Base(name), ".txtar"))
		if err := ws.testSite(dir, a); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}

		pages, unused, err := r.renderGolden(ctx, ws, dir, path.Base(name))
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}

		if err := do(name, a, pages, unused); err != nil {
			return err
		}
	}

	return nil
}

// testSite writes the site of a golden test to dir: the archive's files but
// its golden output, and what makes it a site of the repository's like the
// example site. That is the example site's go.mod, with the repository
// replaced by the copy, its go.sum, vendored modules and npm packages, and,
// unless the archive has its own, a config/_default/module.yaml that imports
// the repository.
func (ws *workspace) testSite(dir string, a *txtar.Archive) error {
	for _, f := range a.Files {
		if strings.HasPrefix(f.Name, goldenPrefix) {
			continue
		}

		if err := writeOS(filepath.Join(dir, filepath.FromSlash(f.Name)), f.Data); err != nil {
			return err
		}
	}

	gomod := filepath.Join(ws.site, "go.mod")

	data, err := os.ReadFile(gomod)
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("a golden test needs the example site's go.mod for the modules it imports")
	} else if err != nil {
		return err
	}

	f, err := modfile.Parse(gomod, data, nil)
	if err != nil {
		return err
	}

	if err := f.DropReplace(ws.module, ""); err != nil {
		return err
	}

	if err := f.AddReplace(ws.module, "", ws.root, ""); err != nil {
		return err
	}

	if data, err = f.Format(); err != nil {
		return err
	}

	if err := writeOS(filepath.Join(dir, "go.mod"), data); err != nil {
		return err
	}

	for _, name := range []string{"go.sum", "package.json", "package-lock.json", "_vendor", "node_modules"} {
		if err := linkTree(filepath.Join(ws.site, name), filepath.Join(dir, name)); err != nil {
			return err
		}
	}

	moduleYAML := filepath.Join(dir, "config", "_default", "module.yaml")
	if ok, err := exists(afero.NewOsFs(), moduleYAML); err != nil || ok {
		return err
	}

	return writeOS(moduleYAML, fmt.Appendf(nil, "imports:\n  - path: %s\n", ws.module))
}

// renderGolden builds the project at source the same way every time and
// returns its pages, normalized, by their path in the built site. The build
// is the production one, unminified so a change reads as a diff of lines,
// with the clock at [goldenClock], in UTC so a time prints the same on every
// machine, every page whatever its dates, and no dates from git, which would
// change with each commit.
//
// It builds twice, as a site's build does: the first, to memory, writes the
// project's hugo_stats.json, which PurgeCSS reads as the second runs. So the
// pages do not hang on the hugo_stats.json the repository committed, or on
// what built in the copy before. The first also lists the templates no page
// used; unused is its output, for [templateCover].
func (r Repository) renderGolden(ctx context.Context, ws *workspace, source, dest string) (pages map[string][]byte, unused []byte, err error) {
	dest = filepath.Join(ws.tmp, "golden", dest)

	args := []string{
		"HUGO_MINIFY_MINIFYOUTPUT=false", "TZ=UTC", r.hugoBin(),
		"--source", source, "--destination", dest,
		"--noBuildLock",
		"--clock", goldenClock, "--buildFuture", "--buildExpired", "--enableGitInfo=false",
	}

	if ws.module != "" {
		args = append(args, "--ignoreVendorPaths", ws.module)
	}

	// env, as a checkout runs a command with no variables of its own. Hugo
	// warns of each unused template, so the first build logs warnings.
	unused, err = r.run(ctx, "env", append(slices.Clone(args),
		"--renderToMemory", "--logLevel", "warn", "--printUnusedTemplates")...)
	if err != nil {
		return nil, nil, warnings(err)
	}

	if _, err := r.run(ctx, "env", append(args, "--logLevel", "error")...); err != nil {
		return nil, nil, warnings(err)
	}

	pages = map[string][]byte{}

	err = filepath.WalkDir(dest, func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !isPage(name) {
			return err
		}

		data, err := os.ReadFile(name)
		if err != nil {
			return err
		}

		rel, err := filepath.Rel(dest, name)
		if err != nil {
			return err
		}

		pages[filepath.ToSlash(rel)] = normalize(data)

		return nil
	})
	if errors.Is(err, fs.ErrNotExist) {
		return pages, unused, nil
	}

	return pages, unused, err
}

// isPage reports whether a built file is a page the golden output holds: its
// HTML, XML and JSON, not its stylesheets, scripts or images.
func isPage(name string) bool {
	switch filepath.Ext(name) {
	case ".html", ".xml", ".json":
		return true
	default:
		return false
	}
}

// normalize keeps of a page what its templates decide. Fingerprints,
// processed images' hashes and integrity hashes become placeholders, since
// they change with every stylesheet, script and image; so does Hugo's
// version. Lines lose trailing white space, and blank lines go.
func normalize(page []byte) []byte {
	page = reIntegrity.ReplaceAll(page, []byte("{integrity}"))
	page = reImageHash.ReplaceAll(page, []byte("_hu_{hash}"))
	page = reHash.ReplaceAll(page, []byte("{hash}"))
	page = reHugo.ReplaceAll(page, []byte("Hugo {version}"))

	var b bytes.Buffer

	for line := range bytes.Lines(page) {
		if line = bytes.TrimRight(line, " \t\r\n"); len(line) > 0 {
			b.Write(line)
			b.WriteByte('\n')
		}
	}

	return b.Bytes()
}

// compareGolden returns a line for each page that is in want or got but not
// the same in both, each named with prefix. want is normalized as got is, so
// golden output written before [normalize] made a placeholder of something
// still compares: the placeholder takes its place on both sides.
func compareGolden(prefix string, want, got map[string][]byte) []string {
	var diffs []string

	for _, p := range sortedKeys(want, got) {
		w, inWant := want[p]
		w = normalize(w)
		g, inGot := got[p]

		switch {
		case !inGot:
			diffs = append(diffs, prefix+p+": no longer built")
		case !inWant:
			diffs = append(diffs, prefix+p+": built, but not in the golden output")
		case !bytes.Equal(w, g):
			diffs = append(diffs, prefix+p+": "+firstDiff(w, g))
		}
	}

	return diffs
}

// firstDiff describes the first line where want and got differ.
func firstDiff(want, got []byte) string {
	wl, gl := strings.Split(string(want), "\n"), strings.Split(string(got), "\n")

	for i := range max(len(wl), len(gl)) {
		w, g := lineAt(wl, i), lineAt(gl, i)
		if w != g {
			w, g = quoteLines(w, g)

			return fmt.Sprintf("line %d is %s, the build wrote %s", i+1, w, g)
		}
	}

	return "differs"
}

func lineAt(lines []string, i int) string {
	if i < len(lines) {
		return lines[i]
	}

	return ""
}

// quoteLines quotes two lines that differ, each cut to a length a message can
// hold: from a little before where they differ.
func quoteLines(a, b string) (string, string) {
	const before, limit = 40, 100

	ra, rb := []rune(a), []rune(b)

	same := 0
	for same < min(len(ra), len(rb)) && ra[same] == rb[same] {
		same++
	}

	start := 0
	if max(len(ra), len(rb)) > limit {
		start = max(0, same-before)
	}

	quote := func(line []rune) string {
		if len(line) == 0 {
			return "empty"
		}

		s, prefix := line[start:], ""
		if start > 0 {
			prefix = "…"
		}

		if len(s) > limit {
			return fmt.Sprintf("%q", prefix+string(s[:limit])+"…")
		}

		return fmt.Sprintf("%q", prefix+string(s))
	}

	return quote(ra), quote(rb)
}

// readGoldenDir returns the pages in [GoldenDir], by their path in it.
func readGoldenDir(fsys afero.Fs) (map[string][]byte, error) {
	pages := map[string][]byte{}

	return pages, afero.Walk(fsys, GoldenDir, func(name string, info fs.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}

		data, err := afero.ReadFile(fsys, name)
		if err != nil {
			return err
		}

		pages[strings.TrimPrefix(filepath.ToSlash(name), GoldenDir+"/")] = data

		return nil
	})
}

// writeGoldenDir makes [GoldenDir] hold pages and nothing else.
func writeGoldenDir(fsys afero.Fs, pages map[string][]byte) error {
	if err := fsys.RemoveAll(GoldenDir); err != nil {
		return err
	}

	for p, data := range pages {
		if err := writeFile(fsys, path.Join(GoldenDir, p), data); err != nil {
			return err
		}
	}

	return nil
}

// linkTree hard-links the file or folder src to dst, symbolic links copied
// as they are, so a test site gets the example site's packages without the
// time or space a copy takes. Where src is not there, it does nothing.
func linkTree(src, dst string) error {
	return filepath.WalkDir(src, func(name string, d fs.DirEntry, err error) error {
		if errors.Is(err, fs.ErrNotExist) && name == src {
			return nil
		} else if err != nil {
			return err
		}

		rel, err := filepath.Rel(src, name)
		if err != nil {
			return err
		}

		to := filepath.Join(dst, rel)

		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o755)
		case d.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}

			return os.Symlink(target, to)
		default:
			if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
				return err
			}

			return os.Link(name, to)
		}
	})
}

// writeOS writes data to the file name, making its folder.
func writeOS(name string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		return err
	}

	return os.WriteFile(name, data, 0o644)
}

// sortedKeys returns the keys of the maps, each once, sorted.
func sortedKeys(ms ...map[string][]byte) []string {
	keys := map[string]bool{}

	for _, m := range ms {
		for k := range m {
			keys[k] = true
		}
	}

	return slices.Sorted(maps.Keys(keys))
}

// plural returns one where n is 1 and many otherwise.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}

	return many
}
