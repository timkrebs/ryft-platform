package db

import "testing"

// 0124 (D469): each role holds exactly what the launch controls need of the two tables and of users.blocked_at,
// RLS is on, and anon and authenticated reach none of it (TestCatalogClosedToAPIRoles checks the rest).
func TestLaunchControlsGrants(t *testing.T) {
	pool := freshDB(t, true)
	if err := Migrate(t.Context(), pool, quiet); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"public.maintenance_pauses", "public.scoring_deferred"} {
		if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid=$1::regclass`, table) {
			t.Errorf("%s: missing RLS", table)
		}
	}
	type grant struct{ role, table, priv string }
	want := map[grant]bool{}
	for _, p := range []string{"SELECT", "INSERT", "UPDATE", "DELETE"} {
		want[grant{"ryft_api", "public.maintenance_pauses", p}] = true
	}
	for _, r := range []string{"ryft_ingest", "ryft_scoring", "ryft_notify"} {
		want[grant{r, "public.maintenance_pauses", "SELECT"}] = true
	}
	for _, p := range []string{"SELECT", "INSERT", "DELETE"} {
		want[grant{"ryft_scoring", "public.scoring_deferred", p}] = true
	}
	for _, role := range []string{"ryft_api", "ryft_ingest", "ryft_scoring", "ryft_notify", "anon", "authenticated"} {
		for _, table := range []string{"public.maintenance_pauses", "public.scoring_deferred"} {
			for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE"} {
				got := scalar[bool](t, pool, `SELECT has_table_privilege($1, $2, $3)`, role, table, priv)
				if got != want[grant{role, table, priv}] {
					t.Errorf("%s %s on %s: %v", role, priv, table, got)
				}
			}
		}
	}
	// Every service that loads the user row reads the block; only the api writes it.
	for _, role := range []string{"ryft_api", "ryft_ingest", "ryft_scoring", "ryft_notify"} {
		if !scalar[bool](t, pool, `SELECT has_column_privilege($1, 'public.users', 'blocked_at', 'SELECT')`, role) {
			t.Errorf("%s cannot read users.blocked_at", role)
		}
	}
	for _, role := range []string{"ryft_scoring", "ryft_notify"} {
		if scalar[bool](t, pool, `SELECT has_column_privilege($1, 'public.users', 'blocked_at', 'UPDATE')`, role) {
			t.Errorf("%s may write users.blocked_at", role)
		}
	}
	for _, role := range []string{"anon", "authenticated"} {
		if scalar[bool](t, pool, `SELECT has_column_privilege($1, 'public.users', 'blocked_at', 'SELECT')`, role) {
			t.Errorf("%s can read users.blocked_at", role)
		}
	}
}
