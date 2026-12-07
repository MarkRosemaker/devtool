package maintain

import (
	"strings"
	"testing"
)

// TestQueriesAreLogged: every query a database runs is logged by name and
// duration, in a transaction too, and never with its arguments, which are
// the data the database holds.
func TestQueriesAreLogged(t *testing.T) {
	b, err := render(openTmpl, struct {
		Package, Repo, Driver, Per string
		Imports                    []string
		Encrypted                  bool
	}{"user", "app", "sqlite", "", []string{"modernc.org/sqlite"}, false})
	if err != nil {
		t.Fatal(err)
	}

	sqlite := string(b)

	for _, want := range []string{
		"return &DB{Queries: New(logged{db}), db: db}, nil",
		"if err := fn(New(logged{tx})); err != nil {",
		"type logged struct{ DBTX }",
		"func (l logged) ExecContext(",
		"func (l logged) QueryContext(",
		"func (l logged) QueryRowContext(",
		"logQuery(ctx, query, start, row.Err())",
		"const slowQuery = 250 * time.Millisecond",
		"errors.Is(err, sql.ErrNoRows)",
		`slog.String("database", "user")`,
		`strings.CutPrefix(query, "-- name: ")`,
		"strings.ToLower(words[0])",
	} {
		if !strings.Contains(sqlite, want) {
			t.Errorf("open.go lacks %q:\n%s", want, sqlite)
		}
	}

	if strings.Contains(sqlite, "d.Queries.WithTx(") {
		t.Error("a transaction's queries bypass the logging")
	}

	for name, src := range map[string]string{"SQLite": sqlite, "Postgres": openPostgresText} {
		_, logging, ok := strings.Cut(src, "func logQuery(")
		if !ok {
			t.Fatalf("%s has no logQuery", name)
		}

		if strings.Contains(logging, "args") || strings.Contains(logging, "data.Args") {
			t.Errorf("%s logs a query's arguments:\n%s", name, logging)
		}
	}
}
