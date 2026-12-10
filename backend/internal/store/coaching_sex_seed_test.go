package store

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

// PR #363 review (D432, D375's open item): 2026-12-17 is the first version model.NamesSexInCoaching names, so a
// capture under it can freeze an expenditure shaped by the profile sex with the same model version, 1.3.0, as a
// neutral one. The row records the sex use (plan.sex_adjusted), and a seed lookup for a computation that does not
// use the sex (no covering grant, a serving policy that does not name it, an unspecified profile) passes over it.

const (
	sexNamingPolicy    = "2026-12-17" // the first version naming sex in coaching
	sexNotNamingPolicy = "2026-12-08" // an earlier one, which does not
)

func TestCoachingSexFixturePolicies(t *testing.T) {
	if !model.NamesSexInCoaching(sexNamingPolicy) || model.NamesSexInCoaching(sexNotNamingPolicy) {
		t.Fatalf("fixture: NamesSexInCoaching(%s) must be true and (%s) false", sexNamingPolicy, sexNotNamingPolicy)
	}
}

// coachingSex marks an estimate exactly when the sex it plans with moves a sex-dependent rule away from the neutral
// path: the resting energy (Mifflin–St Jeor) or the workout physiology (Banister).
func TestCoachingSexAdjustedExactlyWhenTheSexMovesAnEstimate(t *testing.T) {
	named := func(v string) bool { return v == sexNamingPolicy }
	grant := func(v string) *model.Consent { return &model.Consent{ID: 1, PolicyVersion: v} }
	moves := func(sex string) bool {
		a, b := energy.BanisterCoefficients(sex)
		na, nb := energy.BanisterCoefficients("unspecified")
		return energy.MifflinStJeor(70, 172, 36, sex) != energy.MifflinStJeor(70, 172, 36, "unspecified") || a != na || b != nb
	}
	for _, profile := range []string{"female", "male", "unspecified", ""} {
		for _, tc := range []struct {
			name    string
			consent *model.Consent
			names   func(string) bool
			covered bool
		}{
			{"no grant", nil, named, false},
			{"a grant the list does not name", grant(sexNotNamingPolicy), named, false},
			{"a named grant, the serving policy not naming (namedUse nil)", grant(sexNamingPolicy), nil, false},
			{"a named grant", grant(sexNamingPolicy), named, true},
		} {
			sex, adjusted := coachingSex(tc.consent, tc.names, profile)
			wantSex := "unspecified"
			if tc.covered {
				wantSex = profile
			}
			if sex != wantSex {
				t.Errorf("%s, profile %q: sex %q, want %q", tc.name, profile, sex, wantSex)
			}
			if want := tc.covered && moves(profile); adjusted != want {
				t.Errorf("%s, profile %q: adjusted %v, want %v", tc.name, profile, adjusted, want)
			}
		}
	}
}

// The key is additive and omitted for a neutral row, so every row frozen before it (and every neutral one after)
// reads as neutral.
func TestFrozenPlanSexAdjustedKey(t *testing.T) {
	neutral, err := json.Marshal(frozenPlan{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(neutral), "sex_adjusted") {
		t.Errorf("a neutral row carries the key: %s", neutral)
	}
	marked, err := json.Marshal(frozenPlan{SexAdjusted: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(marked), `"sex_adjusted":true`) {
		t.Errorf("a sex-adjusted row lacks the key: %s", marked)
	}
	var legacy frozenPlan
	if err := json.Unmarshal([]byte(`{"energy_kcal":2400}`), &legacy); err != nil || legacy.SexAdjusted {
		t.Errorf("a row without the key: sex_adjusted %v, %v", legacy.SexAdjusted, err)
	}
}

func TestSexAdjustedFrozenTDEESeedsOnlyASexComputation(t *testing.T) {
	day := utc("2026-11-20T00:00:00Z")
	v := coachingModelVersion
	for _, tc := range []struct {
		name            string
		frozen          map[string]frozenCoachDay
		neutral, sexful float64
	}{
		{"a neutral row", map[string]frozenCoachDay{"2026-11-18": {tdee: 2600, version: v}}, 2600, 2600},
		{"a sex-adjusted row", map[string]frozenCoachDay{"2026-11-18": {tdee: 3400, version: v, sexAdjusted: true}}, 0, 3400},
		{"a sex-adjusted row over an older neutral one", map[string]frozenCoachDay{
			"2026-11-10": {tdee: 2500, version: v}, "2026-11-18": {tdee: 3400, version: v, sexAdjusted: true}}, 2500, 3400},
		{"a neutral row over an older sex-adjusted one", map[string]frozenCoachDay{
			"2026-11-10": {tdee: 3400, version: v, sexAdjusted: true}, "2026-11-18": {tdee: 2600, version: v}}, 2600, 2600},
		{"a sex-adjusted row of an older model", map[string]frozenCoachDay{"2026-11-18": {tdee: 3400, version: "1.1.0", sexAdjusted: true}}, 0, 0},
	} {
		if got := latestFrozenTDEE(tc.frozen, day, false); got != tc.neutral {
			t.Errorf("%s, a neutral computation: seed %g, want %g", tc.name, got, tc.neutral)
		}
		if got := latestFrozenTDEE(tc.frozen, day, true); got != tc.sexful {
			t.Errorf("%s, a computation using the sex: seed %g, want %g", tc.name, got, tc.sexful)
		}
	}
}

// The capture records the sex use: a capture under a named grant with a female profile is marked, one under a grant
// the list does not name is not, nor one under a named grant with an unspecified profile. The marked row then seeds
// only a lookup that uses the sex; the window's reader and readEarlierFrozenTDEE agree on the key.
func TestCoachingCaptureRecordsSexUse(t *testing.T) {
	st, root, user, other := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T21:00:00Z")
	today, yesterday := now.Format(time.DateOnly), addCivilDays(now.Format(time.DateOnly), -1)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3)) // female
	seedCoachingN2R(t, st, root, other, now.AddDate(0, 0, -3))
	if _, err := st.PutN2RProfile(ctx, other, nil, model.N2RProfile{BodyMassKG: 70, Sex: "unspecified", ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	// yesterday under a grant the list does not name, today under the named one
	if err := st.GrantConsent(ctx, user, sexNotNamingPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.captureCoachingDay(ctx, user, yesterday, now.AddDate(0, 0, -1), sexNotNamingPolicy); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{user, other} {
		if err := st.GrantConsent(ctx, id, sexNamingPolicy, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.captureCoachingDay(ctx, id, today, now, sexNamingPolicy); err != nil {
			t.Fatal(err)
		}
	}
	marked := func(id uuid.UUID, day string) bool {
		t.Helper()
		var has *bool
		if err := root.QueryRow(ctx, `SELECT (plan->'sex_adjusted')::text::bool FROM nutrition.daily_energy_states
			WHERE user_id=$1 AND day=$2::date AND tdee_kcal>0`, id, day).Scan(&has); err != nil {
			t.Fatalf("setup: no positive frozen row for %s: %v", day, err)
		}
		if has != nil && !*has {
			t.Errorf("%s: sex_adjusted is written as false; a neutral row omits the key", day)
		}
		return has != nil && *has
	}
	if marked(user, yesterday) {
		t.Error("a capture under a grant the list does not name is marked sex-adjusted")
	}
	if !marked(user, today) {
		t.Error("a capture under the named grant with a female profile is not marked sex-adjusted")
	}
	if marked(other, today) {
		t.Error("a capture under the named grant with an unspecified profile is marked sex-adjusted")
	}
	// Both readers of the row agree: the window's parses the key, the lookup past the window filters on it.
	tomorrow := addCivilDays(today, 1)
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		frozen, err := readFrozenCoachDays(ctx, tx, user, yesterday, today, now)
		if err != nil {
			return err
		}
		if !frozen[today].sexAdjusted || frozen[yesterday].sexAdjusted {
			t.Errorf("readFrozenCoachDays: today %v, yesterday %v; want true, false", frozen[today].sexAdjusted, frozen[yesterday].sexAdjusted)
		}
		for _, tc := range []struct {
			sexUsed bool
			want    string
		}{{false, yesterday}, {true, today}} {
			day, row, err := readEarlierFrozenTDEE(ctx, tx, user, tomorrow, now, tc.sexUsed)
			if err != nil {
				return err
			}
			if day != tc.want || row.sexAdjusted != (tc.want == today) {
				t.Errorf("readEarlierFrozenTDEE(sexUsed %v): %s (sex-adjusted %v), want %s", tc.sexUsed, day, row.sexAdjusted, tc.want)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// seedCondition is who reads the seed: the grant ("" for none; withdrawn after it when set), the serving policy and
// the profile sex.
type seedCondition struct {
	name, grant, policy, sex string
	withdrawn, sexUsed       bool
}

// A frozen 1.3.0 row of 3400 kcal, sex-adjusted or not, before today: it seeds today's learned expenditure (carried
// unchanged with sparse intake and weight) and counts as a forecast exactly when the reading computation may use it.
// Else the account falls back as when no row exists. Inside the window (gap 2) and past it (readEarlierFrozenTDEE).
func TestSexAdjustedSeedFollowsTheGrant(t *testing.T) {
	for _, c := range []seedCondition{
		{"no grant", "", "", "female", false, false},
		{"the named grant withdrawn", sexNamingPolicy, sexNamingPolicy, "female", true, false},
		{"a grant the list does not name", sexNotNamingPolicy, sexNamingPolicy, "female", false, false},
		{"a policy rollback: the named grant, a serving policy that does not name it", sexNamingPolicy, sexNotNamingPolicy, "female", false, false},
		{"the named grant, an unspecified profile", sexNamingPolicy, sexNamingPolicy, "unspecified", false, false},
		{"the named grant, a female profile", sexNamingPolicy, sexNamingPolicy, "female", false, true},
		{"the named grant, a male profile", sexNamingPolicy, sexNamingPolicy, "male", false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			read := coachingSeedReader(t, c)
			prior, _ := read("", 0)
			if prior == 3400 {
				t.Fatalf("the prior base %g equals the seed under test", prior)
			}
			for _, gap := range []int{2, coachingHistoryDays + 1} {
				for _, row := range []struct {
					name, plan string
					seeds      bool
				}{
					{"a row without the key", `{}`, true},
					{"a sex-adjusted row", `{"sex_adjusted":true}`, c.sexUsed},
				} {
					base, forecast := read(row.plan, gap)
					want := prior
					if row.seeds {
						want = 3400
					}
					if base != want {
						t.Errorf("gap %d, %s: base %g, want %g", gap, row.name, base, want)
					}
					if gap == 2 && forecast != row.seeds {
						t.Errorf("gap %d, %s: counted as a forecast %v, want %v", gap, row.name, forecast, row.seeds)
					}
				}
			}
		})
	}
}

// coachingSeedReader sets the account up under c and returns a reader of today's adaptive base and whether the
// frozen day counts as a forecast, with one frozen row (the given plan; none when plan is "") gap days before today.
func coachingSeedReader(t *testing.T, c seedCondition) func(plan string, gap int) (float64, bool) {
	t.Helper()
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T21:00:00Z")
	day := now.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, Sex: c.sex, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
	if c.grant != "" {
		if err := st.GrantConsent(ctx, user, c.grant, nil); err != nil {
			t.Fatal(err)
		}
	}
	if c.withdrawn {
		if err := st.RevokeConsent(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	return func(plan string, gap int) (float64, bool) {
		t.Helper()
		if _, err := root.Exec(ctx, `DELETE FROM nutrition.daily_energy_states WHERE user_id=$1`, user); err != nil {
			t.Fatal(err)
		}
		if plan != "" {
			if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
				(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
				VALUES($1,$2::date-$4::int,'FAT_LOSS_RECOMP',$5,'none','none',3400,3400,.239,7700,$6::jsonb,$3)`,
				user, day, now.AddDate(0, 0, -gap), gap, coachingModelVersion, plan); err != nil {
				t.Fatal(err)
			}
		}
		var base float64
		var forecast bool
		if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			p, err := readN2RProfile(ctx, tx, user, false)
			if err != nil {
				return err
			}
			h, err := readN2RHistoryWith(ctx, tx, user, *p, day, day, now, false, c.policy)
			if err != nil {
				return err
			}
			if h.Coaching.sexAdjusted != c.sexUsed {
				t.Errorf("fixture: the walk uses the sex %v, want %v", h.Coaching.sexAdjusted, c.sexUsed)
			}
			base = h.Coaching.plans[day].Adaptive.Base
			_, forecast = h.Coaching.forecasts[addCivilDays(day, -gap)]
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		return base, forecast
	}
}
