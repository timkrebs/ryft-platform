package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestCoachDecisionsRoute(t *testing.T) {
	r := newRecoveryRig(t)
	user := r.user()
	for _, back := range []int{0, 29, 30, 399} {
		key := r.now.AddDate(0, 0, -back).Format(time.DateOnly)
		if _, err := r.pool.Exec(t.Context(), `INSERT INTO coach_decisions(user_id,day,brief,model_version,coaching_version,grant_id)
			SELECT $1,$2,'{}','test','test',id FROM consents WHERE user_id=$1`, user, key); err != nil {
			t.Fatal(err)
		}
	}
	const path = "/v1/coach/decisions"
	tooEarly := r.now.AddDate(0, 0, -401).Format(time.DateOnly)
	for _, tc := range []struct {
		query  string
		status int
	}{
		{"?from=invalid", 400}, {"?from=%ZZ", 400}, {"?from=2026-11-25&to=2026-11-24", 422}, {"?from=" + tooEarly, 422},
	} {
		r.call(user, http.MethodGet, path+tc.query, nil, tc.status, nil)
	}
	for _, tc := range []struct {
		query string
		rows  int
	}{
		{"", 2}, {"?from=" + r.now.AddDate(0, 0, -399).Format(time.DateOnly), 4},
	} {
		var out []map[string]json.RawMessage
		r.call(user, http.MethodGet, path+tc.query, nil, 200, &out)
		if len(out) != tc.rows {
			t.Fatalf("export returned %d rows, want %d", len(out), tc.rows)
		}
		for _, row := range out {
			if _, ok := row["grant_id"]; ok {
				t.Fatal("export contains the admitting grant")
			}
		}
	}
	if !gateOpen["GET "+path] {
		t.Fatal("decision export is behind the beta gate")
	}
	r.call(user, http.MethodDelete, "/v1/me/consent", nil, 204, nil)
	resp := r.do(user, http.MethodGet, path, nil)
	if resp.Code != 200 || strings.TrimSpace(resp.Body.String()) != "[]" {
		t.Fatal("withdrawal did not empty the export")
	}
}

func TestGuardrailCategoryServedByFlag(t *testing.T) {
	r := newRecoveryRig(t)
	user := r.user()
	const path = "/v1/me/notifications"
	patch := `{"categories":{"COACH_GUARDRAIL":false}}`
	r.call(user, http.MethodPatch, path, patch, 422, nil)
	// The 422 names the categories this account is served: the guardrail only while the brief is.
	unknown := `{"categories":{"NOT_A_CATEGORY":true}}`
	off := r.do(user, http.MethodPatch, path, unknown)
	if off.Code != 422 || !strings.Contains(off.Body.String(), "(MORNING_SCORE, SESSION_SCORED, PR, SYNC_STALE)") {
		t.Fatalf("flag off: %d %s", off.Code, off.Body.String())
	}
	var read model.User
	r.call(user, http.MethodGet, "/v1/me", nil, 200, &read)
	if _, ok := read.Notifications.Categories[model.NotifyCoachGuardrail]; ok {
		t.Fatal("the flag is off and the category is present")
	}
	for _, on := range []bool{true, false, true} {
		if _, _, err := r.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagTodayRecommendation, Enabled: on, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
		if on {
			if resp := r.do(user, http.MethodPatch, path, unknown); resp.Code != 422 || !strings.Contains(resp.Body.String(), "SYNC_STALE, COACH_GUARDRAIL)") {
				t.Fatalf("flag on: %d %s", resp.Code, resp.Body.String())
			}
			var out model.NotificationPrefs
			r.call(user, http.MethodPatch, path, patch, 200, &out)
			if enabled, ok := out.Categories[model.NotifyCoachGuardrail]; !ok || enabled {
				t.Fatal("muted category missing")
			}
		}
		read = model.User{}
		r.call(user, http.MethodGet, "/v1/me", nil, 200, &read)
		if enabled, ok := read.Notifications.Categories[model.NotifyCoachGuardrail]; ok != on || enabled {
			t.Fatal("GET categories disagree with the flag or preference")
		}
	}
}

type coachVectorRig struct {
	*recoveryRig
	handler *handler
	user    uuid.UUID
	day     time.Time
}

func newCoachVectorRig(t *testing.T, recovery int, heavy bool) coachVectorRig {
	t.Helper()
	var h *handler
	r := newRecoveryRig(t, useNutritionPilotPolicy, func(handler *handler) {
		h = handler
		h.st.CoachLogNames = func(version string) bool { return version == nutritionPilotPolicy }
		h.beta.Consent = config.ModeOff
	})
	v := coachVectorRig{recoveryRig: r, handler: h, user: r.user(), day: r.now.AddDate(0, 0, -1)}
	v.exec(`UPDATE users SET birth_year=1990 WHERE id=$1`, v.user)
	v.flag(model.FlagNutrition, true)
	v.flag(model.FlagTodayRecommendation, true)
	if _, err := r.st.PutN2RProfile(t.Context(), v.user, nil, model.N2RProfile{BodyMassKG: 80}); err != nil {
		t.Fatal(err)
	}
	fat := 25.
	if _, err := r.st.PutCoachingGoal(t.Context(), v.user, nil, model.GoalProfile{Goal: periodization.FatLoss, HeightCM: 180, BodyFatPct: &fat}, v.day.AddDate(0, 0, -30), store.GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}
	for n := 0; n <= 29; n++ {
		trimp := 20.
		if heavy {
			trimp = float64(4*600-810) / 21
			if n <= 7 {
				trimp = 810. / 7
			}
		}
		rec := 58
		if n == 0 {
			rec = recovery
		}
		v.exec(`INSERT INTO daily_scores(user_id,day,recovery,sleep_actual_min,sleep_has_stages,trimp,hr_min,calibrating,baseline_days)
			VALUES($1,$2,$3,450,true,$4,60,false,7)`, v.user, v.key(n), rec, trimp)
	}
	return v
}

func (v coachVectorRig) key(back int) string { return v.day.AddDate(0, 0, -back).Format(time.DateOnly) }
func (v coachVectorRig) exec(sql string, args ...any) {
	v.t.Helper()
	if _, err := v.pool.Exec(v.t.Context(), sql, args...); err != nil {
		v.t.Fatal(err)
	}
}
func (v coachVectorRig) flag(key string, on bool) {
	v.t.Helper()
	if _, _, err := v.st.PutFlag(v.t.Context(), model.FeatureFlag{Key: key, Enabled: on, AllowUserIDs: []uuid.UUID{v.user}}); err != nil {
		v.t.Fatal(err)
	}
}
func (v coachVectorRig) freeze(back int, plan model.CoachingPlan, fit periodization.Fit, off *model.CoachingPlan) {
	v.t.Helper()
	body, err := json.Marshal(struct {
		model.CoachingPlan
		Fit periodization.Fit   `json:"fit"`
		Off *model.CoachingPlan `json:"recovery_off,omitempty"`
	}{plan, fit, off})
	if err != nil {
		v.t.Fatal(err)
	}
	v.exec(`INSERT INTO nutrition.daily_energy_states(user_id,day,goal,model_version,workout_source,sport,tdee_kcal,projected_kcal,gme,tissue_density,plan,captured_at)
		VALUES($1,$2,$5,'1.3.0','none','none',2650,2650,.23,7700,$3::jsonb,$4)`,
		v.user, v.key(back), string(body), v.day.AddDate(0, 0, -back), periodization.FatLoss)
}
func (v coachVectorRig) food(back, amount, carbs int) {
	v.t.Helper()
	ctx := v.t.Context()
	f, err := v.st.CreateCustomFood(ctx, v.user, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "Fixture"})
	if err != nil {
		v.t.Fatal(err)
	}
	at := v.day.AddDate(0, 0, -back).Add(-2 * time.Hour)
	m, _, err := v.st.CreateNutritionMeal(ctx, v.user, model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: at, Timezone: "UTC", MealType: "breakfast", InputMethod: "manual_entry",
		Items: []model.NutritionMealItemInput{{FoodID: f.ID, Quantity: 100, Unit: "g"}}})
	if err != nil {
		v.t.Fatal(err)
	}
	v.exec(`UPDATE nutrition.meal_items SET nutrients=$2::jsonb WHERE meal_id=$1`, m.ID,
		fmt.Sprintf(`{"energy_kcal":{"amount":%d},"carbohydrates":{"amount":%d},"protein":{"amount":130},"fat":{"amount":70}}`, amount, carbs))
	if _, err := v.st.PutCoachingFeedback(ctx, v.user, nil, v.key(back), model.CoachingFeedback{IntakeComplete: true}, v.now); err != nil {
		v.t.Fatal(err)
	}
}
func (v coachVectorRig) brief() model.CoachBrief {
	v.t.Helper()
	var out model.CoachBrief
	v.call(v.user, http.MethodGet, "/v1/coach/brief?day="+v.key(0), nil, 200, &out)
	return out
}

func TestDayEqualsRoute(t *testing.T) {
	v := newCoachVectorRig(t, 52, true)
	ctx := t.Context()
	user, err := v.st.CoachSubject(ctx, v.user)
	if err != nil {
		t.Fatal(err)
	}
	all, err := v.st.Flags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	direct, err := v.handler.coach().Day(ctx, user, all, v.key(0), true)
	if err != nil {
		t.Fatal(err)
	}
	if wire := v.brief(); !reflect.DeepEqual(direct.Brief, wire) {
		t.Fatal("shared assembly and route differ")
	}
}

func TestF2JonasThroughStore(t *testing.T) {
	v := newCoachVectorRig(t, 52, true)
	// F2's assumed body (SCORING → F2's fuel block): a 20 % adjustment makes the deficit the 500 kcal cap and the
	// frozen REST plan 2,650 kcal, equal to ref. The default 15 % would freeze 2,677.5 and loosen to 2,914.
	adjustment := .20
	p, fit := periodization.PlanWithFit(periodization.Input{Profile: model.GoalProfile{Goal: periodization.FatLoss, GoalAdjustment: &adjustment},
		Day: v.day, Mass: 90, FFM: 70, Base: 3150, Availability: model.Availability{State: periodization.AvailabilityGreen}})
	v.freeze(0, p, fit, nil)
	for back := 1; back <= 3; back++ {
		v.freeze(back, p, fit, nil)
		v.food(back, 2010, 300)
	}
	out := v.brief()
	if out.Stance != "ease" || out.Train.StrainTarget == nil || *out.Train.StrainTarget != (model.CoachRange{Min: 6.7, Max: 10.7}) ||
		out.Fuel == nil || out.Fuel.Deficit != "loosened" || out.Fuel.EnergyKcal != 2900 || out.Fuel.ProteinG != 182 || out.Fuel.CarbG != 398 || out.Fuel.FatG != 64 ||
		!slices.Equal(out.Fuel.DeficitSignals, []string{"load_above_usual", "fuel_low"}) {
		t.Fatalf("Jonas did not serve the loosened day: %+v", out)
	}
}

func TestF5GuardrailThroughStore(t *testing.T) {
	v := newCoachVectorRig(t, 58, false)
	p := model.CoachingPlan{EnergyKcal: 1500, SessionClass: periodization.Rest, ProteinG: 140, CarbsG: 240, FatG: 40}
	v.freeze(0, p, periodization.Fit{Mass: 80, ProteinG: 140, Maintenance: 2100, Deficit: 500, CarbFloorG: 130, CarbCeilingG: 240}, nil)
	for back := 1; back <= 22; back++ {
		v.food(back, 1440, 260)
		if back <= 3 {
			v.freeze(back, p, periodization.Fit{}, nil)
		}
	}
	out := v.brief()
	if out.Stance != "recover" || out.Train.StrainTarget == nil || *out.Train.StrainTarget != (model.CoachRange{Min: 6, Max: 10}) ||
		len(out.Guardrails) != 1 || out.Guardrails[0].Code != "availability_red" {
		t.Fatalf("complete availability did not cap the target: %+v", out)
	}
}

func TestE16BalanceUsesRuleIndependentPlanThroughStore(t *testing.T) {
	v := newCoachVectorRig(t, 60, false)
	p := model.CoachingPlan{EnergyKcal: 2600, SessionClass: periodization.Rest, ProteinG: 150, CarbsG: 310, FatG: 85}
	off := p
	off.EnergyKcal = 2200
	for back := 0; back <= 2; back++ {
		v.freeze(back, p, periodization.Fit{}, &off)
	}
	v.food(1, 1880, 250)
	v.food(2, 1880, 250)
	if got := v.brief(); got.Stance != "hold" || got.Confidence.Fuel != "measured" || got.Train.StrainTarget == nil ||
		*got.Train.StrainTarget != (model.CoachRange{Min: 10, Max: 14}) {
		t.Fatal("the recovery_off reference should keep the balance inside the margin")
	}
	v.flag(model.FlagRecoveryCheckin, true)
	if got := v.brief(); got.Stance != "ease" || !slices.Contains(got.Train.Shift, "fuel_low") {
		t.Fatal("the shown reference should put the balance below the margin")
	}
}

func TestYesterdayNeedsNamingConsent(t *testing.T) {
	v := newCoachVectorRig(t, 60, false)
	v.exec(`INSERT INTO coach_decisions(user_id,day,brief,model_version,coaching_version,grant_id)
		SELECT $1,$2,'{"stance":"recover","train":{"strain_target":{"min":6,"max":10}}}','test','test',id
		FROM consents WHERE user_id=$1`, v.user, v.key(1))
	if y := v.brief().Yesterday; y == nil || y.Stance == nil || *y.Stance != "recover" || y.StrainTarget == nil || y.StrainTarget.Min != 6 {
		t.Fatal("a named row did not project into yesterday")
	}
	v.handler.st.CoachLogNames = func(string) bool { return false }
	if y := v.brief().Yesterday; y == nil || y.Stance != nil || len(y.Effect) != 0 {
		t.Fatal("a grant outside the log naming list projected the stored decision")
	}
	v.handler.st.CoachLogNames = func(string) bool { return true }
	const earlierPolicy = "2026-12-08"
	v.handler.beta.PrivacyPolicyVersion = earlierPolicy
	v.call(v.user, http.MethodGet, coachBriefPath+"?day="+v.key(0), nil, http.StatusForbidden, nil)
	if err := v.st.GrantConsent(t.Context(), v.user, earlierPolicy, nil); err != nil {
		t.Fatal(err)
	}
	out := v.brief()
	if y := out.Yesterday; out.Fuel != nil || len(out.Guardrails) != 0 || !slices.Contains(out.Setup.Missing, "consent") ||
		y == nil || y.Stance != nil || y.EnergyKcal != nil || y.EnergyTargetKcal != nil ||
		y.StrainTarget == nil || *y.StrainTarget != (model.CoachRange{Min: 9.8, Max: 13.8}) || len(y.Effect) != 0 {
		t.Fatal("E17b: the earlier policy's fuel or decision leaked")
	}
	if rows, err := v.st.CoachDecisions(t.Context(), v.user, v.key(1), v.key(1)); err != nil || len(rows) != 1 {
		t.Fatal("policy rollover must preserve the row for export", err)
	}
}

func TestE17NutritionWithdrawnThroughStore(t *testing.T) {
	v := newCoachVectorRig(t, 60, false)
	v.food(1, 1400, 240)
	if err := v.st.RevokeConsent(t.Context(), v.user); err != nil {
		t.Fatal(err)
	}
	v.call(v.user, http.MethodGet, coachBriefPath+"?day="+v.key(0), nil, http.StatusForbidden, nil)
	const earlierPolicy = "2026-12-08"
	v.handler.beta.PrivacyPolicyVersion = earlierPolicy
	if err := v.st.GrantConsent(t.Context(), v.user, earlierPolicy, nil); err != nil {
		t.Fatal(err)
	}
	out := v.brief()
	if out.Stance != "hold" || out.Fuel != nil || len(out.Guardrails) != 0 || !slices.Contains(out.Setup.Missing, "consent") ||
		out.Yesterday == nil || out.Yesterday.EnergyKcal != nil {
		t.Fatal("E17: withdrawn Nutrition consent left a fuel signal")
	}
}

func TestDailyBriefingServesBriefVariant(t *testing.T) {
	v := newCoachVectorRig(t, 52, true)
	v.now = v.day
	// Proportion low against the reference, with too few days to supply availability.
	p := model.CoachingPlan{EnergyKcal: 3600, SessionClass: periodization.Rest}
	for back := 1; back <= 7; back++ {
		if back <= 3 {
			v.freeze(back, p, periodization.Fit{}, nil)
		}
		v.food(back, 2700, 300)
	}
	loosened := v.brief()
	var out model.CoachingBriefing
	v.call(v.user, http.MethodGet, "/v1/coaching/daily-briefing", nil, 200, &out)
	if loosened.Fuel == nil || loosened.Fuel.Deficit != "loosened" || out.Plan == nil || out.Plan.DeficitSuspended || int(out.Plan.EnergyKcal+.5) != loosened.Fuel.EnergyKcal || out.Plan.SessionClass != loosened.Fuel.SessionClass {
		t.Fatal("coaching and coach brief plans diverged")
	}
	v.exec(`UPDATE daily_scores SET recovery=30 WHERE user_id=$1 AND day=$2`, v.user, v.key(0))
	v.call(v.user, http.MethodGet, "/v1/coaching/daily-briefing", nil, 200, &out)
	if out.Plan == nil || !out.Plan.DeficitSuspended || out.Plan.DeficitSuspendedReason == nil ||
		*out.Plan.DeficitSuspendedReason != "signals" {
		t.Fatal("three signals must suspend the daily briefing's deficit")
	}
	for back := 8; back <= 21; back++ {
		v.food(back, 1440, 250)
	}
	v.exec(`UPDATE nutrition.meal_items SET nutrients=jsonb_set(nutrients,'{energy_kcal,amount}','1440') WHERE user_id=$1`, v.user)
	v.call(v.user, http.MethodGet, "/v1/coaching/daily-briefing", nil, 200, &out)
	if out.Plan == nil || !out.Plan.DeficitSuspended || out.Plan.DeficitSuspendedReason == nil ||
		*out.Plan.DeficitSuspendedReason != "availability" || v.brief().Stance != "recover" {
		t.Fatal("RED must suspend the deficit for availability")
	}
	v.flag(model.FlagTodayRecommendation, false)
	var off model.CoachingBriefing
	v.call(v.user, http.MethodGet, "/v1/coaching/daily-briefing", nil, 200, &off)
	if off.Plan == nil || off.Plan.SessionClass != periodization.Rest {
		t.Fatal("the disabled flag must restore the session-derived class")
	}
}

func TestE11YesterdayN2RTagThroughStore(t *testing.T) {
	v := newCoachVectorRig(t, 60, false)
	plan := model.CoachingPlan{EnergyKcal: 2600, SessionClass: periodization.Rest}
	for back := 0; back <= 2; back++ {
		v.freeze(back, plan, periodization.Fit{}, nil)
		if back > 0 {
			v.food(back, 2400, 300)
		}
	}
	v.exec(`INSERT INTO nutrition.daily_biometric_baselines(user_id,wake_date,change,alcohol_g_kg,late_meal_penalty,
		effective_caffeine_half_life_h,n2r_score_breakdown,processed_at)
		VALUES($1,$2,'unavailable',0,0,5,'{"tags":["underfueled_high_strain"]}',$3)`, v.user, v.key(0), v.day)
	out := v.brief()
	if out.Stance != "ease" || out.Train.StrainTarget == nil || *out.Train.StrainTarget != (model.CoachRange{Min: 9, Max: 13}) ||
		!slices.ContainsFunc(out.Reasons, func(reason model.CoachReason) bool { return reason.Code == "underfueled_yesterday" }) {
		t.Fatal("yesterday's N2R tag did not flow through the open fuel gate")
	}
}

func TestE16YesterdayVariantDoesNotMoveReference(t *testing.T) {
	v := newCoachVectorRig(t, 60, false)
	plan := model.CoachingPlan{EnergyKcal: 2200, SessionClass: periodization.Rest, ProteinG: 156, CarbsG: 265, FatG: 57}
	fit := periodization.Fit{Maintenance: 2600, Deficit: 400, Mass: 80, ProteinG: 156, CarbFloorG: 130, CarbCeilingG: 280}
	for _, back := range []int{0, 1, 2, 4} {
		reference := plan
		if back == 4 {
			reference.EnergyKcal = 4000
		}
		v.freeze(back, reference, fit, nil)
		if back != 0 {
			v.food(back, 1880, 250)
		}
	}
	// The heavy day leaves the seven-day window today, but was in it yesterday.
	v.exec(`UPDATE daily_scores SET trimp=100 WHERE user_id=$1 AND day=$2`, v.user, v.key(8))
	v.exec(`UPDATE daily_scores SET recovery=30 WHERE user_id=$1 AND day=$2`, v.user, v.key(1))
	out := v.brief()
	if out.Stance != "hold" || out.Train.StrainTarget == nil || *out.Train.StrainTarget != (model.CoachRange{Min: 10, Max: 14}) ||
		out.Yesterday == nil || out.Yesterday.EnergyTargetKcal == nil || *out.Yesterday.EnergyTargetKcal != 2600 {
		t.Fatalf("E16: the balance should use 2200 even though yesterday closed at 2600: %+v", out)
	}
}

func TestBriefFuelFollowsProfileSex(t *testing.T) {
	v := newCoachVectorRig(t, 60, false)
	ctx := t.Context()
	account, err := v.st.EnsureUser(ctx, store.Identity{ID: v.user, MustExist: true})
	if err != nil || account.Consent == nil || account.Consent.PolicyVersion != nutritionPilotPolicy {
		t.Fatalf("missing naming grant: %v", err)
	}
	setSex := func(sex string) {
		t.Helper()
		if _, err := v.st.PutN2RProfile(ctx, v.user, account.Consent, model.N2RProfile{BodyMassKG: 80, Sex: sex}); err != nil {
			t.Fatal(err)
		}
	}
	setSex("female")
	for back := 0; back <= 2; back++ {
		v.freeze(back, model.CoachingPlan{EnergyKcal: 3200}, periodization.Fit{Mass: 80}, nil)
		if back > 0 {
			v.food(back, 900, 150)
		}
	}
	v.exec(`UPDATE nutrition.daily_energy_states SET plan=plan || '{"sex_adjusted":true}' WHERE user_id=$1`, v.user)
	// The older evidence day is sick and has no saved protective variant. Only a covered read needs its live fallback.
	v.exec(`INSERT INTO athlete_status_periods(user_id,status,from_date,until_date) VALUES($1,'sick',$2,$2)`, v.user, v.key(2))
	check := func(ctx context.Context, day string, covered bool) {
		t.Helper()
		got, err := v.st.ReadCoachBriefNutrition(ctx, v.user, day, v.now, time.UTC, account.Consent, true, true, false, model.NamesAthleteStatus)
		if err != nil {
			t.Fatal(err)
		}
		if got.Plan == nil || got.Yesterday == nil || got.Yesterday.EnergyKcal != 3200 || day == v.key(0) && got.Plan.EnergyKcal != 3200 {
			t.Fatal("brief lost its frozen display target")
		}
		e := got.TodayEvidence
		term := scoring.EvaluateBriefFuel(true, e.History, e.Tagged, e.Availability)
		if term.Gate != covered || term.Low != covered || !covered && term.Counting != 0 {
			t.Errorf("%s covered %v: counting %d, gate %v, fuel_low %v", day, covered, term.Counting, term.Gate, term.Low)
		}
		if !covered {
			for _, d := range e.History {
				if d.FrozenEnergy != 0 {
					t.Errorf("neutral fuel reference %g, want 0", d.FrozenEnergy)
				}
			}
		}
	}
	check(ctx, v.key(-1), true)
	check(ctx, v.key(0), true)
	setSex("unspecified")
	check(ctx, v.key(-1), false)
	// A live walk needs daily_scores. The bounded past read must finish with that table locked.
	lock, err := v.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	if _, err := lock.Exec(ctx, `LOCK TABLE daily_scores IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	bounded, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	check(bounded, v.key(0), false)
}
