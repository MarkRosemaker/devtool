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

	// Content holds the pages, as the content folder does, where Vet is to
	// check the shortcode calls in them.
	Content fs.FS
}

// Problem is something [Vet] found in a template, or in a page.
type Problem struct {
	// File is the template's path in the module's layouts, or the page's in its content where Content.
	File    string
	Line    int
	Content bool

	// Check names the check that found it: partial, exists, func, args, contract, params or shortcode.
	Check   string
	Message string
}

func (p Problem) String() string { return fmt.Sprintf("%s:%d: %s", p.File, p.Line, p.Message) }

// Vet reports what in mod's templates Hugo finds only when it renders them,
// when it parses them, or never, and what in mod's pages breaks a
// shortcode's contract, where mod holds its content folder:
//
//   - partial: a partial called by name that neither mod, the modules it
//     imports nor Hugo defines, unless a templates.Exists asks for it first;
//   - exists: a templates.Exists that is always false, as the name it asks
//     for has no extension;
//   - func: a function or namespace member Hugo does not have;
//   - args: a call with the wrong number of arguments;
//   - contract: a contract that declares what Vet cannot read, a partial or
//     shortcode reading a parameter its contract does not declare, a partial
//     or render hook that returns where its contract says it does not, or
//     the other way round, and a shortcode that reads .Inner where its
//     contract declares no inner, or the other way round, or reads a
//     parameter with a position only one of the two ways;
//   - params: a call that passes a partial a parameter its contract does not
//     declare, or leaves out one it needs, and a shortcode call in a page
//     that does the same, gives a value of the wrong type, or is closed
//     where the contract declares no inner, or the other way round;
//   - shortcode: a shortcode tag in a page that Hugo cannot read.
//
// A partial's contract is the comment it starts with, where the comment's
// first word is the partial's name. Its last paragraph, where it has more
// than one, declares a parameter on each line, as "size int" or "size int
// optional", or the one value it takes as ". page.Page", and what it returns
// as "returns template.HTML". A render hook's contract declares only the dot
// Hugo gives it, as ". hooks.LinkContext" for _markup/render-link.html. A
// shortcode's declares the parameters a call gives it by name, as "theme
// string", or by position too, as "0 id string", any other parameter by
// name, as "... string" for a shortcode that writes whatever attributes a
// call gives it, and what a call takes between its tags, as "inner
// template.HTML".
//
// imports are the modules mod imports, directly or not. A template that does
// not parse is an error.
func Vet(mod Module, imports ...Module) ([]Problem, error) {
	partials := map[string]bool{}
	for _, name := range hugoPartials {
		partials[partialKey(name)] = true
	}

	// The contract of each partial a module's file defines, nil where it has none or one Vet cannot read.
	contracts := map[string]*contract{}

	// The same for each shortcode, by the name a call gives it.
	shortcodes := map[string]*contract{}

	var files []*vetter

	for i, m := range append([]Module{mod}, imports...) {
		err := walkTemplates(m, func(name string, src []byte, trees map[string]*parse.Tree) {
			// A define names a template of its own, as an inline partial.
			for _, tmpl := range append([]string{name}, slices.Collect(maps.Keys(trees))...) {
				if p, ok := cutPartials(tmpl); ok {
					partials[partialKey(p)] = true
				}
			}

			v := &vetter{name: name, src: src, trees: trees}

			if s, ok := subjectOf(name); ok {
				v.kind = s.kind
				v.contract, v.contractProblems = readContract(s, trees[name].Root, src)
			}

			var (
				by  map[string]*contract
				key string
			)

			if p, ok := cutPartials(name); ok {
				by, key = contracts, partialKey(p)
			} else if p, ok := cutShortcodes(name); ok {
				by, key = shortcodes, shortcodeKey(p)
			}

			if _, ok := by[key]; !ok && by != nil {
				by[key] = v.contract
				if len(v.contractProblems) > 0 {
					by[key] = nil
				}
			}

			if i == 0 {
				files = append(files, v)
			}
		})
		if err != nil {
			return nil, err
		}
	}

	var problems []Problem

	for _, v := range files {
		v.partials, v.contracts = partials, contracts
		for _, name := range slices.Sorted(maps.Keys(v.trees)) {
			v.list(v.trees[name].Root, nil)
		}

		v.body()

		problems = append(problems, v.problems...)
	}

	if mod.Content != nil {
		err := fs.WalkDir(mod.Content, ".", func(name string, d fs.DirEntry, err error) error {
			switch {
			case err != nil:
				return err
			case strings.HasPrefix(d.Name(), ".") && name != ".":
				if d.IsDir() {
					return fs.SkipDir
				}

				return nil
			case d.IsDir() || !contentExts[strings.ToLower(path.Ext(name))]:
				return nil
			}

			src, err := fs.ReadFile(mod.Content, name)
			if err != nil {
				return err
			}

			problems = append(problems, calls(name, src, shortcodes)...)

			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	slices.SortFunc(problems, func(a, b Problem) int {
		return cmp.Or(compareBool(a.Content, b.Content), cmp.Compare(a.File, b.File), cmp.Compare(a.Line, b.Line), cmp.Compare(a.Message, b.Message))
	})

	return problems, nil
}

// compareBool puts false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}

	return 1
}

// walkTemplates calls fn with each template of m, parsed with its comments.
// Files and folders whose names start with a dot are skipped.
func walkTemplates(m Module, fn func(name string, src []byte, trees map[string]*parse.Tree)) error {
	return fs.WalkDir(m.Layouts, ".", func(name string, d fs.DirEntry, err error) error {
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

		trees, err := parseTemplate(name, src, parse.ParseComments)
		if err != nil {
			return fmt.Errorf("%s: %w", m.Path, err)
		}

		fn(name, src, trees)

		return nil
	})
}

// cutShortcodes is the name of the shortcode a template defines, where it is one.
func cutShortcodes(tmpl string) (string, bool) {
	if p, ok := strings.CutPrefix(tmpl, "_shortcodes/"); ok {
		return p, true
	}

	return strings.CutPrefix(tmpl, "shortcodes/")
}

// cutPartials is the name of the partial a template defines, where it is one.
func cutPartials(tmpl string) (string, bool) {
	if p, ok := strings.CutPrefix(tmpl, "_partials/"); ok {
		return p, true
	}

	return strings.CutPrefix(tmpl, "partials/")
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

	contracts map[string]*contract

	// kind is "partial" or "render hook" where the file is one, and contract its own, where it has one.
	kind             string
	contract         *contract
	contractProblems []contractProblem
}

func (v *vetter) reportf(n parse.Node, check, format string, args ...any) {
	v.reportLinef(1+strings.Count(string(v.src[:n.Position()]), "\n"), check, format, args...)
}

func (v *vetter) reportLinef(line int, check, format string, args ...any) {
	v.problems = append(v.problems, Problem{
		File:    v.name,
		Line:    line,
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
	v.partial(args, piped, g)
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
func (v *vetter) partial(args []parse.Node, piped bool, g guards) {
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
	if !v.partials[key] && !g[key] {
		v.reportf(s, "partial", "partial %q is defined neither here, in a module imported, nor by Hugo", s.Text)
		return
	}

	c := v.contracts[key]

	switch {
	case c == nil:
	case len(args) > 2:
		v.params(s, c, args[2])
	case !piped:
		v.params(s, c, nil)
	}
}

// params checks what a call passes the partial s names, ctx or nothing where nil, against the partial's contract c.
func (v *vetter) params(s *parse.StringNode, c *contract, ctx parse.Node) {
	if _, ok := ctx.(*parse.NilNode); ok || ctx == nil {
		if c.dot != "" && !c.dotOptional {
			v.reportf(s, "params", "partial %q takes %s as dot, and is given nothing", s.Text, c.dot)
		}

		for _, p := range c.params {
			if !p.Optional {
				v.reportf(s, "params", "partial %q needs parameter %q, %s", s.Text, p.Name, p.Type)
			}
		}

		return
	}

	var cmd *parse.CommandNode

	switch ctx := ctx.(type) {
	case *parse.PipeNode:
		if len(ctx.Decl) == 0 && len(ctx.Cmds) == 1 && ctx.Cmds[0].Args[0].String() == "dict" {
			cmd = ctx.Cmds[0]
		}
	case *parse.StringNode, *parse.NumberNode, *parse.BoolNode:
		if len(c.params) > 0 {
			v.reportf(s, "params", "partial %q takes its parameters by name, in a dict", s.Text)
		}
	}

	// Only a dict that pairs each key with a value, its keys written out, shows all a call passes.
	if cmd == nil || c.dot != "" || len(cmd.Args)%2 == 0 {
		return
	}

	given := map[string]bool{}
	all := true

	for i := 1; i < len(cmd.Args); i += 2 {
		k, ok := cmd.Args[i].(*parse.StringNode)
		if !ok {
			all = false
			continue
		}

		given[k.Text] = true

		if !c.has(k.Text) {
			v.reportf(k, "params", "partial %q has no parameter %q", s.Text, k.Text)
		}
	}

	for _, p := range c.params {
		if all && !p.Optional && !given[p.Name] {
			v.reportf(s, "params", "partial %q needs parameter %q, %s", s.Text, p.Name, p.Type)
		}
	}
}

// body checks a partial against its own contract: what it reads of the
// parameters, and whether it returns. Dot is the one the partial is given
// until a with or range moves it; $ is that one throughout.
func (v *vetter) body() {
	if v.contract == nil {
		return
	}

	for _, p := range v.contractProblems {
		v.reportLinef(p.line, "contract", "%s", p.message)
	}

	if len(v.contractProblems) > 0 {
		return
	}

	if v.kind == "shortcode" {
		v.shortcodeBody()
		return
	}

	c := v.contract

	var ret parse.Node

	read := func(n parse.Node, name string) {
		if !c.has(name) && c.dot == "" {
			v.reportf(n, "contract", "the %s reads %q, which its contract does not declare", v.kind, name)
		}
	}

	var (
		list func(l *parse.ListNode, top bool)
		pipe func(p *parse.PipeNode, top bool)
	)

	arg := func(n parse.Node, top bool) {
		switch n := n.(type) {
		case *parse.FieldNode:
			if top {
				read(n, n.Ident[0])
			}
		case *parse.VariableNode:
			if n.Ident[0] == "$" && len(n.Ident) > 1 {
				read(n, n.Ident[1])
			}
		case *parse.ChainNode:
			if p, ok := n.Node.(*parse.PipeNode); ok {
				pipe(p, top)
			}
		case *parse.PipeNode:
			pipe(n, top)
		}
	}

	pipe = func(p *parse.PipeNode, top bool) {
		if p == nil {
			return
		}

		for _, cmd := range p.Cmds {
			if id, ok := cmd.Args[0].(*parse.IdentifierNode); ok && id.Ident == "return" && ret == nil {
				ret = id
			}

			// index and isset read a parameter by a key written out.
			if f := cmd.Args[0].String(); (f == "index" || f == "isset") && len(cmd.Args) > 2 {
				k, ok := cmd.Args[2].(*parse.StringNode)
				if ok && (cmd.Args[1].String() == "$" || (top && cmd.Args[1].Type() == parse.NodeDot)) {
					read(k, k.Text)
				}
			}

			for _, a := range cmd.Args {
				arg(a, top)
			}
		}
	}

	list = func(l *parse.ListNode, top bool) {
		if l == nil {
			return
		}

		for _, n := range l.Nodes {
			switch n := n.(type) {
			case *parse.ActionNode:
				pipe(n.Pipe, top)
			case *parse.TemplateNode:
				pipe(n.Pipe, top)
			case *parse.IfNode:
				pipe(n.Pipe, top)
				list(n.List, top)
				list(n.ElseList, top)
			case *parse.WithNode:
				pipe(n.Pipe, top)
				list(n.List, false)
				list(n.ElseList, top)
			case *parse.RangeNode:
				pipe(n.Pipe, top)
				list(n.List, false)
				list(n.ElseList, top)
			}
		}
	}

	list(v.trees[v.name].Root, true)

	switch {
	case ret != nil && c.returns == "":
		v.reportf(ret, "contract", "the %s returns a value, which its contract does not declare", v.kind)
	case ret == nil && c.returns != "":
		v.reportLinef(c.returnsLine, "contract", "the contract declares returns %s, but the %s has no return", c.returns, v.kind)
	}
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
