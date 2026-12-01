package score

// Vectors worked by hand from the documented formulas (docs/architecture/nutrition/09 and 10) and recomputed
// blind by a second reader in the metrics audit (RFT-173, part C, docs/work/2026-12-01-metrics-audit/
// findings-c-nutrition.md). They pin behaviour that matches the documentation today; a change here is a
// change of the documented formula.

import (
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func docvNum(v float64) *float64 { return &v }

func docvClose(t *testing.T, name string, got *float64, want float64) {
	t.Helper()
	if got == nil || math.Abs(*got-want) > 1e-6 {
		t.Fatalf("%s = %v, want %v", name, got, want)
	}
}

// docvItem builds a saved item; kcal < 0 leaves energy_kcal out and stores kJ instead.
func docvItem(kcal, kj, fiber, epa, dha, mufa, pufa, sodium, trans, added, total, weight, veg, fruit, nuts, meat float64, sugary bool) model.NutritionMealItem {
	n := map[string]model.NutritionSnapValue{
		"fiber": {Amount: fiber, Unit: "g"}, "epa": {Amount: epa, Unit: "g"}, "dha": {Amount: dha, Unit: "g"},
		"monounsaturated_fat": {Amount: mufa, Unit: "g"}, "polyunsaturated_fat": {Amount: pufa, Unit: "g"},
		"sodium": {Amount: sodium, Unit: "mg"}, "trans_fat": {Amount: trans, Unit: "g"},
		"added_sugar": {Amount: added, Unit: "g"}, "total_sugar": {Amount: total, Unit: "g"},
	}
	if kcal >= 0 {
		n["energy_kcal"] = model.NutritionSnapValue{Amount: kcal, Unit: "kcal"}
	} else {
		n["energy_kj"] = model.NutritionSnapValue{Amount: kj, Unit: "kJ"}
	}
	return model.NutritionMealItem{Nutrients: n, WeightG: docvNum(weight), QualityProfile: &model.NutritionQualityProfile{
		NonStarchyVegetableFraction: docvNum(veg), WholeFruitFraction: docvNum(fruit), NutsLegumesFraction: docvNum(nuts),
		RedProcessedMeatFraction: docvNum(meat), SugaryDrink: &sugary}}
}

func docvMeals(items ...model.NutritionMealItem) []model.NutritionMeal {
	day := time.Date(2026, 11, 20, 7, 0, 0, 0, time.UTC)
	out := make([]model.NutritionMeal, len(items))
	for i, it := range items {
		out[i] = model.NutritionMeal{ID: uuid.New(), ConsumedAt: day.Add(time.Duration(i) * 3 * time.Hour), Items: []model.NutritionMealItem{it}}
	}
	return out
}

// Doc 09, food quality: A+B+C = 1,800 kcal; vegetables 300 g (10), fruit 90 g (4.5), fiber 24 g (8),
// nuts 35 g (10), EPA+DHA 250 mg (10), MUFA+PUFA 25.5 % (10), added sugar 20 g (7.5), meat 67.5 g
// (10 × 42.5 / 110), sodium 2,400 mg (5.5), trans 0.3 % (10): sum 79.3636… = the score.
func TestDocVectorsQuality(t *testing.T) {
	a := docvItem(600, 0, 10, 0, 0, 8, 6, 300, .1, 12, 20, 300, 0, .3, .05, 0, false)
	b := docvItem(700, 0, 8, .1, .15, 15, 7, 1200, .3, 5, 10, 450, .4, 0, 0, .15, false)
	c := docvItem(500, 0, 6, 0, 0, 10, 5, 900, .2, 3, 6, 400, .3, 0, .05, 0, false)
	cKJ := docvItem(-1, 2092, 6, 0, 0, 10, 5, 900, .2, 3, 6, 400, .3, 0, .05, 0, false)
	cola := docvItem(210, 0, 0, 0, 0, 0, 0, 20, 0, 0, 53, 500, 0, 0, 0, 0, true)
	salty := docvItem(300, 0, 0, 0, 0, 2, 1, 3600, 0, 0, 0, 100, 0, 0, 0, 0, false)
	want := 10 + 4.5 + 8 + 10 + 10 + 10 + 7.5 + 10*42.5/110 + 5.5 + 10

	docvClose(t, "Q1 typical", Daily(docvMeals(a, b, c), 2000, nil, nil).NutritionScore, want)
	docvClose(t, "Q3 gate reached exactly (1,800 = 30 % of 6,000)", Daily(docvMeals(a, b, c), 6000, nil, nil).QualityScore, want)
	if got := Daily(docvMeals(a, b, c), 6001, nil, nil); got.QualityScore != nil || got.NutritionScore != nil {
		t.Fatalf("Q2 below the gate (1,800 < 1,800.3) must stay null, got %v", got.QualityScore)
	}
	docvClose(t, "Q4 kJ only: 2,092 kJ / 4.184 = 500 kcal", Daily(docvMeals(a, b, cKJ), 2000, nil, nil).QualityScore, want)
	// Q10: the cola counts its total sugar (73 g in all: 0 points), sodium 6,020 mg (0 points).
	docvClose(t, "Q10 sugary drink and sodium clamp", Daily(docvMeals(a, b, c, cola, salty), 2000, nil, nil).QualityScore, want-7.5-5.5)
	// Q7: 70 % quality and 30 % of the day's glucose score.
	meals := docvMeals(a, b, c)
	glucose := map[uuid.UUID]model.NutritionMealGlucoseScore{meals[0].ID: {MealID: meals[0].ID, GlucoseScore: 60}}
	docvClose(t, "Q7 glucose blend", Daily(meals, 2000, glucose, nil).NutritionScore, .7*want+.3*60)
	// Q8: C (500 of 1,800 kcal = 27.8 %) is strictly under two hours before sleep onset: minus 5.
	meals = docvMeals(a, b, c)
	bed := meals[2].ConsumedAt.Add(time.Hour)
	docvClose(t, "Q8 chrononutrition", Daily(meals, 2000, nil, &Timing{Bedtime: &bed}).NutritionScore, want-5)
}

func docvReadings(pairs ...float64) []model.NutritionGlucoseSample {
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	out := make([]model.NutritionGlucoseSample, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, model.NutritionGlucoseSample{Timestamp: day.Add(time.Duration(pairs[i] * float64(time.Minute))), GlucoseMgDL: pairs[i+1]})
	}
	return out
}

// Doc 09, glucose impact. Minutes after 00:00 UTC; the meal is at 12:00 (720).
func TestDocVectorsGlucose(t *testing.T) {
	meal := model.NutritionMeal{ID: uuid.New(), ConsumedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)}
	next := model.NutritionMeal{ID: uuid.New(), ConsumedAt: meal.ConsumedAt.Add(time.Hour)}
	trace := docvReadings(705, 90, 710, 92, 715, 94, 720, 95, 735, 120, 750, 150, 765, 140, 780, 125, 810, 110, 840, 100, 855, 98)
	for _, c := range []struct {
		name                       string
		meals                      []model.NutritionMeal
		readings                   []model.NutritionGlucoseSample
		base, peak, iauc, end, sum float64
	}{
		// Baseline median(90, 92, 94, 95) = 93; deltas 2, 27, 57, 47, 32, 17, 7; iAUC 3,315; 7.5, 33.857, 92 → 29.4.
		{"G1 typical", []model.NutritionMeal{meal}, trace, 93, 57, 3315, 7, 29.4},
		// The next meal at 13:00 cuts the window (inclusive): iAUC 2,220, end 32 → recovery 0 → 26.55.
		{"G2 cut by the next meal", []model.NutritionMeal{meal, next}, trace, 93, 57, 2220, 32, .5*7.5 + .35*100*(4500-2220)/3500},
		// No premeal reading: the first in-window reading (100) is the baseline; 75, 100, 80 → 84.5.
		{"G3 no premeal reading", []model.NutritionMeal{meal}, docvReadings(725, 100, 740, 130, 755, 110), 100, 30, 525, 10, 84.5},
		// Per-sample positive differences: deltas 0, 20, −20, 0 count as 0, 20, 0, 0 → iAUC 200.
		{"G5 crossing the baseline", []model.NutritionMeal{meal}, docvReadings(710, 100, 720, 100, 730, 120, 740, 80, 750, 100), 100, 20, 200, 0, 100},
		// The window end (14:00) is inclusive, 14:00:30 is not: deltas 0, 40, 12 → 50, 49.714, 72 → 53.2.
		{"G7 inclusive window end", []model.NutritionMeal{meal}, docvReadings(720, 100, 780, 140, 840, 112, 840.5, 150), 100, 40, 2760, 12, 53.2},
	} {
		got, ok := GlucoseByMeal(c.meals, nil, c.readings)[meal.ID]
		if !ok {
			t.Fatalf("%s: not evaluable", c.name)
		}
		for _, v := range []struct {
			field     string
			got, want float64
		}{{"baseline", got.BaselineMgDL, c.base}, {"peak", got.PeakDeltaMgDL, c.peak}, {"iAUC", got.IAUCMgDLMin, c.iauc},
			{"end", got.EndDeltaMgDL, c.end}, {"score", got.GlucoseScore, c.sum}} {
			if math.Abs(v.got-v.want) > 1e-6 {
				t.Fatalf("%s: %s = %v, want %v", c.name, v.field, v.got, v.want)
			}
		}
	}
	if _, ok := GlucoseByMeal([]model.NutritionMeal{meal}, nil, docvReadings(715, 90, 750, 130, 780, 110))[meal.ID]; ok {
		t.Fatal("G4: two in-window timestamps must not be evaluable")
	}
}

// Doc 10, the caffeine tuning pass: 14 pairs, three repeat signals above 25 mg and r ≤ −0.4 (lnRMSSD) or
// r ≥ 0.4 (RHR) raise the effective value by 0.5 h, never above 7.5 h.
func TestDocVectorsCaffeineTuning(t *testing.T) {
	caffeine := []float64{0, 0, 0, 0, 0, 50, 50, 50, 100, 100, 100, 150, 150, 150}
	asOf := time.Date(2026, 11, 14, 0, 0, 0, 0, time.UTC)
	pairs := func(swc, rhr []float64, from int) []CaffeinePair {
		var out []CaffeinePair
		for i := from; i < len(caffeine); i++ {
			p := CaffeinePair{WakeDate: time.Date(2026, 11, 1+i, 0, 0, 0, 0, time.UTC), CaffeineMg: caffeine[i]}
			if swc != nil {
				p.RMSSDDelta, p.SWC = docvNum(swc[i]*.03), docvNum(.03)
			}
			if rhr != nil {
				p.RHRDelta = docvNum(rhr[i])
			}
			out = append(out, p)
		}
		return out
	}
	hrv := []float64{.5, .2, -.1, .3, 0, -.5, -1, .2, -2, -3.5, -1, -3.2, -4, -2.5}
	twoSignals := []float64{.5, .2, -.1, .3, 0, -.5, -1, .2, -2, -3.5, -1, -2.9, -4, -2.5}
	weak := []float64{-3.5, .2, -.1, .3, -3.1, -.5, -1, .2, -2, -3.5, 1, -3.2, 2, 2.5}
	rhr := []float64{0, -1, .5, 0, -.5, 1, 0, .5, 2, 2.5, 1, 2, 3, 1.5}
	for _, c := range []struct {
		name          string
		current, want float64
		pairs         []CaffeinePair
	}{
		{"C1 lnRMSSD, r = −0.90", 5, 5.5, pairs(hrv, nil, 0)},
		{"C2 13 pairs", 5, 5, pairs(hrv, nil, 1)},
		{"C3 two repeat signals", 5, 5, pairs(twoSignals, nil, 0)},
		{"C4 at the ceiling", 7.5, 7.5, pairs(hrv, nil, 0)},
		{"C5 RHR, r = 0.86", 5.5, 6, pairs(nil, rhr, 0)},
		{"C6 r = +0.23", 5, 5, pairs(weak, nil, 0)},
	} {
		if got := CalibrateCaffeine(asOf, c.current, c.pairs); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
