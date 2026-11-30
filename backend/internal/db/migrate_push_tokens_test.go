package db

import (
	"context"
	"errors"
	"testing"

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
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("rerun migration: %v", err)
	}
	checkSurvivors()
}
