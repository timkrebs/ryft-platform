package coach

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestLocation(t *testing.T) {
	t.Parallel()
	first, err := Location("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	if first.String() != "Europe/Berlin" {
		t.Fatalf("zone = %s", first)
	}
	again, err := Location("Europe/Berlin")
	if err != nil || again != first {
		t.Fatalf("the second lookup = %v, %v, want the cached zone", again, err)
	}
	utc, err := Location("UTC")
	if err != nil || utc.String() != "UTC" {
		t.Fatalf("UTC = %v, %v", utc, err)
	}
}

func TestLocationRejectsAnUnknownZoneEveryTime(t *testing.T) {
	t.Parallel()
	for range 2 {
		_, err := Location("Mars/Olympus_Mons")
		if err == nil || err.Error()[:len("invalid account timezone")] != "invalid account timezone" {
			t.Fatalf("err = %v", err)
		}
	}
}

func TestTargetRecoveryAndShortHistory(t *testing.T) {
	t.Parallel()
	short := model.CalibratingShortHistory
	noHRV := model.CalibratingNoHRV
	for _, tc := range []struct {
		name         string
		day          model.DailyScore
		checkins     map[string]int
		wantValue    int
		wantSource   string
		wantOK       bool
		wantCalibrat bool
	}{
		{"wearable recovery", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(64)}, nil, 64, model.RecoverySourceWearable, true, false},
		{"a measured zero is a recovery", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(0)}, nil, 0, model.RecoverySourceWearable, true, false},
		{"wearable wins over a check-in", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(64)}, map[string]int{"d": 30}, 64, model.RecoverySourceWearable, true, false},
		{"calibrating without a reason", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(64), Calibrating: true}, nil, 0, "", false, true},
		{"calibrating on short history", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(64), Calibrating: true, CalibratingReason: &short}, nil, 0, "", false, true},
		{"calibrating on short history does not fall to the check-in", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(64), Calibrating: true, CalibratingReason: &short}, map[string]int{"d": 30}, 0, "", false, true},
		{"calibrating for another reason still sets a target", model.DailyScore{Day: "d", WearableNight: true, Recovery: ptr(64), Calibrating: true, CalibratingReason: &noHRV}, nil, 64, model.RecoverySourceWearable, true, false},
		{"check-in only", model.DailyScore{Day: "d"}, map[string]int{"d": 55}, 55, model.RecoverySourceCheckin, true, false},
		{"wearable night without recovery uses the check-in", model.DailyScore{Day: "d", WearableNight: true}, map[string]int{"d": 55}, 55, model.RecoverySourceCheckin, true, false},
		{"recovery without a wearable night is not wearable", model.DailyScore{Day: "d", Recovery: ptr(64)}, nil, 0, model.RecoverySourceCheckin, false, false},
		{"a check-in of another day does not count", model.DailyScore{Day: "d"}, map[string]int{"e": 55}, 0, model.RecoverySourceCheckin, false, false},
		{"nothing", model.DailyScore{}, nil, 0, model.RecoverySourceCheckin, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			value, source, ok := TargetRecovery(tc.day, tc.checkins)
			if value != tc.wantValue || source != tc.wantSource || ok != tc.wantOK {
				t.Fatalf("TargetRecovery = %d %q %v, want %d %q %v", value, source, ok, tc.wantValue, tc.wantSource, tc.wantOK)
			}
			if got := ShortRecoveryHistory(tc.day); got != tc.wantCalibrat {
				t.Fatalf("ShortRecoveryHistory = %v, want %v", got, tc.wantCalibrat)
			}
		})
	}
}

func TestMorningInput(t *testing.T) {
	t.Parallel()
	scores := map[string]model.DailyScore{
		"wearable": {WearableNight: true, Recovery: ptr(60)},
		"no-rec":   {WearableNight: true},
		"phone":    {Recovery: ptr(60)},
	}
	checkins := map[string]int{"checkin": 40, "zero": 0}
	for day, want := range map[string]bool{"wearable": true, "no-rec": false, "phone": false, "checkin": true, "zero": true, "none": false} {
		if got := MorningInput(day, scores, checkins); got != want {
			t.Errorf("MorningInput(%s) = %v, want %v", day, got, want)
		}
	}
}

func TestSleepPlanHistoryEnd(t *testing.T) {
	t.Parallel()
	auckland, err := Location("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		now  time.Time
		want string
	}{
		{"midday", time.Date(2027, 1, 18, 12, 0, 0, 0, time.UTC), "2027-01-19"},
		{"last minute of the day", time.Date(2027, 1, 18, 23, 59, 0, 0, time.UTC), "2027-01-19"},
		{"month end", time.Date(2027, 1, 31, 8, 0, 0, 0, time.UTC), "2027-02-01"},
		{"year end", time.Date(2027, 12, 31, 8, 0, 0, 0, time.UTC), "2028-01-01"},
		{"leap day", time.Date(2028, 2, 28, 8, 0, 0, 0, time.UTC), "2028-02-29"},
		{"the zone's date, not UTC's", time.Date(2027, 1, 18, 20, 0, 0, 0, time.UTC).In(auckland), "2027-01-20"},
	} {
		if got := SleepPlanHistoryEnd(tc.now); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, got, tc.want)
		}
	}
}

func TestStatusPeriodsAppliesTheNamingPolicyBeforeReading(t *testing.T) {
	t.Parallel()
	grant := &model.Consent{PolicyVersion: testVersion, ID: 3}
	stored := []model.StatusPeriod{{Status: "sick", From: "2027-01-10"}}
	for _, tc := range []struct {
		name     string
		consent  *model.Consent
		names    func(string) bool
		wantRead bool
	}{
		{"no consent", nil, versionIs(testVersion), false},
		{"no policy", grant, nil, false},
		{"policy does not name the grant", grant, versionIs("other"), false},
		{"policy names the grant", grant, versionIs(testVersion), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := &fakeStore{periods: stored}
			got, err := StatusPeriods(context.Background(), st, model.User{ID: testUser, Consent: tc.consent}, "2027-01-17", "2027-01-18", tc.names)
			if err != nil {
				t.Fatal(err)
			}
			if got == nil {
				t.Fatal("nil slice: it would serialise as null")
			}
			if tc.wantRead {
				if len(got) != 1 || got[0].Status != "sick" {
					t.Fatalf("periods = %+v", got)
				}
				if want := (periodsCall{"2027-01-17", "2027-01-18", testVersion}); len(st.periodsArgs) != 1 || st.periodsArgs[0] != want {
					t.Fatalf("read %+v, want %+v", st.periodsArgs, want)
				}
				return
			}
			if len(got) != 0 || len(st.periodsArgs) != 0 {
				t.Fatalf("periods %+v read %v: the policy did not stop the read", got, st.periodsArgs)
			}
		})
	}
}

func TestStatusPeriodsReturnsTheStoreError(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	st := &fakeStore{fail: map[string]error{"ConsentedStatusPeriods": boom}}
	u := model.User{ID: testUser, Consent: &model.Consent{PolicyVersion: testVersion}}
	if _, err := StatusPeriods(context.Background(), st, u, "a", "b", versionIs(testVersion)); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func TestStatusOnDay(t *testing.T) {
	t.Parallel()
	periods := []model.StatusPeriod{
		{Status: "travel", From: "2027-01-01", Until: ptr("2027-01-05")},
		{Status: "sick", From: "2027-01-10"},
	}
	for day, want := range map[string]string{
		"2026-12-31": "", "2027-01-01": "travel", "2027-01-05": "travel", "2027-01-06": "",
		"2027-01-09": "", "2027-01-10": "sick", "2027-06-01": "sick",
	} {
		if got := statusOnDay(periods, day); got != want {
			t.Errorf("statusOnDay(%s) = %q, want %q", day, got, want)
		}
	}
	if got := statusOnDay(nil, "2027-01-10"); got != "" {
		t.Errorf("no periods = %q", got)
	}
}

func utcTime(day string, hour int) time.Time {
	return civilDate(day).Add(time.Duration(hour) * time.Hour)
}

func TestTrainingLoadInputsRejectsBadDays(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, from, to string }{
		{"first", "garbage", "2027-01-18"},
		{"last", "2027-01-17", "2027-13-45"},
	} {
		st := &fakeStore{}
		if _, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, time.UTC, tc.from, tc.to, false, false, nil); err == nil {
			t.Errorf("%s: a malformed day was accepted", tc.name)
		}
		if len(st.calls) != 0 {
			t.Errorf("%s: the store was read for a malformed day", tc.name)
		}
	}
}

func TestTrainingLoadInputsWrapsEachStoreError(t *testing.T) {
	t.Parallel()
	boom := errors.New("boom")
	for _, method := range []string{"TrainingLoadDays", "TrainingLoadWorkouts", "FirstCompletedSessionStart"} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()
			st := &fakeStore{fail: map[string]error{method: boom}}
			_, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, time.UTC, "2027-01-17", "2027-01-18", false, false, nil)
			if !errors.Is(err, boom) {
				t.Fatalf("err = %v, want the store's", err)
			}
		})
	}
}

func TestTrainingLoadInputsLookbackWindows(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name            string
		from            string
		includePrevious bool
		wantFirst       string
	}{
		{"the 28-day window", "2027-01-17", false, "2026-12-21"},
		{"one more day for the previous day's target", "2027-01-17", true, "2026-12-20"},
		{"clamped at the first Postgres date", "0001-01-05", false, "0001-01-01"},
		{"clamped when the extra day crosses it", "0001-01-28", true, "0001-01-01"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := &fakeStore{}
			_, first, _, err := TrainingLoadInputs(context.Background(), st, testUser, time.UTC, tc.from, "2027-01-18", tc.includePrevious, false, nil)
			if err != nil {
				t.Fatal(err)
			}
			if first != tc.wantFirst {
				t.Fatalf("first day %s, want %s", first, tc.wantFirst)
			}
			if got := st.loadDaysArgs[0]; got != [2]string{tc.wantFirst, "2027-01-19"} {
				t.Fatalf("days read %v, want %s..2027-01-19 (through the day after the last)", got, tc.wantFirst)
			}
		})
	}
}

func TestTrainingLoadInputsPadsTheWorkoutReadByADayOnEachSideInTheLocalZone(t *testing.T) {
	t.Parallel()
	berlin, err := Location("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	st := &fakeStore{}
	if _, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, berlin, "2027-01-17", "2027-01-18", false, false, nil); err != nil {
		t.Fatal(err)
	}
	got := st.workoutsArgs[0]
	wantStart := time.Date(2026, 12, 20, 0, 0, 0, 0, berlin)
	wantEnd := time.Date(2027, 1, 20, 0, 0, 0, 0, berlin)
	if !got[0].Equal(wantStart) || !got[1].Equal(wantEnd) {
		t.Fatalf("workouts read %s..%s, want %s..%s", got[0], got[1], wantStart, wantEnd)
	}
}

func workout(start time.Time, minutes int, avgHR, rpe *float64) store.TrainingLoadWorkout {
	return store.TrainingLoadWorkout{Workout: model.Workout{
		ID: uuid.New(), Start: start, End: start.Add(time.Duration(minutes) * time.Minute), AvgHR: avgHR, SessionRPE: rpe, Source: "watch",
	}}
}

func TestTrainingLoadInputsDays(t *testing.T) {
	t.Parallel()
	st := &fakeStore{loadDays: []store.TrainingLoadDay{
		{Day: "2027-01-16", TRIMP: 50, HRMin: 40, MuscularTRIMP: 12},
		{Day: "2027-01-17", TRIMP: 30},            // no heart-rate minutes: not a heart-rate day
		{Day: "2027-01-19", TRIMP: 99, HRMin: 60}, // after the last day: read for coverage, not summed
	}}
	inputs, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, time.UTC, "2027-01-17", "2027-01-18", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]scoring.TrainingLoadDay{
		"2027-01-16": {CardioTRIMP: 50, HasHR: true, MuscularTRIMP: 12},
		"2027-01-17": {CardioTRIMP: 30},
	}
	if len(inputs) != len(want) {
		t.Fatalf("inputs = %+v, want %+v", inputs, want)
	}
	for day, w := range want {
		if inputs[day] != w {
			t.Errorf("%s = %+v, want %+v", day, inputs[day], w)
		}
	}
}

func TestTrainingLoadInputsFirstSessionDayIsInTheLocalZone(t *testing.T) {
	t.Parallel()
	auckland, err := Location("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		first *time.Time
		want  string
	}{
		{"no session", nil, ""},
		{"a session", ptr(time.Date(2027, 1, 10, 20, 0, 0, 0, time.UTC)), "2027-01-11"},
	} {
		st := &fakeStore{firstSession: tc.first}
		_, _, got, err := TrainingLoadInputs(context.Background(), st, testUser, auckland, "2027-01-17", "2027-01-18", false, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("%s: first session day %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestTrainingLoadInputsWorkoutRules(t *testing.T) {
	t.Parallel()
	const day = "2027-01-17"
	noon := utcTime(day, 12)
	hr := func(v float64) *float64 { return &v }
	sessionID := uuid.New()

	ratedMinutes := 60.0
	ratedLoad := scoring.RatedWorkoutTRIMP(ratedMinutes, 7, nil)
	if ratedLoad <= 0 {
		t.Fatal("test premise: a rating of 7 for an hour adds load")
	}

	withTRIMP := workout(noon, 45, hr(140), nil)
	withTRIMP.TRIMP = hr(33)
	noTRIMP := workout(noon, 45, hr(140), nil)
	rated := workout(noon, 60, nil, hr(7))
	ratedInvalid := workout(noon, 60, nil, hr(11))
	ratedWithHR := workout(noon, 60, hr(130), hr(7))
	ratedWithHR.TRIMP = hr(20)
	unrated := workout(noon, 60, nil, nil)
	trainSession := workout(noon, 60, hr(140), nil)
	trainSession.SessionID = &sessionID
	trainSource := workout(noon, 60, hr(140), nil)
	trainSource.Source = model.SessionSource
	tooEarly := workout(utcTime("2026-12-01", 12), 60, hr(140), nil)
	tooLate := workout(utcTime("2027-01-19", 12), 60, hr(140), nil)
	covered := workout(noon, 60, hr(140), nil)
	covered.TRIMP = hr(40)

	for _, tc := range []struct {
		name      string
		workouts  []store.TrainingLoadWorkout
		days      []store.TrainingLoadDay
		ratingsOn bool
		want      scoring.TrainingLoadDay
		wantNone  bool
	}{
		{"average heart rate adds its stored trimp", []store.TrainingLoadWorkout{withTRIMP}, nil, false, scoring.TrainingLoadDay{CardioTRIMP: 33, HasHR: true}, false},
		{"not scored yet counts as heart-rate day without load", []store.TrainingLoadWorkout{noTRIMP}, nil, false, scoring.TrainingLoadDay{HasHR: true}, false},
		{"two workouts add up", []store.TrainingLoadWorkout{withTRIMP, withTRIMP}, nil, false, scoring.TrainingLoadDay{CardioTRIMP: 66, HasHR: true}, false},
		{"rating counts when ratings are on", []store.TrainingLoadWorkout{rated}, nil, true, scoring.TrainingLoadDay{RatedTRIMP: ratedLoad, HasRating: true}, false},
		{"rating is ignored when ratings are off", []store.TrainingLoadWorkout{rated}, nil, false, scoring.TrainingLoadDay{}, true},
		{"an invalid rating is ignored", []store.TrainingLoadWorkout{ratedInvalid}, nil, true, scoring.TrainingLoadDay{}, true},
		{"heart rate wins over the rating's load", []store.TrainingLoadWorkout{ratedWithHR}, nil, true, scoring.TrainingLoadDay{CardioTRIMP: 20, HasHR: true, HasRating: true}, false},
		{"no heart rate and no rating adds nothing", []store.TrainingLoadWorkout{unrated}, nil, true, scoring.TrainingLoadDay{}, true},
		{"a strength session's workout adds no cardio", []store.TrainingLoadWorkout{trainSession}, nil, true, scoring.TrainingLoadDay{}, true},
		{"a session-sourced workout adds no cardio", []store.TrainingLoadWorkout{trainSource}, nil, true, scoring.TrainingLoadDay{}, true},
		{"before the window", []store.TrainingLoadWorkout{tooEarly}, nil, true, scoring.TrainingLoadDay{}, true},
		{"after the last day", []store.TrainingLoadWorkout{tooLate}, nil, true, scoring.TrainingLoadDay{}, true},
		{"a rollup that lists the workout already holds its load", []store.TrainingLoadWorkout{covered},
			[]store.TrainingLoadDay{{Day: day, TRIMP: 40, HRMin: 50, HRListed: true, HRWorkouts: []uuid.UUID{covered.ID}}}, true,
			scoring.TrainingLoadDay{CardioTRIMP: 40, HasHR: true}, false},
		{"a rollup from before the list covers the workout by date", []store.TrainingLoadWorkout{covered},
			[]store.TrainingLoadDay{{Day: day, TRIMP: 40, HRMin: 50}}, true,
			scoring.TrainingLoadDay{CardioTRIMP: 40, HasHR: true}, false},
		{"a covered rating adds only the flag", []store.TrainingLoadWorkout{rated},
			[]store.TrainingLoadDay{{Day: day, TRIMP: 40, HRMin: 50, HRListed: true, HRWorkouts: []uuid.UUID{rated.ID}}}, true,
			scoring.TrainingLoadDay{CardioTRIMP: 40, HasHR: true, HasRating: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			st := &fakeStore{workouts: tc.workouts, loadDays: tc.days}
			inputs, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, time.UTC, "2027-01-17", "2027-01-18", false, tc.ratingsOn, nil)
			if err != nil {
				t.Fatal(err)
			}
			got, present := inputs[day]
			if tc.wantNone {
				if present && got != (scoring.TrainingLoadDay{}) {
					t.Fatalf("%s = %+v, want nothing", day, got)
				}
				return
			}
			if got != tc.want {
				t.Fatalf("%s = %+v, want %+v", day, got, tc.want)
			}
		})
	}
}

func TestTrainingLoadInputsWorkoutLocalDateDecidesTheDay(t *testing.T) {
	t.Parallel()
	auckland, err := Location("Pacific/Auckland")
	if err != nil {
		t.Fatal(err)
	}
	// 20:00 UTC on the 17th is 09:00 on the 18th in Auckland.
	late := workout(time.Date(2027, 1, 17, 20, 0, 0, 0, time.UTC), 30, ptr(150.0), nil)
	late.TRIMP = ptr(21.0)
	st := &fakeStore{workouts: []store.TrainingLoadWorkout{late}}
	inputs, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, auckland, "2027-01-17", "2027-01-18", false, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := inputs["2027-01-18"]; got.CardioTRIMP != 21 || !got.HasHR {
		t.Fatalf("2027-01-18 = %+v, want the workout on its local date", got)
	}
	if _, ok := inputs["2027-01-17"]; ok {
		t.Fatalf("the workout counted on its UTC date: %+v", inputs["2027-01-17"])
	}
}

func TestTrainingLoadInputsRatingUsesTheStrainSex(t *testing.T) {
	t.Parallel()
	w := workout(utcTime("2027-01-17", 12), 60, nil, ptr(7.0))
	female, male := "female", "male"
	load := func(sex *string) float64 {
		st := &fakeStore{workouts: []store.TrainingLoadWorkout{w}}
		inputs, _, _, err := TrainingLoadInputs(context.Background(), st, testUser, time.UTC, "2027-01-17", "2027-01-18", false, true, sex)
		if err != nil {
			t.Fatal(err)
		}
		return inputs["2027-01-17"].RatedTRIMP
	}
	if got, want := load(&female), scoring.RatedWorkoutTRIMP(60, 7, &female); got != want {
		t.Fatalf("female load %v, want %v", got, want)
	}
	if got, want := load(&male), scoring.RatedWorkoutTRIMP(60, 7, &male); got != want {
		t.Fatalf("male load %v, want %v", got, want)
	}
}
