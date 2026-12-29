package maintain

import (
	"strings"
	"testing"
)

// TestQueriesAreLogged: every query a database runs is logged, in a
// transaction too. The logging is the webapp library's, which also keeps
// a query's arguments out of the log; open.go only has every query go
// through it.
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
		`return &DB{Queries: New(sqlite.Logged("user", db)), db: db}, nil`,
		`return fn(New(sqlite.Logged("user", tx)))`,
	} {
		if !strings.Contains(sqlite, want) {
			t.Errorf("open.go lacks %q:\n%s", want, sqlite)
		}
	}

	if strings.Contains(sqlite, "d.Queries.WithTx(") {
		t.Error("a transaction's queries bypass the logging")
	}

	// A Postgres pool logs through the tracer postgres.Open gives it.
	if !strings.Contains(openPostgresText, "postgres.Open(ctx, dsn,") {
		t.Errorf("open.go opens the pool without the webapp library's tracer:\n%s", openPostgresText)
	}
}
