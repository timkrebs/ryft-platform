package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// D435: as ryft_notify (its grants), the activity list skips claimed workouts, a copy whose fold chain or
// hidden duplicate was announced, sessions, duplicates, old workouts and an account without consent.
func TestScoredActivitiesAsNotify(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	for _, u := range []uuid.UUID{a} {
		if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, u); err != nil {
			t.Fatal(err)
		}
	}
	workout := func(user uuid.UUID, ended time.Time, strain *float64, source string, duplicateOf *uuid.UUID) uuid.UUID {
		id := uuid.New()
		if _, err := pool.Exec(ctx, `INSERT INTO workouts (id, user_id, activity, start_at, end_at, source, strain, duplicate_of)
			VALUES ($1, $2, 'running', $3, $4, $5, $6, $7)`, id, user, ended.Add(-time.Hour), ended, source, strain, duplicateOf); err != nil {
			t.Fatal(err)
		}
		return id
	}
	nine := 9.4
	fresh := workout(a, now.Add(-time.Hour), &nine, "com.apple.health", nil)
	// Not listed: no strain yet, past the horizon, a strength session's, shown under fresh, b has no consent.
	workout(a, now.Add(-time.Hour), nil, "com.apple.health", nil)
	workout(a, now.Add(-13*time.Hour), &nine, "com.apple.health", nil)
	workout(a, now.Add(-time.Hour), &nine, model.SessionSource, nil)
	workout(a, now.Add(-time.Hour), &nine, "garmin", &fresh)
	workout(b, now.Add(-time.Hour), &nine, "com.apple.health", nil)
	list, err := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != fresh || list[0].Strain != nine {
		t.Fatalf("only the fresh scored workout: %+v", list)
	}
	if got, _ := ns.ScoredActivities(ctx, b, now.Add(-12*time.Hour)); len(got) != 0 {
		t.Fatalf("no consent, no activity: %+v", got)
	}

	// Announce fresh, then a newer copy replaces it (RFT-216's fold): the copy is the same activity.
	if ok, err := ns.ClaimNotification(ctx, a, "2026-12-15", ActivityClaim(fresh)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	copyID := workout(a, now.Add(-time.Hour), &nine, "com.apple.health", nil)
	if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id, id, kept_id) VALUES ($1, $2, $3)`, a, fresh, copyID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM workouts WHERE user_id=$1 AND id=$2`, a, fresh); err != nil {
		t.Fatal(err)
	}
	if got, err := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("a folded copy of an announced workout is not announced again: %+v %v", got, err)
	}

	// An announced cross-source duplicate that a newer primary now hides: not announced again either.
	garmin := workout(a, now.Add(-30*time.Minute), &nine, "garmin", nil)
	if ok, err := ns.ClaimNotification(ctx, a, "2026-12-15", ActivityClaim(garmin)); err != nil || !ok {
		t.Fatal(ok, err)
	}
	watch := workout(a, now.Add(-30*time.Minute), &nine, "com.apple.health", nil)
	if _, err := pool.Exec(ctx, `UPDATE workouts SET duplicate_of=$3 WHERE user_id=$1 AND id=$2`, a, garmin, watch); err != nil {
		t.Fatal(err)
	}
	if got, err := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); err != nil || len(got) != 0 {
		t.Fatalf("the new primary of an announced duplicate is not announced: %+v %v", got, err)
	}

	// A withdrawal stops the list at once.
	other := workout(a, now.Add(-10*time.Minute), &nine, "com.apple.health", nil)
	if got, _ := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); len(got) != 1 || got[0].ID != other {
		t.Fatalf("a new workout is listed: %+v", got)
	}
	if _, err := pool.Exec(ctx, `UPDATE consents SET revoked_at=now() WHERE user_id=$1`, a); err != nil {
		t.Fatal(err)
	}
	if got, _ := ns.ScoredActivities(ctx, a, now.Add(-12*time.Hour)); len(got) != 0 {
		t.Fatalf("withdrawn: %+v", got)
	}
	_ = st
}

// D435: the morning check's candidates, as ryft_notify: a no-night day without a recovery, a token and a
// consent, and no MORNING_SCORE claim.
func TestNoNightCandidatesAsNotify(t *testing.T) {
	st, pool, a, b := pushAccounts(t)
	ctx := context.Background()
	ns := asNotify(t, pool)
	now := time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	for _, u := range []uuid.UUID{a, b} {
		if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version) VALUES ($1, 'health_processing', '2026-12-01')`, u); err != nil {
			t.Fatal(err)
		}
		if err := st.RegisterPushToken(ctx, u, uuid.New(), model.PushRegistration{Token: hexToken(u), Env: "sandbox", Locale: "de"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, details) VALUES
		($1, '2026-12-15', NULL, '{"no_night": true}'), ($2, '2026-12-15', 70, '{}'), ($2, '2026-12-14', NULL, '{}')`, a, b); err != nil {
		t.Fatal(err)
	}
	got, err := ns.NoNightCandidates(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != a || got[0].Day != "2026-12-15" || len(got[0].Tokens) != 1 || got[0].Tokens[0].Locale != "de" {
		t.Fatalf("only a's no-night day: %+v", got)
	}
	if ok, err := ns.ClaimNotification(ctx, a, "2026-12-15", model.NotifyMorningScore); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if got, err := ns.NoNightCandidates(ctx, now); err != nil || len(got) != 0 {
		t.Fatalf("claimed: %+v %v", got, err)
	}
}
