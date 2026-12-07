package db

import (
	"strings"
	"testing"
)

func TestMigrateNutritionRecognition(t *testing.T) {
	pool := freshDB(t, true)
	ctx := t.Context()
	if err := migrateTo(ctx, pool, quiet, 102); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT enabled AND rollout_pct = 0 AND cardinality(allow_user_ids) = 0
		FROM feature_flags WHERE key = 'nutrition.recognition'`) {
		t.Fatal("recognition must ship enabled at 0% with an empty allow-list")
	}
	if _, err := pool.Exec(ctx, `UPDATE feature_flags SET allow_user_ids = ARRAY[$1::uuid]
		WHERE key = 'nutrition.recognition'`, seed); err != nil {
		t.Fatal(err)
	}
	body, err := migrations.ReadFile("migrations/0103_nutrition_recognition.sql")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(body), "INSERT INTO feature_flags")
	if start < 0 {
		t.Fatal("flag seed absent from 0103")
	}
	statement, _, _ := strings.Cut(string(body[start:]), ";")
	if _, err := pool.Exec(ctx, statement); err != nil {
		t.Fatal(err)
	}
	if !scalar[bool](t, pool, `SELECT enabled AND rollout_pct = 0 AND allow_user_ids = ARRAY[$1::uuid]
		FROM feature_flags WHERE key = 'nutrition.recognition'`, seed) {
		t.Fatal("the seed overwrote the operator's allow-list")
	}
	for _, table := range []string{
		"ai_consents", "ai_consent_history", "nutrition_recognition_admissions", "nutrition_recognition_drafts",
		"nutrition_recognition_quota", "nutrition_recognition_usage", "model_spend_monthly", "model_spend_attempts",
	} {
		table = "public." + table
		if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid = $1::regclass`, table) {
			t.Errorf("%s must enable RLS", table)
		}
		if !scalar[bool](t, pool, `SELECT has_table_privilege('ryft_api', $1, 'SELECT') AND
			has_table_privilege('ryft_api', $1, 'INSERT')`, table) {
			t.Errorf("ryft_api cannot read and insert into %s", table)
		}
		for _, role := range []string{"ryft_ingest", "ryft_scoring", "ryft_notify", "ryft_nutrition_etl", "anon", "authenticated", "service_role"} {
			if scalar[bool](t, pool, `SELECT has_table_privilege($1, $2, 'SELECT,INSERT,UPDATE,DELETE')`, role, table) {
				t.Errorf("%s has access to %s", role, table)
			}
		}
	}
	if !scalar[bool](t, pool, `SELECT is_nullable = 'YES' AND data_type = 'boolean' FROM information_schema.columns
		WHERE table_schema = 'nutrition' AND table_name = 'meal_items' AND column_name = 'photo_amount_unedited'`) {
		t.Error("meal item provenance must be a nullable boolean")
	}
}
