package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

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
	if count(t, r.db, `SELECT count(DISTINCT salt) FROM nutrition_recognition_correction_weeks`) != 2 {
		t.Fatal("consecutive weeks must use different salts")
	}
	_, err := r.st.CleanUpRecognition(ctx, next)
	recognitionOK(t, err)
	confirm(r.user)
	if count(t, r.db, total) != 5 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_contributors WHERE week_start=$1`, monday) != 0 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_weeks WHERE week_start=$1 AND salt IS NOT NULL`, monday) != 0 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_correction_weeks WHERE week_start=$1 AND salt IS NOT NULL`, next) != 1 {
		t.Fatal("finalization did not clear the ended week's contributor set and salt or allowed a late write")
	}
}
