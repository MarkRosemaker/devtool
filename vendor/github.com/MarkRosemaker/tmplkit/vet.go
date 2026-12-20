package tmplkit

import (
	"cmp"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"text/template/parse"
)

// Module is the templates of a Hugo module, theme or site.
type Module struct {
	// Path is the module's path, as module.imports names it.
	Path string

	// Layouts holds the templates, as the layouts folder does.
	Layouts fs.FS
}

// Problem is something [Vet] found in a template.
type Problem struct {
	// File is the template's path in the module's layouts.
	File string
	Line int

	// Check names the check that found it: partial, exists, func or args.
	Check   string
	Message string
}

func (p Problem) String() string { return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Message) }

// Vet reports what in mod's templates Hugo finds only when it renders them,
// when it parses them, or never:
//
//   - partial: a partial called by name that neither mod, the modules it
//     imports nor Hugo defines, unless a templates.Exists asks for it first;
//   - exists: a templates.Exists that is always false, as the name it asks
//     for has no extension;
//   - func: a function or namespace member Hugo does not have;
//   - args: a call with the wrong number of arguments.
//
// imports are the modules mod imports, directly or not. A template that does
// not parse is an error.
func Vet(mod Module, imports ...Module) ([]Problem, error) {
	partials := map[string]bool{}
	for _, name := range hugoPartials {
		partials[partialKey(name)] = true
	}

	var files []*vetter

	for i, m := range append([]Module{mod}, imports...) {
		err := fs.WalkDir(m.Layouts, ".", func(name string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case strings.HasPrefix(d.Name(), ".") && name != ".":
				if d.IsDir() {
					return fs.SkipDir
				}

				return nil
			case d.IsDir():
				return nil
			}

			src, err := fs.ReadFile(m.Layouts, name)
			if err != nil {
				return err
			}

			trees, err := parseTemplate(name, src)
			if err != nil {
				return fmt.Errorf("%s: %w", m.Path, err)
			}

			// A define names a template of its own, as an inline partial.
			for _, tmpl := range append([]string{name}, slices.Collect(maps.Keys(trees))...) {
				if p, ok := strings.CutPrefix(tmpl, "_partials/"); ok {
					partials[partialKey(p)] = true
				} else if p, ok := strings.CutPrefix(tmpl, "partials/"); ok {
					partials[partialKey(p)] = true
				}
			}

			if i == 0 {
				files = append(files, &vetter{name: name, src: src, trees: trees})
			}

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	var problems []Problem

	for _, v := range files {
		v.partials = partials
		for _, name := range slices.Sorted(maps.Keys(v.trees)) {
			v.list(v.trees[name].Root, nil)
		}

		problems = append(problems, v.problems...)
	}

	slices.SortFunc(problems, func(a, b Problem) int {
		return cmp.Or(cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Message, b.Message))
	})

	return problems, nil
}

// partialKey keeps folder, name to the first dot and extension (.html by default), so card.en.html matches card.html.
func partialKey(name string) string {
	name = strings.ToLower(name)
	dir, base := path.Split(name)

	ext := path.Ext(base)
	if ext == "" {
		ext = ".html"
	}

	id, _, _ := strings.Cut(base, ".")

	return dir + id + ext
}

// signature takes params arguments, or at least params-1 where it is variadic.
type signature struct {
	params   int
	variadic bool
}

func (s signature) accepts(n int) bool {
	if s.variadic {
		return n >= s.params-1
	}

	return n == s.params
}

func (s signature) String() string {
	n, word := s.params, "arguments"
	if s.variadic {
		n--
	}

	if n == 1 {
		word = "argument"
	}

	if s.variadic {
		return fmt.Sprintf("at least %d %s", n, word)
	}

	return fmt.Sprintf("%d %s", n, word)
}

// goFuncs are text/template's own functions. Hugo's replace those it shares a name with.
var goFuncs = map[string]signature{
	"and": {2, true}, "call": {2, true}, "eq": {2, true}, "ge": {2, false},
	"gt": {2, false}, "html": {1, true}, "index": {2, true}, "js": {1, true},
	"le": {2, false}, "len": {1, false}, "lt": {2, false}, "ne": {2, false},
	"not": {1, false}, "or": {2, true}, "print": {1, true}, "printf": {2, true},
	"println": {1, true}, "slice": {2, true}, "urlquery": {1, true},
}

// guards are the partials a templates.Exists around a call asks for; "" is one Vet cannot read, which guards all.
type guards map[string]bool

// vetter checks one template file.
type vetter struct {
	name     string
	src      []byte
	trees    map[string]*parse.Tree
	partials map[string]bool
	problems []Problem
}

func (v *vetter) reportf(n parse.Node, check, format string, args ...any) {
	v.problems = append(v.problems, Problem{
		File:    v.name,
		Line:    1 + strings.Count(string(v.src[:n.Position()]), "\n"),
		Check:   check,
		Message: fmt.Sprintf(format, args...),
	})
}

func (v *vetter) list(l *parse.ListNode, g guards) {
	if l == nil {
		return
	}

	for _, n := range l.Nodes {
		switch n := n.(type) {
		case *parse.ActionNode:
			v.pipe(n.Pipe, g)
		case *parse.IfNode:
			v.branch(&n.BranchNode, g)
		case *parse.RangeNode:
			v.branch(&n.BranchNode, g)
		case *parse.WithNode:
			v.branch(&n.BranchNode, g)
		case *parse.TemplateNode:
			v.pipe(n.Pipe, g)
		}
	}
}

func (v *vetter) branch(b *parse.BranchNode, g guards) {
	v.pipe(b.Pipe, g)

	if exists := existsCalls(b.Pipe); len(exists) > 0 {
		inner := guards{}
		for k := range g {
			inner[k] = true
		}

		for k := range exists {
			inner[k] = true
		}

		g = inner
	}

	v.list(b.List, g)
	v.list(b.ElseList, g)
}

// existsCalls are the partials a pipeline asks templates.Exists about.
func existsCalls(p *parse.PipeNode) guards {
	found := guards{}

	var visit func(n parse.Node)

	visit = func(n parse.Node) {
		switch n := n.(type) {
		case *parse.PipeNode:
			for _, c := range n.Cmds {
				visit(c)
			}
		case *parse.CommandNode:
			if ch, ok := n.Args[0].(*parse.ChainNode); ok && ch.String() == "templates.Exists" {
				found[existsKey(n.Args[1:])] = true
			}

			for _, a := range n.Args {
				visit(a)
			}
		}
	}
	visit(p)

	return found
}

// existsKey is the partial templates.Exists names, or "" where Vet cannot read the name.
func existsKey(args []parse.Node) string {
	if len(args) == 0 {
		return ""
	}

	s, ok := args[0].(*parse.StringNode)
	if !ok {
		return ""
	}

	name := strings.TrimPrefix(strings.TrimPrefix(s.Text, "_partials/"), "partials/")

	return partialKey(name)
}

func (v *vetter) pipe(p *parse.PipeNode, g guards) {
	if p == nil {
		return
	}

	for i, c := range p.Cmds {
		v.command(c.Args, i > 0, g)
	}
}

// command checks args[0] called with the rest, and with the value piped in where piped.
func (v *vetter) command(args []parse.Node, piped bool, g guards) {
	// Hugo's return evaluates what follows it as a command of its own.
	if id, ok := args[0].(*parse.IdentifierNode); ok && id.Ident == "return" && len(args) > 1 {
		v.command(args[1:], piped, g)
		return
	}

	n := len(args) - 1
	if piped {
		n++
	}

	v.call(args[0], n, g)
	v.partial(args, g)
	v.exists(args)

	for _, a := range args[1:] {
		v.call(a, 0, g)
	}
}

// call checks n called with argc arguments where it is a function or a namespace's member.
func (v *vetter) call(n parse.Node, argc int, g guards) {
	switch n := n.(type) {
	case *parse.IdentifierNode:
		v.function(n, argc)
	case *parse.ChainNode:
		id, ok := n.Node.(*parse.IdentifierNode)
		if !ok {
			v.call(n.Node, 0, g)
			return
		}

		members, ok := hugoNamespaces[id.Ident]
		if !ok {
			v.function(id, 0)
			return
		}

		if members == nil {
			return
		}

		sig, ok := members[n.Field[0]]
		if !ok {
			v.reportf(n, "func", "%s.%s is not defined", id.Ident, n.Field[0])
			return
		}

		// Only the last field of a chain takes the arguments.
		if len(n.Field) > 1 {
			argc = 0
		}

		if !sig.accepts(argc) {
			v.reportf(n, "args", "%s.%s takes %s, not %d", id.Ident, n.Field[0], sig, argc)
		}
	case *parse.PipeNode:
		v.pipe(n, g)
	}
}

func (v *vetter) function(id *parse.IdentifierNode, argc int) {
	sig, ok := hugoFuncs[id.Ident]
	if !ok {
		if _, ns := hugoNamespaces[id.Ident]; ns {
			return
		}

		if sig, ok = goFuncs[id.Ident]; !ok {
			v.reportf(id, "func", "function %q is not defined", id.Ident)
			return
		}
	}

	if !sig.accepts(argc) {
		v.reportf(id, "args", "%s takes %s, not %d", id.Ident, sig, argc)
	}
}

// partial checks that a partial called by a name written out, as in {{ partial "card.html" . }}, exists.
func (v *vetter) partial(args []parse.Node, g guards) {
	if len(args) < 2 {
		return
	}

	switch f := args[0].(type) {
	case *parse.IdentifierNode:
		if f.Ident != "partial" && f.Ident != "partialCached" {
			return
		}
	case *parse.ChainNode:
		if f.String() != "partials.Include" && f.String() != "partials.IncludeCached" {
			return
		}
	default:
		return
	}

	s, ok := args[1].(*parse.StringNode)
	if !ok || g[""] {
		return
	}

	name := s.Text
	if strings.HasPrefix(name, "./") || strings.HasPrefix(name, "../") {
		dir, ok := strings.CutPrefix(path.Dir(v.name), "_partials")
		if !ok {
			dir, ok = strings.CutPrefix(path.Dir(v.name), "partials")
		}

		if !ok {
			return
		}

		name = strings.TrimPrefix(path.Join(dir, name), "/")
	}

	key := partialKey(strings.TrimPrefix(name, "partials/"))
	if v.partials[key] || g[key] {
		return
	}

	v.reportf(s, "partial", "partial %q is defined neither here, in a module imported, nor by Hugo", s.Text)
}

// exists reports a templates.Exists that asks for a name without an extension, which no template has.
func (v *vetter) exists(args []parse.Node) {
	if ch, ok := args[0].(*parse.ChainNode); !ok || ch.String() != "templates.Exists" || len(args) < 2 {
		return
	}

	s, ok := args[1].(*parse.StringNode)
	if !ok || path.Ext(s.Text) != "" {
		return
	}

	want := s.Text + ".html"
	if !strings.HasPrefix(s.Text, "_") && !strings.HasPrefix(s.Text, "partials/") && !strings.HasPrefix(s.Text, "shortcodes/") {
		want = "_partials/" + want
	}

	v.reportf(s, "exists", "templates.Exists %q is always false: it takes a template's path with its extension, as %q", s.Text, want)
}
