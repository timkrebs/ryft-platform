package db

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

// D477 (0134): private barcode links. The composite key admits only the account's own food, RLS scopes every row
// to nutrition.account() under ryft_api, no other role has a privilege, nothing public reads the table, and the
// food and the account cascade.
func TestBarcodeLinksArePrivate(t *testing.T) {
	pool := freshDB(t, true)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	const (
		userA      = "0b000000-0000-4000-8000-00000000000a"
		userB      = "0b000000-0000-4000-8000-00000000000b"
		publicFood = "0b000000-0000-4000-8000-0000000000f0"
		foodA      = "0b000000-0000-4000-8000-0000000000fa"
		foodA2     = "0b000000-0000-4000-8000-0000000000a2"
		inactiveA  = "0b000000-0000-4000-8000-0000000000ac"
		foodB      = "0b000000-0000-4000-8000-0000000000fb"
		gtin       = "04012345678901"
	)
	if _, err := pool.Exec(ctx, `
INSERT INTO users(id) VALUES ('`+userA+`'), ('`+userB+`');
INSERT INTO nutrition.foods(id, owner_user_id, canonical_name, food_type, quality, status) VALUES
  ('`+publicFood+`', NULL, 'Milch 1,5 %', 'branded', 'source_reported', 'active'),
  ('`+foodA+`', '`+userA+`', 'Haferdrink ungesuesst', 'custom', 'user_reported', 'active'),
  ('`+foodA2+`', '`+userA+`', 'Haferdrink Barista', 'custom', 'user_reported', 'active'),
  ('`+inactiveA+`', '`+userA+`', 'Old', 'custom', 'user_reported', 'inactive'),
  ('`+foodB+`', '`+userB+`', 'Mine', 'custom', 'user_reported', 'active')`); err != nil {
		t.Fatal(err)
	}
	link := `INSERT INTO nutrition.barcode_links(id, user_id, food_id, gtin, market) VALUES (gen_random_uuid(), $1, $2, $3, $4)`
	code := func(err error) string {
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			return pg.Code
		}
		return ""
	}

	// The composite key, even for a caller that bypasses RLS: never a public food, never another account's.
	for _, c := range []struct{ name, user, food string }{
		{"public food", userA, publicFood},
		{"another account's food", userA, foodB},
	} {
		if _, err := pool.Exec(ctx, link, c.user, c.food, gtin, "DE"); code(err) != "23503" {
			t.Errorf("link to %s: err = %v, want a foreign key violation", c.name, err)
		}
	}
	for _, bad := range [][2]string{{"4012345678901", "DE"}, {"0401234567890X", "DE"}, {gtin, "de"}, {gtin, "DEU"}} {
		if _, err := pool.Exec(ctx, link, userA, foodA, bad[0], bad[1]); code(err) != "23514" {
			t.Errorf("link %q/%q: err = %v, want a check violation", bad[0], bad[1], err)
		}
	}
	if _, err := pool.Exec(ctx, link, userA, foodA, gtin, "DE"); err != nil {
		t.Fatalf("own food: %v", err)
	}
	if _, err := pool.Exec(ctx, link, userA, foodA, gtin, "DE"); code(err) != "23505" {
		t.Errorf("repeated link: err = %v, want a unique violation", err)
	}

	// asAPI runs one statement as ryft_api with the nutrition scope of user ("" = no scope), transaction-local.
	asAPI := func(user, q string, args ...any) (int64, error) {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(ctx) // a no-op after Commit
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE ryft_api`); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('ryft.nutrition_user', $1, true)`, user); err != nil {
			t.Fatal(err)
		}
		var n int64
		if strings.HasPrefix(q, "SELECT") {
			err = tx.QueryRow(ctx, q, args...).Scan(&n)
		} else {
			var tag pgconn.CommandTag
			tag, err = tx.Exec(ctx, q, args...)
			n = tag.RowsAffected()
		}
		if err != nil {
			return 0, err
		}
		return n, tx.Commit(ctx)
	}
	count := `SELECT count(*) FROM nutrition.barcode_links`
	if n, err := asAPI(userA, count); err != nil || n != 1 {
		t.Errorf("A sees %d own links (%v), want 1", n, err)
	}
	if n, err := asAPI(userB, count); err != nil || n != 0 {
		t.Errorf("B sees %d of A's links (%v)", n, err)
	}
	if n, err := asAPI("", count); err != nil || n != 0 {
		t.Errorf("no scope sees %d links (%v)", n, err)
	}
	if n, err := asAPI(userB, `SELECT count(*) FROM nutrition.barcode_links WHERE gtin = $1`, gtin); err != nil || n != 0 {
		t.Errorf("B's lookup of A's code finds %d (%v)", n, err)
	}
	if n, err := asAPI(userB, `DELETE FROM nutrition.barcode_links`); err != nil || n != 0 {
		t.Errorf("B deleted %d of A's links (%v)", n, err)
	}
	if n := scalar[int](t, pool, count); n != 1 {
		t.Fatalf("A's link gone after B's delete: %d rows", n)
	}

	// Inserts through RLS: only the account's own, active food, only as itself.
	if _, err := asAPI(userA, link, userA, foodA2, gtin, "AT"); err != nil {
		t.Errorf("A links its own active food: %v", err)
	}
	for _, c := range []struct{ name, scope, user, food string }{
		{"own inactive food", userA, userA, inactiveA},
		{"a row for another account", userA, userB, foodB},
		{"another account's food", userB, userB, foodA},
		{"a public food", userA, userA, publicFood},
		{"no scope", "", userA, foodA},
	} {
		if _, err := asAPI(c.scope, link, c.user, c.food, "00000000000017", "DE"); err == nil {
			t.Errorf("insert of %s accepted", c.name)
		} else if got := code(err); got != "42501" && got != "23503" {
			t.Errorf("insert of %s: %v, want an RLS or foreign key refusal", c.name, err)
		}
	}
	if _, err := asAPI(userA, `UPDATE nutrition.barcode_links SET market = 'AT'`); code(err) != "42501" {
		t.Errorf("API UPDATE: err = %v, want permission denied", err)
	}
	if n, err := asAPI(userA, `DELETE FROM nutrition.barcode_links WHERE food_id = $1`, foodA2); err != nil || n != 1 {
		t.Errorf("A unlinks: %d rows (%v), want 1", n, err)
	}

	// Grants: ryft_api has exactly SELECT, INSERT, DELETE; nobody else has anything.
	for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
		want := priv == "SELECT" || priv == "INSERT" || priv == "DELETE"
		if got := scalar[bool](t, pool, `SELECT has_table_privilege('ryft_api', 'nutrition.barcode_links', $1)`, priv); got != want {
			t.Errorf("ryft_api %s = %v, want %v", priv, got, want)
		}
		for _, role := range []string{"ryft_nutrition_etl", "ryft_notify", "ryft_ingest", "ryft_scoring", "anon", "authenticated", "service_role"} {
			if scalar[bool](t, pool, `SELECT has_table_privilege($1, 'nutrition.barcode_links', $2)`, role, priv) {
				t.Errorf("%s has %s on nutrition.barcode_links", role, priv)
			}
		}
	}
	if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid = 'nutrition.barcode_links'::regclass`) {
		t.Error("nutrition.barcode_links without RLS")
	}
	// Nothing public reads the table: the export view and every catalog function leave it out.
	if n := scalar[int](t, pool, `SELECT count(*) FROM pg_proc p JOIN pg_namespace s ON s.oid = p.pronamespace
		WHERE s.nspname = 'nutrition' AND p.prosrc LIKE '%barcode_links%'`); n != 0 {
		t.Errorf("%d nutrition functions read barcode_links", n)
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM pg_views WHERE schemaname = 'nutrition' AND definition LIKE '%barcode_links%'`); n != 0 {
		t.Errorf("%d nutrition views read barcode_links", n)
	}
	// The lookup and the account cascade use the UNIQUE index's (user_id, gtin) prefix; the food cascade its own.
	for _, def := range []string{"(user_id, gtin, market, food_id)", "(food_id)"} {
		if n := scalar[int](t, pool, `SELECT count(*) FROM pg_indexes WHERE schemaname = 'nutrition' AND tablename = 'barcode_links'
			AND indexdef LIKE '%' || $1`, def); n != 1 {
			t.Errorf("index %s: %d", def, n)
		}
	}

	// Re-running the file changes nothing (idempotent).
	sql, err := os.ReadFile("migrations/0134_barcode_links.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(sql)); err != nil {
		t.Fatalf("second run: %v", err)
	}

	// Lifecycle: the food's deletion cascades, then the account's.
	if _, err := pool.Exec(ctx, link, userA, foodA2, gtin, "AT"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, link, userB, foodB, gtin, "DE"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM nutrition.foods WHERE id = $1`, foodA); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM nutrition.barcode_links WHERE food_id = $1`, foodA); n != 0 {
		t.Errorf("%d links of a deleted food", n)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, userA); err != nil {
		t.Fatal(err)
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM nutrition.barcode_links WHERE user_id = $1`, userA); n != 0 {
		t.Errorf("%d links of a deleted account", n)
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM nutrition.barcode_links WHERE user_id = $1`, userB); n != 1 {
		t.Errorf("B's link after A's deletion: %d rows, want 1", n)
	}
}
