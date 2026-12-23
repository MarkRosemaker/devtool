package tmplkit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"path"
	"strings"
	"text/template/parse"
)

// subject is a template that takes a contract: a partial, or a render hook Hugo calls.
type subject struct {
	// kind is "partial" or "render hook".
	kind string

	// name is what the contract's first word must be, as img/alt or render-link.
	name string

	// hook is the kind of render hook, as link, which Hugo names after render-.
	hook string
}

// subjectOf is the subject the template file is, where it is one.
func subjectOf(file string) (subject, bool) {
	if p, ok := cutPartials(file); ok {
		return subject{kind: "partial", name: contractName(p)}, true
	}

	dir, base := path.Split(file)
	if path.Base(dir) != "_markup" {
		return subject{}, false
	}

	name := contractName(base)

	hook, ok := strings.CutPrefix(name, "render-")
	hook, _, _ = strings.Cut(hook, "-")

	if _, known := hugoHooks[hook]; !ok || !known {
		return subject{}, false
	}

	return subject{kind: "render hook", name: name, hook: hook}, true
}

// contractName is p up to the first dot of its file name, as a contract names it.
func contractName(p string) string {
	dir, base := path.Split(p)
	id, _, _ := strings.Cut(base, ".")

	return dir + id
}

// leadingComment is the comment root starts with, after whitespace, if it starts with one.
func leadingComment(root *parse.ListNode) *parse.CommentNode {
	for _, n := range root.Nodes {
		if text, ok := n.(*parse.TextNode); ok && strings.TrimSpace(string(text.Text)) == "" {
			continue
		}

		c, _ := n.(*parse.CommentNode)

		return c
	}

	return nil
}

// commentText is a comment without its markers.
func commentText(c *parse.CommentNode) string {
	return strings.TrimSuffix(strings.TrimPrefix(c.Text, "/*"), "*/")
}

// names is whether a comment's first word names s, as a contract's does.
func (s subject) names(comment string) bool {
	words := strings.Fields(comment)
	return len(words) > 0 && strings.EqualFold(contractName(words[0]), s.name)
}

// contract is what a partial's leading comment declares it takes and returns.
type contract struct {
	// doc is what the contract says before it declares, a slice of lines to a paragraph.
	doc [][]string

	// dot is the type of the one value the partial takes, where it takes no parameters by name.
	dot         string
	dotOptional bool
	params      []Param
	returns     string

	// returnsLine is the line that declares returns.
	returnsLine int
}

func (c *contract) has(name string) bool {
	for _, p := range c.params {
		if p.Name == name {
			return true
		}
	}

	return false
}

// contractProblem is a line of a contract that Vet cannot read.
type contractProblem struct {
	line    int
	message string
}

// readContract reads the contract of s from the comment that starts root,
// parsed from src, if there is one: a comment whose first word names s. Its
// last paragraph, where it has more than one, declares.
func readContract(s subject, root *parse.ListNode, src []byte) (*contract, []contractProblem) {
	comment := leadingComment(root)
	if comment == nil || !s.names(commentText(comment)) {
		return nil, nil
	}

	text := commentText(comment)

	// The paragraphs, a slice of lines each, and the line each starts on.
	var (
		paragraphs [][]string
		starts     []int
		blank      = true
	)

	first := 1 + strings.Count(string(src[:comment.Pos]), "\n")

	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			blank = true
			continue
		}

		if blank {
			paragraphs, starts, blank = append(paragraphs, nil), append(starts, first+i), false
		}

		paragraphs[len(paragraphs)-1] = append(paragraphs[len(paragraphs)-1], line)
	}

	c := &contract{doc: paragraphs}

	var (
		problems []contractProblem
		last     []string
		start    int
	)

	if n := len(paragraphs); n > 1 {
		c.doc, last, start = paragraphs[:n-1], paragraphs[n-1], starts[n-1]
	}

	declared := map[string]bool{}

	for i, line := range last {
		at := start + i
		bad := func(format string, args ...any) {
			problems = append(problems, contractProblem{at, fmt.Sprintf(format, args...)})
		}

		name, typ, optional, ok := declaration(line)

		switch {
		case !ok:
			bad(`%q declares neither "name type", "name type optional" nor "returns type"`, line)
		case declared[name]:
			bad("the contract declares %s twice", name)
		case !isType(typ):
			bad("the contract gives %s the type %q, which is not a type", name, typ)
		case name == "returns":
			c.returns, c.returnsLine = typ, at
		case name == "." && len(c.params) > 0, name != "." && c.dot != "":
			bad("the contract declares both . and parameters by name")
		case name == ".":
			c.dot, c.dotOptional = typ, optional
		default:
			c.params = append(c.params, Param{Name: name, Type: typ, Optional: optional})
		}

		declared[name] = true
	}

	// Hugo gives a render hook its dot, and takes nothing back.
	if want := hugoHooks[s.hook]; s.hook != "" && (c.dot != want || c.dotOptional || c.returns != "") {
		problems = append(problems, contractProblem{first, fmt.Sprintf("%s takes only the dot Hugo gives it: its contract declares . %s and nothing else", s.name, want)})
	}

	return c, problems
}

// declaration splits "name type", "name type optional" or "returns type".
func declaration(line string) (name, typ string, optional, ok bool) {
	f := strings.Fields(line)

	switch {
	case len(f) == 2:
		return f[0], f[1], false, true
	case len(f) == 3 && f[0] != "returns" && f[2] == "optional":
		return f[0], f[1], true, true
	}

	return "", "", false, false
}

// predeclared are Go's predeclared types.
var predeclared = map[string]bool{
	"any": true, "bool": true, "byte": true, "complex64": true, "complex128": true, "error": true,
	"float32": true, "float64": true, "int": true, "int8": true, "int16": true, "int32": true,
	"int64": true, "rune": true, "string": true, "uint": true, "uint8": true, "uint16": true,
	"uint32": true, "uint64": true, "uintptr": true,
}

// isType is whether s is a Go type: predeclared, from a package, or a slice, map or pointer of those.
func isType(s string) bool {
	expr, err := parser.ParseExpr(s)
	if err != nil {
		return false
	}

	var ok func(e ast.Expr) bool

	ok = func(e ast.Expr) bool {
		switch e := e.(type) {
		case *ast.Ident:
			return predeclared[e.Name]
		case *ast.SelectorExpr:
			_, pkg := e.X.(*ast.Ident)
			return pkg
		case *ast.ArrayType:
			return e.Len == nil && ok(e.Elt)
		case *ast.MapType:
			return ok(e.Key) && ok(e.Value)
		case *ast.StarExpr:
			return ok(e.X)
		}

		return false
	}

	return ok(expr)
}
