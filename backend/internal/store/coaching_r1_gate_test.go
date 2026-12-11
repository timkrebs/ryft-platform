package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/wearables"
)

// Codex r1 F1 (#314), the owner's test: a Strain-only grant still gives sex-neutral coaching. A policy version that
// names sex for Strain says nothing about resting energy, workout physiology or energy availability, so the coaching
// gate (its own list) does not name it, and the plan through the full CoachingBriefing path is the unspecified one.
// Needs the symbols coachingNamesSex and model.NamesSexInCoaching, which 7c477e2 lacks (it passed the Strain list to
// loadCoaching; TestCoachingNeverConsultsTheStrainSexList is the red test there).
func TestCoachingStrainOnlyConsentStaysSexNeutral(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	serveTestPilot(st, "test-pilot-policy")
	ctx := context.Background()
	now := utc("2026-11-20T12:00:00Z")
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	plan := func(sex string) model.CoachingPlan {
		t.Helper()
		if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, Sex: sex}); err != nil {
			t.Fatal(err)
		}
		b, err := st.CoachingBriefing(ctx, user, now)
		if err != nil || b.Plan == nil {
			t.Fatalf("briefing: %v, plan %v", err, b.Plan)
		}
		return *b.Plan
	}
	// Today: no published version names sex for coaching, whatever a Strain policy will name.
	for _, version := range []string{"2026-10-26", "2026-11-28", "2026-12-01"} {
		if err := st.GrantConsent(ctx, user, version, nil); err != nil {
			t.Fatal(err)
		}
		if neutral, male := plan("unspecified"), plan("male"); !reflect.DeepEqual(male, neutral) {
			t.Errorf("policy %s: the male plan differs from the unspecified one: %+v vs %+v", version, male, neutral)
		}
	}
	// A coaching list that names another version than the granted one (the Strain-only case, as far as the store can
	// tell: it never sees the Strain list) stays neutral; the grant that is named switches it on.
	const strainOnly, named = "2026-12-01", "2027-01-15"
	serveTestPilot(st, named)
	old := coachingNamesSex
	coachingNamesSex = func(version string) bool { return version == named }
	t.Cleanup(func() { coachingNamesSex = old })
	if err := st.GrantConsent(ctx, user, strainOnly, nil); err != nil {
		t.Fatal(err)
	}
	neutral := plan("unspecified")
	if male := plan("male"); !reflect.DeepEqual(male, neutral) {
		t.Errorf("a grant the coaching list does not name: male plan %+v, want the unspecified %+v", male, neutral)
	}
	if err := st.GrantConsent(ctx, user, named, nil); err != nil {
		t.Fatal(err)
	}
	if male := plan("male"); male.EnergyKcal <= neutral.EnergyKcal {
		t.Errorf("a grant the coaching list names: male energy %g, want above the neutral %g", male.EnergyKcal, neutral.EnergyKcal)
	}
}

func TestCoachingPolicyRollbackKeepsSexNeutral(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T12:00:00Z")
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	const named = "test-coaching-sex"
	old := coachingNamesSex
	coachingNamesSex = func(v string) bool { return v == named }
	t.Cleanup(func() { coachingNamesSex = old })
	if err := st.GrantConsent(ctx, user, named, nil); err != nil {
		t.Fatal(err)
	}
	serveTestPilot(st, "2026-12-08")
	plan := func(sex string) model.CoachingPlan {
		t.Helper()
		if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, Sex: sex}); err != nil {
			t.Fatal(err)
		}
		b, err := st.CoachingBriefing(ctx, user, now)
		if err != nil || b.Plan == nil {
			t.Fatalf("coaching plan unavailable: %v", err)
		}
		return *b.Plan
	}
	neutral := plan("unspecified")
	if male := plan("male"); !reflect.DeepEqual(male, neutral) {
		t.Error("profile sex changed coaching under the serving policy")
	}
	serveTestPilot(st, named)
	if male := plan("male"); male.EnergyKcal <= neutral.EnergyKcal {
		t.Fatal("named policy must use the profile sex")
	}
	coachingNamesSex = old
	st.PilotPolicy = nil
	st.PrivacyPolicyVersion = "2026-12-17"
	if err := st.GrantConsent(ctx, user, "2026-12-17", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	// A read of any profile column, including sex, would now fail with a database error.
	if _, err := root.Exec(ctx, `REVOKE SELECT ON nutrition.n2r_profiles FROM ryft_api`); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CoachingBriefing(ctx, user, now); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("beta coaching: got %v, want consent refusal before reading the profile", err)
	}
}

// Codex r1 F7 (#314): a stored strain of 0 is a measurement when scoring says it came from heart rate: a sampled
// curve below the reserve floor leaves workouts.avg_hr NULL, and the older rule (a positive average heart rate on the
// row) lost it. A row scored before 0096 (strain_measured NULL) keeps the older rule.
func TestCoachingMeasuredZeroFollowsScoringProvenance(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := context.Background()
	now := utc("2026-11-20T21:00:00Z")
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	avg := func(v float64) *float64 { return &v }
	rows := []struct {
		name     string
		avgHR    *float64
		measured *bool
		known    bool
	}{
		{"a sampled zero without an average heart rate", nil, boolPtr(true), true},
		{"no heart rate at all", nil, boolPtr(false), false},
		{"a zero from the average heart rate", avg(95), boolPtr(true), true},
		{"scoring says unmeasured whatever the average", avg(95), boolPtr(false), false},
		{"scored before the column, an average heart rate", avg(95), nil, true},
		{"scored before the column, none", nil, nil, false},
	}
	starts := map[string]time.Time{}
	for i, r := range rows {
		start := now.Add(-4*time.Hour).AddDate(0, 0, -i)
		starts[r.name] = start
		if _, err := root.Exec(ctx, `INSERT INTO workouts(id,user_id,activity,start_at,end_at,avg_hr,energy_kcal,strain,strain_measured)
			VALUES($1,$2,'walking',$3,$4,$5,300,0,$6)`, uuid.New(), user, start, start.Add(150*time.Minute), r.avgHR, r.measured); err != nil {
			t.Fatal(err)
		}
	}
	var facts []wearables.Workout
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) (err error) {
		facts, err = readWorkoutFacts(ctx, tx, user, now.AddDate(0, 0, -10), now, false)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		var seen int
		for _, w := range facts {
			if !w.Start.Equal(starts[r.name]) {
				continue
			}
			seen++
			if w.StrainKnown != r.known {
				t.Errorf("%s: StrainKnown %v, want %v", r.name, w.StrainKnown, r.known)
			}
			// A partner recording that replaces the copy keeps the measurement (and a missing one stays missing).
			file := wearables.Workout{Provider: wearables.SuuntoFIT, ExternalID: "file-" + r.name, Sport: "walking", Start: w.Start, End: w.End}
			for _, kept := range wearables.Reconcile([]wearables.Workout{w, file}) {
				if m := kept.Model(); (m.Strain != nil) != r.known {
					t.Errorf("%s: the replacement's strain %v, want measured=%v", r.name, m.Strain, r.known)
				}
			}
		}
		if seen != 1 {
			t.Errorf("%s: %d rows in the coaching history, want 1", r.name, seen)
		}
	}
}

func boolPtr(v bool) *bool { return &v }
