package scoring

import (
	"reflect"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func briefPtr[T any](v T) *T { return &v }

func TestCoachBriefVectors(t *testing.T) {
	neutral := model.LoadPart{State: briefPtr(model.LoadStateOptimal), Acute7D: 520, Chronic28DWeekly: 560, DaysWithData: 28}
	heavy := model.LoadPart{State: briefPtr(model.LoadStateAbove), Acute7D: 810, Chronic28DWeekly: 600, DaysWithData: 28}
	fresh := model.LoadPart{State: briefPtr(model.LoadStateBelow), Acute7D: 400, Chronic28DWeekly: 600, DaysWithData: 28}
	short := model.LoadPart{DaysWithData: 9}
	const m, e, x = "measured", "estimated", "missing"
	tests := []struct {
		name, stance    string
		r, shown        int
		quality, status string
		load            model.LoadPart
		gate, low, red  bool
		days            *int
		min, max        float64
		shift, levers   []string
		confidence      model.CoachConfidence
		calibration     *model.CoachCalibration
	}{
		{"F1 Mara", "build", 72, 72, m, "", neutral, true, false, false, nil, 11.2, 15.2, nil, nil, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"F2 Jonas", "ease", 52, 52, e, "", heavy, true, true, false, briefPtr(2), 6.7, 10.7, []string{"load_above_usual", "fuel_low"}, []string{"eat_to_plan", "sleep_window"}, model.CoachConfidence{Overall: "medium", Training: m, Recovery: e, Fuel: m}, nil},
		{"F3 calibrating", "hold", -1, 61, e, "", short, false, false, false, nil, 0, 0, nil, []string{"sleep_window"}, model.CoachConfidence{Overall: "low", Training: x, Recovery: e, Fuel: x}, &model.CoachCalibration{LoadDays: 9, LoadDaysNeeded: 21, Nights: 4, NightsNeeded: 7}},
		{"F4 paused", "paused", 31, 31, m, "sick", neutral, false, false, false, nil, 0, 0, nil, nil, model.CoachConfidence{Overall: "medium", Training: m, Recovery: m, Fuel: x}, nil},
		{"F5 guardrail", "recover", 58, 58, m, "", neutral, true, true, true, nil, 6, 10, []string{"fuel_low", "availability_red"}, []string{"eat_to_plan", "sleep_window"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"F6 no food log", "build", 70, 70, m, "", neutral, false, false, false, nil, 11, 15, nil, nil, model.CoachConfidence{Overall: "medium", Training: m, Recovery: m, Fuel: x}, nil},
		{"F7 not set up", "hold", 55, 55, m, "", neutral, false, false, false, nil, 9.5, 13.5, nil, []string{"sleep_window"}, model.CoachConfidence{Overall: "medium", Training: m, Recovery: m, Fuel: x}, nil},
		{"F8 stale", "build", 69, 69, m, "", neutral, true, false, false, nil, 10.9, 14.9, nil, nil, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"F9 null recovery", "hold", -1, -1, x, "", neutral, true, false, false, nil, 0, 0, nil, []string{"check_in"}, model.CoachConfidence{Overall: "low", Training: m, Recovery: x, Fuel: m}, nil},
		{"E1 fresh and fuel low", "hold", 72, 72, m, "", fresh, true, true, false, briefPtr(1), 10.2, 14.2, []string{"fuel_low"}, []string{"eat_to_plan"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E2 floor reached", "ease", 0, 0, e, "", heavy, true, true, false, nil, 1.5, 5.5, []string{"load_above_usual", "fuel_low"}, []string{"eat_to_plan", "sleep_window"}, model.CoachConfidence{Overall: "medium", Training: m, Recovery: e, Fuel: m}, nil},
		{"E3 RED before fuel", "recover", 72, 72, m, "", heavy, true, true, true, nil, 6, 10, []string{"load_above_usual", "fuel_low", "availability_red"}, []string{"eat_to_plan"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E4 RED low recovery", "recover", 20, 20, m, "", neutral, true, true, true, nil, 5, 9, []string{"fuel_low"}, []string{"eat_to_plan", "sleep_window"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E5 status first", "paused", 20, 20, m, "sick", neutral, true, true, true, nil, 0, 0, nil, nil, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E7 low confidence", "hold", 80, 80, e, "", model.LoadPart{DaysWithData: 20}, false, false, false, nil, 12, 16, nil, nil, model.CoachConfidence{Overall: "low", Training: x, Recovery: e, Fuel: x}, &model.CoachCalibration{LoadDays: 20, LoadDaysNeeded: 21, Nights: 0, NightsNeeded: 7}},
		{"E8 null recovery fuel low", "ease", -1, -1, x, "", neutral, true, true, false, briefPtr(2), 0, 0, nil, []string{"eat_to_plan", "check_in"}, model.CoachConfidence{Overall: "low", Training: m, Recovery: x, Fuel: m}, nil},
		{"E9 heavy week", "hold", 72, 72, m, "", heavy, true, false, false, nil, 9.7, 13.7, []string{"load_above_usual"}, []string{"easy_day"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E10 recovery 30", "ease", 30, 30, m, "", neutral, true, false, false, nil, 7, 11, nil, []string{"sleep_window"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E10 recovery 29", "ease", 29, 29, m, "", neutral, true, false, false, nil, 6.9, 10.9, nil, []string{"sleep_window"}, model.CoachConfidence{Overall: "high", Training: m, Recovery: m, Fuel: m}, nil},
		{"E17 consent withdrawn", "hold", 60, 60, m, "", neutral, false, true, true, nil, 10, 14, nil, []string{"sleep_window"}, model.CoachConfidence{Overall: "medium", Training: m, Recovery: m, Fuel: x}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := BriefInputs{Load: model.TrainingLoad{Cardio: tt.load}, Status: tt.status, CheckinsOn: true, HasSleepWindow: true, FuelGate: tt.gate, FuelLow: tt.low, AvailRED: tt.red, EatToPlanDays: tt.days}
			if tt.r >= 0 {
				in.Recovery = &tt.r
			}
			if tt.shown >= 0 {
				in.RecoveryShown = &tt.shown
			}
			in.Wearable = tt.quality == m || tt.name == "F3 calibrating"
			if tt.name == "F3 calibrating" {
				in.ShortHistory, in.BaselineNights = true, 4
			}
			got := EvaluateBrief(in)
			var target *model.CoachRange
			if tt.max > 0 {
				target = &model.CoachRange{Min: tt.min, Max: tt.max}
			}
			levers := []model.CoachStep{}
			for _, code := range tt.levers {
				lever := model.CoachStep{Code: code}
				if code == "eat_to_plan" {
					lever.Days = tt.days
				}
				levers = append(levers, lever)
			}
			shift := append([]string{}, tt.shift...)
			if got.Stance != tt.stance || !reflect.DeepEqual(got.Train, model.CoachTrain{StrainTarget: target, Shift: shift}) ||
				got.Confidence != tt.confidence || !reflect.DeepEqual(got.Calibration, tt.calibration) || !reflect.DeepEqual(got.Levers, levers) {
				t.Errorf("stance %s, train %+v (%+v), confidence %+v, calibration %+v, levers %+v", got.Stance, got.Train, got.Train.StrainTarget, got.Confidence, got.Calibration, got.Levers)
			}
		})
	}
}

func TestCoachBriefFuelGate(t *testing.T) {
	for _, tt := range []struct {
		name             string
		intake           [3]*float64
		complete, frozen [3]bool
		fasting          bool
		count            int
	}{
		{"E6 one credible", [3]*float64{briefPtr(400.), briefPtr(2300.), briefPtr(380.)}, [3]bool{true, true, true}, [3]bool{true, true, true}, false, 1},
		{"E12 incomplete yesterday", [3]*float64{briefPtr(2400.), briefPtr(2400.), briefPtr(2400.)}, [3]bool{true, true, false}, [3]bool{true, true, true}, false, 2},
		{"E14 unlogged D-3", [3]*float64{nil, briefPtr(1950.), briefPtr(1950.)}, [3]bool{true, true, true}, [3]bool{true, true, true}, false, 2},
		{"E15a YELLOW incomplete", [3]*float64{briefPtr(2400.), briefPtr(2400.), briefPtr(2400.)}, [3]bool{}, [3]bool{true, true, true}, false, 0},
		{"E15b RED incomplete", [3]*float64{briefPtr(2400.), briefPtr(2400.), briefPtr(2400.)}, [3]bool{}, [3]bool{true, true, true}, false, 0},
		{"E15c tag alone", [3]*float64{nil, nil, briefPtr(2400.)}, [3]bool{false, false, true}, [3]bool{true, true, true}, false, 1},
		{"fasting day", [3]*float64{nil, nil, briefPtr(2200.)}, [3]bool{true, false, true}, [3]bool{true, true, true}, true, 2},
		{"day without frozen plan", [3]*float64{nil, briefPtr(2200.), briefPtr(2200.)}, [3]bool{true, true, true}, [3]bool{true, false, true}, false, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var days [14]BriefFuelDay
			for i := range days[:11] {
				days[i].Intake = briefPtr(2200.)
			}
			for i := range tt.intake {
				d := &days[11+i]
				d.Day = energy.Day{Intake: tt.intake[i], IntakeConfirmed: tt.complete[i], Fasting: i == 0 && tt.fasting}
				if tt.frozen[i] {
					d.FrozenEnergy = 2200
				}
			}
			count := BriefFuelCountingDays(days)
			if count != tt.count {
				t.Fatalf("count = %d, want %d", count, tt.count)
			}
			gate := BriefFuelGate(true, days)
			if gate != (count >= 2) || BriefFuelGate(false, days) {
				t.Fatalf("gate = %v for %d days", gate, count)
			}
			in := BriefInputs{Recovery: briefPtr(60), RecoveryShown: briefPtr(60), Wearable: true, FuelGate: gate, FuelLow: !gate, AvailRED: !gate}
			got := EvaluateBrief(in)
			if !gate && (got.Stance != "hold" || got.Confidence.Fuel != "missing" || got.Train.StrainTarget == nil ||
				*got.Train.StrainTarget != (model.CoachRange{Min: 10, Max: 14}) || len(got.Train.Shift) != 0) {
				t.Fatalf("closed gate served fuel signals: %+v", got)
			}
			if gate && got.Confidence.Fuel != "measured" {
				t.Fatalf("open gate: %+v", got.Confidence)
			}
		})
	}
}

func TestCoachBriefSleepWindow(t *testing.T) {
	for _, tt := range []struct {
		wakes []int
		want  string
	}{
		{[]int{400, 415, 430, 390, 465}, "06:55"},
		{[]int{390, 400, 420, 440}, "06:50"},
		{[]int{390, 400}, ""},
		{[]int{-1, 0, -1, 0}, "23:59"},
	} {
		var nights []Night
		for _, wake := range tt.wakes {
			nights = append(nights, Night{Start: wake - 480, End: wake})
		}
		if got := BriefUsualWake(nights); got != tt.want {
			t.Errorf("wakes %v gave %q, want %q", tt.wakes, got, tt.want)
		}
	}
	now := time.Date(2027, 1, 18, 8, 0, 0, 0, time.UTC)
	history := []store.History{{Day: "2027-01-18", Efficiency: briefPtr(90)}}
	if got := BriefSleepWindow([]Night{{End: 390}, {End: 390}}, 480, history, now); got != nil {
		t.Fatalf("two nights: %+v", got)
	}
	want := model.CoachRecover{BedtimeFrom: "21:30", BedtimeTo: "22:00", Wake: "06:30", NeedMin: 480}
	for _, loc := range []*time.Location{time.UTC, time.FixedZone("fixture", 3600)} {
		got := BriefSleepWindow([]Night{{End: 390}, {End: 390}, {End: 390}}, 480, history, now.In(loc))
		if got == nil || *got != want {
			t.Fatalf("window in %s = %+v, want %+v", loc, got, want)
		}
	}
}
