package hugorepo

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/afero"
)

// googleFontsCSS is Google Fonts' CSS API.
const googleFontsCSS = "https://fonts.googleapis.com/css2"

// fontsAPI is where Google Fonts is reached: its CSS API with the default
// client, unless a test sets a server of its own.
type fontsAPI struct {
	css    string
	client *http.Client
}

// browserAgent is the user agent Google Fonts is asked as. Google picks the
// format it serves by the user agent, and serves a browser of today WOFF2, the
// one format every browser in use reads.
const browserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0 Safari/537.36"

// fontsDir is where a font module keeps its font files.
const fontsDir = "assets/fonts"

// fontExts are the extensions of the font files [Repository.UpdateGoogleFont]
// removes once the stylesheet no longer declares them.
var fontExts = map[string]bool{".woff2": true, ".woff": true, ".ttf": true, ".otf": true, ".eot": true, ".svg": true}

// A fontFace is an @font-face rule of a Google font: the file Google serves
// for a subset of the family's characters in a style, and the weights it
// covers, more than one where the font is variable.
type fontFace struct {
	family, subset, style, unicodeRange, url string
	weights                                  []int

	// version is the font's version, and file the name of its file in
	// assets/fonts, once [fontFace.place] has given them.
	version, file string
}

var (
	// fontFaceRule is a rule of Google's CSS: the subset in the comment before
	// it, then its descriptors.
	fontFaceRule = regexp.MustCompile(`/\* ([^*]+) \*/\s*@font-face \{([^}]*)\}`)

	// fontDescriptor is a descriptor of a rule, on a line of its own.
	fontDescriptor = regexp.MustCompile(`(?m)^\s*([a-z-]+): (.+);$`)

	// woff2Source is the source Google gives a face.
	woff2Source = regexp.MustCompile(`^url\((https://[^)]+)\) format\('woff2'\)$`)

	// googleFontPath is the path of a font file on Google's servers:
	// /s/<family>/<version>/<file>.
	googleFontPath = regexp.MustCompile(`^/s/([a-z0-9]+)/(v[0-9]+)/[^/]+\.woff2$`)
)

// UpdateGoogleFont makes the repository a font module serving the latest files
// of family, named as Google Fonts names it, such as "PT Sans". It asks
// Google's CSS API for each weight from 100 to 900, upright and italic, and
// keeps the variants the family has. Into assets/fonts it downloads the WOFF2
// file Google serves for each subset of each, and it writes the stylesheet
// declaring them to assets/css/<name>.css.tpl, where name is the last element
// of the module's path. The stylesheet declares a subset where the site's
// fontSubsets parameter lists it, or only latin where the site sets none.
//
// A file a face declares is not downloaded where it is there already: its name
// holds the font's version. A font file the stylesheet no longer declares is
// removed.
func (r Repository) UpdateGoogleFont(ctx context.Context, family string) error {
	mod, err := modulePath(r)
	if err != nil {
		return err
	} else if mod == "" {
		return errors.New("a font module needs a go.mod")
	}

	faces, err := r.fonts.faces(ctx, family)
	if err != nil {
		return err
	}

	files := map[string]bool{}

	for i := range faces {
		if err := faces[i].place(); err != nil {
			return err
		}

		files[faces[i].file] = true

		if err := r.fonts.download(ctx, r, faces[i].url, path.Join(fontsDir, faces[i].file)); err != nil {
			return err
		}
	}

	if err := removeFontsBut(r, files); err != nil {
		return err
	}

	return writeFile(r, path.Join("assets/css", path.Base(mod)+".css.tpl"), fontStylesheet(faces))
}

// faces returns the faces of every variant of family, by subset in the order
// Google gives them, then upright before italic, then by weight.
func (api fontsAPI) faces(ctx context.Context, family string) ([]fontFace, error) {
	var variants []string

	for ital := range 2 {
		for weight := 100; weight <= 900; weight += 100 {
			v := fmt.Sprintf("%d,%d", ital, weight)

			css, err := api.stylesheet(ctx, family+":ital,wght@"+v)
			if err != nil {
				return nil, err
			} else if css != nil {
				variants = append(variants, v)
			}
		}
	}

	if len(variants) == 0 {
		return nil, fmt.Errorf("no family on Google Fonts is named %q", family)
	}

	// Asked for one weight, Google serves a file of that weight alone; asked
	// for all, as a site asks, a variable font's one file for all of them.
	css, err := api.stylesheet(ctx, family+":ital,wght@"+strings.Join(variants, ";"))
	if err != nil {
		return nil, err
	} else if css == nil {
		return nil, fmt.Errorf("the CSS API refused %s's variants %s together", family, strings.Join(variants, ";"))
	}

	faces, err := parseFontFaces(css)
	if err != nil {
		return nil, fmt.Errorf("reading what Google Fonts serves for %s: %w", family, err)
	}

	var merged []fontFace

	for _, f := range faces {
		i := slices.IndexFunc(merged, func(m fontFace) bool {
			return m.url == f.url && m.subset == f.subset && m.style == f.style
		})
		if i < 0 {
			merged = append(merged, f)
		} else {
			merged[i].weights = append(merged[i].weights, f.weights...)
		}
	}

	var subsets []string

	for _, f := range merged {
		if !slices.Contains(subsets, f.subset) {
			subsets = append(subsets, f.subset)
		}
	}

	slices.SortFunc(merged, func(a, b fontFace) int {
		return cmp.Or(
			cmp.Compare(slices.Index(subsets, a.subset), slices.Index(subsets, b.subset)),
			cmp.Compare(styleOrder(a.style), styleOrder(b.style)),
			cmp.Compare(slices.Min(a.weights), slices.Min(b.weights)),
		)
	})

	return merged, nil
}

// styleOrder puts an upright face before an italic one.
func styleOrder(style string) int {
	if style == "italic" {
		return 1
	}

	return 0
}

// stylesheet returns what Google's CSS API serves for a family and its
// variants, as the API's family parameter gives them, or nothing where the
// family has no such variant: the API answers that with 400 Bad Request.
func (api fontsAPI) stylesheet(ctx context.Context, variant string) ([]byte, error) {
	endpoint := cmp.Or(api.css, googleFontsCSS)

	body, status, err := api.fetch(ctx, endpoint+"?"+url.Values{"family": {variant}}.Encode())
	if err != nil {
		return nil, err
	}

	switch status {
	case http.StatusOK:
		return body, nil
	case http.StatusBadRequest:
		return nil, nil
	default:
		return nil, fmt.Errorf("the CSS API at %s answered %s with %d %s",
			endpoint, variant, status, http.StatusText(status))
	}
}

// parseFontFaces reads the rules of Google's CSS. It fails on a rule it does
// not know how to read rather than leave the rule out.
func parseFontFaces(css []byte) ([]fontFace, error) {
	rules := fontFaceRule.FindAllSubmatch(css, -1)
	if n := bytes.Count(css, []byte("@font-face")); n != len(rules) {
		return nil, fmt.Errorf("%d of %d rules are not a subset's @font-face", n-len(rules), n)
	}

	faces := make([]fontFace, 0, len(rules))

	for _, rule := range rules {
		d := map[string]string{}
		for _, m := range fontDescriptor.FindAllSubmatch(rule[2], -1) {
			d[string(m[1])] = string(m[2])
		}

		src := woff2Source.FindStringSubmatch(d["src"])
		if src == nil {
			return nil, fmt.Errorf("the %s rule's source %q is not one WOFF2 file", rule[1], d["src"])
		}

		weight, err := strconv.Atoi(d["font-weight"])
		if err != nil {
			return nil, fmt.Errorf("the %s rule's weight %q: %w", rule[1], d["font-weight"], err)
		}

		f := fontFace{
			family:       strings.Trim(d["font-family"], "'"),
			subset:       string(rule[1]),
			style:        d["font-style"],
			unicodeRange: d["unicode-range"],
			url:          src[1],
			weights:      []int{weight},
		}

		if f.family == "" || f.style == "" || f.unicodeRange == "" {
			return nil, fmt.Errorf("the %s rule names no family, style or unicode range", f.subset)
		}

		faces = append(faces, f)
	}

	return faces, nil
}

// place gives the face its version, as Google's path to its file names it,
// and the name of its file in assets/fonts: the family and version, as the
// path names them, then its subset, style and weights, as in
// arimo-v36-latin-italic-400-700.woff2.
func (f *fontFace) place() error {
	u, err := url.Parse(f.url)
	if err != nil {
		return err
	}

	m := googleFontPath.FindStringSubmatch(u.Path)
	if m == nil {
		return fmt.Errorf("%s is not where Google keeps a font's file", f.url)
	}

	subset := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}

		return -1
	}, f.subset)

	f.version = m[2]
	f.file = fmt.Sprintf("%s-%s-%s-%s-%s.woff2", m[1], m[2], subset, f.style, f.weightRange("-"))

	return nil
}

// weightRange is the face's weight, or its lowest and highest weight joined
// by sep.
func (f fontFace) weightRange(sep string) string {
	lo, hi := slices.Min(f.weights), slices.Max(f.weights)
	if lo == hi {
		return strconv.Itoa(lo)
	}

	return strconv.Itoa(lo) + sep + strconv.Itoa(hi)
}

// fontStylesheet is the stylesheet declaring faces, placed, with a block of
// them for each subset that a site lists in its fontSubsets parameter.
func fontStylesheet(faces []fontFace) []byte {
	var versions []string

	for _, f := range faces {
		if !slices.Contains(versions, f.version) {
			versions = append(versions, f.version)
		}
	}

	var b strings.Builder

	fmt.Fprintf(&b, "{{/* Google Fonts' %s %s, generated: do not edit. */}}\n", faces[0].family, strings.Join(versions, ", "))
	b.WriteString(`{{ $subsets := site.Params.FontSubsets | default (slice "latin") }}` + "\n")

	for i, f := range faces {
		if i == 0 || faces[i-1].subset != f.subset {
			fmt.Fprintf(&b, "\n{{ if in $subsets %q }}\n", f.subset)
		} else {
			b.WriteString("\n")
		}

		fmt.Fprintf(&b, "@font-face {\n\tfont-family: '%s';\n\tfont-style: %s;\n\tfont-weight: %s;\n"+
			"\tsrc: url('../fonts/%s') format('woff2');\n\tunicode-range: %s;\n}\n",
			f.family, f.style, f.weightRange(" "), f.file, f.unicodeRange)

		if i == len(faces)-1 || faces[i+1].subset != f.subset {
			b.WriteString("{{ end }}\n")
		}
	}

	return []byte(b.String())
}

// download writes what is at url to name, unless name is there already.
func (api fontsAPI) download(ctx context.Context, fsys afero.Fs, url, name string) error {
	if ok, err := exists(fsys, name); err != nil || ok {
		return err
	}

	body, status, err := api.fetch(ctx, url)
	if err != nil {
		return err
	} else if status != http.StatusOK {
		return fmt.Errorf("downloading %s: %d %s", url, status, http.StatusText(status))
	}

	return writeFile(fsys, name, body)
}

// fetch gets url as a browser of today, returning the body and the status.
func (api fontsAPI) fetch(ctx context.Context, url string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}

	req.Header.Set("User-Agent", browserAgent)

	client := api.client
	if client == nil {
		client = http.DefaultClient
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, 0, fmt.Errorf("reading %s: %w", url, err)
	}

	return body, resp.StatusCode, nil
}

// removeFontsBut removes the font files in assets/fonts not among keep.
func removeFontsBut(fsys afero.Fs, keep map[string]bool) error {
	entries, err := afero.ReadDir(fsys, fontsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}

	for _, e := range entries {
		if e.IsDir() || keep[e.Name()] || !fontExts[path.Ext(e.Name())] {
			continue
		}

		if err := fsys.Remove(path.Join(fontsDir, e.Name())); err != nil {
			return err
		}
	}

	return nil
}

// writeFile writes content to name, making its folder where it is missing.
func writeFile(fsys afero.Fs, name string, content []byte) error {
	if err := fsys.MkdirAll(path.Dir(name), 0o755); err != nil {
		return err
	}

	return afero.WriteFile(fsys, name, content, 0o644)
}
