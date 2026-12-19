package db

import "testing"

// 0117 (D442): the erasure job's three marks are nullable columns of consents that the api may write, and the pending
// jobs have a partial index. A consent row that exists before the migration gets no job.
func TestMigrateHealthErasureJobs(t *testing.T) {
	pool := freshDB(t, true)
	ctx := t.Context()
	if err := migrateTo(ctx, pool, quiet, 116); err != nil {
		t.Fatal(err)
	}
	const user = "00000000-0000-0000-0000-000000000117"
	if _, err := pool.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, revoked_at) VALUES ($1, 'health_processing', '2026-12-17', now())`, user); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"erase_due_at", "erase_attempted_at", "erased_at"} {
		if !scalar[bool](t, pool, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema = 'public' AND table_name = 'consents'
			AND column_name = $1 AND data_type = 'timestamp with time zone' AND is_nullable = 'YES')`, column) {
			t.Errorf("consents.%s must be a nullable timestamptz", column)
		}
		if !scalar[bool](t, pool, `SELECT has_column_privilege('ryft_api', 'public.consents', $1, 'UPDATE')`, column) {
			t.Errorf("ryft_api cannot update consents.%s", column)
		}
		for _, role := range []string{"ryft_ingest", "ryft_scoring"} {
			if scalar[bool](t, pool, `SELECT has_column_privilege($1, 'public.consents', $2, 'UPDATE')`, role, column) {
				t.Errorf("%s can update consents.%s", role, column)
			}
		}
	}
	if !scalar[bool](t, pool, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = 'public' AND indexname = 'consents_erase_pending'
		AND indexdef LIKE '%WHERE%erase_due_at IS NOT NULL%erased_at IS NULL%')`) {
		t.Error("the partial index of pending erasure jobs is missing")
	}
	if !scalar[bool](t, pool, `SELECT count(*) = 1 AND bool_and(erase_due_at IS NULL AND erase_attempted_at IS NULL AND erased_at IS NULL) FROM consents`) {
		t.Error("a consent row from before the migration got a job")
	}
}
