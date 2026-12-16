package main

import (
	"fmt"
	"math"
	"net/http"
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

// E15d (docs/SCORING.md → the brief's vectors; docs/API.md → GET /v1/coach/brief): the fuel gate is open on two
// complete days while the other five days of the week are credible but incomplete. The plan reads all seven days and
// is YELLOW (high strain on D-5, under 3 g/kg carbohydrate); the brief's own availability rests on complete days only
// and is UNKNOWN. So the brief shows measured fuel confidence and D331's range for the day's recovery and load, and
// no availability signal: no shift, guardrail, reason, lever or stance from the plan's YELLOW. The plan itself still
// pauses the fat-loss deficit for availability.
//
// The rig: R 60 from a wearable night, 28 days of equal training load (form neutral), 80 kg and 25 % body fat (fat-free
// mass 60 kg), a fat-loss goal, no sex. D-7 … D-3 log 2,000 kcal and 150 g carbohydrate without the day's
// intake_complete; D-2 and D-1 log 2,300 kcal and 300 g with it, each with a plan frozen by the capture the
// platform runs (RefreshCoaching), the way the gate counts a day. A 100-minute walk on D-5 makes that day high strain.
//
// The vector's 34.8 energy availability (14,600 kcal / (7 days × 60 kg)) has no exact twin here: the walk is exercise
// energy, which the plan subtracts, so the rig's figure is a little lower (the test pins the carbohydrate figure
// 1,350 g / (7 × 80 kg) = 2.41 g/kg and the bounds of the energy figure instead).
func TestCoachBriefE15dGateOpenAvailabilityOnIncompleteLogs(t *testing.T) {
	rig := &recoveryRig{now: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)}
	rig.nutritionRig = newNutritionRigOnPool(t, testPool(t), useNutritionPilotPolicy, func(h *handler) {
		h.coachingClock = func() time.Time { return rig.now }
		h.beta.Consent = config.ModeOff
	})
	u := rig.user()
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := rig.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// back is the local date n days before D (the rig is in UTC).
	back := func(n int) string { return rig.now.AddDate(0, 0, -n).Format(time.DateOnly) }
	day := back(0)

	for _, key := range []string{model.FlagTodayRecommendation, model.FlagNutrition} {
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{u}}); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE users SET birth_year=1990 WHERE id=$1`, u)
	if _, err := rig.st.PutN2RProfile(ctx, u, nil, model.N2RProfile{BodyMassKG: 80}); err != nil {
		t.Fatal(err)
	}
	// 186 cm: resting energy 1,704.5 kcal, so the plan's reference lands near the vector's 2,300 (margin 345).
	fatPercent := 25.0
	if _, err := rig.st.PutCoachingGoal(ctx, u, nil,
		model.GoalProfile{Goal: periodization.FatLoss, HeightCM: 186, BodyFatPct: &fatPercent}, rig.now.AddDate(0, 0, -14), store.GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}

	// The food log: one meal a day whose item carries the day's measured amounts (the way readCoachIntake reads them).
	energy := 100.0
	food, err := rig.st.CreateCustomFood(ctx, u, currentGrant(t, rig.st, u), model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "E15d fixture food",
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &energy, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}}})
	if err != nil {
		t.Fatal(err)
	}
	for n := 7; n >= 1; n-- {
		kcal, carbs, complete := 2000, 150, false
		if n <= 2 {
			kcal, carbs, complete = 2300, 300, true
		}
		at := rig.now.AddDate(0, 0, -n)
		meal, _, err := rig.st.CreateNutritionMeal(ctx, u, currentGrant(t, rig.st, u), model.NutritionMealInput{
			ClientRequestID: uuid.New(), ConsumedAt: time.Date(at.Year(), at.Month(), at.Day(), 12, 0, 0, 0, time.UTC), Timezone: "UTC",
			MealType: "lunch", InputMethod: "manual_entry",
			Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 100, Unit: "g"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		exec(`UPDATE nutrition.meal_items SET nutrients=$2::jsonb WHERE meal_id=$1`, meal.ID,
			fmt.Sprintf(`{"energy_kcal":{"amount":%d},"carbohydrates":{"amount":%d},"protein":{"amount":130},"fat":{"amount":70}}`, kcal, carbs))
		if complete {
			if _, err := rig.st.PutCoachingFeedback(ctx, u, nil, back(n), model.CoachingFeedback{IntakeComplete: true}, rig.now); err != nil {
				t.Fatal(err)
			}
		}
	}

	// D-5 is high strain: a 100-minute walk (at least 90 minutes), without heart rate, so it adds exercise energy to the
	// plan's availability window but no cardio load to the brief's training load.
	walk := rig.now.AddDate(0, 0, -5)
	start := time.Date(walk.Year(), walk.Month(), walk.Day(), 7, 30, 0, 0, time.UTC)
	if _, err := rig.st.UpsertWorkouts(ctx, u, []model.Workout{{
		ID: uuid.New(), Activity: "walking", Source: "Watch", Start: start, End: start.Add(100 * time.Minute)}}); err != nil {
		t.Fatal(err)
	}

	// Scores: 29 days of equal training load through D-1 (28 days with heart-rate data: neutral form, trained), and D's
	// row, a wearable night with recovery 60 on a settled baseline (calibrating defaults to true, 0001).
	const trimp = 10.0
	exec(`INSERT INTO daily_scores(user_id,day,trimp,hr_min)
		SELECT $1::uuid,d::date,$4::float8,60 FROM generate_series($2::date,$3::date,interval '1 day') d`, u, back(29), back(1), trimp)
	exec(`INSERT INTO daily_scores(user_id,day,recovery,sleep_actual_min,sleep_has_stages,details,
		calibrating,baseline_days,baseline_hrv_days,baseline_rhr_days) VALUES ($1,$2,60,470,true,'{}',false,7,7,7)`, u, day)

	// The frozen plans of D-2 and D-1: the capture as the platform runs it, at the hour of each day.
	enabled := func(id uuid.UUID) bool { return id == u }
	for _, n := range []int{2, 1} {
		if err := rig.st.RefreshCoaching(ctx, rig.now.AddDate(0, 0, -n), nutritionPilotPolicy, enabled); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := rig.pool.Query(ctx, `SELECT day::text,(plan->>'energy_target_kcal')::float8
		FROM nutrition.daily_energy_states WHERE user_id=$1 ORDER BY day`, u)
	if err != nil {
		t.Fatal(err)
	}
	var frozen []string
	for rows.Next() {
		var frozenDay string
		var kcal float64
		if err := rows.Scan(&frozenDay, &kcal); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		frozen = append(frozen, frozenDay)
		// The vector's reference is 2,300 with a 15 % margin: 2,300 kcal of intake is on target against both plans.
		if math.Abs(kcal-2300) > 345 {
			t.Errorf("frozen plan of %s: %.0f kcal, outside 2,300 ± 345", frozenDay, kcal)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(frozen, []string{back(2), back(1)}) {
		t.Fatalf("frozen days %v, want [%s %s]", frozen, back(2), back(1))
	}

	// Precondition, the E15d split: the plan's availability reads the seven credible days as YELLOW.
	var briefing model.CoachingBriefing
	rig.call(u, http.MethodGet, "/v1/coaching/daily-briefing", nil, 200, &briefing)
	if briefing.Plan == nil {
		t.Fatalf("no plan today: %+v", briefing)
	}
	availability := briefing.Plan.Availability
	if availability.State != periodization.AvailabilityYellow || !slices.Contains(availability.Markers, "low_carbohydrate_availability") {
		t.Fatalf("the rig does not reproduce the plan's YELLOW: %+v", availability)
	}
	if availability.Carbs == nil || math.Abs(*availability.Carbs-1350.0/(7*80)) > 1e-9 {
		t.Errorf("carbohydrate availability %v, want 1350 g / (7 x 80 kg) = 2.41", availability.Carbs)
	}
	// 14,600 kcal over 7 days and 60 kg of fat-free mass is 34.8; the walk's exercise energy lowers it.
	if availability.Energy == nil || *availability.Energy >= 14600.0/(7*60) || *availability.Energy <= 30 {
		t.Errorf("energy availability %v, want below 34.8 (the walk) and above 30", availability.Energy)
	}

	// The brief.
	var out struct {
		Day   string `json:"day"`
		Stale bool   `json:"stale"`
		Setup struct {
			State   string   `json:"state"`
			Missing []string `json:"missing"`
		} `json:"setup"`
		Stance string `json:"stance"`
		Train  struct {
			StrainTarget *struct {
				Min float64 `json:"min"`
				Max float64 `json:"max"`
			} `json:"strain_target"`
			Shift []string `json:"shift"`
		} `json:"train"`
		Fuel *struct {
			Deficit       string  `json:"deficit"`
			DeficitReason *string `json:"deficit_reason"`
		} `json:"fuel"`
		Reasons []struct {
			Code string `json:"code"`
		} `json:"reasons"`
		Confidence struct {
			Overall  string `json:"overall"`
			Training string `json:"training"`
			Recovery string `json:"recovery"`
			Fuel     string `json:"fuel"`
		} `json:"confidence"`
		Guardrails rawJSON `json:"guardrails"`
		Levers     []struct {
			Code string `json:"code"`
		} `json:"levers"`
	}
	rig.call(u, http.MethodGet, "/v1/coach/brief", nil, 200, &out)
	if out.Day != day || out.Stale || out.Setup.State != "ready" || len(out.Setup.Missing) != 0 {
		t.Fatalf("the brief is not today's ready one: %+v", out)
	}

	// Measured fuel: two counting days opened the gate. Recovery and training are measured too, so overall is high.
	if out.Confidence.Fuel != "measured" || out.Confidence.Recovery != "measured" || out.Confidence.Training != "measured" || out.Confidence.Overall != "high" {
		t.Errorf("confidence %+v, want measured fuel, recovery and training, overall high", out.Confidence)
	}

	// D331's range for R 60 and the neutral form of the equal load, computed the way GET /v1/days does (the target of
	// day D reads the load through D-1); SCORING's literal for it is hold 10.0-14.0.
	inputs := map[string]scoring.TrainingLoadDay{}
	for n := 1; n <= 29; n++ {
		inputs[back(n)] = scoring.TrainingLoadDay{CardioTRIMP: trimp, HasHR: true}
	}
	load := scoring.TrainingLoadOn(back(1), inputs, "")
	want := scoring.StrainTarget(60, model.RecoverySourceWearable, &load)
	if want.FormState == nil || *want.FormState != model.FormNeutral || want.Min != 10 || want.Max != 14 {
		t.Fatalf("D331 for R 60 and the rig's load: %+v (form %v), want neutral 10.0-14.0", want, want.FormState)
	}
	if got := out.Train.StrainTarget; got == nil || got.Min != want.Min || got.Max != want.Max {
		t.Errorf("strain_target %+v, want D331's %v-%v", got, want.Min, want.Max)
	}
	if out.Stance != "hold" {
		t.Errorf("stance %q, want hold (and never recover)", out.Stance)
	}

	// No availability signal, whatever the plan's YELLOW says.
	if len(out.Train.Shift) != 0 {
		t.Errorf("train.shift %v, want none (no availability_*, no fuel_low)", out.Train.Shift)
	}
	for _, shift := range out.Train.Shift {
		if strings.HasPrefix(shift, "availability_") || shift == "fuel_low" {
			t.Errorf("train.shift names %q", shift)
		}
	}
	if string(out.Guardrails) != "[]" {
		t.Errorf("guardrails %s, want []", out.Guardrails)
	}
	for _, reason := range out.Reasons {
		if strings.HasPrefix(reason.Code, "availability_") {
			t.Errorf("reasons name %q", reason.Code)
		}
	}
	for _, lever := range out.Levers {
		if lever.Code == "eat_to_plan" {
			t.Errorf("levers name %q", lever.Code)
		}
	}

	// The plan the brief serves is still the plan: the fat-loss deficit stays paused for availability.
	if out.Fuel == nil || out.Fuel.Deficit != "paused" || out.Fuel.DeficitReason == nil || *out.Fuel.DeficitReason != "availability" {
		t.Errorf("fuel %+v, want the deficit paused with reason availability", out.Fuel)
	}
}

// rawJSON keeps a field's bytes as sent, so a test tells [] from null.
type rawJSON []byte

func (r *rawJSON) UnmarshalJSON(data []byte) error {
	*r = append((*r)[:0], data...)
	return nil
}
