// Package diagnose sums up how a web app is doing, for whoever corrects it:
// its errors grouped, and the lines leading up to the latest, from its logs on
// Render or the files it writes on the machine it runs on.
package diagnose

import (
	"bufio"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
	"unicode"
)

// Entry is one line of a log.
type Entry struct {
	Time    time.Time
	Level   string // DEBUG, INFO, WARN or ERROR; "" where the line says none
	Message string
	Error   string // its "error", where it has one
	Line    string // as written
}

// serious says it is a warning or an error.
func (e Entry) serious() bool { return e.Level == "WARN" || e.Level == "ERROR" }

// Parse reads a line as slog's JSON handler writes it, and any other line as
// its message, at the time given and the level given, either of which the
// line's own wins over.
func Parse(line string, at time.Time, level string) Entry {
	e := Entry{Time: at, Level: levelOf(level), Message: line, Line: line}

	var rec struct {
		Time  time.Time      `json:"time"`
		Level string         `json:"level"`
		Msg   *string        `json:"msg"`
		Error jsontext.Value `json:"error"`
	}

	if json.Unmarshal([]byte(line), &rec) != nil || rec.Msg == nil {
		return e
	}

	e.Message = *rec.Msg

	if !rec.Time.IsZero() {
		e.Time = rec.Time
	}

	if rec.Level != "" {
		e.Level = levelOf(rec.Level)
	}

	if len(rec.Error) > 0 && json.Unmarshal(rec.Error, &e.Error) != nil {
		e.Error = string(rec.Error)
	}

	return e
}

// levelOf is a level as slog names it, whoever named it.
func levelOf(s string) string {
	s = strings.ToUpper(s)
	if s == "WARNING" {
		return "WARN"
	}

	return s
}

// Read parses each line of r.
func Read(r io.Reader) ([]Entry, error) {
	var entries []Entry

	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 4<<20)

	for sc.Scan() {
		if line := strings.TrimSpace(sc.Text()); line != "" {
			entries = append(entries, Parse(line, time.Time{}, ""))
		}
	}

	return entries, sc.Err()
}

// Group is the warnings or errors that say the same, but for their numbers.
type Group struct {
	Level, Message, Error string // as the latest said them
	Count                 int
	First, Last           time.Time
}

// Report is what is known of the app.
type Report struct {
	// Source is where the lines came from.
	Source string

	// Status says how the app stands, a line each: whether it answers, how its
	// last deploys ended, what its host saw.
	Status []string

	Entries []Entry
}

// Groups are the warnings and errors among the entries, the latest first.
func (r Report) Groups() []Group {
	var groups []*Group

	byKey := map[string]*Group{}

	for _, e := range r.Entries {
		if !e.serious() {
			continue
		}

		key := e.Level + "\x00" + numberless(e.Message) + "\x00" + numberless(e.Error)

		g, ok := byKey[key]
		if !ok {
			g = &Group{First: e.Time}
			byKey[key] = g
			groups = append(groups, g)
		}

		g.Level, g.Message, g.Error = e.Level, e.Message, e.Error
		g.Count++
		g.Last = e.Time
	}

	slices.SortStableFunc(groups, func(a, b *Group) int { return b.Last.Compare(a.Last) })

	out := make([]Group, len(groups))
	for i, g := range groups {
		out[i] = *g
	}

	return out
}

// numberless is s with every run of digits one #, so an error naming a port
// or an ID groups with the same one naming another.
func numberless(s string) string {
	var b strings.Builder

	digits := false

	for _, r := range s {
		if unicode.IsDigit(r) {
			if !digits {
				b.WriteByte('#')
			}

			digits = true

			continue
		}

		digits = false

		b.WriteRune(r)
	}

	return b.String()
}

// Tail is the n entries up to the latest warning or error, it included, or
// the last n where there is none.
func (r Report) Tail(n int) []Entry {
	end := len(r.Entries)

	for i, v := range slices.Backward(r.Entries) {
		if v.serious() {
			end = i + 1

			break
		}
	}

	return r.Entries[max(0, end-n):end]
}

// Write writes the report for a person or an agent to read: where it is
// from, how the app stands, its warnings and errors grouped, and the lines
// leading up to the latest.
func (r Report) Write(w io.Writer, lines int) error {
	var b strings.Builder

	fmt.Fprintf(&b, "Diagnosis of %s\n", r.Source)

	for _, s := range r.Status {
		fmt.Fprintf(&b, "- %s\n", s)
	}

	groups := r.Groups()
	if len(groups) == 0 {
		fmt.Fprintf(&b, "\nNo warnings or errors in %d lines.\n", len(r.Entries))
	} else {
		fmt.Fprintf(&b, "\nWarnings and errors in %d lines, the latest first:\n", len(r.Entries))

		for _, g := range groups {
			fmt.Fprintf(&b, "- %s %s", g.Level, g.Message)

			if g.Error != "" {
				fmt.Fprintf(&b, ": %s", g.Error)
			}

			fmt.Fprintf(&b, " (%s)\n", span(g))
		}
	}

	if tail := r.Tail(lines); len(tail) > 0 {
		what := "The last lines"
		if len(groups) > 0 {
			what = "The lines up to the latest"
		}

		fmt.Fprintf(&b, "\n%s:\n", what)

		for _, e := range tail {
			fmt.Fprintf(&b, "%s\n", e.Line)
		}
	}

	_, err := io.WriteString(w, b.String())

	return err
}

// span says how often and when a group happened.
func span(g Group) string {
	at := func(t time.Time) string { return t.UTC().Format(time.DateTime) }

	if g.Time() {
		if g.Count == 1 {
			return "once, " + at(g.Last)
		}

		return fmt.Sprintf("%d times, %s to %s", g.Count, at(g.First), at(g.Last))
	}

	if g.Count == 1 {
		return "once"
	}

	return fmt.Sprintf("%d times", g.Count)
}

// Time says the group's lines said when.
func (g Group) Time() bool { return !g.Last.IsZero() }
