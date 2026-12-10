package store

import (
	"math"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
	"github.com/timkrebs/ryft/internal/periodization"
)

// PR #366, review round 2 (D375, D432): known neutral provenance.
//
// Once a computation cannot use the sex, stored evidence (a row, a plan, a residual, a coefficient) may change what it
// computes only when it carries no sex-use mark and its version has known neutral provenance (knownNeutral, mayInform).
// One rule, every reader. The tests that need no database are first; the Postgres ones follow.

func TestKnownNeutralProvenanceRule(t *testing.T) {
	for _, tc := range []struct {
		version string
		marked  bool
		neutral bool // may inform a walk that does not use the sex
	}{
		{"1.3.0", false, true},
		{"1.2.0", false, true},
		{"1.1.0", false, false}, // unmarked, but pre-1.2.0 expenditure may be shaped by the sex (D375)
		{"1.0.0", false, false},
		{"", false, false},
		{"1.3.0", true, false},
		{"1.2.0", true, false},
	} {
		frozen := frozenCoachDay{version: tc.version, sexAdjusted: tc.marked, tdee: 2400}
		plan := coachingPlanDay{version: tc.version, sexAdjusted: tc.marked}
		for _, sexUsed := range []bool{false, true} {
			want := tc.neutral || sexUsed // a walk that uses the sex may use everything it may use today
			if got := frozen.mayInform(sexUsed); got != want {
				t.Errorf("frozen %q marked %v, sex used %v: mayInform %v, want %v", tc.version, tc.marked, sexUsed, got, want)
			}
			if got := plan.mayInform(sexUsed); got != want {
				t.Errorf("plan %q marked %v, sex used %v: mayInform %v, want %v", tc.version, tc.marked, sexUsed, got, want)
			}
			// A forecast also keeps its version check for a walk that uses the sex (seedingModelVersions).
			wantForecast := slices.Contains(seedingModelVersions, tc.version) && (sexUsed || !tc.marked)
			if got := frozen.countsAsForecast(sexUsed); got != wantForecast {
				t.Errorf("frozen %q marked %v, sex used %v: countsAsForecast %v, want %v", tc.version, tc.marked, sexUsed, got, wantForecast)
			}
		}
		walk := coachingData{plans: map[string]coachingPlanDay{"2026-11-20": plan}}
		if got := walk.n2rPlan("2026-11-20") != nil; got != tc.neutral {
			t.Errorf("plan %q marked %v, a neutral walk: n2rPlan present %v, want %v", tc.version, tc.marked, got, tc.neutral)
		}
		walk.sexAdjusted = true
		if walk.n2rPlan("2026-11-20") == nil {
			t.Errorf("plan %q marked %v, a walk using the sex: no plan", tc.version, tc.marked)
		}
	}
}

// F3: the brief's fuel reference. A neutral computation gives an unmarked pre-1.2.0 target no weight: the 1.1.0 day has
// reference 0 and does not count, the 1.2.0 day does. Without the rule two of the three days count and the gate opens
// on a target the sex may have shaped.
func TestBriefFuelIgnoresLegacyTargets(t *testing.T) {
	end := civilDay("2026-11-20")
	row := func(version string, kcal float64) frozenCoachDay {
		return frozenCoachDay{version: version, state: coachingPlanDay{Plan: model.CoachingPlan{EnergyKcal: kcal}}}
	}
	frozen := map[string]frozenCoachDay{
		"2026-11-18": row("1.1.0", 3200), // D-3 of the 14 completed days ending on the 20th, unmarked
		"2026-11-19": row("1.2.0", 3000), // D-2, eligible
	}
	history := func(sexUsed bool) (hist [14]energy.BriefFuelDay, refs [3]float64) {
		for i := range hist {
			day := end.AddDate(0, 0, i-13)
			intake := 1200. // well below either target, credible against the median, confirmed
			ref, needsLive := frozenFuelReference(frozen, day.Format(time.DateOnly), true, false, sexUsed)
			if needsLive {
				t.Fatal("no sick day in the fixture")
			}
			hist[i] = energy.BriefFuelDay{Day: energy.Day{Date: day, Intake: &intake, IntakeConfirmed: true}, FrozenEnergy: ref}
			if i >= 11 {
				refs[i-11] = ref
			}
		}
		return hist, refs
	}
	for _, tc := range []struct {
		name    string
		sexUsed bool
		refs    [3]float64
		counts  [3]bool
		gate    bool
	}{
		{"a neutral computation", false, [3]float64{0, 3000, 0}, [3]bool{false, true, false}, false},
		{"a computation using the sex", true, [3]float64{3200, 3000, 0}, [3]bool{true, true, false}, true},
	} {
		hist, refs := history(tc.sexUsed)
		_, counts := energy.BriefFuelCounting(hist)
		if gate := energy.BriefFuelGate(true, hist); refs != tc.refs || counts != tc.counts || gate != tc.gate {
			t.Errorf("%s: references %v, counting %v, gate %v; want %v, %v, %v", tc.name, refs, counts, gate, tc.refs, tc.counts, tc.gate)
		}
	}
}

// F4: guidance derives cards and fuel targets from the plan it holds for the day, which before an after-midnight
// bedtime is yesterday's restored one. A plan that may not inform the walk derives nothing, and a previous plan of that
// kind counts as no plan (the glycogen card needs the previous day's carbohydrate load).
func TestPlanGuidanceUsesOnlyPlansThatMayInform(t *testing.T) {
	const day, prior = "2026-11-20", "2026-11-19"
	rehydrate := 1.2
	red := model.CoachingPlan{Availability: model.Availability{State: periodization.AvailabilityRed}, Fuel: &model.FuelingPlan{RehydrateL: &rehydrate}}
	carbLoad := model.CoachingPlan{SessionClass: periodization.CarbLoad}
	weights := []float64{70, 71.5}
	days := []energy.Day{{Weight: &weights[0]}, {Weight: &weights[1]}}
	codes := func(cards []model.N2RGuidanceCard) []string {
		var out []string
		for _, c := range cards {
			out = append(out, c.Code)
		}
		return out
	}
	for _, tc := range []struct {
		name              string
		today, yesterday  coachingPlanDay
		sexUsed           bool
		wantCodes         []string
		wantFuelTargetSet bool
	}{
		{"a marked plan on a neutral walk",
			coachingPlanDay{Plan: red, version: "1.3.0", sexAdjusted: true}, coachingPlanDay{Plan: carbLoad, version: "1.3.0"},
			false, []string{score.GuideEndurance}, false},
		{"an unmarked 1.1.0 plan on a neutral walk",
			coachingPlanDay{Plan: red, version: "1.1.0"}, coachingPlanDay{Plan: carbLoad, version: "1.3.0"},
			false, []string{score.GuideEndurance}, false},
		{"the same marked plan on a walk using the sex",
			coachingPlanDay{Plan: red, version: "1.3.0", sexAdjusted: true}, coachingPlanDay{Plan: carbLoad, version: "1.3.0", sexAdjusted: true},
			true, []string{"LEA_DEFICIT_SUSPENDED", "GLYCOGEN_WEIGHT_CHANGE", score.GuideEndurance}, true},
		{"an eligible plan after an ineligible previous one",
			coachingPlanDay{Plan: red, version: "1.3.0"}, coachingPlanDay{Plan: carbLoad, version: "1.1.0"},
			false, []string{"LEA_DEFICIT_SUSPENDED", score.GuideEndurance}, true},
		{"an eligible plan after an eligible previous one",
			coachingPlanDay{Plan: red, version: "1.3.0"}, coachingPlanDay{Plan: carbLoad, version: "1.2.0"},
			false, []string{"LEA_DEFICIT_SUSPENDED", "GLYCOGEN_WEIGHT_CHANGE", score.GuideEndurance}, true},
	} {
		d := coachingData{plans: map[string]coachingPlanDay{day: tc.today, prior: tc.yesterday}, days: days, sexAdjusted: tc.sexUsed}
		cards := []model.N2RGuidanceCard{{Code: score.GuideEndurance, Targets: map[string]float64{}}}
		got := d.planGuidance(day, prior, cards, model.N2RScore{}, time.Date(2026, 11, 21, 0, 30, 0, 0, time.UTC))
		if !slices.Equal(codes(got), tc.wantCodes) {
			t.Errorf("%s: cards %v, want %v", tc.name, codes(got), tc.wantCodes)
		}
		if _, set := cards[0].Targets["post_workout_fluids_l"]; set != tc.wantFuelTargetSet {
			t.Errorf("%s: fuel targets set %v, want %v", tc.name, set, tc.wantFuelTargetSet)
		}
	}
}

// F1: coefficients of unknown or sex-adjusted provenance never reach a walk that does not use the sex, and a legacy row
// (tuned before the key existed) is unknown.
func TestNeutralWalkPlansWithNeutralCoefficientsOnly(t *testing.T) {
	for _, tc := range []struct {
		coefficients string
		sexUsed      bool
		wantStored   bool
	}{
		{provenanceNeutral, false, true},
		{provenanceSexAdjusted, false, false},
		{"", false, false}, // legacy
		{provenanceNeutral, true, true},
		{provenanceSexAdjusted, true, true},
		{"", true, true},
	} {
		stored := &coachingProfile{coefficients: tc.coefficients}
		stored.GME, stored.Density = .22, 6900
		got := stored.forWalk(tc.sexUsed)
		wantGME, wantDensity := energy.DefaultGME, float64(energy.DefaultTissueDensity)
		if tc.wantStored {
			wantGME, wantDensity = .22, 6900
		}
		if got.GME != wantGME || got.Density != wantDensity {
			t.Errorf("coefficients %q, sex used %v: GME %g, density %g; want %g, %g", tc.coefficients, tc.sexUsed, got.GME, got.Density, wantGME, wantDensity)
		}
		if !tc.sexUsed && got.coefficients != provenanceNeutral {
			t.Errorf("coefficients %q, a neutral walk: provenance %q, want neutral", tc.coefficients, got.coefficients)
		}
		if stored.GME != .22 || stored.Density != 6900 || stored.coefficients != tc.coefficients {
			t.Errorf("coefficients %q: the stored profile changed to GME %g, density %g, provenance %q", tc.coefficients, stored.GME, stored.Density, stored.coefficients)
		}
	}
}

func TestCalibrationProvenance(t *testing.T) {
	for _, tc := range []struct {
		input          string
		moved, sexUsed bool
		want           string
	}{
		{provenanceNeutral, false, false, provenanceNeutral},
		{provenanceNeutral, false, true, provenanceNeutral}, // a covered tuning that left them alone
		{provenanceSexAdjusted, false, true, provenanceSexAdjusted},
		{"", false, true, ""}, // legacy stays unknown
		{provenanceNeutral, true, false, provenanceNeutral},
		{provenanceNeutral, true, true, provenanceSexAdjusted},
		{"", true, true, provenanceSexAdjusted},
	} {
		if got := calibrationProvenance(tc.input, tc.moved, tc.sexUsed); got != tc.want {
			t.Errorf("input %q, moved %v, sex used %v: %q, want %q", tc.input, tc.moved, tc.sexUsed, got, tc.want)
		}
	}
}

// F2: which stored residuals a tuning that does not use the sex admits.
func TestAdmitsResidual(t *testing.T) {
	const day = "2026-11-20" // the residual of this day was written by the capture of the 21st
	neutral := capturedRow{version: "1.3.0", gme: energy.DefaultGME, density: energy.DefaultTissueDensity}
	with := func(change func(*capturedRow)) capturedRow {
		r := neutral
		change(&r)
		return r
	}
	at := func(rows map[string]capturedRow, offset int, r capturedRow) map[string]capturedRow {
		rows[addCivilDays(day, offset)] = r
		return rows
	}
	for _, tc := range []struct {
		name    string
		version string
		rows    map[string]capturedRow
		want    bool
	}{
		{"no rows at all (a legacy residual with nothing to contradict it)", "1.3.0", map[string]capturedRow{}, true},
		{"a legacy residual of a pre-1.2.0 evaluation", "1.1.0", map[string]capturedRow{}, false},
		{"a recorded neutral residual, whatever the window holds", "1.1.0",
			at(map[string]capturedRow{}, 1, with(func(r *capturedRow) { r.residual, r.marked, r.version = provenanceNeutral, true, "1.1.0" })), true},
		{"a recorded sex-adjusted residual", "1.3.0",
			at(map[string]capturedRow{}, 1, with(func(r *capturedRow) { r.residual = provenanceSexAdjusted })), false},
		{"an unknown recorded value", "1.3.0",
			at(map[string]capturedRow{}, 1, with(func(r *capturedRow) { r.residual = "x" })), false},
		{"legacy, every row of known neutral provenance", "1.3.0", at(at(map[string]capturedRow{}, -13, neutral), 1, neutral), true},
		{"legacy, the oldest forecast day is an unmarked 1.1.0 row", "1.3.0",
			at(map[string]capturedRow{}, -13, with(func(r *capturedRow) { r.version = "1.1.0" })), false},
		{"legacy, the day before the forecast window is not read", "1.3.0",
			at(map[string]capturedRow{}, -14, with(func(r *capturedRow) { r.version = "1.1.0" })), true},
		{"legacy, a forecast day is marked", "1.3.0",
			at(map[string]capturedRow{}, -5, with(func(r *capturedRow) { r.marked = true })), false},
		{"legacy, the capture row is marked", "1.3.0",
			at(map[string]capturedRow{}, 1, with(func(r *capturedRow) { r.marked = true })), false},
		{"legacy, the capture row carries tuned density", "1.3.0",
			at(map[string]capturedRow{}, 1, with(func(r *capturedRow) { r.density = 7600 })), false},
		{"legacy, a forecast day carries tuned GME", "1.3.0",
			at(map[string]capturedRow{}, 0, with(func(r *capturedRow) { r.gme = .238 })), false},
		{"legacy, the day after the capture row is not read", "1.3.0",
			at(map[string]capturedRow{}, 2, with(func(r *capturedRow) { r.marked = true })), true},
	} {
		if got := admitsResidual(day, tc.version, tc.rows); got != tc.want {
			t.Errorf("%s: admitted %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestResidualProvenance(t *testing.T) {
	neutral := frozenCoachDay{version: "1.3.0"}
	for _, tc := range []struct {
		name         string
		has          bool
		forecasts    []frozenCoachDay
		coefficients string
		want         string
	}{
		{"no residual", false, nil, provenanceNeutral, ""},
		{"neutral forecasts and coefficients", true, []frozenCoachDay{neutral, {version: "1.2.0"}}, provenanceNeutral, provenanceNeutral},
		{"a marked forecast", true, []frozenCoachDay{neutral, {version: "1.3.0", sexAdjusted: true}}, provenanceNeutral, provenanceSexAdjusted},
		{"an unmarked 1.1.0 forecast", true, []frozenCoachDay{{version: "1.1.0"}, neutral}, provenanceNeutral, provenanceSexAdjusted},
		{"coefficients tuned under the sex", true, []frozenCoachDay{neutral}, provenanceSexAdjusted, provenanceSexAdjusted},
		{"coefficients of unknown provenance", true, []frozenCoachDay{neutral}, "", provenanceSexAdjusted},
	} {
		if got := residualProvenance(tc.has, tc.forecasts, tc.coefficients); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

// ---- Postgres ----------------------------------------------------------------------------------------------------

// residualRig is the 21-residual fixture of TestCalibrationUsesEligibleResiduals: a persistent, confident, powered
// positive bias on the 21 days before the capture, so a tuning that reads all of them moves GME by .001 (.239 to .238)
// and one that leaves out a single residual does not (evaluation.EnergyParameters needs 21 known biases).
type residualRig struct {
	st   *Store
	root *pgxpool.Pool
	user uuid.UUID
	now  time.Time
	day  string
}

func newResidualRig(t *testing.T, sex string) residualRig {
	t.Helper()
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	now := utc("2026-11-20T21:00:00Z")
	r := residualRig{st: st, root: root, user: user, now: now, day: now.Format(time.DateOnly)}
	seedCoachingN2R(t, st, root, user, now.AddDate(0, 0, -40))
	setSeedProfileSex(t, st, user, sex)
	if err := st.GrantConsent(ctx, user, sexNamingPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.model_evaluation_logs
		(user_id,day,goal,model_version,workout_source,sport,energy_bias,intake_confidence,cycling_power_kcal,confounder_attributed,adherence)
		SELECT $1,$2::date-i,'FAT_LOSS_RECOMP','1.3.0','none','none',100,.9,150,false,'{}'
		FROM generate_series(2,22) i`, user, r.day); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r residualRig) capture(t *testing.T, at time.Time) {
	t.Helper()
	if err := r.st.captureCoachingDay(t.Context(), r.user, r.day, at, sexNamingPolicy); err != nil {
		t.Fatal(err)
	}
}

// frozen inserts one row per day from `from` to `to` days before the capture.
func (r residualRig) frozen(t *testing.T, from, to int, version, plan string) {
	t.Helper()
	if _, err := r.root.Exec(t.Context(), `INSERT INTO nutrition.daily_energy_states
		(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
		SELECT $1,$2::date-i,'FAT_LOSS_RECOMP',$3,'none','none',2400,2400,.239,7700,$4::jsonb,$5
		FROM generate_series($6::int,$7::int) i`, r.user, r.day, version, plan, r.now, from, to); err != nil {
		t.Fatal(err)
	}
}

func (r residualRig) gme(t *testing.T) float64 {
	t.Helper()
	var gme float64
	if err := r.root.QueryRow(t.Context(), `SELECT gme FROM nutrition.user_goal_profiles WHERE user_id=$1`, r.user).Scan(&gme); err != nil {
		t.Fatal(err)
	}
	return gme
}

// row is what the frozen row of the capture day says: the calibration and residual provenance, and its own mark.
func (r residualRig) row(t *testing.T) (calibration, residual string, marked bool) {
	t.Helper()
	if err := r.root.QueryRow(t.Context(), `SELECT coalesce(plan->>'calibration',''),coalesce(plan->>'residual',''),plan ? 'sex_adjusted'
		FROM nutrition.daily_energy_states WHERE user_id=$1 AND day=$2::date`, r.user, r.day).Scan(&calibration, &residual, &marked); err != nil {
		t.Fatal(err)
	}
	return calibration, residual, marked
}

// neutralWalk reads the next day as a computation that does not use the sex (a serving policy that does not name it).
func (r residualRig) neutralWalk(t *testing.T) coachingData {
	t.Helper()
	return seedHistory(t, r.st, r.user, r.now.AddDate(0, 0, 1), sexNotNamingPolicy).Coaching
}

// F1. A same-day recapture rewrites the row and its forecast, but the coefficients it did not tune keep the
// provenance of the capture that did (plan.calibration, kept by the upsert), and the row's own mark follows its own
// walk. Both transition orders, the recapture two hours after the capture (the interval of coaching_due).
func TestRecaptureKeepsRowMarkAndCalibrationProvenanceApart(t *testing.T) {
	t.Run("a neutral capture tunes, a covered recapture follows", func(t *testing.T) {
		r := newResidualRig(t, "unspecified")
		r.capture(t, r.now)
		if calibration, _, marked := r.row(t); calibration != provenanceNeutral || marked {
			t.Fatalf("neutral capture: calibration %q, marked %v; want neutral, unmarked", calibration, marked)
		}
		if gme := r.gme(t); math.Abs(gme-.238) > 1e-9 {
			t.Fatalf("fixture: the neutral capture tuned GME to %g, want .238", gme)
		}
		setSeedProfileSex(t, r.st, r.user, "female")
		r.capture(t, r.now.Add(2*time.Hour))
		if calibration, _, marked := r.row(t); calibration != provenanceNeutral || !marked {
			t.Errorf("covered recapture: calibration %q, marked %v; want neutral (kept), marked", calibration, marked)
		}
		if p := r.neutralWalk(t).profile; p == nil || math.Abs(p.GME-.238) > 1e-9 {
			t.Errorf("the next neutral walk plans with %+v, want the tuned GME .238 (the covered recapture did not retune)", p)
		}
	})
	t.Run("a covered capture tunes, a neutral recapture follows", func(t *testing.T) {
		r := newResidualRig(t, "female")
		r.capture(t, r.now)
		if calibration, _, marked := r.row(t); calibration != provenanceSexAdjusted || !marked {
			t.Fatalf("covered capture: calibration %q, marked %v; want sex_adjusted, marked", calibration, marked)
		}
		if gme := r.gme(t); math.Abs(gme-.238) > 1e-9 {
			t.Fatalf("fixture: the covered capture tuned GME to %g, want .238", gme)
		}
		setSeedProfileSex(t, r.st, r.user, "unspecified")
		r.capture(t, r.now.Add(2*time.Hour))
		if calibration, _, marked := r.row(t); calibration != provenanceSexAdjusted || marked {
			t.Errorf("neutral recapture: calibration %q, marked %v; want sex_adjusted (kept), unmarked", calibration, marked)
		}
		walk := r.neutralWalk(t)
		if _, counts := walk.forecasts[r.day]; !counts {
			t.Error("the neutral recapture's own forecast does not count for a neutral walk (its mark was inherited)")
		}
		if p := walk.profile; p == nil || p.GME != energy.DefaultGME || p.Density != energy.DefaultTissueDensity {
			t.Errorf("the next neutral walk plans with %+v, want the default coefficients (they were tuned under the sex)", p)
		}
	})
}

// F2, legacy residuals. The 21 residuals have no provenance key, so a neutral tuning admits one only when its inputs
// verify: the evaluation row's version and every frozen row of its 14 forecast days and its capture row. One unmarked
// 1.1.0 row on the 20th (in the window of the residual of the 19th alone) leaves 20 admitted, and GME stays; the same
// rows of 1.2.0 admit all 21 and GME moves.
func TestNeutralCalibrationNeedsLegacyResidualInputsToVerify(t *testing.T) {
	for _, tc := range []struct {
		name, old string
		want      float64
	}{
		{"an unmarked 1.1.0 row in one forecast window", "1.1.0", .239},
		{"the same rows of 1.2.0", "1.2.0", .238},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newResidualRig(t, "unspecified")
			r.frozen(t, 1, 35, "1.2.0", `{}`)
			if _, err := r.root.Exec(t.Context(), `UPDATE nutrition.daily_energy_states SET model_version=$3
				WHERE user_id=$1 AND day=$2::date-1`, r.user, r.day, tc.old); err != nil {
				t.Fatal(err)
			}
			r.capture(t, r.now)
			if gme := r.gme(t); math.Abs(gme-tc.want) > 1e-9 {
				t.Errorf("GME %g, want %g", gme, tc.want)
			}
		})
	}
}

// F2, recorded residuals. The capture row of day Y+1 says whether the residual of day Y may inform a neutral tuning,
// whatever the row's own mark: here every row is marked, so only the key can admit the residuals.
func TestNeutralCalibrationReadsTheResidualKey(t *testing.T) {
	for _, tc := range []struct {
		residual string
		want     float64
	}{
		{provenanceNeutral, .238},
		{provenanceSexAdjusted, .239},
	} {
		t.Run(tc.residual, func(t *testing.T) {
			r := newResidualRig(t, "unspecified")
			r.frozen(t, 1, 21, "1.3.0", `{"sex_adjusted":true,"residual":"`+tc.residual+`"}`)
			r.capture(t, r.now)
			if gme := r.gme(t); math.Abs(gme-tc.want) > 1e-9 {
				t.Errorf("residual %q: GME %g, want %g", tc.residual, gme, tc.want)
			}
		})
	}
}

// F2, writing. A capture that evaluates a residual records its provenance on its own row, in the same transaction:
// neutral when the 14 forecasts and the density have known neutral provenance, whatever the walk, else sex_adjusted.
// The fixture gives the covered walk 14 credible days of intake, daily weights and 14 frozen forecasts, so
// the weight residual of the previous day exists (bias 100 kcal/day: 1400 kcal over 7700 kcal/kg against no change).
func TestCaptureRecordsTheProvenanceOfItsResidual(t *testing.T) {
	for _, tc := range []struct {
		name, fifthDay, want string
	}{
		{"forecasts of known neutral provenance", `{}`, provenanceNeutral},
		{"one forecast marked as sex-adjusted", `{"sex_adjusted":true}`, provenanceSexAdjusted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newResidualRig(t, "female")
			ctx := t.Context()
			r.frozen(t, 1, 14, "1.3.0", `{}`)
			if _, err := r.root.Exec(ctx, `UPDATE nutrition.daily_energy_states SET plan=$3::jsonb
				WHERE user_id=$1 AND day=$2::date-5`, r.user, r.day, tc.fifthDay); err != nil {
				t.Fatal(err)
			}
			for back := 0; back <= 14; back++ {
				at := r.now.AddDate(0, 0, -back)
				if _, err := r.root.Exec(ctx, `INSERT INTO nutrition.wearable_weights(user_id,provider,at_time,mass_kg) VALUES($1,'garmin',$2,70)`,
					r.user, at.Add(-time.Hour)); err != nil {
					t.Fatal(err)
				}
				if back >= 1 { // the 14 completed days before the capture
					n2rMealWithNutrients(t, r.st, r.root, r.user, at.Add(-9*time.Hour), `{"energy_kcal":{"amount":2500,"unit":"kcal"}}`)
				}
			}
			r.capture(t, r.now)
			var bias float64
			if err := r.root.QueryRow(ctx, `SELECT energy_bias FROM nutrition.model_evaluation_logs WHERE user_id=$1 AND day=$2::date-1`,
				r.user, r.day).Scan(&bias); err != nil || math.Abs(bias-100) > 1e-6 {
				t.Fatalf("fixture: the residual of the previous day is %g (%v), want a bias of 100", bias, err)
			}
			if _, residual, _ := r.row(t); residual != tc.want {
				t.Errorf("residual provenance %q, want %q", residual, tc.want)
			}
		})
	}
}

// F4. Before an expected after-midnight bedtime guidance takes yesterday's restored plan as its day. The saved plan
// is marked as sex-adjusted and its availability is RED, so a walk that uses the sex gets the card that suspends the
// deficit (the control). With the profile switched to unspecified the plan is still shown but derives no card.
func TestAfterMidnightGuidanceChecksTheSavedPlan(t *testing.T) {
	st, root, user, _ := nutritionTestStore(t)
	ctx := t.Context()
	request := utc("2026-11-21T00:30:00Z") // before the 01:00 bedtime of the night that began on the 20th
	day := "2026-11-20"
	seedCoachingN2R(t, st, root, user, utc("2026-11-17T12:00:00Z"))
	if err := st.GrantConsent(ctx, user, sexNamingPolicy, nil); err != nil {
		t.Fatal(err)
	}
	st.PrivacyPolicyVersion = sexNamingPolicy
	profile := func(sex string) {
		t.Helper()
		if _, err := st.PutN2RProfile(ctx, user, nil, model.N2RProfile{BodyMassKG: 70, Sex: sex, ExpectedBedtime: "01:00"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := root.Exec(ctx, `INSERT INTO nutrition.daily_energy_states
		(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
		VALUES($1,$2::date,'FAT_LOSS_RECOMP','1.3.0','none','none',2400,2400,.239,7700,
		'{"sex_adjusted":true,"energy_target_kcal":2000,"availability":{"state":"RED","markers":[]}}',$3)`,
		user, day, request.Add(-3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	hasCard := func(cards []model.N2RGuidanceCard) bool {
		return slices.ContainsFunc(cards, func(c model.N2RGuidanceCard) bool { return c.Code == "LEA_DEFICIT_SUSPENDED" })
	}
	for _, tc := range []struct {
		sex  string
		card bool
	}{{"female", true}, {"unspecified", false}} {
		profile(tc.sex)
		guide, err := st.N2RGuidance(ctx, user, request)
		if err != nil || guide.Date != day || hasCard(guide.Cards) != tc.card {
			t.Errorf("%s: guidance for %s (%v), deficit card %v, want %s and %v", tc.sex, guide.Date, err, hasCard(guide.Cards), day, tc.card)
		}
		briefing, err := st.CoachingBriefing(ctx, user, request)
		if err != nil || briefing.Plan == nil || briefing.Plan.EnergyKcal != 2000 || hasCard(briefing.Cards) != tc.card {
			t.Errorf("%s: briefing plan %+v (%v), deficit card %v, want the saved plan shown and card %v", tc.sex, briefing.Plan, err, hasCard(briefing.Cards), tc.card)
		}
	}
}
