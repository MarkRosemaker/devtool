package tmplkit

import (
	"bytes"
	"cmp"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/template/parse"
	"unicode"
)

// Reference documents a module's partials, shortcodes and render hooks by
// their contracts, as go doc documents a package by its doc comments.
type Reference struct {
	// Module is the module's path.
	Module    string
	Templates []Template
}

// Template is a partial, shortcode or render hook, as its contract documents it.
type Template struct {
	// File is the template's path in the module's layouts.
	File string

	// Kind is "partial", "shortcode" or "render hook".
	Kind string

	// Name is what the contract's first word must be, as img/alt, spotify/track or render-link.
	Name string

	// Doc is what the contract says before it declares, its paragraphs
	// apart by a blank line; empty where the template has no contract.
	Doc string

	// Contract is whether the template starts with its contract.
	Contract bool

	// Dot is the type of the one value the template takes, where it takes no parameters by name.
	Dot         string
	DotOptional bool
	Params      []Param

	// Returns is the type the template returns, where it returns.
	Returns string

	// Rest is the type of any other parameter a shortcode takes by name, where it takes any.
	Rest string

	// Inner is the type of what a shortcode takes between its tags, where it takes anything.
	Inner         string
	InnerOptional bool
}

// Param is a parameter a partial takes by name, in a dict, or a shortcode
// takes by name, or by position too where ByPosition.
type Param struct {
	Name     string
	Type     string
	Optional bool

	// Position counts from 0, as .Get 0 does.
	ByPosition bool
	Position   int
}

// Doc reads the contract of each of mod's partials, shortcodes and render
// hooks: partials by name, then shortcodes, then render hooks. It reads what
// a contract declares as [Vet] does, leaving out a line Vet reports. A
// template that does not parse is an error.
func Doc(mod Module) (Reference, error) {
	ref := Reference{Module: mod.Path}

	err := walkTemplates(mod, func(name string, src []byte, trees map[string]*parse.Tree) {
		s, ok := subjectOf(name)
		if !ok {
			return
		}

		t := Template{File: name, Kind: s.kind, Name: s.name}

		if c, _ := readContract(s, trees[name].Root, src); c != nil {
			paragraphs := make([]string, len(c.doc))
			for i, lines := range c.doc {
				paragraphs[i] = strings.Join(lines, "\n")
			}

			t.Contract, t.Doc = true, strings.Join(paragraphs, "\n\n")
			t.Dot, t.DotOptional, t.Params, t.Returns = c.dot, c.dotOptional, c.params, c.returns
			t.Inner, t.InnerOptional, t.Rest = c.inner, c.innerOptional, c.rest
		}

		ref.Templates = append(ref.Templates, t)
	})
	if err != nil {
		return Reference{}, err
	}

	order := func(kind string) int {
		return slices.IndexFunc(sections, func(s section) bool { return s.kind == kind })
	}

	slices.SortStableFunc(ref.Templates, func(a, b Template) int {
		return cmp.Or(cmp.Compare(order(a.Kind), order(b.Kind)), strings.Compare(a.Name, b.Name), strings.Compare(a.File, b.File))
	})

	return ref, nil
}

// section is a kind of template a reference has a section for, and its heading.
type section struct{ kind, title string }

// sections are in the order the reference has them.
var sections = []section{
	{"partial", "Partials"},
	{"shortcode", "Shortcodes"},
	{"render hook", "Render hooks"},
}

// Markdown is r as Markdown, for a file in dir, a folder of the module such
// as docs: for partials, shortcodes and then render hooks, an index, then
// each one with what its contract says and declares and a link to its file
// in the module's layouts folder. Its anchors are those GitHub gives its
// headings.
func (r Reference) Markdown(dir string) []byte {
	var b bytes.Buffer

	fmt.Fprintf(&b, "# Reference\n\nThe partials, shortcodes and render hooks of `%s`, as their contracts document them.\n", r.Module)

	if len(r.Templates) == 0 {
		b.WriteString("\nIt has none.\n")
		return b.Bytes()
	}

	// GitHub's anchors, in the order of the headings.
	anchors := map[*Template]string{}
	seen := map[string]int{}
	anchor := func(heading string) string {
		slug := strings.Map(func(r rune) rune {
			switch {
			case r == ' ':
				return '-'
			case r == '-', r == '_', unicode.IsLetter(r), unicode.IsDigit(r), unicode.IsMark(r):
				return unicode.ToLower(r)
			}

			return -1
		}, heading)

		n := seen[slug]
		seen[slug]++

		if n > 0 {
			return slug + "-" + strconv.Itoa(n)
		}

		return slug
	}

	anchor("Reference")

	for _, sec := range sections {
		anchor(sec.title)

		for i := range r.Templates {
			if t := &r.Templates[i]; t.Kind == sec.kind {
				anchors[t] = anchor(t.Name)
			}
		}
	}

	up := ""
	if d := path.Clean(dir); d != "." {
		up = strings.Repeat("../", strings.Count(d, "/")+1)
	}

	for _, sec := range sections {
		var ts []*Template

		for i := range r.Templates {
			if t := &r.Templates[i]; t.Kind == sec.kind {
				ts = append(ts, t)
			}
		}

		if len(ts) == 0 {
			continue
		}

		fmt.Fprintf(&b, "\n## %s\n\n", sec.title)

		for _, t := range ts {
			fmt.Fprintf(&b, "- [%s](#%s)%s\n", escapeText(t.Name), anchors[t], synopsis(t.Doc))
		}

		for _, t := range ts {
			fmt.Fprintf(&b, "\n### %s\n", escapeText(t.Name))

			if t.Doc != "" {
				b.WriteString("\n")

				for line := range strings.SplitSeq(t.Doc, "\n") {
					b.WriteString(escapeLine(line) + "\n")
				}
			}

			b.WriteString(declares(t))

			file := path.Join("layouts", t.File)
			fmt.Fprintf(&b, "\nDefined in [`%s`](%s).\n", file, (&url.URL{Path: up + file}).String())
		}
	}

	return b.Bytes()
}

// declares is what t's contract declares, in Markdown, as a paragraph or a
// table, each after a blank line.
func declares(t *Template) string {
	var b strings.Builder

	switch {
	case !t.Contract:
		return "\nIt has no contract.\n"
	case t.Dot != "" && t.DotOptional:
		fmt.Fprintf(&b, "\nTakes `%s` as its dot, or nothing.\n", t.Dot)
	case t.Dot != "":
		fmt.Fprintf(&b, "\nTakes `%s` as its dot.\n", t.Dot)
	case len(t.Params) > 0:
		b.WriteString(params(t.Params))
	case t.Inner == "" && t.Rest == "":
		b.WriteString("\nTakes nothing.\n")
	}

	if t.Rest != "" {
		fmt.Fprintf(&b, "\nTakes any other parameter by name, as `%s`.\n", t.Rest)
	}

	switch {
	case t.Inner != "" && t.InnerOptional:
		fmt.Fprintf(&b, "\nTakes `%s` between its tags, or nothing.\n", t.Inner)
	case t.Inner != "":
		fmt.Fprintf(&b, "\nTakes `%s` between its tags.\n", t.Inner)
	}

	if t.Returns != "" {
		fmt.Fprintf(&b, "\nReturns `%s`.\n", t.Returns)
	}

	return b.String()
}

// params is a table of ps, with a column for their positions where any has one.
func params(ps []Param) string {
	positions := slices.ContainsFunc(ps, func(p Param) bool { return p.ByPosition })

	var b strings.Builder

	if positions {
		b.WriteString("\n| Parameter | Position | Type |\n| --- | --- | --- |\n")
	} else {
		b.WriteString("\n| Parameter | Type |\n| --- | --- |\n")
	}

	for _, p := range ps {
		typ := "`" + p.Type + "`"
		if p.Optional {
			typ += ", optional"
		}

		switch {
		case p.ByPosition:
			fmt.Fprintf(&b, "| `%s` | %d | %s |\n", p.Name, p.Position, typ)
		case positions:
			fmt.Fprintf(&b, "| `%s` | | %s |\n", p.Name, typ)
		default:
			fmt.Fprintf(&b, "| `%s` | %s |\n", p.Name, typ)
		}
	}

	return b.String()
}

// synopsis is the first sentence of doc after its first word, the
// template's name, which the index links instead.
func synopsis(doc string) string {
	first, _, _ := strings.Cut(doc, "\n\n")
	first = strings.Join(strings.Fields(first), " ")

	if i := strings.Index(first+" ", ". "); i >= 0 {
		first = first[:i+1]
	}

	_, rest, ok := strings.Cut(first, " ")
	if !ok {
		return ""
	}

	return " " + escapeText(rest)
}

// escapeText escapes s so that Markdown renders it as it is, but a URL,
// which GitHub links.
func escapeText(s string) string {
	words := strings.Split(s, " ")
	for i, w := range words {
		if !strings.Contains(w, "://") {
			words[i] = escapeWord(w)
		}
	}

	return strings.Join(words, " ")
}

// escapeWord escapes what Markdown reads as markup in a word. An underscore
// between two letters or digits, as in body_class, is none.
func escapeWord(w string) string {
	var b strings.Builder

	rs := []rune(w)
	for i, r := range rs {
		if strings.ContainsRune("\\`*_[]<>&", r) && (r != '_' || i == 0 || i == len(rs)-1 || !alnum(rs[i-1]) || !alnum(rs[i+1])) {
			b.WriteByte('\\')
		}

		b.WriteRune(r)
	}

	return b.String()
}

func alnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// blockStart is how a line starts that Markdown would read as a heading, a
// list item, a rule, a fence or the underline of a heading.
var blockStart = regexp.MustCompile(`^(?:[#+=~-]|\d+[.)](?: |$))`)

// escapeLine escapes a line of text so that Markdown renders it as it is.
func escapeLine(line string) string {
	line = escapeText(line)

	if m := blockStart.FindString(line); m != "" {
		if i := strings.IndexAny(m, ".)"); i > 0 {
			return line[:i] + `\` + line[i:]
		}

		return `\` + line
	}

	return line
}
