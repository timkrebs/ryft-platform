package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
)

// frozenBriefRig is the sick-mode rig with three frozen days in a row (2026-11-22 to 2026-11-24, captured at their
// own evenings), the sick period on the last one, and the gate's evidence around them: a logged meal on 11-22
// (confirmed), a confirmed fasting day on 11-23 and a planned session on 11-24. The brief reads 11-24 the evening
// after, when it is a past day and 11-23 is its day before.
type frozenBriefRig struct {
	sickModeRig
	grant *model.Consent
	read  time.Time
}

func newFrozenBriefRig(t *testing.T) frozenBriefRig {
	t.Helper()
	ctx := t.Context()
	r := frozenBriefRig{sickModeRig: newSickModeRig(t)}
	r.flag(t, true)
	// The planned session is saved before 11-24 is frozen, so the frozen plan carries its class (ZONE2_LOW) and
	// PlannedSession is true on both readers.
	session := &model.PlannedSession{Start: time.Date(2026, 11, 24, 18, 0, 0, 0, time.UTC), Sport: "running", Minutes: 60, Class: periodization.Zone2}
	if _, err := r.st.PutCoachingFeedback(ctx, r.athlete, nil, "2026-11-24", model.CoachingFeedback{Session: session}, r.now); err != nil {
		t.Fatal(err)
	}
	for back := 2; back >= 0; back-- {
		at := r.now.AddDate(0, 0, -back)
		if err := r.st.RefreshCoaching(ctx, at, statusTestVersion, func(id uuid.UUID) bool { return id == r.athlete }); err != nil {
			t.Fatal(err)
		}
	}
	var frozen int
	if err := r.root.QueryRow(ctx, `SELECT count(*) FROM nutrition.daily_energy_states WHERE user_id=$1
		AND day BETWEEN '2026-11-22' AND '2026-11-24'`, r.athlete).Scan(&frozen); err != nil || frozen != 3 {
		t.Fatalf("frozen days: %d, %v", frozen, err)
	}
	if _, _, err := r.st.CreateNutritionMeal(ctx, r.athlete, diaryGrant(t, r.st, r.athlete), model.NutritionMealInput{
		ClientRequestID: uuid.New(), ConsumedAt: time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC), Timezone: "UTC", MealType: "lunch",
		InputMethod: "manual_search", Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 200, Unit: "g"}},
	}); err != nil {
		t.Fatal(err)
	}
	for day, feedback := range map[string]model.CoachingFeedback{
		"2026-11-22": {IntakeComplete: true},
		"2026-11-23": {IntakeComplete: true, Fasting: true},
	} {
		if _, err := r.st.PutCoachingFeedback(ctx, r.athlete, nil, day, feedback, r.now); err != nil {
			t.Fatal(err)
		}
	}
	account, err := r.st.EnsureUser(ctx, Identity{ID: r.athlete, MustExist: true})
	if err != nil || account.Consent == nil {
		t.Fatalf("account lookup: %v", err)
	}
	r.grant, r.read = account.Consent, r.now.AddDate(0, 0, 1)
	return r
}

// A brief of a past day whose plan and day before are both frozen needs no live coaching data: a read that blocks
// on the tables of the morning biometrics and the nights (daily_scores, wearable_nights, daily_biometric_baselines)
// still answers from the frozen rows.
func TestReadCoachBriefNutritionFrozenDaysNeedNoLiveBiometrics(t *testing.T) {
	r := newFrozenBriefRig(t)
	// One counting day leaves the gate closed, so availability requires no live walk.
	r.exec(t, `UPDATE nutrition.coaching_feedback SET data = data - 'intake_complete'
		WHERE user_id=$1 AND day='2026-11-22'`, r.athlete)
	read := func(ctx context.Context) (CoachBriefNutrition, error) {
		return r.st.ReadCoachBriefNutrition(ctx, r.athlete, "2026-11-24", r.read, time.UTC, r.grant, true, true, false, namingStatusPolicy)
	}
	want, err := read(t.Context())
	if err != nil || want.Plan == nil || want.Yesterday == nil {
		t.Fatalf("unlocked read: %+v, %v", want, err)
	}

	lock, err := r.root.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lock.Rollback(context.Background()) })
	if _, err := lock.Exec(t.Context(), `LOCK TABLE public.daily_scores, nutrition.wearable_nights, nutrition.daily_biometric_baselines
		IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	got, err := read(ctx)
	if err != nil {
		t.Fatalf("a frozen day waited for the live biometrics: %v", err)
	}
	if got.Plan == nil || got.Plan.CarbsG < sickCarbFloor || got.Yesterday == nil || got.TodayEvidence.History[13].FrozenEnergy <= 0 || !reflect.DeepEqual(got, want) {
		t.Fatalf("frozen values changed under the lock:\ngot  %+v\nwant %+v", got, want)
	}
}
