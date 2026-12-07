package testdb

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/url"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/db"
)

// templateLock is the session-level advisory lock (in the database of the admin URL)
// a process holds while it looks for or builds the template, so two packages never
// build it at once. testsupport.RoleLockKey is 7419099.
const templateLock = 7419100

var (
	mu     sync.Mutex
	ready  = map[string]bool{}  // admin URL -> template exists (this process checked or built it)
	failed = map[string]error{} // admin URL -> the build failed in this process; not retried per test
)

// TemplateName is the template database of the current migrations.
func TemplateName() string { return "ryft_tmpl_" + db.MigrationsKey()[:16] }

// Fresh creates a database for t, named prefix_<random>, as a copy of the migrated
// template on the server of admin (a superuser URL, RYFT_TEST_POSTGRES_URL), and drops
// it when t ends (after the cleanups t registers later, such as closing a pool). It
// returns the database's name and URL. A build ensures the service roles the migrations
// grant to; a caller that needs them (a copy has the grants, the roles are cluster-wide)
// still calls db.EnsureServiceRoles itself, as the package helpers do.
func Fresh(t testing.TB, admin, prefix string) (name, dsn string) {
	t.Helper()
	ctx := context.Background()
	tmpl, err := ensureTemplate(ctx, admin)
	if err != nil {
		t.Fatalf("testdb: template: %v", err)
	}
	name = fmt.Sprintf("%s_%d", prefix, rand.Uint32()) //nolint:gosec // a unique database name, not a secret
	if err := exec(ctx, admin, "CREATE DATABASE "+name+" TEMPLATE "+tmpl); err != nil {
		t.Fatalf("testdb: %v", err)
	}
	t.Cleanup(func() {
		_ = exec(context.Background(), admin, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return name, u.String()
}

// exec runs one statement on its own connection to the admin URL (CREATE and DROP
// DATABASE cannot run in a transaction or a pool's prepared path).
func exec(ctx context.Context, admin, sql string) error {
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close(context.Background()) }()
	_, err = conn.Exec(ctx, sql)
	return err
}

// ensureTemplate returns the template's name, building it under the advisory lock when
// the server does not have it yet. It is built as ryft_tmplbuild_<random> and renamed
// only when every migration applied, so a template that exists is complete; a build
// left behind by a killed process is dropped by the next builder (it holds the lock, so
// no build is running).
func ensureTemplate(ctx context.Context, admin string) (string, error) {
	tmpl := TemplateName()
	mu.Lock()
	defer mu.Unlock()
	if ready[admin] {
		return tmpl, nil
	}
	if err := failed[admin]; err != nil {
		return "", fmt.Errorf("an earlier build in this process failed: %w", err)
	}
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close(context.Background()) }() // closing the session releases the lock
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock($1)`, templateLock); err != nil {
		return "", err
	}
	var exists bool
	if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, tmpl).Scan(&exists); err != nil {
		return "", err
	}
	if !exists {
		if err := build(ctx, conn, admin, tmpl); err != nil {
			failed[admin] = err
			return "", err
		}
	}
	ready[admin] = true
	return tmpl, nil
}

func build(ctx context.Context, conn *pgx.Conn, admin, tmpl string) error {
	rows, err := conn.Query(ctx, `SELECT datname FROM pg_database WHERE datname LIKE 'ryft\_tmplbuild\_%'`)
	if err != nil {
		return err
	}
	orphans, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	// Without FORCE, errors ignored: the lock is per database, so a run whose admin URL
	// names another database on this server may be building one right now (55006, in use).
	for _, o := range orphans {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+o)
	}
	root, err := db.Connect(ctx, admin, 2)
	if err != nil {
		return err
	}
	defer root.Close()
	// The migrations grant to the service roles, which are cluster-wide.
	if err := db.EnsureServiceRoles(ctx, root); err != nil {
		return err
	}
	tmp := fmt.Sprintf("ryft_tmplbuild_%d", rand.Uint32()) //nolint:gosec // a unique database name, not a secret
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+tmp); err != nil {
		return err
	}
	u, err := url.Parse(admin)
	if err != nil {
		return err
	}
	u.Path = "/" + tmp
	pool, err := db.Connect(ctx, u.String(), 4)
	if err != nil {
		return err
	}
	err = db.Migrate(ctx, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	pool.Close()
	if err != nil {
		_, _ = conn.Exec(ctx, "DROP DATABASE IF EXISTS "+tmp+" WITH (FORCE)")
		return err
	}
	// Nobody may be connected to a template while it is copied; RENAME and CREATE ...
	// TEMPLATE wait up to 5 s for the closed pool's backends to exit. Connections are
	// refused afterwards (a psql or IDE session would block every copy); a superuser still
	// copies it, and a copy allows connections (CREATE DATABASE's default).
	if _, err := conn.Exec(ctx, "ALTER DATABASE "+tmp+" WITH ALLOW_CONNECTIONS false"); err != nil {
		return err
	}
	_, err = conn.Exec(ctx, "ALTER DATABASE "+tmp+" RENAME TO "+tmpl)
	return err
}
