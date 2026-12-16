package maintain

import (
	"strconv"
	"strings"
	"unicode"
)

// standardTools are the openapi tools whose lines devtool writes itself, so
// adopting a generate.go needs nothing of theirs but that they are there.
var standardTools = map[string]bool{"openapi-enrich": true, "openapi-flatten": true, "openapi-compress": true}

// adoptGenerate reads what a generate.go devtool did not write says beyond
// the standard commands, for devtool.json to say instead: -debug and -agent
// on openapi-codegen, and any further command. own is true for one devtool
// cannot write the same, running no openapi-codegen or giving it a flag
// devtool does not know, which stays the library's.
func adoptGenerate(src []byte, module string) (lib APILib, own bool) {
	codegen := false

	for line := range strings.SplitSeq(string(src), "\n") {
		directive, ok := strings.CutPrefix(strings.TrimSpace(line), directivePrefix)
		if !ok {
			continue
		}

		directive = strings.TrimSpace(directive)

		args, ok := splitDirective(directive)
		if !ok {
			return APILib{}, true
		}

		tool := ""
		if len(args) >= 3 && args[0] == "go" && args[1] == "tool" {
			tool = args[2]
		}

		switch {
		case standardTools[tool]:
		case tool == "openapi-codegen":
			if codegen || !adoptCodegen(args[3:], module, &lib) {
				return APILib{}, true
			}

			codegen = true
		default:
			lib.Generate = append(lib.Generate, directive)
		}
	}

	if !codegen {
		return APILib{}, true
	}

	return lib, false
}

// adoptCodegen reads openapi-codegen's flags into lib, reporting false for
// one devtool does not write.
func adoptCodegen(flags []string, module string, lib *APILib) bool {
	client := false

	for i := 0; i < len(flags); i++ {
		name, value, hasValue := strings.Cut(strings.TrimLeft(flags[i], "-"), "=")

		takeValue := func() bool {
			if hasValue {
				return true
			}

			if i+1 == len(flags) {
				return false
			}

			i++
			value = flags[i]

			return true
		}

		switch name {
		case "client":
			client = true
		case "fake": // devtool writes it for every library
		case "debug":
			lib.Debug = true
		case "agent":
			if !takeValue() {
				return false
			}

			lib.Agent = value
		case "pkg":
			if !takeValue() || value != packageName(module) {
				return false
			}
		default:
			return false
		}
	}

	return client
}

// splitDirective splits a go:generate line into its words as go generate
// does: at spaces, with a double-quoted Go string as one word.
func splitDirective(s string) ([]string, bool) {
	var words []string

	for s = strings.TrimSpace(s); s != ""; s = strings.TrimLeftFunc(s, unicode.IsSpace) {
		if s[0] != '"' {
			end := strings.IndexFunc(s, unicode.IsSpace)
			if end < 0 {
				end = len(s)
			}

			if strings.Contains(s[:end], "\"") {
				return nil, false
			}

			words = append(words, s[:end])
			s = s[end:]

			continue
		}

		quoted, err := strconv.QuotedPrefix(s)
		if err != nil {
			return nil, false
		}

		word, err := strconv.Unquote(quoted)
		if err != nil {
			return nil, false
		}

		words = append(words, word)
		s = s[len(quoted):]
	}

	return words, true
}

// directiveWord writes s as one word of a go:generate line, quoted where it
// holds a space or a quote.
func directiveWord(s string) string {
	if s == "" || strings.ContainsAny(s, " \t\"") {
		return strconv.Quote(s)
	}

	return s
}

// merge fills what a lacks from b: devtool.json's own say comes first.
func (a APILib) merge(b APILib) APILib {
	a.Debug = a.Debug || b.Debug
	a.OwnGenerate = a.OwnGenerate || b.OwnGenerate

	if a.Agent == "" {
		a.Agent = b.Agent
	}

	if len(a.Generate) == 0 {
		a.Generate = b.Generate
	}

	return a
}
