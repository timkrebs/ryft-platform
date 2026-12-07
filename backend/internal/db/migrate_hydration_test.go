package db

import "testing"

func TestHydrationMigrationGrants(t *testing.T) {
	pool := freshDB(t, true)
	if err := Migrate(t.Context(), pool, quiet); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT enabled AND rollout_pct = 0 AND cardinality(allow_user_ids) = 0
		FROM feature_flags WHERE key='hydration.enabled'`) {
		t.Fatal("hydration rollout must ship dark")
	}
	for _, table := range []string{"public.hydration_tags", "public.hydration_logs", "public.hydration_sync_state"} {
		if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid=$1::regclass`, table) {
			t.Errorf("RLS is off on %s", table)
		}
		for _, role := range []string{"ryft_api", "ryft_notify", "ryft_ingest", "ryft_scoring", "anon", "authenticated", "service_role"} {
			for _, privilege := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
				want := role == "ryft_api" && privilege != "DELETE"
				if got := scalar[bool](t, pool, `SELECT has_table_privilege($1,$2,$3)`, role, table, privilege); got != want {
					t.Errorf("%s %s on %s: %v, want %v", role, privilege, table, got, want)
				}
			}
		}
	}
}
