package db

import (
	"testing"

	"github.com/google/uuid"
)

func TestMigratePlusSandboxTesters(t *testing.T) {
	pool := freshDB(t, true)
	ctx := t.Context()
	if err := migrateTo(ctx, pool, quiet, 104); err != nil {
		t.Fatal(err)
	}
	// Simulate PR #344 already applying version 0105. Plus still needs its own migration (0107).
	if _, err := pool.Exec(ctx, `INSERT INTO schema_migrations(version) VALUES (105)`); err != nil {
		t.Fatal(err)
	}
	listed, missing := uuid.New(), uuid.New()
	if _, err := pool.Exec(ctx, `INSERT INTO users (id, name) VALUES ($1, 'synthetic')`, listed); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE feature_flags SET enabled=false, rollout_pct=100,
		allow_user_ids=ARRAY[$1::uuid,$1::uuid,$2::uuid] WHERE key='plus.enabled'`, listed, missing); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT count(*)=1 AND bool_and(user_id=$1 AND
		reason='moved from the plus.enabled allow-list (D414)' AND added_by='migration' AND added_at IS NOT NULL)
		FROM plus_sandbox_testers`, listed) {
		t.Fatal("migration did not copy only the existing listed account")
	}
	if !scalar[bool](t, pool, `SELECT NOT enabled AND rollout_pct=100 AND cardinality(allow_user_ids)=3
		FROM feature_flags WHERE key='plus.enabled'`) {
		t.Error("migration changed the purchase flag")
	}
	if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid='public.plus_sandbox_testers'::regclass`) {
		t.Error("tester table must have RLS")
	}
	for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		if !scalar[bool](t, pool, `SELECT has_table_privilege('ryft_api','public.plus_sandbox_testers',$1)`, privilege) {
			t.Errorf("ryft_api lacks %s", privilege)
		}
	}
	for _, role := range []string{"ryft_ingest", "ryft_scoring", "ryft_notify", "anon", "authenticated", "service_role"} {
		if scalar[bool](t, pool, `SELECT has_table_privilege($1,'public.plus_sandbox_testers','SELECT,INSERT,UPDATE,DELETE')`, role) {
			t.Errorf("%s has tester table access", role)
		}
	}
}
