package store

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

func testRecognitionRateCells(t *testing.T, r recognitionFixture, user uuid.UUID, week time.Time, outcomes ...string) {
	t.Helper()
	recognitionOK(t, r.st.withApplyLock(t.Context(), user, func(tx pgx.Tx) error {
		return recordRecognitionRateCells(t.Context(), tx, user, week, "en", make([]string, len(outcomes)), outcomes)
	}))
}

func TestRecognitionOpenContributionsErasure(t *testing.T) {
	for _, path := range []string{"opt out", "delete"} {
		t.Run(path, func(t *testing.T) {
			r := recognitionTest(t, false, false)
			ctx := t.Context()
			week := recognitionWeek(time.Now())
			testRecognitionRateCells(t, r, r.user, week, "kept", "removed")
			testRecognitionRateCells(t, r, r.other, week, "kept")

			operator, err := r.st.RecognitionExport(ctx, r.user, time.Now())
			recognitionOK(t, err)
			account, err := r.st.ExportNutritionMeals(ctx, r.user, uuid.Nil, 1)
			recognitionOK(t, err)
			later, err := r.st.ExportNutritionMeals(ctx, r.user, uuid.New(), 1)
			recognitionOK(t, err)
			checkExport := func(value any, field, want string) {
				t.Helper()
				raw, err := json.Marshal(value)
				recognitionOK(t, err)
				var fields map[string]json.RawMessage
				recognitionOK(t, json.Unmarshal(raw, &fields))
				if got := string(fields[field]); got != want {
					t.Fatalf("%s = %s, want %s", field, got, want)
				}
			}
			want := `[{"week_start":"` + week.Format(time.DateOnly) + `","label":"other","language":"en","outcome":"kept"},` +
				`{"week_start":"` + week.Format(time.DateOnly) + `","label":"other","language":"en","outcome":"removed"}]`
			checkExport(operator, "correction_contributions", want)
			checkExport(account, "recognition_correction_contributions", want)
			checkExport(later, "recognition_correction_contributions", "")

			if path == "opt out" {
				_, err := r.st.UpdateUser(ctx, r.user, model.UserPatch{
					RecognitionMemory: model.RecognitionMemoryPatch{Enabled: new(false)},
				}, nil)
				recognitionOK(t, err)
			} else {
				recognitionOK(t, r.st.DeleteUser(ctx, r.user))
			}
			const contributors = `SELECT count(*) FROM nutrition_recognition_correction_contributors WHERE user_id=$1`
			if count(t, r.db, contributors, r.user) != 0 || count(t, r.db, contributors, r.other) != 1 ||
				count(t, r.db, `SELECT count FROM nutrition_recognition_correction_rates WHERE outcome='kept'`) != 1 ||
				count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_rates WHERE outcome='removed'`) != 0 {
				t.Fatal("erasure did not remove the account's contributions and adjust both rates")
			}
		})
	}
}

func TestRecognitionCorrectionCohortDisclosure(t *testing.T) {
	r := recognitionTest(t, false, false)
	ctx := t.Context()
	current := recognitionWeek(time.Now())
	small, large := current.AddDate(0, 0, -14), current.AddDate(0, 0, -7)
	for i := range 20 {
		user := uuid.New()
		_, err := r.st.EnsureUser(ctx, Identity{ID: user})
		recognitionOK(t, err)
		if i < 19 {
			testRecognitionRateCells(t, r, user, small, "added")
			if i < 5 {
				testRecognitionRateCells(t, r, user, small, "kept")
			}
		}
		testRecognitionRateCells(t, r, user, large, "added")
		if i < 16 {
			testRecognitionRateCells(t, r, user, large, "food_changed")
		}
		if i < 5 {
			testRecognitionRateCells(t, r, user, large, "kept")
		}
		if i < 4 {
			testRecognitionRateCells(t, r, user, large, "amount_changed")
		}
	}
	recognitionOK(t, r.st.finalizeRecognitionRates(ctx, current))
	out, err := r.st.RecognitionCorrections(ctx, current)
	recognitionOK(t, err)
	if len(out.Weeks) != 1 || out.Weeks[0].From != large.Format(time.DateOnly) || len(out.Weeks[0].Labels) != 1 {
		t.Fatalf("want only one group in the 20-account week, got %+v", out)
	}
	counts := out.Weeks[0].Labels[0].Counts
	if counts.Kept == nil || *counts.Kept != 5 || counts.FoodChanged != nil || counts.AmountChanged != nil || counts.Added != nil {
		t.Fatalf("want only the cell with five contributors disclosed, got %+v", counts)
	}
}

func TestRecognitionRestoreErasure(t *testing.T) {
	for _, snapshot := range []bool{true, false} {
		name := "snapshot"
		if !snapshot {
			name = "no snapshot"
		}
		t.Run(name, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			ctx := t.Context()
			optedOut, untouched, missing, tombstoned := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			week := recognitionWeek(time.Now())
			for _, user := range []uuid.UUID{optedOut, untouched, tombstoned} {
				_, err := r.st.EnsureUser(ctx, Identity{ID: user})
				recognitionOK(t, err)
			}
			admission := r.admit(t, r.input(t))
			input := r.draft(admission)
			_, err := r.st.StoreRecognitionDraft(ctx, input)
			recognitionOK(t, err)
			seed := func(user uuid.UUID) {
				t.Helper()
				r.exec(t, `INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
					VALUES ($1,'synthetic','en',$2,20,'g')`, user, uuid.New())
				testRecognitionRateCells(t, r, user, week, "kept")
			}
			seed(r.user)
			seed(optedOut)
			seed(untouched)
			setDraft := func() {
				t.Helper()
				r.exec(t, `UPDATE nutrition_recognition_drafts SET items=jsonb_set(items,'{0,candidates}',
					'[{"match_basis":["personal"]},{"match_basis":["name"]}]') WHERE user_id=$1`, r.user)
			}
			setDraft()
			testRecognitionRateCells(t, r, r.user, week, "removed")
			recognitionOK(t, r.st.EraseRecognitionMemory(ctx, r.user))
			_, err = r.st.UpdateUser(ctx, optedOut, model.UserPatch{
				RecognitionMemory: model.RecognitionMemoryPatch{Enabled: new(false)},
			}, nil)
			recognitionOK(t, err)
			export, err := os.ReadFile("../../../scripts/sql/recognition_restore_export.sql")
			recognitionOK(t, err)
			repair, err := os.ReadFile("../../../scripts/sql/recognition_restore_repair.sql")
			recognitionOK(t, err)

			recognitionOK(t, pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, `CREATE TEMP TABLE recognition_restore_snapshot (
					id uuid PRIMARY KEY, recognition_memory_enabled boolean,
					recognition_memory_revision bigint NOT NULL) ON COMMIT DROP`)
				recognitionOK(t, err)
				if snapshot {
					_, err := tx.Exec(ctx, `INSERT INTO recognition_restore_snapshot `+string(export))
					recognitionOK(t, err)
					_, err = tx.Exec(ctx, `INSERT INTO recognition_restore_snapshot VALUES ($1,false,10)
						ON CONFLICT (id) DO UPDATE SET recognition_memory_revision=10`, tombstoned)
					recognitionOK(t, err)
					_, err = tx.Exec(ctx, `INSERT INTO recognition_restore_snapshot VALUES ($1,false,10)`, uuid.New())
					recognitionOK(t, err)
				}
				// Reconstruct backed-up state while keeping the live snapshot in this session.
				r.exec(t, `UPDATE users SET recognition_memory_enabled=NULL, recognition_memory_revision=0 WHERE id IN ($1,$2)`, r.user, optedOut)
				if snapshot {
					r.exec(t, `UPDATE users SET recognition_memory_revision=3 WHERE id=$1`, optedOut)
				}
				r.exec(t, `INSERT INTO deleted_users (id) VALUES ($1)`, tombstoned)
				_, err = r.st.EnsureUser(ctx, Identity{ID: missing})
				recognitionOK(t, err)
				for _, user := range []uuid.UUID{r.user, optedOut, missing, tombstoned} {
					seed(user)
				}
				testRecognitionRateCells(t, r, r.user, week, "removed")
				setDraft()
				_, err = tx.Exec(ctx, string(repair))
				return err
			}))

			const memory = `SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1`
			const contrib = `SELECT count(*) FROM nutrition_recognition_correction_contributors WHERE user_id=$1`
			for _, user := range []uuid.UUID{r.user, optedOut, untouched, missing, tombstoned} {
				want := 0
				if snapshot && user != r.user && user != optedOut {
					want = 1
				}
				if count(t, r.db, memory, user) != want || count(t, r.db, contrib, user) != want {
					t.Fatal("repair retained the wrong memory or contribution rows")
				}
			}
			wantRates := 0
			if snapshot {
				wantRates = 3
			}
			if count(t, r.db, `SELECT COALESCE(sum(count),0) FROM nutrition_recognition_correction_rates`) != wantRates ||
				count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_rates WHERE outcome='removed'`) != 0 ||
				count(t, r.db, `SELECT count(*) FROM nutrition_recognition_drafts WHERE user_id=$1
					AND items->0->'candidates' = '[{"match_basis":["name"]}]'::jsonb`, r.user) != 1 {
				t.Fatal("repair did not adjust rates and redact only the personal candidate")
			}
			for _, user := range []uuid.UUID{r.user, optedOut, untouched, missing, tombstoned} {
				var revision int64
				var setting *bool
				recognitionOK(t, r.db.QueryRow(ctx, `SELECT recognition_memory_revision, recognition_memory_enabled FROM users WHERE id=$1`,
					user).Scan(&revision, &setting))
				switch {
				case !snapshot && (revision != 1 || setting != nil):
					t.Fatal("fallback must advance every revision and preserve settings")
				case snapshot && user == r.user && (revision <= 1 || setting != nil):
					t.Fatal("repair must advance above the live erasure revision")
				case snapshot && user == optedOut && (revision <= 3 || setting == nil || *setting):
					t.Fatal("repair must carry the opt-out setting and advance above the restored revision")
				case snapshot && user != r.user && user != optedOut && (revision != 0 || setting != nil):
					t.Fatal("repair modified an account without a restored erasure")
				}
			}
		})
	}
}

func TestRecognitionMemoryRetention(t *testing.T) {
	r := recognitionTest(t, false, false)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	cutoff := now.AddDate(-1, 0, 0)
	r.exec(t, `INSERT INTO nutrition_recognition_memory
		(user_id,label,language,food_id,quantity,unit,last_chosen_at,created_at)
		VALUES ($1,'old','en',$2,20,'g',$3,$3),($1,'recent','en',$2,20,'g',$4,$3)`,
		r.user, uuid.New(), cutoff, cutoff.Add(time.Second))
	recentWeek := now.AddDate(0, 0, -400) // Monday, 2025-11-03.
	oldWeek := recentWeek.AddDate(0, 0, -7)
	oldBucket, recentBucket := uuid.NewString(), uuid.NewString()
	r.exec(t, `INSERT INTO nutrition_recognition_correction_weeks (week_start) VALUES ($1),($2)`, oldWeek, recentWeek)
	r.exec(t, `INSERT INTO nutrition_recognition_correction_rates (week_start,label,language,outcome,count)
		VALUES ($1,$3,'en','kept',5),($2,$4,'en','kept',5)`, oldWeek, recentWeek, oldBucket, recentBucket)
	_, err := r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	if count(t, r.db, "SELECT count(*) FROM nutrition_recognition_memory WHERE label='recent'") != 1 ||
		count(t, r.db, "SELECT count(*) FROM nutrition_recognition_memory WHERE label='old'") != 0 ||
		count(t, r.db, "SELECT count(*) FROM nutrition_recognition_correction_rates WHERE label=$1", recentBucket) != 1 ||
		count(t, r.db, "SELECT count(*) FROM nutrition_recognition_correction_rates WHERE label=$1", oldBucket) != 0 {
		t.Fatal("cleanup failed its retention boundaries")
	}
}

// Run the withdrawal statements issued by the previous API under its service role.
func TestRecognitionMemoryLegacyConsentWithdrawal(t *testing.T) {
	for _, path := range []string{"health", "meal photo"} {
		t.Run(path, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			const memoryRows = "SELECT count(*) FROM nutrition_recognition_memory WHERE user_id=$1"
			r.exec(t, `INSERT INTO nutrition_recognition_memory (user_id,label,language,food_id,quantity,unit)
				VALUES ($1,'synthetic','en',$3,20,'g'),($2,'synthetic','en',$3,20,'g')`, r.user, r.other, uuid.New())
			a := r.admit(t, r.input(t))
			ctx := t.Context()
			_, err := r.st.StoreRecognitionDraft(ctx, r.draft(a))
			recognitionOK(t, err)
			err = pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error {
				if _, err := tx.Exec(ctx, "SET LOCAL ROLE ryft_api"); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`, r.user); err != nil {
					return err
				}
				if path == "meal photo" {
					return legacyMealPhotoDecline(ctx, tx, r.user)
				}
				return legacyRecognitionHealthWithdrawal(ctx, tx, r.user)
			})
			recognitionOK(t, err)
			if count(t, r.db, memoryRows, r.user) != 0 || count(t, r.db, memoryRows, r.other) != 1 {
				t.Fatal("legacy withdrawal did not erase exactly the withdrawing account's memory")
			}
			if count(t, r.db, "SELECT count(*) FROM nutrition_recognition_drafts WHERE user_id=$1", r.user) != 0 {
				t.Fatal("legacy withdrawal did not erase the draft")
			}
			var revision int64
			recognitionOK(t, r.db.QueryRow(ctx, "SELECT recognition_memory_revision FROM users WHERE id=$1", r.user).Scan(&revision))
			if revision != 1 {
				t.Fatalf("memory revision = %d, want 1", revision)
			}
		})
	}
}

func legacyMealPhotoDecline(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	purpose := model.AIPurposeMealPhoto
	if _, err := tx.Exec(ctx, `INSERT INTO ai_consents (user_id, purpose, choice, policy_version, app_version, decided_at, revision)
			VALUES ($1, $2, 'declined', $3, $4, clock_timestamp(), $5)
			ON CONFLICT (user_id, purpose) DO UPDATE SET choice=EXCLUDED.choice, policy_version=EXCLUDED.policy_version,
			    app_version=EXCLUDED.app_version, decided_at=GREATEST(EXCLUDED.decided_at, ai_consents.decided_at + interval '1 microsecond'),
			    revision=EXCLUDED.revision, updated_at=GREATEST(EXCLUDED.decided_at, ai_consents.updated_at)`,
		user, purpose, recognitionTestPolicy, "test-app", newAIConsentRevision()); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ai_consent_history (user_id, purpose, choice, policy_version, app_version, decided_at, revision)
		SELECT user_id, purpose, choice, policy_version, app_version, decided_at, revision
		FROM ai_consents WHERE user_id=$1 AND purpose=$2`, user, purpose); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `SELECT public.erase_meal_photo_recognition($1)`, user)
	return err
}

func legacyRecognitionHealthWithdrawal(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	revoked, err := tx.Exec(ctx, `UPDATE consents SET revoked_at = (SELECT GREATEST(clock_timestamp(),
	(SELECT max(GREATEST(granted_at, COALESCE(revoked_at, granted_at))) FROM public.consents
	  WHERE user_id=$1 AND kind='health_processing') + interval '1 microsecond'))
			WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`, user)
	if err != nil {
		return err
	}
	for _, query := range []string{
		`DELETE FROM ryft_age_weeks WHERE user_id=$1`,
		`UPDATE daily_scores SET details = details - 'heart_zone_minutes' - 'hr_minutes_awake' WHERE user_id=$1 AND details ?| array['heart_zone_minutes','hr_minutes_awake']`,
		`DELETE FROM coach_decisions WHERE user_id=$1`,
		`DELETE FROM coach_decision_pending WHERE user_id=$1`,
		`DELETE FROM notifications_sent WHERE user_id=$1 AND category='COACH_GUARDRAIL'`,
		`DELETE FROM coach_guardrail_periods WHERE user_id=$1`,
		`UPDATE public.users SET consent_rev = consent_rev + 1 WHERE id=$1`,
	} {
		if _, err := tx.Exec(ctx, query, user); err != nil {
			return err
		}
	}
	if revoked.RowsAffected() == 0 {
		_, err = tx.Exec(ctx, `SELECT public.erase_meal_photo_recognition($1)`, user)
	}
	return err
}

func TestRecognitionMemoryWeeklyContributors(t *testing.T) {
	r := recognitionTest(t, true, true)
	ctx := t.Context()
	var monday time.Time
	recognitionOK(t, r.db.QueryRow(ctx, `SELECT date_trunc('week', clock_timestamp() AT TIME ZONE 'UTC')::date`).Scan(&monday))
	next := monday.AddDate(0, 0, 7)
	accounts := []uuid.UUID{r.user, r.other, uuid.New(), uuid.New(), uuid.New()}
	for _, user := range accounts[1:] {
		_, err := r.st.EnsureUser(ctx, Identity{ID: user})
		recognitionOK(t, err)
		recognitionOK(t, r.st.GrantConsent(ctx, user, recognitionTestPolicy, nil))
		r.grant(t, user)
	}
	r.flag(t, model.FlagNutritionRecognitionMemory, accounts...)
	// Admission reads the photo and diary flags since D412, so every contributor is listed there too. The diary is a
	// single-account pilot (D483); nutrition.enabled opens the same admission leg for the cohort.
	r.flag(t, model.FlagNutritionRecognition, accounts...)
	r.flag(t, model.FlagNutrition, accounts...)
	confirm := func(user uuid.UUID) {
		t.Helper()
		fixture := r
		fixture.user = user
		a := fixture.admit(t, fixture.input(t))
		d, err := r.st.StoreRecognitionDraft(ctx, fixture.draft(a))
		recognitionOK(t, err)
		body := model.NutritionRecognitionConfirm{Items: []model.NutritionRecognitionConfirmItem{
			{DraftItemID: &d.Items[0].ID, FoodID: fixtureApple, Quantity: 20, Unit: "g"},
		}}
		_, created, err := r.st.ConfirmRecognitionItems(ctx, user, d.ID, body, time.Now(), nil, &r.policy)
		recognitionOK(t, err)
		if !created {
			t.Fatal("confirmation did not save the meal")
		}
	}
	for range 6 {
		confirm(r.user)
	}
	for _, user := range accounts[1:] {
		confirm(user)
	}
	const total = `SELECT COALESCE(sum(count),0) FROM nutrition_recognition_correction_rates WHERE outcome='food_changed'`
	if got := count(t, r.db, total); got != 5 {
		t.Fatalf("cell counted %d, want five distinct contributors", got)
	}
	if count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_contributors WHERE week_start=$1`, monday) != 5 {
		t.Fatal("weekly contributor set did not deduplicate confirmations")
	}
	r.exec(t, `INSERT INTO nutrition_recognition_correction_weeks (week_start) VALUES ($1)`, next)
	if count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_weeks WHERE finalized_at IS NULL`) != 2 {
		t.Fatal("consecutive weeks must be independently open before finalization")
	}
	_, err := r.st.CleanUpRecognition(ctx, next)
	recognitionOK(t, err)
	confirm(r.user)
	if count(t, r.db, total) != 5 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_contributors WHERE week_start=$1`, monday) != 0 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_weeks WHERE week_start=$1 AND finalized_at IS NOT NULL AND accounts=5`, monday) != 1 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_weeks WHERE week_start=$1 AND finalized_at IS NULL`, next) != 1 {
		t.Fatal("finalization did not close the ended week, record its population and clear its contributor set, or allowed a late write")
	}
}
