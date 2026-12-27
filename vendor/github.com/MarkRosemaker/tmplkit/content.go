package tmplkit

import (
	"bytes"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// contentExts are the extensions of the pages Hugo reads shortcodes in.
var contentExts = map[string]bool{
	".md": true, ".mdown": true, ".markdown": true,
	".html": true, ".htm": true,
	".adoc": true, ".asciidoc": true, ".ad": true,
	".pandoc": true, ".pdc": true,
	".rst": true, ".org": true,
}

// shortcodeKey is the name a call gives the shortcode a template defines, in lower case, as Hugo looks it up.
func shortcodeKey(name string) string {
	dir, base := path.Split(strings.ToLower(name))
	id, _, _ := strings.Cut(base, ".")

	return dir + id
}

// tag is a shortcode tag in a page: a call, or the closing tag of one.
type tag struct {
	line int
	name string

	// closing is {{< /name >}}, selfClosing {{< name />}}.
	closing, selfClosing bool

	// inline is a call to a shortcode the page defines, as {{< name.inline >}}.
	inline bool

	// named is whether args are by name; args holds what Hugo makes of each value.
	named bool
	args  []arg

	// closed is whether a closing tag later in the page closes this call.
	closed bool
}

// arg is a parameter a call gives a shortcode: name is "" where it gives it by position.
type arg struct {
	name  string
	value any
}

// tagError is where and why Hugo cannot read a shortcode tag.
type tagError struct {
	line    int
	message string
}

func (e *tagError) Error() string { return e.message }

// What Hugo makes of a value a call does not quote.
var (
	boolValue  = regexp.MustCompile(`^(true|false)$`)
	intValue   = regexp.MustCompile(`^[-+]?\d+$`)
	floatValue = regexp.MustCompile(`^[-+]?\d*\.\d+$`)
)

// typed is the value Hugo gives a shortcode for s, which a call does not quote: a bool or number where it reads as one, else a string.
func typed(s string) any {
	switch {
	case boolValue.MatchString(s):
		return s == "true"
	case intValue.MatchString(s):
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	case floatValue.MatchString(s):
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return f
		}
	}

	return s
}

// shortcodeTags reads the shortcode tags in a page, as Hugo's page lexer
// does, past its front matter. A tag escaped as {{</* name */>}} is text.
// It pairs each closing tag with the call it closes.
func shortcodeTags(src []byte) ([]*tag, error) {
	s := &scanner{src: src, pos: frontMatterEnd(src)}

	var (
		tags []*tag
		open []*tag
	)

	for {
		t, err := s.next()
		if err != nil || t == nil {
			return tags, err
		}

		if !t.closing {
			tags = append(tags, t)
			if !t.selfClosing {
				open = append(open, t)
			}

			continue
		}

		closes := -1

		for i, o := range slices.Backward(open) {
			if o.name == t.name {
				closes = i
				break
			}
		}

		if closes < 0 {
			return tags, &tagError{t.line, fmt.Sprintf("the closing tag of %s closes no call", t.name)}
		}

		open[closes].closed = true
		open = append(open[:closes], open[closes+1:]...)
	}
}

// frontMatterEnd is where a page's content starts, after its YAML, TOML, JSON or Org front matter.
// As in Hugo, a page that starts with { starts with JSON front matter.
func frontMatterEnd(src []byte) int {
	start := len(src) - len(bytes.TrimLeftFunc(src, isTagSpace))

	switch rest := src[start:]; {
	case bytes.HasPrefix(rest, []byte("---")), bytes.HasPrefix(rest, []byte("+++")):
		delim := rest[:3]

		for i := start + 3; ; {
			eol := bytes.IndexByte(src[i:], '\n')
			if eol < 0 {
				return len(src)
			}

			i += eol + 1
			if bytes.HasPrefix(src[i:], delim) {
				return i + 3
			}
		}
	case bytes.HasPrefix(rest, []byte("{")):
		level, quoted := 0, false

		for i := start; i < len(src); i++ {
			switch c := src[i]; {
			case c == '\\':
				i++
			case c == '"':
				quoted = !quoted
			case quoted:
			case c == '{':
				level++
			case c == '}':
				level--
				if level == 0 {
					return i + 1
				}
			}
		}

		return len(src)
	case bytes.HasPrefix(rest, []byte("#+")):
		i := start
		for bytes.HasPrefix(src[i:], []byte("#+")) {
			eol := bytes.IndexByte(src[i:], '\n')
			if eol < 0 {
				return len(src)
			}

			i += eol + 1
		}

		return i
	}

	return 0
}

// scanner reads shortcode tags off src from pos.
type scanner struct {
	src []byte
	pos int
}

func (s *scanner) line(pos int) int { return 1 + bytes.Count(s.src[:pos], []byte("\n")) }

func (s *scanner) at(prefix string) bool { return bytes.HasPrefix(s.src[s.pos:], []byte(prefix)) }

// peek is the rune at pos, or -1 at the end.
func (s *scanner) peek() rune {
	if s.pos >= len(s.src) {
		return -1
	}

	r, _ := utf8.DecodeRune(s.src[s.pos:])

	return r
}

func (s *scanner) read() rune {
	r := s.peek()
	if r >= 0 {
		s.pos += utf8.RuneLen(r)
	}

	return r
}

func (s *scanner) skipSpace() {
	for isTagSpace(s.peek()) {
		s.read()
	}
}

// isTagSpace is what Hugo skips between the parts of a shortcode tag.
func isTagSpace(r rune) bool {
	return r == ' ' || r == '\t' || r == '\n' || r == '\r' || r == '\v' || r == '\f'
}

// isWord is what Hugo lets a name and an unquoted value hold.
func isWord(r rune) bool { return r == '_' || r == '-' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// isNameStart is what Hugo lets a shortcode's name start with.
func isNameStart(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// next is the next tag, or nil where the page has none.
func (s *scanner) next() (*tag, error) {
	for {
		i := bytes.Index(s.src[s.pos:], []byte("{{"))
		if i < 0 {
			return nil, nil
		}

		s.pos += i

		var right string

		switch {
		case s.at("{{<"):
			right = ">}}"
		case s.at("{{%"):
			right = "%}}"
		default:
			s.pos += 2
			continue
		}

		start := s.pos
		s.pos += 3

		if !s.at("/*") {
			return s.tag(start, right)
		}

		end := bytes.Index(s.src[s.pos:], []byte("*/"+right))
		if end <= 1 {
			return nil, &tagError{s.line(start), "the escaped shortcode tag is never closed with */" + right}
		}

		s.pos += end + 2 + len(right)
	}
}

// tag reads a tag whose left delimiter starts at start, up to and with right.
func (s *scanner) tag(start int, right string) (*tag, error) {
	t := &tag{line: s.line(start)}
	bad := func(format string, args ...any) (*tag, error) {
		return nil, &tagError{t.line, fmt.Sprintf(format, args...)}
	}

	s.skipSpace()

	if s.at("/") {
		s.read()
		s.skipSpace()

		t.closing = true
	}

	switch r := s.peek(); {
	case s.at(right):
		return bad("the shortcode tag names no shortcode")
	case r < 0:
		return bad("the shortcode tag is never closed with %s", right)
	case !isNameStart(r):
		return bad("the shortcode tag starts with %q, where its name should be", r)
	}

	if err := s.name(t); err != nil {
		return nil, err
	}

	for {
		s.skipSpace()

		switch {
		case s.at(right):
			s.pos += len(right)
			return t, nil
		case s.peek() < 0:
			return bad("the shortcode tag is never closed with %s", right)
		case t.closing:
			return bad("the closing tag of %s holds more than its name", t.name)
		case s.at("/"):
			s.read()
			s.skipSpace()

			if !s.at(right) {
				return bad("the tag of %s holds nothing after its / but %s", t.name, right)
			}

			t.selfClosing = true
		default:
			if err := s.arg(t); err != nil {
				return nil, err
			}
		}
	}
}

// name reads the name of the shortcode t calls or closes.
func (s *scanner) name(t *tag) error {
	start := s.pos

	for {
		switch r := s.peek(); {
		case isWord(r), r == '/':
			s.read()
		case s.at(".inline "):
			s.pos += len(".inline")
			t.inline = true
		case r == '.':
			return &tagError{t.line, "only a shortcode defined inline has a . in its name, before inline"}
		default:
			t.name = string(s.src[start:s.pos])
			return nil
		}
	}
}

// arg reads a parameter t gives, by position or as name=value.
func (s *scanner) arg(t *tag) error {
	bad := func(format string, args ...any) error {
		return &tagError{t.line, fmt.Sprintf(format, args...)}
	}

	mixed := func(what string) error {
		return bad("%s is given %s: a call gives all its parameters by position or all by name", t.name, what)
	}

	v, ok, err := s.quoted(t)

	switch {
	case err != nil:
		return err
	case ok && t.named:
		return mixed("a parameter by position after one by name")
	case ok:
		t.args = append(t.args, arg{value: v})
		return nil
	case !isWord(s.peek()):
		return bad("%s is given %q, which is neither a parameter nor quoted: quote a value that holds more than letters, digits, _, - and .", t.name, s.peek())
	}

	start := s.pos
	for isWord(s.peek()) || s.at(".") {
		s.read()
	}

	word := string(s.src[start:s.pos])

	s.skipSpace()

	switch {
	case !s.at("=") && t.named:
		return mixed(word + " by position after a parameter by name")
	case !s.at("="):
		t.args = append(t.args, arg{value: typed(word)})
		return nil
	case len(t.args) > 0 && !t.named:
		return mixed(word + " by name after a parameter by position")
	}

	s.read()
	s.skipSpace()

	t.named = true

	v, ok, err = s.quoted(t)
	if err != nil {
		return err
	}

	if !ok {
		start := s.pos
		for r := s.peek(); r >= 0 && !isTagSpace(r); r = s.peek() {
			s.read()
		}

		value := typed(string(s.src[start:s.pos]))
		t.args = append(t.args, arg{name: word, value: value})

		return nil
	}

	t.args = append(t.args, arg{name: word, value: v})

	return nil
}

// quoted reads a value that starts at pos in "double quotes", where \" is a
// quote, in `backquotes`, which hold anything but a backquote, or in
// \"escaped quotes\", as a shortcode tag inside a quoted value has them.
// ok is whether one starts there.
func (s *scanner) quoted(t *tag) (v string, ok bool, err error) {
	var end string

	switch {
	case s.at(`"`):
		end = `"`
	case s.at("`"):
		end = "`"
	case s.at(`\"`):
		end = `\"`
	default:
		return "", false, nil
	}

	s.pos += len(end)

	var b strings.Builder

	for !s.at(end) {
		switch r := s.read(); {
		case r < 0, r == '\n' && end != "`":
			return "", true, &tagError{t.line, fmt.Sprintf("%s is given a value whose %s is never closed", t.name, end)}
		case r == '\\' && end == `"` && s.at(`"`):
			b.WriteRune(s.read())
		default:
			b.WriteRune(r)
		}
	}

	s.pos += len(end)

	return b.String(), true, nil
}

// calls checks each call to a shortcode with a contract in the page file of mod's content.
func calls(file string, src []byte, contracts map[string]*contract) []Problem {
	var problems []Problem

	report := func(line int, check, format string, args ...any) {
		problems = append(problems, Problem{File: file, Line: line, Check: check, Message: fmt.Sprintf(format, args...), Content: true})
	}

	tags, err := shortcodeTags(src)
	if err != nil {
		e := func() *tagError {
			target := &tagError{}
			_ = errors.As(err, &target)
			return target
		}()
		report(e.line, "shortcode", "Hugo cannot read this shortcode tag: %s", e.message)
	}

	for _, t := range tags {
		c := contracts[shortcodeKey(t.name)]
		if t.inline || c == nil {
			continue
		}

		bad := func(format string, args ...any) {
			report(t.line, "params", "shortcode %q "+format, append([]any{t.name}, args...)...)
		}

		if n := positions(c); !t.named && len(t.args) > n {
			word := "parameters"
			if n == 1 {
				word = "parameter"
			}

			bad("takes %d %s by position, not %d", n, word, len(t.args))
		}

		given := map[string]bool{}

		for i, a := range t.args {
			p := c.param(a.name)
			if !t.named {
				p = c.at(i)
			}

			switch {
			case p == nil && t.named && c.rest != "":
				if !fits(a.value, c.rest) {
					bad("takes parameter %q as %s, and is given %s%s", a.name, c.rest, describe(a.value), quoteHint(c.rest))
				}
			case p == nil && t.named:
				bad("has no parameter %q", a.name)
			case p == nil:
			case !fits(a.value, p.Type):
				given[p.Name] = true
				bad("takes parameter %q as %s, and is given %s%s", p.Name, p.Type, describe(a.value), quoteHint(p.Type))
			default:
				given[p.Name] = true
			}
		}

		for _, p := range c.params {
			switch {
			case given[p.Name] || p.Optional:
			case !p.ByPosition && len(t.args) > 0 && !t.named:
				bad("needs parameter %q, %s, which it takes only by name: give its parameters by name", p.Name, p.Type)
			default:
				bad("needs parameter %q, %s", p.Name, p.Type)
			}
		}

		switch {
		case c.inner == "" && t.closed:
			bad("takes nothing between its tags, and is closed")
		case c.inner == "" && t.selfClosing:
			bad("takes nothing between its tags, and is self-closed")
		case c.inner != "" && !t.closed && !t.selfClosing:
			bad("takes %s between its tags, and is neither closed nor self-closed", c.inner)
		case c.inner != "" && !c.innerOptional && t.selfClosing:
			bad("needs %s between its tags, and is self-closed", c.inner)
		}
	}

	return problems
}

// positions is how many parameters c lets a call give by position.
func positions(c *contract) int {
	n := 0

	for _, p := range c.params {
		if p.ByPosition {
			n++
		}
	}

	return n
}

// fits is whether a shortcode that takes typ may be given v: an int fits a float64.
func fits(v any, typ string) bool {
	switch v.(type) {
	case string:
		return typ == "string" || typ == "any"
	case bool:
		return typ == "bool" || typ == "any"
	case int:
		return typ == "int" || typ == "float64" || typ == "any"
	default:
		return typ == "float64" || typ == "any"
	}
}

// describe is v as Hugo gives it, with its type.
func describe(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("the string %q", s)
	}

	return fmt.Sprintf("the %T %v", v, v)
}

// quoteHint tells a call to quote a value where the shortcode takes a string.
func quoteHint(typ string) string {
	if typ == "string" {
		return ": quote it"
	}

	return ""
}
