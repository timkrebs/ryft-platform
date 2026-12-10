package store

import (
	"encoding/json"
	"math"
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
			use := coachingSex(tc.consent, tc.names, profile)
			sex, adjusted := use.value, use.adjusted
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
			prior, _ := read("", 0, coachingModelVersion)
			if prior == 3400 {
				t.Fatalf("the prior base %g equals the seed under test", prior)
			}
			// The walk starts at D − 13 − 45. Only the earlier-row query reaches D − 59.
			for _, gap := range []int{2, n2rLookback + coachingHistoryDays + 1} {
				for _, row := range []struct {
					name, plan string
					seeds      bool
				}{
					{"a row without the key", `{}`, true},
					{"a sex-adjusted row", `{"sex_adjusted":true}`, c.sexUsed},
				} {
					base, forecast := read(row.plan, gap, coachingModelVersion)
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
func coachingSeedReader(t *testing.T, c seedCondition) func(plan string, gap int, version string) (float64, bool) {
	t.Helper()
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T21:00:00Z")
	day := now.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -3))
	setSeedProfileSex(t, st, user, c.sex)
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
	return func(plan string, gap int, version string) (float64, bool) {
		t.Helper()
		if _, err := root.Exec(ctx, `DELETE FROM nutrition.daily_energy_states WHERE user_id=$1`, user); err != nil {
			t.Fatal(err)
		}
		if plan != "" {
			if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
				(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
				VALUES($1,$2::date-$4::int,'FAT_LOSS_RECOMP',$5,'none','none',3400,3400,.239,7700,$6::jsonb,$3)`,
				user, day, now.AddDate(0, 0, -gap), gap, version, plan); err != nil {
				t.Fatal(err)
			}
		}
		data := seedHistory(t, st, user, now, c.policy).Coaching
		if data.sexAdjusted != c.sexUsed {
			t.Errorf("fixture: the walk uses the sex %v, want %v", data.sexAdjusted, c.sexUsed)
		}
		key := addCivilDays(day, -gap)
		if gap > coachingHistoryDays {
			// A far seed must come only from the earlier-row query, which filters before LIMIT 1.
			first := data.days[0].Date.Format(time.DateOnly)
			if key >= first {
				t.Fatalf("far seed %s is inside the walk beginning %s", key, first)
			}
			_, loaded := data.frozen[key]
			if want := plan == "{}" || c.sexUsed; loaded != want {
				t.Errorf("far seed returned by the earlier lookup %v, want %v", loaded, want)
			}
		}
		_, forecast := data.forecasts[key]
		return data.plans[day].Adaptive.Base, forecast
	}
}

func TestForecastRequiresSeedingVersion(t *testing.T) {
	read := coachingSeedReader(t, seedCondition{sex: "unspecified"})
	prior, _ := read("", 0, coachingModelVersion)
	for _, tc := range []struct {
		version string
		base    float64
		counts  bool
	}{{"1.1.0", prior, false}, {"1.3.0", 3400, true}} {
		base, counts := read("{}", 2, tc.version)
		if base != tc.base || counts != tc.counts {
			t.Errorf("%s: base %g, forecast %v; want %g, %v", tc.version, base, counts, tc.base, tc.counts)
		}
	}
}

// Each residual needs both the evaluated day and the following capture day to be safe.
// With exactly 21 known biases, excluding even one prevents the .001 GME step.
func TestCalibrationUsesEligibleResiduals(t *testing.T) {
	for _, tc := range []struct {
		name, sex           string
		firstMark, lastMark int // days before the capture, inclusive
		want                float64
	}{
		{"all captures marked", "unspecified", 1, 21, .239},
		{"covered captures", "female", 1, 21, .238},
		{"only final capture marked", "unspecified", 1, 1, .239},
		{"only first evaluated day marked", "unspecified", 22, 22, .239},
		{"no frozen rows", "unspecified", 1, 0, .238},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, root, user, _ := nutritionTestStore(t)
			ctx := t.Context()
			now := utc("2026-11-20T21:00:00Z")
			day := now.Format(time.DateOnly)
			seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -40))
			setSeedProfileSex(t, st, user, tc.sex)
			if err := st.GrantConsent(ctx, user, sexNamingPolicy, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := root.Exec(ctx, `INSERT INTO nutrition.model_evaluation_logs
				(user_id,day,goal,model_version,workout_source,sport,energy_bias,intake_confidence,cycling_power_kcal,confounder_attributed,adherence)
				SELECT $1,$2::date-i,'FAT_LOSS_RECOMP','1.3.0','none','none',100,.9,150,false,'{}'
				FROM generate_series(2,22) i`, user, day); err != nil {
				t.Fatal(err)
			}
			if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
				(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
				SELECT $1,$2::date-i,'FAT_LOSS_RECOMP','1.3.0','none','none',2400,2400,.239,7700,'{"sex_adjusted":true}',$3
				FROM generate_series($4::int,$5::int) i`, user, day, now, tc.firstMark, tc.lastMark); err != nil {
				t.Fatal(err)
			}
			for range 2 { // replay must not tune twice
				if err := st.captureCoachingDay(ctx, user, day, now, sexNamingPolicy); err != nil {
					t.Fatal(err)
				}
			}
			var gme float64
			if err := root.QueryRow(ctx, `SELECT gme FROM nutrition.user_goal_profiles
				WHERE user_id=$1 AND last_calibrated=$2::date-1`, user, day).Scan(&gme); err != nil {
				t.Fatal(err)
			}
			if math.Abs(gme-tc.want) > 1e-9 {
				t.Errorf("calibrated GME %g, want %g", gme, tc.want)
			}
		})
	}
}

func setSeedProfileSex(t *testing.T, st *Store, user uuid.UUID, sex string) {
	t.Helper()
	if _, err := st.PutN2RProfile(t.Context(), user, nil, model.N2RProfile{BodyMassKG: 70, Sex: sex, ExpectedBedtime: "23:00"}); err != nil {
		t.Fatal(err)
	}
}

func seedHistory(t *testing.T, st *Store, user uuid.UUID, now time.Time, policy string) n2rHistory {
	t.Helper()
	ctx := t.Context()
	var h n2rHistory
	if err := st.nutritionTx(ctx, user, pgx.TxOptions{AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		p, err := readN2RProfile(ctx, tx, user, false)
		if err != nil {
			return err
		}
		day := now.Format(time.DateOnly)
		h, err = readN2RHistoryWith(ctx, tx, user, *p, day, day, now, false, policy)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return h
}

func TestCalibrationCoefficientsFollowCaptureMark(t *testing.T) {
	st, root, user, other := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T20:00:00Z")
	day := now.Format(time.DateOnly)
	// Both accounts have the same calibration date. Only the first one's capture used sex.
	for _, id := range []uuid.UUID{user, other} {
		seedCoachingN2R(t, st, root, id, now.AddDate(0, 0, -40))
		if id == other {
			setSeedProfileSex(t, st, id, "unspecified")
		}
		if err := st.GrantConsent(ctx, id, sexNamingPolicy, nil); err != nil {
			t.Fatal(err)
		}
		if err := st.captureCoachingDay(ctx, id, day, now, sexNamingPolicy); err != nil {
			t.Fatal(err)
		}
		// Stand in for a tuning that moved the coefficients. The capture records its provenance on its own row
		// (plan.calibration): the covered account's tuning used the sex, the other's did not. Round 2 changed this
		// fixture: the provenance used to be derived from the row's sex_adjusted mark, which describes the row's own
		// forecast and now follows each capture.
		if _, err := root.Exec(ctx, `UPDATE nutrition.user_goal_profiles SET gme=.22,tissue_density=6900
			WHERE user_id=$1 AND last_calibrated=$2::date-1`, id, day); err != nil {
			t.Fatal(err)
		}
		provenance := provenanceNeutral
		if id == user {
			provenance = provenanceSexAdjusted
		}
		if _, err := root.Exec(ctx, `UPDATE nutrition.daily_energy_states SET plan=plan||jsonb_build_object('calibration',$3::text)
			WHERE user_id=$1 AND day=$2::date`, id, day, provenance); err != nil {
			t.Fatal(err)
		}
	}
	check := func(id uuid.UUID, at time.Time, policy string, gme, density float64) {
		t.Helper()
		p := seedHistory(t, st, id, at, policy).Coaching.profile
		if p == nil {
			t.Fatal("missing coaching profile")
		}
		if p.GME != gme || p.Density != density {
			t.Fatalf("walk GME %g, density %g; want %g, %g", p.GME, p.Density, gme, density)
		}
	}
	check(user, now, sexNamingPolicy, .22, 6900)
	check(other, now, sexNamingPolicy, .22, 6900)

	// A late arrival for yesterday makes an evaluation possible on retry. The already saved
	// neutral capture must not acquire an evaluation written by a now-covered walk.
	yesterday := now.AddDate(0, 0, -1)
	if err := st.captureCoachingDay(ctx, other, yesterday.Format(time.DateOnly), yesterday, sexNamingPolicy); err != nil {
		t.Fatal(err)
	}
	setSeedProfileSex(t, st, other, "female")
	if err := st.captureCoachingDay(ctx, other, day, now, sexNamingPolicy); err != nil {
		t.Fatal(err)
	}
	if countRows(t, root, `SELECT count(*) FROM nutrition.model_evaluation_logs WHERE user_id=$1 AND day=$2::date-1`, other, day) != 0 {
		t.Error("retry wrote a covered evaluation under the original neutral capture")
	}

	check(user, now, sexNotNamingPolicy, .239, 7700)
	setSeedProfileSex(t, st, user, "unspecified")
	// Re-capturing on the same evening must keep the calibration's provenance, not the row's own mark: the walk is
	// neutral now, so the row is unmarked, while the coefficients stay recorded as tuned under the sex.
	if err := st.captureCoachingDay(ctx, user, day, now.Add(time.Hour), sexNamingPolicy); err != nil {
		t.Fatal(err)
	}
	var calibration string
	var ownMark bool
	if err := root.QueryRow(ctx, `SELECT plan->>'calibration',plan ? 'sex_adjusted' FROM nutrition.daily_energy_states
		WHERE user_id=$1 AND day=$2::date`, user, day).Scan(&calibration, &ownMark); err != nil {
		t.Fatal(err)
	}
	if calibration != provenanceSexAdjusted || ownMark {
		t.Fatalf("recapture: calibration %q, own mark %v; want %q, false", calibration, ownMark, provenanceSexAdjusted)
	}
	check(user, now.Add(time.Hour), sexNamingPolicy, .239, 7700)
	tomorrow := now.AddDate(0, 0, 1)
	if err := st.captureCoachingDay(ctx, user, tomorrow.Format(time.DateOnly), tomorrow, sexNamingPolicy); err != nil {
		t.Fatal(err)
	}
	var gme, density float64
	var marked bool
	if err := root.QueryRow(ctx, `SELECT gme,tissue_density,plan ? 'sex_adjusted' FROM nutrition.daily_energy_states
		WHERE user_id=$1 AND day=$2::date`, user, tomorrow.Format(time.DateOnly)).Scan(&gme, &density, &marked); err != nil {
		t.Fatal(err)
	}
	if gme != .239 || density != 7700 || marked {
		t.Fatalf("neutral capture GME %g, density %g, marked %v", gme, density, marked)
	}
	check(user, tomorrow, sexNamingPolicy, .239, 7700)
}

func TestMarkedPlanCannotSetNeutralOmegaTarget(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T21:00:00Z")
	past := now.AddDate(0, 0, -1)
	key := past.Format(time.DateOnly)
	seedCoachingN2R(t, st, root, user, past.AddDate(0, 0, -3))
	if err := st.GrantConsent(ctx, user, sexNamingPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutNutritionGoals(ctx, user, model.NutritionGoalInput{Targets: map[string]float64{"energy_kcal": 2000}}); err != nil {
		t.Fatal(err)
	}
	if err := st.captureCoachingDay(ctx, user, key, past, sexNamingPolicy); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `UPDATE nutrition.daily_energy_states SET plan=plan || '{"energy_target_kcal":4000}'
		WHERE user_id=$1 AND day=$2::date AND plan @> '{"sex_adjusted":true}'`, user, key); err != nil {
		t.Fatal(err)
	}
	// 900 kcal clears 30% of 2000, but not of 4000.
	n2rMealWithNutrients(t, st, root, user, past.Add(-time.Hour), `{"energy_kcal":{"amount":900,"unit":"kcal"},"epa":{"amount":0.25,"unit":"g"},"dha":{"amount":0.25,"unit":"g"}}`)
	check := func(policy string, covered bool) {
		t.Helper()
		h := seedHistory(t, st, user, now, policy)
		if mg, ok := h.Omega[key]; ok == covered || ok && mg != 500 {
			t.Errorf("covered %v: omega history %g mg, present %v", covered, mg, ok)
		}
		if got := h.input(key, false).Coaching; (got != nil) != covered {
			t.Errorf("covered %v: frozen plan used for the day's N2R budget %v", covered, got != nil)
		}
	}
	check(sexNamingPolicy, true)
	check(sexNotNamingPolicy, false)
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	check(sexNamingPolicy, false)
}
