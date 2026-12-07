package testdb

import (
	"context"
	"io"
	"log/slog"
	"os"
	"regexp"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/db"
)

func quietLog() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

// The key is a stable hex SHA-256, and the template's name carries its start.
func TestMigrationsKey(t *testing.T) {
	k := db.MigrationsKey()
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(k) || k != db.MigrationsKey() {
		t.Fatalf("key %q", k)
	}
	if TemplateName() != "ryft_tmpl_"+k[:16] {
		t.Fatalf("template %q", TemplateName())
	}
}

// Two Fresh databases are two databases, each with every migration applied (as many
// as Migrate records in a database of its own, which is a no-op on a copy), and a
// change in one is not seen in the other. Needs RYFT_TEST_POSTGRES_URL.
func TestFresh(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server")
	}
	ctx := context.Background()
	nameA, dsnA := Fresh(t, admin, "ryft_testdbtest")
	nameB, dsnB := Fresh(t, admin, "ryft_testdbtest")
	if nameA == nameB {
		t.Fatalf("one name twice: %s", nameA)
	}
	open := func(dsn string) *pgx.Conn {
		t.Helper()
		c, err := pgx.Connect(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close(context.Background()) })
		return c
	}
	a, b := open(dsnA), open(dsnB)
	count := func(c *pgx.Conn) (n int) {
		t.Helper()
		if err := c.QueryRow(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count(a)
	if before == 0 || count(b) != before {
		t.Fatalf("migrations: a %d, b %d", before, count(b))
	}
	// Migrate on the copy applies nothing: the template holds every migration.
	pool, err := db.Connect(ctx, dsnA, 2)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, quietLog()); err != nil {
		t.Fatal(err)
	}
	if count(a) != before {
		t.Fatalf("Migrate on a copy applied %d more", count(a)-before)
	}
	if _, err := a.Exec(ctx, `CREATE TABLE testdb_only_a (x int)`); err != nil {
		t.Fatal(err)
	}
	var seen bool
	if err := b.QueryRow(ctx, `SELECT to_regclass('testdb_only_a') IS NOT NULL`).Scan(&seen); err != nil {
		t.Fatal(err)
	}
	if seen {
		t.Fatal("a table created in one Fresh database is visible in the other")
	}
}
