package tmplkit

import (
	"fmt"
	"strings"
	"text/template/parse"
)

// Lint reports what in mod's templates breaks the rules tmplkit holds them
// to, as Go's linters do Go code:
//
//   - doc: a partial, a shortcode, or a render hook Hugo calls, that does
//     not start with its contract, a comment whose first word is its name,
//     as img/alt for partials/img/alt.html, spotify/track for
//     shortcodes/spotify/track.html or render-link for
//     _markup/render-link.html.
//
// Lint does not read the contracts: [Vet] reports one that declares what it
// cannot read. A template that does not parse is an error.
func Lint(mod Module) ([]Problem, error) {
	var problems []Problem

	err := walkTemplates(mod, func(name string, src []byte, trees map[string]*parse.Tree) {
		s, ok := subjectOf(name)
		if !ok {
			return
		}

		report := func(pos parse.Pos, format string) {
			problems = append(problems, Problem{
				File:    name,
				Line:    1 + strings.Count(string(src[:pos]), "\n"),
				Check:   "doc",
				Message: fmt.Sprintf(format, s.kind, s.name, s.name),
			})
		}

		switch c := leadingComment(trees[name].Root); {
		case c == nil:
			report(0, "%s %s has no contract: start it with a comment whose first word is %s")
		case !s.names(commentText(c)):
			report(c.Pos, "%s %s starts with a comment that is no contract: its first word must be %s")
		}
	})
	if err != nil {
		return nil, err
	}

	return problems, nil
}
