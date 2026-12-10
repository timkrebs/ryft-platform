package coach

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestCoachBriefAPIExamples(t *testing.T) {
	examples := []string{"F1 Mara", "F2 Jonas", "F3 calibrating", "F4 paused", "F5 guardrail",
		"F6 no food log", "F7 not set up", "F8 stale", "F9 null recovery"}
	blocks := readCoachBriefExamples(t)
	if len(blocks) != len(examples) {
		t.Fatalf("found %d coach brief examples, want %d", len(blocks), len(examples))
	}
	for i, example := range examples {
		t.Run(example, func(t *testing.T) {
			var want map[string]any
			if err := json.Unmarshal([]byte(blocks[i]), &want); err != nil {
				t.Fatal(err)
			}
			gotJSON, err := json.Marshal(assembleCoachBrief(coachBriefExampleInput(i)).Brief)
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
		in.nutrition.Plan.Fit = periodization.Fit{Mass: 50, ProteinG: 130, CarbCeilingG: 260}
		in.nutrition.Yesterday = plan(2305, 130, 260, 83, bulk, rest, "")
	case 1:
		in.score.Recovery, in.score.WearableNight = nil, false
		in.checkins = map[string]int{day: recovery[i]}
		in.load.Cardio.Acute7D, in.load.Cardio.Chronic28DWeekly = 810, 600
		jonas, fit := periodization.PlanWithFit(periodization.Input{
			Profile: model.GoalProfile{Goal: fatLoss, GoalAdjustment: ptr(.20)},
			Day:     date, Mass: 90, FFM: 70, Base: 3150,
			Availability: model.Availability{State: periodization.AvailabilityGreen},
		})
		in.nutrition.Plan = &store.CoachBriefPlan{CoachingPlan: jonas, Fit: fit, Goal: fatLoss}
		in.nutrition.Yesterday = plan(2650, 182, 348, 59, fatLoss, periodization.Zone2, "")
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
		in.nutrition.Plan.Fit = periodization.Fit{Maintenance: 2300, Mass: 66.66666666666667, ProteinG: 140, CarbFloorG: 300, CarbCeilingG: 300}
		in.nutrition.Plan.Availability.State = periodization.AvailabilityRed
		in.nutrition.TodayEvidence.Availability = model.Availability{State: periodization.AvailabilityRed, Energy: ptr(24.)}
		in.nutrition.Availability[10].State = periodization.AvailabilityGreen
		in.nutrition.Availability[11].State = periodization.AvailabilityYellow
		in.nutrition.Yesterday = plan(2400, 140, 280, 80, fatLoss, periodization.Zone2, "availability")
	case 5:
		in.nutrition.Plan = plan(2540, 150, 275, 93, bulk, rest, "")
		in.nutrition.Plan.Fit = periodization.Fit{Mass: 305.0 / 6, ProteinG: 150, CarbCeilingG: 275}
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
			in.nutrition.TodayEvidence.History[n].Intake = &kcal
			in.nutrition.TodayEvidence.History[n].IntakeConfirmed = true
			in.nutrition.TodayEvidence.History[n].FrozenEnergy = in.nutrition.Plan.EnergyKcal
			if i == 4 {
				in.nutrition.TodayEvidence.History[n].FrozenEnergy = 2200
			}
		}
	}
	if i != 2 {
		stance := []string{"build", "hold", "", "hold", "recover", "hold", "hold", "hold", "hold"}[i]
		target := scoring.StrainTarget(priorRecovery[i], model.RecoverySourceWearable, &in.yesterdayLoad)
		rangeShown := &model.CoachRange{Min: target.Min, Max: target.Max}
		if i == 4 {
			rangeShown = &model.CoachRange{Min: 6, Max: 10}
		}
		in.previousDecision = &model.CoachDecision{Day: previous, Brief: model.CoachBrief{
			Stance: stance, Train: model.CoachTrain{StrainTarget: rangeShown},
		}}
	}
	return in
}

func TestProducerCheckFailsClosed(t *testing.T) {
	consent := &model.Consent{ID: 1, PolicyVersion: "2026-12-03"}
	for _, version := range []string{"", "2027-01-01"} {
		in := coachBriefExampleInput(4)
		in.nutrition = store.CoachBriefNutrition{HasGoal: true, HasProfile: true,
			Consented: store.PilotPolicy(nil).Grant(consent, version) != nil}
		in.previousDecision = nil
		out := assembleCoachBrief(in).Brief
		if out.Fuel != nil || len(out.Guardrails) != 0 || !slices.Contains(out.Setup.Missing, "consent") {
			t.Fatal("a producer with no current Nutrition consent served protected fields")
		}
	}
}
