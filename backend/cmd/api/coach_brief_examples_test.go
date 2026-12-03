package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

type briefExampleChange struct {
	path, value, reason string
}

func TestCoachBriefAPIExamples(t *testing.T) {
	// Each substitution names the A3 field and pins its A2 value. A path
	// ending in a code addresses just that element of a reason or lever list.
	examples := []struct {
		name    string
		changes []briefExampleChange
	}{
		{"F1 Mara", []briefExampleChange{
			{"fuel.session_class", `"REST"`, "A3 supplies the class from the target."},
			{"fuel.session_class_source", `"none"`, "A2 has neither a session nor a race in this example."},
			{"fuel.carb_g", `260`, "A3 raises the carbohydrate ceiling via the target class."},
			{"fuel.fat_g", `93`, "The accompanying A3 carbohydrate change moves fat within the same energy."},
			{"fuel.delta.carb_g", `0`, "A2 retains both plans' REST carbohydrate."},
			{"fuel.delta.fat_g", `10`, "A2 retains today's REST fat."},
			{"fuel.delta.reason", `"other"`, "A3 supplies the class transition responsible for the illustrated macro shift."},
			{"yesterday.stance", `null`, "A3 records the stance."},
		}},
		{"F2 Jonas", []briefExampleChange{
			{"stance", `"hold"`, "Without A3's low-fuel signal, recovery 52 with fatigued load holds."},
			{"train.strain_target", `{"min":7.7,"max":11.7}`, "Only the D331 load shift applies before A3."},
			{"train.shift.fuel_low", `null`, "A3 supplies the fuel shift."},
			{"fuel.energy_kcal", `2650`, "A3 loosens the deficit from the frozen 2650 kcal."},
			{"fuel.carb_g", `315`, "A3 loosens the deficit and raises the REST carbohydrate ceiling."},
			{"fuel.fat_g", `74`, "The A3 variant reallocates macros within its loosened budget."},
			{"fuel.deficit", `"active"`, "A3 loosens the active deficit."},
			{"fuel.deficit_reason", `null`, "A3 supplies the signals reason."},
			{"fuel.deficit_signals", `[]`, "A3 names the deciding signals."},
			{"fuel.session_class", `"REST"`, "A3 supplies the class from the target."},
			{"fuel.session_class_source", `"none"`, "A2 has neither a session nor a race in this example."},
			{"fuel.delta.energy_kcal", `0`, "Both A2 plans run the frozen deficit."},
			{"fuel.delta.carb_g", `0`, "Both A2 plans use the REST ceiling."},
			{"fuel.delta.fat_g", `0`, "Both A2 plans use the remaining fat from the REST ceiling."},
			{"fuel.delta.reason", `"other"`, "A3 supplies the deficit transition."},
			{"reasons.fuel_low", `null`, "A3 measures the balance signal."},
			{"yesterday.stance", `null`, "A3 records the stance."},
			{"yesterday.effect", `[]`, "A3 records the effect."},
			{"levers.eat_to_plan", `null`, "A3 supplies the fuel lever."},
			{"levers.easy_day", `{"code":"easy_day","days":null}`, "With the A3 fuel lever absent, fatigued load gives easy_day after sleep_window."},
		}},
		{"F3 calibrating", nil},
		{"F4 paused", []briefExampleChange{
			{"yesterday.stance", `null`, "A3 records the stance."},
		}},
		{"F5 guardrail", []briefExampleChange{
			{"stance", `"hold"`, "Without A3's RED signal, recovery 58 and neutral load hold."},
			{"train.strain_target", `{"min":9.8,"max":13.8}`, "A2 serves D331's range without the A3 fuel reduction and RED cap."},
			{"train.shift.fuel_low", `null`, "A3 supplies the fuel shift."},
			{"train.shift.availability_red", `null`, "A3 supplies the RED cap."},
			{"fuel.session_class", `"REST"`, "A3 supplies the class from the target."},
			{"fuel.session_class_source", `"none"`, "A2 has neither a session nor a race in this example."},
			{"reasons.availability_red", `null`, "A3 measures availability on complete days for the brief."},
			{"guardrails", `[]`, "A3 supplies the guardrail and its period."},
			{"yesterday.strain_target", `{"min":9.8,"max":13.8}`, "Yesterday also lacks the A3 RED cap and is shown with D331's range."},
			{"yesterday.stance", `null`, "A3 records the stance."},
			{"yesterday.effect", `[]`, "A3 records the effect."},
			{"levers.eat_to_plan", `null`, "A3 supplies the fuel lever."},
		}},
		{"F6 no food log", []briefExampleChange{
			{"fuel.session_class", `"REST"`, "A3 supplies the class from the target."},
			{"fuel.session_class_source", `"none"`, "A2 has neither a session nor a race in this example."},
			{"fuel.carb_g", `275`, "A3 raises the carbohydrate ceiling via the target class."},
			{"fuel.fat_g", `93`, "Without the A3 ceiling, the carbohydrate energy stays in fat."},
			{"fuel.delta.carb_g", `0`, "A2 retains both plans' REST carbohydrate."},
			{"fuel.delta.fat_g", `13`, "A2 retains today's REST fat."},
			{"fuel.delta.reason", `"other"`, "A3 supplies the class transition responsible for the illustrated macro shift."},
			{"yesterday.stance", `null`, "A3 records the stance."},
		}},
		{"F7 not set up", []briefExampleChange{
			{"yesterday.stance", `null`, "A3 records the stance."},
		}},
		{"F8 stale", []briefExampleChange{
			{"yesterday.stance", `null`, "A3 records the stance."},
		}},
		{"F9 null recovery", []briefExampleChange{
			{"yesterday.stance", `null`, "A3 records the stance."},
		}},
	}
	blocks := readCoachBriefExamples(t)
	if len(blocks) != len(examples) {
		t.Fatalf("found %d coach brief examples, want %d", len(blocks), len(examples))
	}
	for i, example := range examples {
		t.Run(example.name, func(t *testing.T) {
			var want map[string]any
			if err := json.Unmarshal([]byte(blocks[i]), &want); err != nil {
				t.Fatal(err)
			}
			for _, change := range example.changes {
				applyBriefExampleChange(t, want, change)
			}
			gotJSON, err := json.Marshal(assembleCoachBrief(coachBriefExampleInput(i)))
			if err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := json.Unmarshal(gotJSON, &got); err != nil {
				t.Fatal(err)
			}
			for key, value := range want {
				if !reflect.DeepEqual(got[key], value) {
					t.Errorf("%s = %v, want %v", key, got[key], value)
				}
			}
			if !reflect.DeepEqual(got, want) && !t.Failed() {
				t.Fatalf("JSON keys differ: %s", gotJSON)
			}
		})
	}
}

func readCoachBriefExamples(t *testing.T) []string {
	t.Helper()
	f, err := os.Open("../../../docs/API.md")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	var previous string
	var out []string
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "```json" && previous == "<!-- type: model.CoachBrief -->" {
			var block strings.Builder
			for scanner.Scan() && scanner.Text() != "```" {
				fmt.Fprintln(&block, scanner.Text())
			}
			out = append(out, block.String())
		}
		if line != "" {
			previous = line
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func applyBriefExampleChange(t *testing.T, want map[string]any, change briefExampleChange) {
	t.Helper()
	if change.reason == "" {
		t.Fatalf("%s has no reason", change.path)
	}
	var value any
	if err := json.Unmarshal([]byte(change.value), &value); err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(change.path, ".")
	for i, part := range parts {
		if i == len(parts)-1 {
			if _, ok := want[part]; !ok {
				t.Fatalf("missing fixture field %s", change.path)
			}
			want[part] = value
			return
		}
		switch field := want[part].(type) {
		case map[string]any:
			want = field
		case []any:
			code := parts[i+1]
			items := make([]any, 0, len(field))
			found := false
			for _, entry := range field {
				entryCode, ok := entry.(string)
				if !ok {
					entryCode, _ = entry.(map[string]any)["code"].(string)
				}
				if entryCode == code {
					found = true
				} else {
					items = append(items, entry)
				}
			}
			if found != (value == nil) {
				t.Fatalf("unexpected fixture entry at %s", change.path)
			}
			if value != nil {
				items = append(items, value)
			}
			want[part] = items
			return
		default:
			t.Fatalf("missing fixture field %s", change.path)
		}
	}
}

func coachBriefExampleInput(i int) coachBriefInput {
	clock := []string{"06:42:17", "07:05:44", "06:58:03", "06:35:50", "06:47:29", "06:31:48", "06:50:12", "05:10:00", "06:20:31"}
	wake := []int{405, 390, 405, 390, 405, 390, 420, 405, 420}
	need := []int{465, 495, 480, 510, 495, 465, 495, 465, 480}
	recovery := []int{72, 52, 61, 31, 58, 70, 55, 69, 0}
	priorRecovery := []int{69, 66, 0, 62, 58, 66, 52, 64, 58}
	priorStrain := []float64{11.6, 15.8, 7.4, 8.4, 5.2, 10.2, 8.6, 10.4, 9.9}
	intake := []float64{2290, 2010, 0, 1960, 1890, 0, 0, 0, 2390}
	now, _ := time.Parse(time.RFC3339, "2027-01-18T"+clock[i]+"Z")
	day := "2027-01-18"
	if i == 7 {
		day = "2027-01-17"
	}
	date, _ := time.Parse(time.DateOnly, day)
	previous := date.AddDate(0, 0, -1).Format(time.DateOnly)
	neutral := model.TrainingLoad{Cardio: model.LoadPart{State: ptr(model.LoadStateOptimal), Acute7D: 520, Chronic28DWeekly: 560, DaysWithData: 28}}
	in := coachBriefInput{
		now: now, day: day, stale: i == 7, checkinsOn: true, adult: true, nutritionAccess: true,
		score:     model.DailyScore{Day: day, Recovery: &recovery[i], WearableNight: true, BaselineDays: 7},
		yesterday: &model.DailyScore{Day: previous, Recovery: &priorRecovery[i], WearableNight: true, Strain: &priorStrain[i]},
		load:      neutral, yesterdayLoad: neutral, sleepBase: need[i],
		nutrition: store.CoachBriefNutrition{Consented: true, HasGoal: i != 6, HasProfile: i != 6},
	}
	for range 4 {
		in.nights = append(in.nights, scoring.Night{Start: wake[i] - 520, End: wake[i]})
	}
	if intake[i] > 0 {
		in.nutrition.YesterdayKcal = &intake[i]
	}
	plan := func(energy, protein, carbs, fat float64, goal, class, pause string) *store.CoachBriefPlan {
		p := &store.CoachBriefPlan{Goal: goal, CoachingPlan: model.CoachingPlan{EnergyKcal: energy, ProteinG: protein, CarbsG: carbs, FatG: fat, SessionClass: class}}
		if pause != "" {
			p.DeficitSuspended, p.DeficitSuspendedReason = true, &pause
		}
		return p
	}
	const rest, fatLoss, bulk = periodization.Rest, periodization.FatLoss, periodization.Hypertrophy
	switch i {
	case 0:
		in.nutrition.Plan = plan(2395, 130, 260, 93, bulk, rest, "")
		in.nutrition.Yesterday = plan(2305, 130, 260, 83, bulk, rest, "")
	case 1:
		in.score.Recovery, in.score.WearableNight = nil, false
		in.checkins = map[string]int{day: recovery[i]}
		in.load.Cardio.Acute7D, in.load.Cardio.Chronic28DWeekly = 810, 600
		jonas := periodization.Plan(periodization.Input{
			Profile: model.GoalProfile{Goal: fatLoss, GoalAdjustment: ptr(.20)},
			Day:     date, Mass: 90, FFM: 70, Base: 3150,
			Availability: model.Availability{State: periodization.AvailabilityGreen},
		})
		in.nutrition.Plan = &store.CoachBriefPlan{CoachingPlan: jonas, Goal: fatLoss}
		in.nutrition.Yesterday = in.nutrition.Plan
	case 2:
		in.load.Cardio = model.LoadPart{DaysWithData: 9}
		in.score.Calibrating, in.score.CalibratingReason, in.score.BaselineDays = true, ptr(model.CalibratingShortHistory), 4
		in.yesterday.Recovery, in.yesterday.WearableNight = nil, false
		in.nutrition.Plan = plan(2020, 120, 250, 60, bulk, rest, "")
	case 3:
		in.status = "sick"
		in.nutrition.Plan = plan(2190, 130, 260, 70, fatLoss, rest, "protective")
		in.nutrition.Yesterday = plan(2010, 130, 215, 70, fatLoss, rest, "")
	case 4:
		in.nutrition.Plan = plan(2480, 140, 300, 80, fatLoss, rest, "availability")
		in.nutrition.Yesterday = plan(2400, 140, 280, 80, fatLoss, rest, "availability")
	case 5:
		in.nutrition.Plan = plan(2540, 150, 275, 93, bulk, rest, "")
		in.nutrition.Yesterday = plan(2420, 150, 275, 80, bulk, rest, "")
	case 7:
		in.nutrition.Plan = plan(2305, 130, 260, 83, bulk, periodization.Zone2, "")
		in.nutrition.Plan.PlannedSession = true
	case 8:
		in.score.Recovery, in.score.WearableNight = nil, false
		in.nutrition.Plan = plan(2215, 125, 260, 75, fatLoss, rest, "")
		in.nutrition.Yesterday = plan(2455, 125, 320, 75, fatLoss, rest, "availability")
	}
	switch i {
	case 0, 1, 4, 7, 8:
		for n := 11; n < 14; n++ {
			// F8's immediately preceding day is unlogged. The other two count.
			if i == 7 && n == 13 {
				break
			}
			kcal := intake[i]
			if i == 7 {
				kcal = 2290
			}
			in.nutrition.History[n].Intake = &kcal
			in.nutrition.History[n].IntakeConfirmed = true
			in.nutrition.FrozenEnergy[n] = in.nutrition.Plan.EnergyKcal
		}
	}
	return in
}
