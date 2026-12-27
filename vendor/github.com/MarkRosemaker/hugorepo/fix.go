package hugorepo

import (
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"text/template/parse"

	"github.com/spf13/afero"
)

// A deprecation is a field Hugo has deprecated or removed from templates and
// what replaces it, as Hugo's own message names it.
type deprecation struct {
	// on is the field or function the deprecated field is read from, and
	// field the deprecated field.
	on, field string

	// with replaces the field. A global replacement, such as hugo.Data,
	// replaces what the field was read from as well.
	with   string
	global bool
}

// deprecations are what Fix rewrites.
var deprecations = []deprecation{
	{on: "Site", field: "LanguageCode", with: "Language.Locale"},
	{on: "Language", field: "LanguageCode", with: "Locale"},
	{on: "Language", field: "LanguageDirection", with: "Direction"},
	{on: "Language", field: "LanguageName", with: "Label"},
	{on: "Site", field: "Author", with: "Params.author"},
	{on: "Site", field: "Data", with: "hugo.Data", global: true},
	{on: "Site", field: "IsServer", with: "hugo.IsServer", global: true},
	{on: "Site", field: "Sites", with: "hugo.Sites", global: true},
	{on: "Page", field: "Sites", with: "hugo.Sites", global: true},
}

// Fix rewrites what Hugo has deprecated or removed in the templates and the
// configuration of the repository and of the Hugo projects in it, such as
// its example site, to what Hugo names in its place, as go fix does for Go.
// It reads each template as Go's template parser does, so a field of the
// same name on anything but a site, a language or a page is left as it is.
// Configuration it rewrites in YAML only, and fails naming each deprecated
// setting it leaves for a person: one in TOML or JSON, and one with no
// direct replacement.
func (r Repository) Fix() error {
	if err := walkTemplates(r, r.fixTemplate); err != nil {
		return err
	}

	return r.fixConfigs()
}

// walkTemplates calls fn for each file in the layouts folder of the
// repository and of each Hugo project in it, with its permissions.
func walkTemplates(r Repository, fn func(name string, perm fs.FileMode) error) error {
	mods, err := goMods(r)
	if err != nil {
		return err
	}

	for _, mod := range mods {
		layouts := path.Join(path.Dir(mod), "layouts")
		if ok, err := afero.DirExists(r, layouts); err != nil {
			return err
		} else if !ok {
			continue
		}

		if err := afero.Walk(r, layouts, func(name string, info fs.FileInfo, err error) error {
			switch {
			case err != nil:
				return err
			case info.IsDir() && skipped[info.Name()]:
				return filepath.SkipDir
			case info.IsDir():
				return nil
			}

			return fn(name, info.Mode().Perm())
		}); err != nil {
			return err
		}
	}

	return nil
}

// fixTemplate rewrites the deprecated fields in one template, and leaves a
// template with none untouched.
func (r Repository) fixTemplate(name string, perm fs.FileMode) error {
	data, err := afero.ReadFile(r, name)
	if err != nil {
		return err
	}

	fixed, err := fixText(name, string(data))
	if err != nil || fixed == string(data) {
		return err
	}

	return afero.WriteFile(r, name, []byte(fixed), perm)
}

// An edit replaces text[start:end].
type edit struct {
	start, end int
	with       string
}

// fixText returns text with its deprecated fields rewritten.
func fixText(name, text string) (string, error) {
	tree := parse.New(name)
	tree.Mode = parse.SkipFuncCheck

	trees := map[string]*parse.Tree{}
	if _, err := tree.Parse(text, "", "", trees); err != nil {
		return "", err
	}

	roots := []*parse.ListNode{tree.Root}
	for _, t := range trees {
		if t != tree {
			roots = append(roots, t.Root)
		}
	}

	var edits []edit
	for _, root := range roots {
		walk(root, func(n parse.Node) {
			edits = append(edits, fieldEdits(n)...)
		})
	}

	slices.SortFunc(edits, func(a, b edit) int { return b.start - a.start })

	for _, e := range edits {
		text = text[:e.start] + e.with + text[e.end:]
	}

	return text, nil
}

// A segment is one part of a chain of fields as the template spells it:
// ".Site", or what the chain starts from, such as "$" or "site".
type segment struct {
	name       string
	start, end int
}

// fieldEdits returns the edits a chain of fields needs, such as
// .Site.LanguageCode, $.Site.Data or site.Data.
func fieldEdits(n parse.Node) []edit {
	segments := chain(n)

	var edits []edit

	for i := 1; i < len(segments); i++ {
		on := strings.TrimPrefix(segments[i-1].name, ".")
		if i == 1 && on == "site" {
			on = "Site"
		}

		for _, d := range deprecations {
			if d.on != on || segments[i].name != "."+d.field {
				continue
			}

			if d.global {
				edits = append(edits, edit{start: segments[0].start, end: segments[i].end, with: d.with})
			} else {
				edits = append(edits, edit{start: segments[i].start, end: segments[i].end, with: "." + d.with})
			}
		}
	}

	return edits
}

// chain splits a chain of fields into its segments, where they are in the
// template. The parser puts a chain of two fields or more at its second, so
// its start is worked out from its first.
func chain(n parse.Node) []segment {
	var (
		spelled string
		start   int
	)

	switch n := n.(type) {
	case *parse.FieldNode:
		spelled, start = n.String(), int(n.Pos)
		if len(n.Ident) > 1 {
			start -= len(n.Ident[0]) + 1
		}
	case *parse.VariableNode:
		spelled, start = n.String(), int(n.Pos)
		if len(n.Ident) > 1 {
			start -= len(n.Ident[0])
		}
	case *parse.ChainNode:
		id, ok := n.Node.(*parse.IdentifierNode)
		if !ok {
			return nil
		}

		spelled, start = n.String(), int(id.Pos)
	default:
		return nil
	}

	var segments []segment

	for i := 0; i < len(spelled); {
		end := strings.IndexByte(spelled[i+1:], '.')
		if end < 0 {
			end = len(spelled)
		} else {
			end += i + 1
		}

		segments = append(segments, segment{name: spelled[i:end], start: start + i, end: start + end})
		i = end
	}

	return segments
}

// walk calls visit for every node under n.
func walk(n parse.Node, visit func(parse.Node)) {
	switch n := n.(type) {
	case *parse.ListNode:
		if n != nil {
			for _, c := range n.Nodes {
				walk(c, visit)
			}
		}
	case *parse.ActionNode:
		walk(n.Pipe, visit)
	case *parse.PipeNode:
		if n != nil {
			for _, c := range n.Cmds {
				walk(c, visit)
			}
		}
	case *parse.CommandNode:
		for _, a := range n.Args {
			walk(a, visit)
		}
	case *parse.IfNode:
		walkBranch(&n.BranchNode, visit)
	case *parse.RangeNode:
		walkBranch(&n.BranchNode, visit)
	case *parse.WithNode:
		walkBranch(&n.BranchNode, visit)
	case *parse.TemplateNode:
		walk(n.Pipe, visit)
	case *parse.ChainNode:
		visit(n)
		walk(n.Node, visit)
	case *parse.FieldNode, *parse.VariableNode:
		visit(n)
	}
}

func walkBranch(n *parse.BranchNode, visit func(parse.Node)) {
	walk(n.Pipe, visit)
	walk(n.List, visit)
	walk(n.ElseList, visit)
}
