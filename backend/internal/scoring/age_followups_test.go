package scoring

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
)

func TestLatestPositiveRestingHR(t *testing.T) {
	var omitted model.Sample
	if err := json.Unmarshal([]byte(`{"type":"resting_hr"}`), &omitted); err != nil {
		t.Fatal(err)
	}
	at := func(h int, v float64) model.Sample {
		return model.Sample{Start: time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC), Value: v}
	}
	late := omitted
	late.Start = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		samples []model.Sample
		want    *float64
	}{
		{"omitted", []model.Sample{omitted}, nil},
		{"omitted after valid", []model.Sample{at(6, 80), late}, ptrTo(80.0)},
		{"zero after valid", []model.Sample{at(5, 80), at(6, 73), at(7, 0)}, ptrTo(73.0)},
		{"only zeros", []model.Sample{at(5, 0), at(6, 0)}, nil},
		// Two sources at one instant: the highest, in either row order.
		{"tie 58 then 61", []model.Sample{at(5, 70), at(6, 58), at(6, 61)}, ptrTo(61.0)},
		{"tie 61 then 58", []model.Sample{at(5, 70), at(6, 61), at(6, 58)}, ptrTo(61.0)},
		{"tie with a zero", []model.Sample{at(6, 0), at(6, 61), at(6, 0)}, ptrTo(61.0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := lastRestingHR(tc.samples)
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Errorf("resting HR present=%t, bpm=%g; want present=%t, bpm=%g",
					got != nil, deref(got), tc.want != nil, deref(tc.want))
			}
		})
	}
}

func TestRangeDatesAcrossSkippedMidnight(t *testing.T) {
	loc, err := time.LoadLocation("America/Santiago")
	if err != nil {
		t.Fatal(err)
	}
	start, _, err := DayBoundsIn("2026-09-06", loc)
	if err != nil || start.Hour() != 1 {
		t.Fatalf("expected a skipped midnight, got %v (%v)", start, err)
	}
	got := rangeDates("2026-09-05", "2026-09-07")
	if want := []string{"2026-09-05", "2026-09-06", "2026-09-07"}; !slices.Equal(got, want) {
		t.Fatalf("range dates = %v; want %v", got, want)
	}
}

func TestSameTimestampHeartRateUsesHighestReading(t *testing.T) {
	at := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	after := at.Add(5 * time.Minute)
	wantStrain := Strain([]HRPoint{{at, 150}, {after, 100}}, 60, 190, nil)
	for _, values := range [][]float64{{150, 100, 0}, {0, 100, 150}} {
		var samples []model.Sample
		for _, bpm := range values {
			samples = append(samples, model.Sample{Start: at, Value: bpm})
		}
		samples = append(samples, model.Sample{Start: after, Value: 100})
		points := hrPoints(collapseHeartRate(samples))
		gotStrain := Strain(points, 60, 190, nil)
		zones, awake, measured := heartZoneMinutes(points, nil, 60, 190, at, at.Add(time.Hour), SleepTotals{})
		if zones != 10 || awake != 5 || !measured || gotStrain != wantStrain {
			t.Errorf("same instant %v: zone=%d awake=%d measured=%t strain_matches=%t; want 10, 5, true, true",
				values, zones, awake, measured, gotStrain == wantStrain)
		}
	}
}

func TestZeroOnlyHeartRateHasNoMeasuredMinutes(t *testing.T) {
	at := time.Date(2026, 9, 6, 12, 0, 0, 0, time.UTC)
	points := []HRPoint{{at, 0}, {at.Add(5 * time.Minute), 0}}
	got := Strain(points, 60, 190, nil)
	if got != (StrainResult{}) {
		t.Fatalf("zero-only strain: minutes=%g, want no measured minutes, as with no samples", got.Minutes)
	}
	hints := func(hr StrainResult) ([]string, []string) {
		t.Helper()
		details := dayDetails(dayScore{strain: strainDay{hr: hr}}, 0)
		days := map[string]ryftage.Day{}
		for _, offset := range []int{0, 1, 7, 8} {
			end := at.AddDate(0, 0, -offset)
			days[end.Format(time.DateOnly)] = ryftage.Day{
				Steps: 8000, AllHR: int(details["hr_minutes"].(float64)),
				Night: &ryftage.Night{Minutes: 420, Start: end.Add(-14 * time.Hour), End: end.Add(-7 * time.Hour)},
			}
		}
		in := ryftage.Inputs{Days: days, Profile: ryftage.Profile{BirthYear: 1990}}
		age := in.Evaluate(uuid.Nil, ryftage.CivilDate(at), ModelVersion, false)
		return age.Components[0].Needs, age.Components[3].Needs
	}
	rest, zone := hints(got)
	noRest, noZone := hints(StrainResult{})
	if !slices.Equal(rest, noRest) || !slices.Equal(zone, noZone) || !slices.Equal(zone, []string{"daytime_heart_rate"}) {
		t.Errorf("zero-only hints %v and %v, want the same hints as no samples: %v and %v", rest, zone, noRest, noZone)
	}
}

func TestInBedOnlySourceRankedByUnion(t *testing.T) {
	bed := time.Date(2026, 9, 5, 23, 0, 0, 0, time.UTC)
	night := []model.SleepSegment{
		seg("A", model.SleepInBed, bed, 270), seg("A", model.SleepInBed, bed.Add(30*time.Minute), 210),
		seg("B", model.SleepInBed, bed, 420),
	}
	chosen := DedupSleepSources(night)
	totals := SummarizeSleep(chosen)
	if len(chosen) != 1 || chosen[0].Source != "B" || totals.InBedUnionMin != 420 || !totals.End.Equal(bed.Add(7*time.Hour)) {
		t.Fatalf("selected %s with %d union minutes; want B with 420 ending at 06:00", chosen[0].Source, totals.InBedUnionMin)
	}
}

func TestStagedSourcePreservesSleepAndRecovery(t *testing.T) {
	bed := time.Date(2026, 9, 5, 23, 0, 0, 0, time.UTC)
	winner := []model.SleepSegment{
		seg("A", model.SleepCore, bed, 240), seg("A", model.SleepDeep, bed.Add(4*time.Hour), 90),
		seg("A", model.SleepREM, bed.Add(330*time.Minute), 90),
	}
	night := append(slices.Clone(winner), seg("B", model.SleepCore, bed, 410))
	chosen := DedupSleepSources(night)
	if !slices.Equal(chosen, winner) {
		t.Fatal("the 420-minute staged source should win")
	}
	score := func(segs []model.SleepSegment) (sleepScores, RecoveryResult) {
		d := bed.Add(time.Hour)
		n := overnight{sleep: SummarizeSleep(segs), rhr: ptrTo(60.0), hrv: ptrTo(50.0)}
		b := baselines(nil, n.sleep, d)
		s := sleepNeed(480, nil, b, n, d)
		return s, recoveryOf(n, b, s.performance)
	}
	gotSleep, gotRecovery := score(chosen)
	wantSleep, wantRecovery := score(winner)
	if deref(gotSleep.performance) != 88 || gotRecovery.Score != 60 {
		t.Errorf("staged night: sleep performance=%d, recovery=%d; want 88 and 60", deref(gotSleep.performance), gotRecovery.Score)
	}
	if !reflect.DeepEqual(gotSleep, wantSleep) || !reflect.DeepEqual(gotRecovery, wantRecovery) {
		t.Fatal("two staged sources changed the winning night's Sleep or Recovery")
	}
}
