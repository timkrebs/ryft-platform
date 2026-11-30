package db

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestMigratePushTokenOneAccount(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := migrateTo(ctx, pool, quiet, 75); err != nil {
		t.Fatal(err)
	}
	const (
		a      = "11111111-2222-4333-8444-555555555555"
		b      = "22222222-2222-4333-8444-555555555555"
		device = "33333333-2222-4333-8444-555555555555"
		tied   = "44444444-2222-4333-8444-555555555555"
	)
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1), ($2)`, a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO push_tokens (user_id, device_id, token, env, updated_at) VALUES
		($1, $3, repeat('a',64), 'sandbox', '2026-11-28 12:00:00.123455+00'),
		($2, $3, repeat('b',64), 'sandbox', '2026-11-28 12:00:00.123456+00'),
		($2, $4, repeat('c',64), 'sandbox', '2026-11-28 12:00:00.123456+00'),
		($1, $4, repeat('d',64), 'sandbox', '2026-11-28 12:00:00.123456+00')`, a, b, device, tied); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	checkSurvivors := func() {
		t.Helper()
		if n := scalar[int](t, pool, `SELECT count(*) FROM push_tokens`); n != 2 {
			t.Errorf("want one binding per device, got %d bindings", n)
		}
		if !scalar[bool](t, pool, `SELECT EXISTS (SELECT 1 FROM push_tokens
			WHERE user_id=$1 AND device_id=$2 AND token=repeat('b',64))`, b, device) {
			t.Error("the newest binding must survive")
		}
		if !scalar[bool](t, pool, `SELECT EXISTS (SELECT 1 FROM push_tokens
			WHERE user_id=$1 AND device_id=$2 AND token=repeat('d',64))`, a, tied) {
			t.Error("an exact timestamp tie must keep the lower user_id")
		}
	}
	checkSurvivors()

	_, err := pool.Exec(ctx, `INSERT INTO push_tokens (user_id, device_id, token, env)
		VALUES ($1, $2, repeat('e',64), 'sandbox')`, a, device)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "23505" || pgErr.ConstraintName != "push_tokens_one_account_per_device" {
		t.Fatalf("want device uniqueness violation, got %v", err)
	}

	body, err := migrations.ReadFile("migrations/0079_push_token_one_account.sql")
	if err != nil {
		t.Fatal(err)
	}
	// The migrator runs each file in a transaction (LOCK TABLE needs one).
	if err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, string(body))
		return err
	}); err != nil {
		t.Fatalf("rerun migration: %v", err)
	}
	checkSurvivors()

	// 0080: the registering session's iat, unknown (NULL) for every existing binding.
	if n := scalar[int](t, pool, `SELECT count(*) FROM push_tokens WHERE auth_iat IS NULL`); n != 2 {
		t.Fatalf("existing bindings have no auth_iat: %d of 2", n)
	}
}

// D327: 0079's first statement locks push_tokens against writes and not reads:
// no registration can add a second binding of a device between the cleanup and
// the index build, and notify's reads go on meanwhile.
func TestMigratePushTokenOneAccountLocksWritesFirst(t *testing.T) {
	body, err := migrations.ReadFile("migrations/0079_push_token_one_account.sql")
	if err != nil {
		t.Fatal(err)
	}
	var code []string // the file without its comment lines
	for _, l := range strings.Split(string(body), "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "--") {
			code = append(code, l)
		}
	}
	var stmts []string
	for _, s := range strings.Split(strings.Join(code, " "), ";") {
		if s = strings.TrimSpace(s); s != "" {
			stmts = append(stmts, s)
		}
	}
	if len(stmts) == 0 || stmts[0] != "LOCK TABLE push_tokens IN SHARE ROW EXCLUSIVE MODE" {
		t.Fatalf("0079 must lock writers out first, starts with %q", stmts)
	}

	pool := freshDB(t, false)
	ctx := context.Background()
	if err := migrateTo(ctx, pool, quiet, 75); err != nil {
		t.Fatal(err)
	}
	const user, device = "11111111-2222-4333-8444-555555555555", "33333333-2222-4333-8444-555555555555"
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, user); err != nil {
		t.Fatal(err)
	}
	mig, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = mig.Rollback(ctx) }()
	if _, err := mig.Exec(ctx, stmts[0]); err != nil {
		t.Fatal(err)
	}
	other := func(q string, args ...any) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '200ms'`); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, q, args...)
		return err
	}
	if err := other(`SELECT count(*) FROM push_tokens`); err != nil {
		t.Fatalf("a read during the migration: %v", err)
	}
	err = other(`INSERT INTO push_tokens (user_id, device_id, token, env) VALUES ($1, $2, repeat('a',64), 'sandbox')`, user, device)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("a write during the migration must wait for it, got %v", err)
	}
	for _, s := range stmts[1:] {
		if _, err := mig.Exec(ctx, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}
