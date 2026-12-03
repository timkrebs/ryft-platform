package periodization

import (
	"math"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
)

func TestFemaleSustainedLEASuspendsDeficit(t *testing.T) {
	intake, carbs := 2100., 220.
	days := make([]energy.Day, 20)
	for i := range days {
		days[i] = energy.Day{Intake: &intake, Carbs: &carbs, NetExercise: 650, HighStrain: true}
	}
	for _, tc := range []struct {
		n     int
		state string
	}{{5, AvailabilityUnknown}, {14, AvailabilityYellow}, {20, AvailabilityRed}} {
		a := CheckAvailability(days[:tc.n], 70, 56, "female", Recovery{})
		if a.State != tc.state {
			t.Fatalf("%d days: %+v", tc.n, a)
		}
		out := Plan(Input{Profile: model.GoalProfile{Goal: FatLoss, TrainLow: true}, Mass: 70, FFM: 56, Base: 2050, Sex: "female",
			Minutes: 115, NetExercise: 650, Availability: a})
		if !out.DeficitSuspended || out.TrainLow || out.FatG*9 < .20*out.EnergyKcal-.0001 {
			t.Fatalf("guard: %+v", out)
		}
		if tc.state == AvailabilityRed && out.EnergyKcal < 45*56+650 {
			t.Fatalf("maintenance floor: %+v", out)
		}
	}
}

func TestRecoveryConfoundersAndRaceFuel(t *testing.T) {
	delta, swc, cv, previous, rhr, fatigue, rmr := -.08, .04, 3., 2., -3., 8., .85
	a := model.Availability{State: AvailabilityGreen}
	r := Recovery{Today: &model.N2RBiometrics{RMSSDDelta: &delta, SWC: &swc, RMSSDCV: &cv, RHRDelta: &rhr},
		Prior: &model.N2RBiometrics{RMSSDCV: &previous}, Fatigue: &fatigue, RMRRatio: &rmr}
	if state, _ := Readiness(r, a); state != ReadinessFatigue {
		t.Fatal(state)
	}
	if len(redMarkers(r)) != 2 {
		t.Fatalf("paradox markers: %v", redMarkers(r))
	}
	r.YesterdayTags = []string{"alcohol_above_035gkg"}
	if state, _ := Readiness(r, a); state != ReadinessLifestyle {
		t.Fatal(state)
	}
	day := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	race := day.AddDate(0, 0, 2).Format(time.DateOnly)
	out := Plan(Input{Profile: model.GoalProfile{Goal: Marathon, RaceDate: &race}, Day: day, Mass: 69, Base: 2200, Availability: a})
	if out.SessionClass != CarbLoad || out.CarbsG != 759 || math.Abs(out.EnergyKcal-4*(out.CarbsG+out.ProteinG)-9*out.FatG) > 1e-8 {
		t.Fatalf("taper: %+v", out)
	}
}

func TestStatusSickProtectsEvenWithGreenReadiness(t *testing.T) {
	in := Input{Profile: model.GoalProfile{Goal: FatLoss}, Mass: 70, Base: 2500,
		Availability: model.Availability{State: AvailabilityGreen}, Readiness: ReadinessOptimal}
	normal := Plan(in)
	in.StatusSick = true
	sick := Plan(in)
	if normal.DeficitSuspended || normal.EnergyKcal != 2125 || normal.CarbsG >= 4.5*in.Mass {
		t.Fatalf("unrestricted plan: %+v", normal)
	}
	if !sick.DeficitSuspended || sick.EnergyKcal != in.Base || sick.CarbsG != 4.5*in.Mass {
		t.Fatalf("protective plan: %+v", sick)
	}
}

// A sick day never trains low, even with green availability and optimal readiness (D332).
func TestStatusSickNeverTrainsLow(t *testing.T) {
	in := Input{Profile: model.GoalProfile{Goal: Marathon, TrainLow: true}, Mass: 70, Base: 2500, Minutes: 40,
		Availability: model.Availability{State: AvailabilityGreen}, Readiness: ReadinessOptimal}
	if !Plan(in).TrainLow {
		t.Fatal("a green zone-2 day with train low on should train low")
	}
	in.StatusSick = true
	if Plan(in).TrainLow {
		t.Fatal("a sick day trains low")
	}
}

func TestPlanFitsInsideEnergyTargetC01(t *testing.T) {
	for _, tc := range []struct {
		class, goal                       string
		minutes, net, kcal, p, carbs, fat float64
	}{
		{Rest, FatLoss, 0, 0, 1694.90, 135.20, 194.03, 42.00},
		{Moderate, FatLoss, 75, 600, 2126.90, 135.20, 290.18, 47.26},
		{Key, FatLoss, 100, 900, 2342.90, 135.20, 333.38, 52.06},
		{Moderate, Marathon, 75, 600, 2426.00, 126.00, 359.20, 53.91},
	} {
		t.Run(tc.goal+"/"+tc.class, func(t *testing.T) {
			const base = 1994
			got := Plan(Input{Profile: model.GoalProfile{Goal: tc.goal}, Sex: "female", Mass: 70, FFM: 52,
				Base: base, NetExercise: tc.net, Minutes: tc.minutes, Readiness: ReadinessOptimal,
				Availability: model.Availability{State: AvailabilityGreen}})
			if got.SessionClass != tc.class || got.DeficitSuspended || got.DeficitSuspendedReason != nil {
				t.Fatalf("unexpected plan status: %+v", got)
			}
			for _, target := range []struct {
				name      string
				got, want float64
			}{
				{"energy", got.EnergyKcal, tc.kcal}, {"protein", got.ProteinG, tc.p},
				{"carbs", got.CarbsG, tc.carbs}, {"fat", got.FatG, tc.fat},
				{"macro sum", 4*got.ProteinG + 4*got.CarbsG + 9*got.FatG, got.EnergyKcal},
			} {
				if math.Abs(target.got-target.want) > .01 {
					t.Errorf("%s = %.5f, want %.2f", target.name, target.got, target.want)
				}
			}
			if got.EnergyKcal > base+tc.net {
				t.Errorf("target %.2f exceeds expenditure %.2f", got.EnergyKcal, base+tc.net)
			}
		})
	}
}

func TestPlanSuspendsDeficitWhenFloorsDoNotFit(t *testing.T) {
	got := Plan(Input{Profile: model.GoalProfile{Goal: FatLoss}, Sex: "male", Mass: 90, FFM: 80,
		Base: 1700, NetExercise: 300, Minutes: 100, Readiness: ReadinessOptimal,
		Availability: model.Availability{State: AvailabilityGreen}})
	if !got.DeficitSuspended || got.DeficitSuspendedReason == nil || *got.DeficitSuspendedReason != "macro_floors" {
		t.Fatalf("deficit must be suspended because of the macro floors: %+v", got)
	}
	if math.Abs(got.EnergyKcal-2398) > .01 || math.Abs(4*got.ProteinG+4*got.CarbsG+9*got.FatG-got.EnergyKcal) > .01 {
		t.Fatalf("macro floors do not fit: %+v", got)
	}
}

func TestPlanDeficitSuspensionReasonPriority(t *testing.T) {
	loss := -2.
	in := Input{Profile: model.GoalProfile{Goal: FatLoss}, Mass: 70, FFM: 52, Base: 1700,
		Availability: model.Availability{State: AvailabilityYellow}, Readiness: ReadinessOptimal,
		WeightChange: &loss, StatusSick: true, Session: &model.PlannedSession{Class: CarbLoad}}
	check := func(want string) {
		t.Helper()
		got := Plan(in)
		if !got.DeficitSuspended || got.DeficitSuspendedReason == nil || *got.DeficitSuspendedReason != want {
			t.Fatalf("want suspension reason %q, got %+v", want, got)
		}
	}
	check("availability")
	in.Availability.State = AvailabilityGreen
	check("race_window")
	in.Session = nil
	check("protective")
	in.StatusSick = false
	check("rapid_weight_loss")
	in.WeightChange = nil
	in.Mass, in.FFM, in.Base, in.Minutes = 90, 80, 2500, 100
	check("macro_floors")
	if got := Plan(in); got.EnergyKcal != 2500 {
		t.Fatalf("maintenance can hold the floors: %+v", got)
	}
}

// Review (scoring-scientist): a REST day keeps the 130 g carbohydrate RDA. 60 kg, FFM 45, base 1300: the deficit
// target 1105 cannot hold 117 g protein (468 kcal), 130 g carbohydrate (520) and 36 g fat (324) = 1312 kcal, nor
// can maintenance (1300), so the deficit is suspended and the target is the floors, 1312.
func TestPlanRestDayKeepsCarbohydrateRDA(t *testing.T) {
	got := Plan(Input{Profile: model.GoalProfile{Goal: FatLoss}, Sex: "female", Mass: 60, FFM: 45, Base: 1300,
		Readiness: ReadinessOptimal, Availability: model.Availability{State: AvailabilityGreen}})
	if got.SessionClass != Rest || !got.DeficitSuspended || got.DeficitSuspendedReason == nil || *got.DeficitSuspendedReason != "macro_floors" {
		t.Fatalf("rest day below the carbohydrate RDA: %+v", got)
	}
	for _, c := range []struct {
		name      string
		got, want float64
	}{{"energy", got.EnergyKcal, 1312}, {"carbs", got.CarbsG, 130}, {"protein", got.ProteinG, 117}, {"fat", got.FatG, 36}} {
		if math.Abs(c.got-c.want) > .01 {
			t.Errorf("%s = %.4f, want %.2f", c.name, c.got, c.want)
		}
	}
}

// The day's carbohydrate target never falls below the minimum fueling of the session it prescribes (H1, D344): a
// 60 kg athlete on a 1,700 kcal base with a four-hour key ride needs at least 240 g during the ride, whether the
// planned exercise estimate still counts (before the start) or has dropped out (after it).
func TestCarbTargetCoversSessionFuelingMinimum(t *testing.T) {
	start := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	session := &model.PlannedSession{Class: Key, Sport: "cycling", Start: start, Minutes: 240}
	for name, net := range map[string]float64{"before the start (planned exercise counts)": 1500, "after the start (no exercise yet)": 0} {
		out := Plan(Input{Profile: model.GoalProfile{Goal: FatLoss}, Day: start.Truncate(24 * time.Hour), Mass: 60, FFM: 45, Base: 1700,
			NetExercise: net, Session: session, Availability: model.Availability{State: AvailabilityGreen}, Readiness: ReadinessOptimal})
		if out.Fuel == nil {
			t.Fatalf("%s: no fueling plan", name)
		}
		minimum := out.Fuel.CarbMinGPerH * 4
		if minimum != 240 {
			t.Fatalf("%s: fueling minimum %v", name, minimum)
		}
		if out.CarbsG < minimum {
			t.Fatalf("%s: carbs %.0f g below the session's fueling minimum %.0f g: %+v", name, out.CarbsG, minimum, out)
		}
		if math.Abs(out.EnergyKcal-4*(out.CarbsG+out.ProteinG)-9*out.FatG) > 1e-8 {
			t.Fatalf("%s: macros do not sum to the energy target: %+v", name, out)
		}
		if net == 0 && (!out.DeficitSuspended || out.DeficitSuspendedReason == nil || *out.DeficitSuspendedReason != deficitMacroFloors) {
			t.Fatalf("%s: the deficit must be suspended for the floors: %+v", name, out)
		}
	}
}

func TestRaceCarbTargetCoversPreRaceAndInRaceMinimums(t *testing.T) {
	day := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	race := day.Format(time.DateOnly)
	out := Plan(Input{Profile: model.GoalProfile{Goal: CyclingRace, RaceDate: &race}, Day: day,
		Mass: 50, FFM: 40, Base: 1700, Session: &model.PlannedSession{Start: day.Add(8 * time.Hour), Minutes: 420}})
	if out.SessionClass != Race || out.Fuel == nil || out.Fuel.PreRaceMinG == nil {
		t.Fatalf("missing race fuel plan: %+v", out)
	}
	minimum := *out.Fuel.PreRaceMinG + out.Fuel.CarbMinGPerH*7
	if minimum != 470 || out.CarbsG < minimum {
		t.Fatalf("race carbs = %g g, need %g g including pre-race fueling", out.CarbsG, minimum)
	}
}
