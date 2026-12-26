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
	if !scalar[bool](t, pool, `SELECT NOT enabled AND rollout_pct = 0 AND cardinality(allow_user_ids) = 0
		FROM feature_flags WHERE key = 'nutrition.recognition_memory'`) {
		t.Fatal("recognition memory must ship disabled with an empty allow-list")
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
		"nutrition_recognition_memory", "nutrition_recognition_correction_rates",
		"nutrition_recognition_correction_weeks", "nutrition_recognition_correction_contributors",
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
	for _, tc := range []struct {
		role             string
		health, revision bool
	}{
		{"ryft_api", true, true},
		{"ryft_ingest", false, false},
		{"ryft_scoring", false, false},
		{"ryft_notify", false, false},
		{"ryft_nutrition_etl", false, false},
		{"anon", false, false},
		{"authenticated", false, false},
		{"service_role", false, false},
	} {
		if got := scalar[bool](t, pool, `SELECT has_column_privilege($1,'public.consents','revoked_at','UPDATE')`, tc.role); got != tc.health {
			t.Errorf("%s health withdrawal update privilege = %t, want %t", tc.role, got, tc.health)
		}
		if got := scalar[bool](t, pool, `SELECT has_column_privilege($1,'public.users','consent_rev','UPDATE')`, tc.role); got != tc.revision {
			t.Errorf("%s health revision update privilege = %t, want %t", tc.role, got, tc.revision)
		}
		for _, fn := range []string{
			"public.erase_meal_photo_on_health_withdrawal()",
			"public.rotate_meal_photo_on_health_revision()",
			"public.erase_meal_photo_recognition(uuid)",
			"public.release_meal_photo_recognition_spend(uuid[])",
			"public.erase_meal_photo_memory(uuid)",
			"public.redact_meal_photo_personal_candidates(jsonb)",
		} {
			want := tc.role == "ryft_api" && !strings.HasSuffix(fn, "()")
			if got := scalar[bool](t, pool, `SELECT has_function_privilege($1,$2,'EXECUTE')`, tc.role, fn); got != want {
				t.Errorf("%s EXECUTE on %s = %t, want %t", tc.role, fn, got, want)
			}
		}
	}
	if !scalar[bool](t, pool, `SELECT is_nullable = 'YES' AND data_type = 'boolean' FROM information_schema.columns
		WHERE table_schema = 'nutrition' AND table_name = 'meal_items' AND column_name = 'photo_amount_unedited'`) {
		t.Error("meal item provenance must be a nullable boolean")
	}
}
