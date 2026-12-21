package db

import "testing"

func TestWaitlistPrivate(t *testing.T) {
	pool := freshDB(t, true)
	if err := Migrate(t.Context(), pool, quiet); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"ryft_waitlist.entries", "ryft_waitlist.campaign"} {
		if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid=$1::regclass`, name) {
			t.Fatal("missing RLS")
		}
		for _, role := range []string{"anon", "authenticated", "service_role", "ryft_ingest", "ryft_scoring", "ryft_notify"} {
			if scalar[bool](t, pool, `SELECT has_schema_privilege($1,'ryft_waitlist','USAGE') OR has_any_column_privilege($1,$2,'SELECT,INSERT,UPDATE') OR has_table_privilege($1,$2,'DELETE')`, role, name) {
				t.Fatalf("%s can access %s", role, name)
			}
		}
	}
	if scalar[bool](t, pool, `SELECT has_column_privilege('ryft_api','ryft_waitlist.entries','address','UPDATE') OR has_table_privilege('ryft_api','ryft_waitlist.campaign','DELETE,INSERT')`) {
		t.Fatal("excess grants")
	}
}
