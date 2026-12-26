package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

// Account deletion's coverage, enforced by the catalog (D330, RFT-78): every uuid column in public and nutrition that
// names a user, or references users, is anchored by a foreign key into users (directly or through anchored tables),
// or is listed below with its reason. A new table holding a user id needs one or the other.
//
// erasedWithoutForeignKey: columns eraseUser clears by an explicit statement.
var erasedWithoutForeignKey = map[string]string{
	"public.outbox.user_id":               "0026: eraseUser deletes the account's outbox rows.",
	"public.feature_flags.allow_user_ids": "D249: eraseUser removes the account from every allow-list with array_remove.",
}

// keptOnPurpose: columns a decision keeps after the account is gone.
var keptOnPurpose = map[string]string{
	"public.admin_audit.target_user":            "D88: append-only audit keeps the pseudonymous target ID.",
	"public.admin_audit.actor_user":             "D88 and 0032: append-only audit keeps the pseudonymous operator ID.",
	"public.maintenance_pauses.paused_by_user":  "D469: a pause keeps the pseudonymous operator ID that set it, as admin_audit.actor_user.",
	"public.admin_accounts.user_id":             "0032: the operator allow-list survives and the admin gate rejects tombstoned IDs.",
	"public.connection_deregistrations.user_id": "D257: sealed tokens wait for provider deregistration for up to 30 days.",
}

type userColumn struct {
	schema, table, column string
	array, anchored       bool
}

func (c userColumn) name() string {
	return c.schema + "." + c.table + "." + c.column
}

func (c userColumn) countQuery() string {
	table := pgx.Identifier{c.schema, c.table}.Sanitize()
	column := pgx.Identifier{c.column}.Sanitize()
	if c.array {
		return "SELECT count(*) FROM " + table + " WHERE $1 = ANY(" + column + ")"
	}
	return "SELECT count(*) FROM " + table + " WHERE " + column + " = $1"
}

func userKeyedColumns(t *testing.T, pool *pgxpool.Pool) []userColumn {
	t.Helper()
	// Expand each FK's referencing columns, including every member of a composite FK.
	// The recursive UNION follows FKs on user-keyed columns to a fixed point, even with cycles.
	rows, err := pool.Query(context.Background(), `
		WITH RECURSIVE foreign_keys AS (
			SELECT c.conrelid, k.attnum, c.confrelid
			FROM pg_catalog.pg_constraint c
			CROSS JOIN LATERAL unnest(c.conkey) AS k(attnum)
			WHERE c.contype = 'f'
		), user_columns AS (
			SELECT n.nspname, r.relname, a.attname, a.attrelid, a.attnum,
			       a.atttypid = 'pg_catalog.uuid[]'::regtype AS is_array
			FROM pg_catalog.pg_attribute a
			JOIN pg_catalog.pg_class r ON r.oid = a.attrelid
			JOIN pg_catalog.pg_namespace n ON n.oid = r.relnamespace
			WHERE n.nspname IN ('public', 'nutrition')
			  AND r.relkind IN ('r', 'p', 'f')
			  AND a.attnum > 0 AND NOT a.attisdropped
			  AND a.atttypid IN ('pg_catalog.uuid'::regtype, 'pg_catalog.uuid[]'::regtype)
			  AND NOT (r.oid = 'public.users'::regclass AND a.attname = 'id')
			  AND (a.attname ILIKE '%user%' OR EXISTS (
				  SELECT 1 FROM foreign_keys fk
				  WHERE fk.conrelid = a.attrelid AND fk.attnum = a.attnum
				    AND fk.confrelid = 'public.users'::regclass
			  ))
		), user_foreign_keys AS (
			SELECT fk.* FROM foreign_keys fk
			JOIN user_columns c ON c.attrelid = fk.conrelid AND c.attnum = fk.attnum
		), anchored_tables(relid) AS (
			SELECT 'public.users'::regclass::oid
			UNION
			SELECT fk.conrelid FROM user_foreign_keys fk
			JOIN anchored_tables parent ON parent.relid = fk.confrelid
		)
		SELECT c.nspname, c.relname, c.attname, c.is_array, EXISTS (
			SELECT 1 FROM user_foreign_keys fk
			JOIN anchored_tables parent ON parent.relid = fk.confrelid
			WHERE fk.conrelid = c.attrelid AND fk.attnum = c.attnum
		)
		FROM user_columns c
		ORDER BY c.nspname, c.relname, c.attname`)
	if err != nil {
		t.Fatalf("query user-keyed columns: %v", err)
	}
	columns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (userColumn, error) {
		var c userColumn
		err := row.Scan(&c.schema, &c.table, &c.column, &c.array, &c.anchored)
		return c, err
	})
	if err != nil {
		t.Fatalf("read user-keyed columns: %v", err)
	}
	return columns
}

func TestDeleteUserCoversEveryUserKeyedColumn(t *testing.T) {
	_, pool := testStore(t)
	columns := make(map[string]userColumn)
	for _, column := range userKeyedColumns(t, pool) {
		name := column.name()
		columns[name] = column
		_, erased := erasedWithoutForeignKey[name]
		_, kept := keptOnPurpose[name]
		switch {
		case erased && kept:
			t.Errorf("%s appears in both exception maps; list it in exactly one", name)
		case !column.anchored && !erased && !kept:
			t.Errorf("%s is unanchored: delete it in eraseUser and list it in erasedWithoutForeignKey, give it a foreign key to public.users, or list it in keptOnPurpose with its decision", name)
		}
	}

	for _, name := range []string{"plus_tokens", "plus_purchases", "plus_grants", "plus_links", "plus_sandbox_testers", "workout_folds", "workout_deletions"} {
		if col, ok := columns["public."+name+".user_id"]; !ok || !col.anchored {
			t.Errorf("%s is missing account deletion coverage", name)
		}
	}

	// model_spend_attempts has no account column. It keeps charges and
	// uncertain sends across erasure while eraseUser releases unclaimed work.
	for _, column := range columns {
		if column.table == "model_spend_attempts" || column.table == "nutrition_recognition_correction_rates" ||
			column.table == "nutrition_recognition_correction_weeks" {
			t.Errorf("%s would link aggregate records to an account", column.name())
		}
	}

	for _, table := range []string{"coach_decisions", "coach_decision_pending", "coach_decision_due", "coach_guardrail_periods",
		"ai_consents", "ai_consent_history", "nutrition_recognition_admissions", "nutrition_recognition_drafts",
		"nutrition_recognition_quota", "nutrition_recognition_usage", "nutrition_recognition_memory",
		"nutrition_recognition_correction_contributors"} {
		if column, ok := columns["public."+table+".user_id"]; !ok || !column.anchored {
			t.Errorf("%s.user_id must be anchored to users", table)
		}
	}

	for _, exceptions := range []struct {
		name    string
		entries map[string]string
	}{
		{"erasedWithoutForeignKey", erasedWithoutForeignKey},
		{"keptOnPurpose", keptOnPurpose},
	} {
		for name := range exceptions.entries {
			column, exists := columns[name]
			switch {
			case !exists:
				t.Errorf("%s is no longer a user-keyed column; remove its stale %s entry", name, exceptions.name)
			case column.anchored:
				t.Errorf("%s is anchored by a foreign key; remove its stale %s entry", name, exceptions.name)
			}
		}
	}
}

func TestDeleteUserLeavesNoUserKeyedRow(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	for _, user := range []uuid.UUID{a, b} {
		// A private food gives the meal and favorite a catalog entry without loading fixtures.
		food, err := st.CreateCustomFood(ctx, user, diaryGrant(t, st, user), model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Test apple"})
		if err != nil {
			t.Fatalf("seed private food for %s: %v", user, err)
		}
		if err := st.PutFoodFavorite(ctx, user, food.ID, diaryGrant(t, st, user)); err != nil {
			t.Fatalf("seed food favorite for %s: %v", user, err)
		}
		_, created, err := st.CreateNutritionMeal(ctx, user, diaryGrant(t, st, user), model.NutritionMealInput{
			ClientRequestID: uuid.New(), ConsumedAt: time.Now(), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
			Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}},
		})
		if err != nil || !created {
			t.Fatalf("seed nutrition meal for %s: created=%t, err=%v", user, created, err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id,id,kept_id) VALUES ($1,$2,$3)`, user, uuid.New(), uuid.New()); err != nil {
			t.Fatalf("seed workout fold: %v", err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO workout_deletions (user_id,id) VALUES ($1,$2)`, user, uuid.New()); err != nil {
			t.Fatalf("seed workout deletion: %v", err)
		}

		// A status period (D332, migration 0082), inserted directly: no privacy version names the status yet.
		if _, err := pool.Exec(ctx, `INSERT INTO athlete_status_periods (user_id, status, from_date, until_date)
			VALUES ($1, 'sick', '2026-11-29', '2026-12-03')`, user); err != nil {
			t.Fatalf("seed status period for %s: %v", user, err)
		}
	}
	seedAgeWeek(t, pool, a, "2026-10-25")
	seedAgeWeek(t, pool, b, "2026-10-25")
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: "test.delete_coverage", AllowUserIDs: []uuid.UUID{a, b}}); err != nil {
		t.Fatalf("seed feature flag allow-list: %v", err)
	}

	columns := userKeyedColumns(t, pool)
	before := make(map[userColumn]int)
	for _, column := range columns {
		if _, kept := keptOnPurpose[column.name()]; !kept {
			before[column] = count(t, pool, column.countQuery(), b)
		}
	}
	if err := New(dupRolePool(t, pool, "ryft_api")).DeleteUser(ctx, a); err != nil {
		t.Fatalf("delete account: %v", err)
	}
	remaining := 0
	for _, column := range columns {
		want, checked := before[column]
		if !checked {
			continue
		}
		query := column.countQuery()
		if got := count(t, pool, query, a); got != 0 {
			t.Errorf("%s: %d rows still reference the deleted account, want 0", column.name(), got)
		}
		got := count(t, pool, query, b)
		if got != want {
			t.Errorf("%s: the other account has %d matching rows after deletion, want %d", column.name(), got, want)
		}
		remaining += got
	}
	if remaining == 0 {
		t.Error("the other account must still have rows in user-keyed columns")
	}
}

func TestRecognitionMemoryDeleteCoverage(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	source, target := uuid.New(), uuid.New()
	week := recognitionWeek(time.Now())
	for _, user := range []uuid.UUID{source, target} {
		seedUser(t, st, pool, user)
		_, err := pool.Exec(ctx, `INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
			VALUES ($1,$2,'en',$3,50,'g')`, user, user.String(), uuid.New())
		recognitionOK(t, err)
		recognitionOK(t, st.withApplyLock(ctx, user, func(tx pgx.Tx) error {
			return recordRecognitionRateCells(ctx, tx, user, week, "en", []string{""}, []string{"kept"})
		}))
	}
	const rows = "SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1"
	const contributions = "SELECT count(*) FROM nutrition_recognition_correction_contributors WHERE user_id=$1"
	const rates = "SELECT COALESCE(sum(count),0) FROM nutrition_recognition_correction_rates"
	// A bare account, so no other table's foreign key fires before the contributors'.
	bare := uuid.New()
	_, err := st.EnsureUser(ctx, Identity{ID: bare, Email: "bare@example.com"})
	recognitionOK(t, err)
	recognitionOK(t, st.withApplyLock(ctx, bare, func(tx pgx.Tx) error {
		return recordRecognitionRateCells(ctx, tx, bare, week, "en", []string{""}, []string{"removed"})
	}))
	_, err = pool.Exec(ctx, "DELETE FROM users WHERE id=$1", bare)
	var fk *pgconn.PgError
	if !errors.As(err, &fk) || fk.Code != "23503" || fk.TableName != "nutrition_recognition_correction_contributors" {
		t.Fatalf("direct account deletion must fail while open-week contributions exist, got %v", err)
	}
	recognitionOK(t, st.DeleteUser(ctx, bare))
	merged, err := st.MergeUsers(ctx, source, target, false)
	recognitionOK(t, err)
	reported, contributionsReported := false, false
	for _, table := range merged.Tables {
		if table.Table == "nutrition_recognition_memory" {
			reported = table.Moved == 0 && table.Dropped == 1
		}
		if table.Table == "nutrition_recognition_correction_contributors" {
			contributionsReported = table.Moved == 0 && table.Dropped == 1
		}
	}
	if !reported {
		t.Fatal("merge report did not disclose the dropped memory row")
	}
	if count(t, pool, rows, source) != 0 || count(t, pool, rows, target) != 1 {
		t.Fatal("merge transferred or retained the source's recognition memory")
	}
	if !contributionsReported || count(t, pool, contributions, source) != 0 ||
		count(t, pool, contributions, target) != 1 || count(t, pool, rates) != 1 {
		t.Fatal("merge did not erase and report the source contribution or preserve the target count")
	}
	recognitionOK(t, st.DeleteUser(ctx, target))
	if count(t, pool, rows, target) != 0 {
		t.Fatal("recognition memory survived account deletion")
	}
	if count(t, pool, contributions, target) != 0 || count(t, pool, rates) != 0 {
		t.Fatal("an open-week contribution or its rate survived account deletion")
	}
	if got := count(t, pool, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema='public' AND table_name='nutrition_recognition_correction_rates'
		AND column_name IN ('week_start','label','language','outcome','count')`); got != 5 {
		t.Fatalf("correction rates have %d expected columns", got)
	}
	if got := count(t, pool, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema='public' AND table_name='nutrition_recognition_correction_rates'`); got != 5 {
		t.Fatal("correction rates have unexpected columns")
	}
}
