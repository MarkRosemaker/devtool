package tmplkit

import (
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"
)

var (
	trailingSpace = regexp.MustCompile(`[ \t]+\n`)
	blankLines    = regexp.MustCompile(`\n{3,}`)
	leadingBlank  = regexp.MustCompile(`^\n{2,}`)
	trailingBlank = regexp.MustCompile(`\n{2,}([ \t]*)$`)
)

// tidy returns out, a template in a file named name, without the whitespace
// gotmplfmt leaves that HTML and XML render as any other: whitespace at the
// end of a line, more than one blank line in a row, and a blank line right
// inside a block. Text that renders verbatim, and a template that does not
// parse, are left as they are.
func tidy(name string, out []byte) []byte {
	if !markup(name) {
		return out
	}

	trees, err := parseTemplate(name, out, 0)
	if err != nil {
		return out
	}

	t := &tidier{}

	for _, n := range slices.Sorted(maps.Keys(trees)) {
		t.html = html{}
		t.list(trees[n].Root, n != name)
	}

	slices.SortFunc(t.edits, func(a, b edit) int { return b.start - a.start })

	out = slices.Clone(out)
	for _, e := range t.edits {
		out = slices.Replace(out, e.start, e.end, []byte(e.text)...)
	}

	return out
}

// edit replaces the text node from start to end with text.
type edit struct {
	start, end int
	text       string
}

// tidier collects the edits tidy makes, following the HTML through the
// text nodes in the order they render.
type tidier struct {
	html  html
	edits []edit
}

// list tidies the text nodes of a list, which is the body of a block, such
// as an if or a define, where block is true.
func (t *tidier) list(l *parse.ListNode, block bool) {
	if l == nil {
		return
	}

	for i, n := range l.Nodes {
		switch n := n.(type) {
		case *parse.TextNode:
			t.text(n, block && i == 0, block && i == len(l.Nodes)-1)
		case *parse.IfNode:
			t.branch(&n.BranchNode)
		case *parse.RangeNode:
			t.branch(&n.BranchNode)
		case *parse.WithNode:
			t.branch(&n.BranchNode)
		}
	}
}

func (t *tidier) branch(b *parse.BranchNode) {
	before := t.html
	t.list(b.List, true)
	after := t.html
	t.html = before
	t.list(b.ElseList, true)
	t.html = after
}

// text tidies a text node: opens and closes say whether it starts or ends
// the body of a block.
func (t *tidier) text(n *parse.TextNode, opens, closes bool) {
	text := string(n.Text)
	segs := t.html.split(text)

	for k := range segs {
		s := &segs[k]
		if s.verbatim {
			continue
		}

		s.text = trailingSpace.ReplaceAllString(s.text, "\n")
		s.text = blankLines.ReplaceAllString(s.text, "\n\n")

		if opens {
			s.text = leadingBlank.ReplaceAllString(s.text, "\n")
		}

		if closes {
			s.text = trailingBlank.ReplaceAllString(s.text, "\n$1")
		}
	}

	var b strings.Builder
	for _, s := range segs {
		b.WriteString(s.text)
	}

	if tidied := b.String(); tidied != text {
		t.edits = append(t.edits, edit{start: int(n.Pos), end: int(n.Pos) + len(text), text: tidied})
	}
}
