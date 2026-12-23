package tmplkit

import (
	"cmp"
	"text/template/parse"
)

// shortcodeBody checks a shortcode against its own contract. Each .Get, and
// each parameter read off .Params, must be one the contract declares, by
// its position or its name, and a parameter the contract gives a position
// must be read both ways, so that a call may give it either way. The
// shortcode reads .Inner where the contract declares inner, and only there.
// Dot is the shortcode until a with or range moves it; $ is that one
// throughout. Where the shortcode reads a parameter Vet cannot name, as
// with .Get $key or all of .Params, it is not told it never reads one.
func (v *vetter) shortcodeBody() {
	c := v.contract

	var (
		byPosition = map[int]bool{}
		byName     = map[string]bool{}
		unknown    bool
		inner      parse.Node
	)

	get := func(arg parse.Node) {
		switch a := arg.(type) {
		case *parse.NumberNode:
			if !a.IsInt {
				unknown = true
				return
			}

			pos := int(a.Int64)
			byPosition[pos] = true

			if c.at(pos) == nil {
				v.reportf(a, "contract", "the shortcode reads position %d, which its contract does not declare", pos)
			}
		case *parse.StringNode:
			byName[a.Text] = true

			if !c.has(a.Text) {
				v.reportf(a, "contract", "the shortcode reads %q, which its contract does not declare", a.Text)
			}
		default:
			unknown = true
		}
	}

	// fields are what a field of the shortcode reads, where n is one: .Inner, .Params.x or .Params.
	fields := func(n parse.Node, idents []string) {
		switch {
		case len(idents) == 0:
		case idents[0] == "Inner" || idents[0] == "InnerDeindent":
			inner = cmp.Or(inner, n)
		case idents[0] == "Params" && len(idents) > 1:
			get(&parse.StringNode{NodeType: parse.NodeString, Pos: n.Position(), Text: idents[1]})
		case idents[0] == "Params":
			unknown = true
		}
	}

	// shortcode is what of the shortcode n is, or nil where n is no field of it.
	shortcode := func(n parse.Node, top bool) []string {
		switch n := n.(type) {
		case *parse.FieldNode:
			if top {
				return n.Ident
			}
		case *parse.VariableNode:
			if n.Ident[0] == "$" {
				return n.Ident[1:]
			}
		}

		return nil
	}

	var (
		list func(l *parse.ListNode, top bool)
		pipe func(p *parse.PipeNode, top bool)
	)

	arg := func(n parse.Node, top bool) {
		switch n := n.(type) {
		case *parse.ChainNode:
			if p, ok := n.Node.(*parse.PipeNode); ok {
				pipe(p, top)
			}
		case *parse.PipeNode:
			pipe(n, top)
		default:
			fields(n, shortcode(n, top))
		}
	}

	pipe = func(p *parse.PipeNode, top bool) {
		if p == nil {
			return
		}

		for i, cmd := range p.Cmds {
			args := cmd.Args

			switch f := shortcode(args[0], top); {
			case len(f) == 1 && f[0] == "Get" && len(args) > 1:
				get(args[1])
				args = args[2:]
			case len(f) == 1 && f[0] == "Get":
				// The key is piped in, out of sight.
				unknown = unknown || i > 0
				args = args[1:]
			}

			// index and isset read a parameter off .Params by a key written out.
			if len(args) > 2 && (args[0].String() == "index" || args[0].String() == "isset") {
				if f := shortcode(args[1], top); len(f) == 1 && f[0] == "Params" {
					get(args[2])
					args = args[3:]
				}
			}

			for _, a := range args {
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
	case inner != nil && c.inner == "":
		v.reportf(inner, "contract", "the shortcode reads what is between its tags, which its contract does not declare: declare inner template.HTML")
	case inner == nil && c.inner != "":
		v.reportLinef(c.innerLine, "contract", "the contract declares inner %s, but the shortcode never reads .Inner", c.inner)
	}

	if unknown {
		return
	}

	for _, p := range c.params {
		if !p.ByPosition {
			continue
		}

		if !byPosition[p.Position] {
			v.reportLinef(c.lines[p.Name], "contract", "the contract lets %s come by position %d, but the shortcode never reads .Get %d", p.Name, p.Position, p.Position)
		}

		if !byName[p.Name] {
			v.reportLinef(c.lines[p.Name], "contract", "the contract lets %s come by name, but the shortcode never reads .Get %q", p.Name, p.Name)
		}
	}
}
