package db

import (
	"context"
	"testing"
)

// 0115 (D439): app.design_direction ships dark (enabled, 0 %, an empty allow-list), and a rerun keeps what the
// operator set since.
func TestMigrateDesignDirectionFlag(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT enabled AND rollout_pct = 0 AND cardinality(allow_user_ids) = 0
		FROM feature_flags WHERE key = 'app.design_direction'`) {
		t.Fatal("app.design_direction ships enabled at 0 % with an empty allow-list")
	}
	if _, err := pool.Exec(ctx, `UPDATE feature_flags SET enabled = false, rollout_pct = 100 WHERE key = 'app.design_direction'`); err != nil {
		t.Fatal(err)
	}
	body, err := migrations.ReadFile("migrations/0115_app_design_direction_flag.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(body)); err != nil {
		t.Fatalf("0115 a second time: %v", err)
	}
	if !scalar[bool](t, pool, `SELECT NOT enabled AND rollout_pct = 100 FROM feature_flags WHERE key = 'app.design_direction'`) {
		t.Error("a rerun of 0115 overwrote the operator's setting")
	}
}
