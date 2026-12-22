package tmplkit

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/template/parse"
)

// rounds caps how often Format formats again after adding trim markers.
const rounds = 8

// Formats reports whether Format formats a file named name: one with an
// extension gotmplfmt formats when it walks a directory.
func Formats(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm", ".xml", ".svg", ".rss", ".atom", ".gotmpl", ".txt":
		return true
	default:
		return false
	}
}

// markup reports whether a file named name renders HTML or XML, where a run
// of whitespace between words renders as any other.
func markup(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".html", ".htm", ".xml", ".svg", ".rss", ".atom":
		return true
	default:
		return false
	}
}

// Format formats src, the template in a file named name, with the gotmplfmt
// on PATH, and returns a template that renders what src renders.
//
// gotmplfmt moves actions onto lines of their own, and the newline and
// indentation it puts beside an action are rendered. Format trims those away
// with a trim marker, {{- or -}}, on that action, and formats again. In HTML
// and XML, outside pre, textarea, script and style, one run of whitespace
// between words may stand for another, so there Format also removes the
// whitespace at the end of a line, more than one blank line in a row, and a
// blank line right inside a block. Any other change to what the template
// renders is an *OutputError.
//
// It returns src as it is for a name that Formats does not take.
func Format(ctx context.Context, name string, src []byte) ([]byte, error) {
	return format(ctx, name, src, gotmplfmt)
}

// format is Format, formatting with formatter.
func format(ctx context.Context, name string, src []byte, formatter func(context.Context, []byte) ([]byte, error)) ([]byte, error) {
	if !Formats(name) {
		return src, nil
	}

	want, err := parseTemplate(name, src, 0)
	if err != nil {
		return nil, err
	}

	out := src

	for range rounds {
		if out, err = formatter(ctx, out); err != nil {
			return nil, err
		}

		out = tidy(name, out)

		got, err := parseTemplate(name, out, 0)
		if err != nil {
			return nil, fmt.Errorf("gotmplfmt wrote a template that does not parse: %w", err)
		}

		c := &comparer{src: src, out: out, markup: markup(name)}
		c.trees(want, got)

		if len(c.trims) > 0 {
			out = addTrims(out, c.trims)

			continue
		}

		if c.err != nil {
			c.err.Name = name

			return nil, c.err
		}

		return out, nil
	}

	return nil, fmt.Errorf("%s: gotmplfmt still adds whitespace after %d rounds of trim markers", name, rounds)
}

// parseTemplate parses src as text/template does, without asking which
// functions exist, into its templates by name. mode adds to that, as
// parse.ParseComments keeps the comments.
func parseTemplate(name string, src []byte, mode parse.Mode) (map[string]*parse.Tree, error) {
	t := parse.New(name)
	t.Mode = parse.SkipFuncCheck | mode
	trees := map[string]*parse.Tree{}

	if _, err := t.Parse(string(src), "", "", trees); err != nil {
		return nil, err
	}

	return trees, nil
}

// gotmplfmt formats src with the gotmplfmt on PATH.
func gotmplfmt(ctx context.Context, src []byte) ([]byte, error) {
	var stdout, stderr bytes.Buffer

	cmd := exec.CommandContext(ctx, "gotmplfmt")
	cmd.Stdin = bytes.NewReader(src)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("gotmplfmt: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}

	return stdout.Bytes(), nil
}

// trim is a trim marker to add to the delimiter at pos: {{- where pos is
// the start of {{, or -}} where it is the end of }}.
type trim struct {
	pos  int
	left bool
}

// addTrims returns src with the trim markers added.
func addTrims(src []byte, trims []trim) []byte {
	slices.SortFunc(trims, func(a, b trim) int { return b.pos - a.pos })
	trims = slices.Compact(trims)

	out := slices.Clone(src)

	for _, t := range trims {
		if t.left {
			marker := "- "
			if isSpace(out[t.pos+2]) {
				marker = "-"
			}

			out = slices.Insert(out, t.pos+2, []byte(marker)...)

			continue
		}

		marker := " -"
		if isSpace(out[t.pos-3]) {
			marker = "-"
		}

		out = slices.Insert(out, t.pos-2, []byte(marker)...)
	}

	return out
}
