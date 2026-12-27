package tmplkit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"path"
	"regexp"
	"strconv"
	"strings"
	"text/template/parse"
)

// subject is a template that takes a contract: a partial, a shortcode, or a render hook Hugo calls.
type subject struct {
	// kind is "partial", "shortcode" or "render hook".
	kind string

	// name is what the contract's first word must be, as img/alt, spotify/track or render-link.
	name string

	// hook is the kind of render hook, as link, which Hugo names after render-.
	hook string
}

// subjectOf is the subject the template file is, where it is one.
func subjectOf(file string) (subject, bool) {
	if p, ok := cutPartials(file); ok {
		return subject{kind: "partial", name: contractName(p)}, true
	}

	if p, ok := cutShortcodes(file); ok {
		return subject{kind: "shortcode", name: contractName(p)}, true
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

	// inner is the type of what a shortcode takes between its tags, where it takes anything.
	inner         string
	innerOptional bool
	innerLine     int

	// rest is the type of any parameter a shortcode takes by a name the contract does not declare, where it takes any.
	rest string

	// lines are where the contract declares each parameter.
	lines map[string]int
}

// param is the parameter of c called name, or nil.
func (c *contract) param(name string) *Param {
	for i := range c.params {
		if c.params[i].Name == name {
			return &c.params[i]
		}
	}

	return nil
}

// at is the parameter of c at position pos, or nil.
func (c *contract) at(pos int) *Param {
	for i := range c.params {
		if c.params[i].ByPosition && c.params[i].Position == pos {
			return &c.params[i]
		}
	}

	return nil
}

func (c *contract) has(name string) bool { return c.param(name) != nil }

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

	c := &contract{doc: paragraphs, lines: map[string]int{}}

	var (
		problems []contractProblem
		last     []string
		start    int
	)

	if n := len(paragraphs); n > 1 {
		c.doc, last, start = paragraphs[:n-1], paragraphs[n-1], starts[n-1]
	}

	declared := map[string]bool{}
	shortcode := s.kind == "shortcode"

	// The line of each parameter a shortcode takes by position, by its position.
	positions := map[int]int{}

	for i, line := range last {
		at := start + i
		bad := func(format string, args ...any) {
			problems = append(problems, contractProblem{at, fmt.Sprintf(format, args...)})
		}

		pos, name, typ, optional, ok := declaration(line)

		switch {
		case !ok && shortcode:
			bad(`%q declares neither "name type", "N name type" nor "inner type", each optionally followed by "optional"`, line)
		case !ok:
			bad(`%q declares neither "name type", "name type optional" nor "returns type"`, line)
		case declared[name]:
			bad("the contract declares %s twice", name)
		case !isType(typ):
			bad("the contract gives %s the type %q, which is not a type", name, typ)
		case pos >= 0 && !shortcode:
			bad("only a shortcode takes a parameter by position")
		case shortcode && (name == "." || name == "returns"):
			bad("a shortcode takes parameters and what is between its tags, and returns nothing: its contract declares no %s", name)
		case name == rest && !shortcode:
			bad("only a shortcode takes parameters by any other name")
		case name == rest && (pos >= 0 || optional):
			bad("%s is any other parameter by name: it has no position, and none is needed", rest)
		case name == rest && !shortcodeTypes[typ]:
			bad("a shortcode is given strings, numbers and bools: %s is %s, not string, bool, int, float64 or any", name, typ)
		case name == rest:
			c.rest = typ
		case shortcode && name == "inner" && pos >= 0:
			bad("inner is what is between the shortcode's tags, which it takes by no position")
		case shortcode && name == "inner":
			c.inner, c.innerOptional, c.innerLine = typ, optional, at
		case shortcode && !shortcodeTypes[typ]:
			bad("a shortcode is given strings, numbers and bools: %s is %s, not string, bool, int, float64 or any", name, typ)
		case shortcode && !shortcodeParamName.MatchString(name):
			bad("%q is no name a shortcode call can give a parameter: it starts with a letter or _ and holds letters, digits, _ and -", name)
		case shortcode && positions[pos] != 0 && pos >= 0:
			bad("the contract declares position %d twice", pos)
		case name == "returns":
			c.returns, c.returnsLine = typ, at
		case name == "." && len(c.params) > 0, name != "." && c.dot != "":
			bad("the contract declares both . and parameters by name")
		case name == ".":
			c.dot, c.dotOptional = typ, optional
		default:
			p := Param{Name: name, Type: typ, Optional: optional}
			if pos >= 0 {
				p.ByPosition, p.Position, positions[pos] = true, pos, at
			}

			c.params, c.lines[name] = append(c.params, p), at
		}

		declared[name] = true
	}

	// A call gives the parameters it takes by position in order, leaving out only those at the end.
	optionalBefore := false

	for pos := range len(positions) {
		p := c.at(pos)
		if p == nil {
			problems = append(problems, contractProblem{start, fmt.Sprintf("the contract declares no position %d, but a later one: positions count from 0 without a gap", pos)})
			break
		}

		if optionalBefore && !p.Optional {
			problems = append(problems, contractProblem{positions[pos], p.Name + " comes by position after an optional parameter, so it must be optional too"})
		}

		optionalBefore = optionalBefore || p.Optional
	}

	// Hugo gives a render hook its dot, and takes nothing back.
	if want := hugoHooks[s.hook]; s.hook != "" && (c.dot != want || c.dotOptional || c.returns != "") {
		problems = append(problems, contractProblem{first, fmt.Sprintf("%s takes only the dot Hugo gives it: its contract declares . %s and nothing else", s.name, want)})
	}

	return c, problems
}

// declaration splits "name type", "name type optional" or "returns type",
// and "N name type" or "N name type optional", where N is the position of a
// parameter a shortcode takes by position too; pos is -1 where none is given.
func declaration(line string) (pos int, name, typ string, optional, ok bool) {
	f := strings.Fields(line)

	pos = -1
	if n, err := strconv.Atoi(f[0]); err == nil && n >= 0 && len(f) > 2 && f[0] == strconv.Itoa(n) {
		pos, f = n, f[1:]
	}

	switch {
	case len(f) == 2:
		return pos, f[0], f[1], false, true
	case len(f) == 3 && f[0] != "returns" && f[2] == "optional":
		return pos, f[0], f[1], true, true
	}

	return -1, "", "", false, false
}

// rest is the name a shortcode's contract declares every other parameter by name under, as "... string" for a
// shortcode that writes whatever attributes a call gives it.
const rest = "..."

// shortcodeTypes are what a shortcode call gives a parameter: Hugo makes a
// quoted value a string, and true, false and numbers written out a bool, an
// int or a float64.
var shortcodeTypes = map[string]bool{"string": true, "bool": true, "int": true, "float64": true, "any": true}

// shortcodeParamName is a name a call can give a parameter, as Hugo reads one.
var shortcodeParamName = regexp.MustCompile(`^[\p{L}_][\p{L}\p{N}_-]*$`)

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
