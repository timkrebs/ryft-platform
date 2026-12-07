package testdb

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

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

// A copy equals a per-test Migrate only while no migration sets what CREATE DATABASE ...
// TEMPLATE does not copy: database-level settings and privileges, per-database role
// settings, or anything keyed on the database's name. One that does fails here; give it
// a per-test step in the helpers (or drop the template) before allowing it.
func TestMigrationsCopyWithTheTemplate(t *testing.T) {
	files, err := filepath.Glob("../../db/migrations/*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("migrations: %v %v", files, err)
	}
	notCopied := regexp.MustCompile(`(?i)\b(ALTER\s+DATABASE|ON\s+DATABASE|IN\s+DATABASE|current_database|current_catalog)\b`)
	lineComment := regexp.MustCompile(`--[^\n]*`) // prose in comments may say "in database"
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b = lineComment.ReplaceAll(b, nil)
		if m := notCopied.Find(b); m != nil {
			t.Errorf("%s uses %q, which a template copy does not carry", filepath.Base(f), m)
		}
	}
}

// Exercise the server lock directly so the in-process cache and mutex cannot
// serialize the callers. Other test packages share TemplateName on this server.
func TestConcurrentTemplateAcrossAdminDatabases(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	suffix := fmt.Sprintf("%x", rand.Uint64())
	second, tmpl := "ryft_admin_"+suffix, "ryft_tmpl_test_"+suffix
	orphan := "ryft_tmplbuild_test_" + suffix
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	query := u.Query()
	query.Set("application_name", tmpl)
	u.RawQuery = query.Encode()
	adminA := u.String()
	u.Path = "/" + second
	adminB := u.String()
	u.Path = "/postgres"
	maintenance := u.String()

	conn, err := pgx.Connect(ctx, maintenance)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close(context.Background())
	drop := func(name string) {
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := exec(ctx, maintenance, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)"); err != nil {
				t.Error(err)
			}
		})
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, templateLock); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{second, orphan} {
		if _, err := conn.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
			t.Fatal(err)
		}
		drop(name)
	}
	drop(tmpl)
	u.Path = "/" + orphan
	// A leftover may still have a backend. The sweep must drop it while holding the lock.
	leftover, err := pgx.Connect(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer leftover.Close(context.Background())

	admins := []string{adminA, adminB}
	results := make(chan error, len(admins))
	for _, dsn := range admins {
		go func() { results <- ensureTemplateOnServer(ctx, dsn, tmpl) }()
	}
	// Both calls must queue in postgres before either can start building.
	waitCtx, stopWaiting := context.WithTimeout(ctx, 10*time.Second)
	defer stopWaiting()
	var waiting int
	for waitCtx.Err() == nil {
		if err := conn.QueryRow(waitCtx, `SELECT count(*) FROM pg_stat_activity
			WHERE application_name = $1 AND datname = 'postgres'
			AND wait_event_type = 'Lock' AND wait_event = 'advisory'`, tmpl).Scan(&waiting); err != nil {
			t.Error(err)
			break
		}
		if waiting == len(admins) {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if waiting != len(admins) {
		t.Errorf("saw %d of %d template initializers waiting on the postgres lock", waiting, len(admins))
	}
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_unlock($1)`, templateLock); err != nil {
		t.Error(err)
		cancel()
	}
	for range admins {
		if err := <-results; err != nil {
			t.Errorf("initialize template: %v", err)
		}
	}

	// Take the lock again so another package's legitimate build cannot affect the count.
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, templateLock); err != nil {
		t.Fatal(err)
	}
	var templates, builds int
	if err := conn.QueryRow(ctx, `SELECT count(*) FILTER (WHERE datname = $1),
		count(*) FILTER (WHERE datname LIKE 'ryft\_tmplbuild\_%') FROM pg_database`, tmpl).Scan(&templates, &builds); err != nil {
		t.Fatal(err)
	}
	if templates != 1 || builds != 0 {
		t.Fatalf("found %d templates and %d leftover builds, want 1 template and 0 builds", templates, builds)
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
