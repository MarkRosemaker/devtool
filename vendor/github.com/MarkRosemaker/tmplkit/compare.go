package tmplkit

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"
)

// space holds the bytes a trim marker trims, which are those HTML collapses.
const space = " \t\r\n"

func isSpace(b byte) bool { return strings.IndexByte(space, b) >= 0 }

// OutputError reports a template that formatting would make render
// differently, in a way no trim marker undoes.
type OutputError struct {
	Name string
	Line int // where the change starts, in the template as it was

	// Before and After are the rendered text around the change, as it was
	// and as it would be, or the actions that differ.
	Before, After string
}

func (e *OutputError) Error() string {
	return fmt.Sprintf("%s:%d: formatting would render %q as %q", e.Name, e.Line, e.Before, e.After)
}

// run is a text node, or the place of one that the other template lacks.
type run struct {
	text       string
	start, end int // offsets in the source
}

// item is one element of a list as it renders: a run or another node.
type item struct {
	run  *run
	node parse.Node
}

func (i item) pos() int {
	if i.run != nil {
		return i.run.start
	}

	return int(i.node.Position())
}

// items returns what list renders, in order. Two runs follow each other
// where a comment, which renders nothing, stood between them.
func items(list *parse.ListNode) []item {
	if list == nil {
		return nil
	}

	out := make([]item, len(list.Nodes))

	for i, n := range list.Nodes {
		if t, ok := n.(*parse.TextNode); ok {
			out[i].run = &run{text: string(t.Text), start: int(t.Pos), end: int(t.Pos) + len(t.Text)}
		} else {
			out[i].node = n
		}
	}

	return out
}

// comparer compares a template as it was, src, with gotmplfmt's output, out,
// and collects the trim markers that would make out render as src does, or
// the first change that none would undo.
type comparer struct {
	src, out []byte
	markup   bool
	html     html

	trims []trim
	err   *OutputError
}

func (c *comparer) fail(pos int, before, after string) {
	if c.err == nil {
		c.err = &OutputError{Line: 1 + bytes.Count(c.src[:pos], []byte("\n")), Before: before, After: after}
	}
}

func (c *comparer) trees(want, got map[string]*parse.Tree) {
	names := slices.Collect(maps.Keys(want))
	for name := range got {
		if want[name] == nil {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	for _, name := range names {
		w, g := want[name], got[name]

		switch {
		case g == nil:
			c.fail(int(w.Root.Pos), fmt.Sprintf("{{define %q}}", name), "")
		case w == nil:
			c.fail(0, "", fmt.Sprintf("{{define %q}}", name))
		default:
			c.html = html{}
			c.list(w.Root, g.Root, int(w.Root.Pos))
		}
	}
}

// list compares two lists of nodes; pos is where want starts, or the node
// it belongs to where it is empty.
func (c *comparer) list(want, got *parse.ListNode, pos int) {
	x, y := items(want), items(got)

	for i, j := 0, 0; i < len(x) || j < len(y); {
		if i < len(x) {
			pos = x[i].pos()
		}

		switch {
		case i < len(x) && j < len(y) && x[i].run != nil && y[j].run != nil:
			c.text(x[i].run, y[j].run)
			i, j = i+1, j+1
		case j < len(y) && y[j].run != nil:
			c.text(&run{start: pos, end: pos}, y[j].run)
			j++
		case i < len(x) && x[i].run != nil:
			c.text(x[i].run, &run{})
			i++
		case i < len(x) && j < len(y):
			c.node(x[i].node, y[j].node)
			i, j = i+1, j+1
		case i < len(x):
			c.fail(pos, x[i].node.String(), "")

			return
		default:
			c.fail(pos, "", y[j].node.String())

			return
		}
	}
}

func (c *comparer) node(want, got parse.Node) {
	if want.Type() != got.Type() {
		c.fail(int(want.Position()), want.String(), got.String())

		return
	}

	var x, y *parse.BranchNode

	switch n := want.(type) {
	case *parse.IfNode:
		x, y = &n.BranchNode, &got.(*parse.IfNode).BranchNode
	case *parse.RangeNode:
		x, y = &n.BranchNode, &got.(*parse.RangeNode).BranchNode
	case *parse.WithNode:
		x, y = &n.BranchNode, &got.(*parse.WithNode).BranchNode
	default:
		if want.String() != got.String() {
			c.fail(int(want.Position()), want.String(), got.String())
		}

		return
	}

	if x.Pipe.String() != y.Pipe.String() {
		c.fail(int(x.Position()), x.Pipe.String(), y.Pipe.String())

		return
	}

	before := c.html
	c.list(x.List, y.List, int(x.Position()))
	after := c.html
	c.html = before
	c.list(x.ElseList, y.ElseList, int(x.Position()))
	c.html = after
}

// text compares a run as it was with the run gotmplfmt wrote in its place.
// Either may be empty: a run gotmplfmt added or removed.
func (c *comparer) text(want, got *run) {
	hw, hg := c.html, c.html
	x, y := c.split(&hw, want.text), c.split(&hg, got.text)
	c.html = hw

	if len(x) != len(y) {
		c.mismatch(want, got, x, y)

		return
	}

	var lead, trail bool

	for k := range x {
		l, t, ok := sameText(x[k], y[k])
		if !ok || l && k > 0 || t && k < len(x)-1 {
			c.mismatch(want, got, x, y)

			return
		}

		lead, trail = lead || l, trail || t
	}

	// A run starts right after an action's }} and ends right before the next
	// one's {{, unless it starts or ends the template.
	first, last := got.start == 0, got.end == len(c.out)

	// Either marker trims whitespace alone: the next action's, unless none follows.
	if lead && trail && strings.Trim(got.text, space) == "" {
		if last {
			trail = false
		} else {
			lead = false
		}
	}

	if lead && first || trail && last {
		c.mismatch(want, got, x, y)

		return
	}

	if lead {
		c.trims = append(c.trims, trim{pos: got.start})
	}

	if trail {
		c.trims = append(c.trims, trim{pos: got.end, left: true})
	}
}

// mismatch fails with the part of the two runs, cut into x and y, that
// renders differently, and some context.
func (c *comparer) mismatch(want, got *run, x, y []segment) {
	const (
		context = 20
		longest = 80
	)

	a, b := want.text, got.text

	p, q, ok := firstChange(x, y)
	if !ok {
		// Only whitespace at an end differs, which no trim marker can undo there.
		p, q = 0, 0
		for p < len(a) && p < len(b) && a[p] == b[p] {
			p, q = p+1, q+1
		}
	}

	s := 0
	for s < len(a)-p && s < len(b)-q && a[len(a)-1-s] == b[len(b)-1-s] {
		s++
	}

	around := func(text string, at int) string {
		return text[max(0, at-context):min(len(text), len(text)-s+context, at+longest)]
	}

	c.fail(want.start+p, around(a, p), around(b, q))
}

// firstChange returns where want and got first render differently, as
// offsets in the text of each. It passes over whitespace that renders alike,
// and over whitespace got adds at either end, which a trim marker undoes. ok
// is false where they differ in no more than that.
func firstChange(want, got []segment) (p, q int, ok bool) {
	for k := range min(len(want), len(got)) {
		a, b := want[k].text, got[k].text
		i, j := 0, 0

		if k == 0 && !startsSpace(a) {
			j = spaces(b)
		}

		for i < len(a) && j < len(b) {
			if !want[k].verbatim && isSpace(a[i]) && isSpace(b[j]) {
				i, j = i+spaces(a[i:]), j+spaces(b[j:])

				continue
			}

			if a[i] != b[j] {
				return p + i, q + j, true
			}

			i, j = i+1, j+1
		}

		if k == len(want)-1 && k == len(got)-1 && !endsSpace(a) {
			j += spaces(b[j:])
		}

		if i < len(a) || j < len(b) {
			return p + i, q + j, true
		}

		p, q = p+len(a), q+len(b)
	}

	return p, q, len(want) != len(got)
}

// spaces is how much whitespace s starts with.
func spaces(s string) int { return len(s) - len(strings.TrimLeft(s, space)) }

// segment is part of a run: verbatim where it is the content of pre,
// textarea, script or style, or where the template renders no markup.
type segment struct {
	text     string
	verbatim bool
}

func (c *comparer) split(h *html, text string) []segment {
	if !c.markup {
		return []segment{{text: text, verbatim: true}}
	}

	return h.split(text)
}

// sameText reports whether got renders as want, once whitespace gotmplfmt
// put at either end where want has none is trimmed: lead and trail say
// whether that is needed.
func sameText(want, got segment) (lead, trail, ok bool) {
	a, b := want.text, got.text
	lead = !startsSpace(a) && startsSpace(b)
	trail = !endsSpace(a) && endsSpace(b)

	if lead {
		b = strings.TrimLeft(b, space)
	}

	if trail {
		b = strings.TrimRight(b, space)
	}

	if want.verbatim {
		return lead, trail, a == b
	}

	return lead, trail, startsSpace(a) == startsSpace(b) && endsSpace(a) == endsSpace(b) &&
		slices.Equal(fields(a), fields(b))
}

func startsSpace(s string) bool { return s != "" && isSpace(s[0]) }

func endsSpace(s string) bool { return s != "" && isSpace(s[len(s)-1]) }

func fields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r < 0x80 && isSpace(byte(r)) })
}

var verbatimStart = regexp.MustCompile(`(?i)<(pre|textarea|script|style)\b`)

// html follows text through an HTML document as far as whether it is the
// content of an element that renders its whitespace verbatim.
type html struct {
	element string // the element whose content the text is in, or ""
	inTag   bool   // in that element's start tag
}

// split cuts text where content that renders verbatim starts and ends.
func (h *html) split(text string) []segment {
	var segs []segment

	for {
		switch {
		case h.element == "":
			loc := verbatimStart.FindStringSubmatchIndex(text)
			if loc == nil {
				return append(segs, segment{text: text})
			}

			h.element, h.inTag = strings.ToLower(text[loc[2]:loc[3]]), true
			segs = append(segs, segment{text: text[:loc[1]]})
			text = text[loc[1]:]
		case h.inTag:
			i := strings.IndexByte(text, '>')
			if i < 0 {
				return append(segs, segment{text: text})
			}

			h.inTag = false

			segs = append(segs, segment{text: text[:i+1]})
			text = text[i+1:]
		default:
			i := indexFold(text, "</"+h.element)
			if i < 0 {
				return append(segs, segment{text: text, verbatim: true})
			}

			h.element = ""

			segs = append(segs, segment{text: text[:i], verbatim: true})
			text = text[i:]
		}
	}
}

// indexFold returns the index of the first instance of the ASCII string sub
// in s, in any case, or -1.
func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}

	return -1
}
