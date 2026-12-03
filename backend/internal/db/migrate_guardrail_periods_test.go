package db

import (
	"context"
	"testing"
)

// 0101 (D380): the account's guardrail period. notify claims it and ends it on a GREEN day (UPDATE of seen_on only);
// the api erases it (a withdrawal, a merge); nobody else, and no API role of Supabase, touches it. RLS is on.
func TestGuardrailPeriodGrants(t *testing.T) {
	pool := freshDB(t, true)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid = 'public.coach_guardrail_periods'::regclass`) {
		t.Error("row level security is off on coach_guardrail_periods")
	}
	for _, c := range []struct {
		role, privilege string
		want            bool
	}{
		{"ryft_notify", "SELECT", true}, {"ryft_notify", "INSERT", true}, {"ryft_notify", "DELETE", true},
		{"ryft_notify", "UPDATE", false}, // by column only, below
		{"ryft_api", "SELECT", true}, {"ryft_api", "DELETE", true}, {"ryft_api", "INSERT", false}, {"ryft_api", "UPDATE", false},
		{"ryft_ingest", "SELECT", false}, {"ryft_scoring", "SELECT", false},
		{"anon", "SELECT", false}, {"authenticated", "SELECT", false}, {"service_role", "SELECT", false},
	} {
		if got := scalar[bool](t, pool, `SELECT has_table_privilege($1, 'public.coach_guardrail_periods', $2)`, c.role, c.privilege); got != c.want {
			t.Errorf("%s %s coach_guardrail_periods: %v, want %v", c.role, c.privilege, got, c.want)
		}
	}
	for col, want := range map[string]bool{"seen_on": true, "claimed_on": false, "user_id": false} {
		if got := scalar[bool](t, pool, `SELECT has_column_privilege('ryft_notify', 'public.coach_guardrail_periods', $1, 'UPDATE')`, col); got != want {
			t.Errorf("ryft_notify UPDATE coach_guardrail_periods.%s: %v, want %v", col, got, want)
		}
	}
}
