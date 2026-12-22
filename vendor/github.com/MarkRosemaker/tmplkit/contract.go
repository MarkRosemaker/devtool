package tmplkit

import (
	"fmt"
	"go/ast"
	"go/parser"
	"strings"
	"text/template/parse"
)

// contract is what a partial's leading comment declares it takes and returns.
type contract struct {
	// dot is the type of the one value the partial takes, where it takes no parameters by name.
	dot         string
	dotOptional bool
	params      []param
	returns     string

	// returnsLine is the line that declares returns.
	returnsLine int
}

type param struct {
	name     string
	typ      string
	optional bool
}

func (c *contract) has(name string) bool {
	for _, p := range c.params {
		if p.name == name {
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

// readContract reads the contract of the partial key from the comment that
// starts root, parsed from src, if there is one: a comment whose first word
// names the partial. Its last paragraph, where it has more than one, declares.
func readContract(key string, root *parse.ListNode, src []byte) (*contract, []contractProblem) {
	var comment *parse.CommentNode

	for _, n := range root.Nodes {
		if text, ok := n.(*parse.TextNode); ok && strings.TrimSpace(string(text.Text)) == "" {
			continue
		}

		comment, _ = n.(*parse.CommentNode)

		break
	}

	if comment == nil {
		return nil, nil
	}

	text := strings.TrimSuffix(strings.TrimPrefix(comment.Text, "/*"), "*/")
	if words := strings.Fields(text); len(words) == 0 || partialKey(words[0]) != key {
		return nil, nil
	}

	// The last paragraph, with the line it starts on, and how many there are.
	var (
		last       []string
		start      int
		paragraphs int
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
			last, start, blank = nil, first+i, false
			paragraphs++
		}

		last = append(last, line)
	}

	c := &contract{}
	if paragraphs < 2 {
		return c, nil
	}

	var problems []contractProblem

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
			c.params = append(c.params, param{name: name, typ: typ, optional: optional})
		}

		declared[name] = true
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
