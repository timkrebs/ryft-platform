package main

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// The same two cases without a database (the PostgreSQL ones below skip locally): ageResponse alone.
func TestAgeResponseDefersTheLiveAgeWhileYesterdaysWindowIsUnrescored(t *testing.T) {
	end := ageTestSunday.AddDate(0, 0, 2)
	user := model.User{ID: uuid.New(), BirthYear: ptr(1990)}
	snapshotWith := func(unrescored time.Time) store.AgeSnapshot {
		s := store.AgeSnapshot{Oldest: ageTestSunday.AddDate(0, 0, -77), Unrescored: map[string]bool{unrescored.Format(time.DateOnly): true},
			Inputs: ryftage.Inputs{Profile: ryftage.Profile{BirthYear: *user.BirthYear}, Days: map[string]ryftage.Day{}}}
		for i := range 12*7 + ryftage.WindowDays {
			day := end.AddDate(0, 0, -i)
			s.Days[day.Format(time.DateOnly)] = ageTestDay(day)
		}
		return s
	}

	// Every window holds the day: no week is computed or saved, the headline has no age and no window.
	mixed := snapshotWith(ageTestSunday.AddDate(0, 0, -80))
	got, save, err := ageResponse(user, mixed, end, end.AddDate(0, 0, 1))
	if err != nil || len(save.Weeks) != 0 || len(save.Delete) != 0 || save.ClearRebuild {
		t.Fatalf("err=%v weeks=%d delete=%v: want nothing saved", err, len(save.Weeks), save.Delete)
	}
	if got.Status != "locked" || got.Age != nil || got.Window != nil || got.Locked == nil ||
		got.Locked.Reason != "not_enough_data" || got.Locked.Progress != nil {
		t.Errorf("headline %+v; want locked not_enough_data without a window or progress", got)
	}

	// Only yesterday's window holds it: the 12 weeks are computed, the headline is still deferred, and with the newest
	// week committed it is served from that week.
	after := snapshotWith(ageTestSunday.AddDate(0, 0, 1))
	got, save, err = ageResponse(user, after, end, end.AddDate(0, 0, 1))
	if err != nil || len(save.Weeks) != 12 || got.Age != nil || got.Window != nil || got.Locked == nil {
		t.Fatalf("err=%v weeks=%d headline %+v; want 12 weeks and a deferred headline", err, len(save.Weeks), got)
	}
	held := ageWithCommittedHistory(got, save.Weeks[:1], after, end)
	if save.Weeks[0].WeekEnd != ageTestSunday.Format(time.DateOnly) || held.Locked != nil || held.Age == nil ||
		held.Window != nil || len(held.Options) != 0 {
		t.Errorf("held headline %+v; want the newest stored week's age and no live fields", held)
	}
}

// setDayModel gives one day row of the route's user the model version that scored it.
func (r *ageRebuildRoute) setDayModel(t *testing.T, day time.Time, version string) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), `UPDATE daily_scores SET model_version=$3 WHERE user_id=$1 AND day=$2::date`,
		r.user, day.Format(time.DateOnly), version); err != nil {
		t.Fatal(err)
	}
}

// addDay writes a current-model day row like the ones newAgeRebuildRoute seeds (they end on ageTestSunday).
func (r *ageRebuildRoute) addDay(t *testing.T, day time.Time) {
	t.Helper()
	d := ageTestDay(day)
	if _, err := r.pool.Exec(t.Context(), `INSERT INTO daily_scores
		(user_id,day,steps,rhr,sleep_actual_min,sleep_start,sleep_end,model_version,details)
		VALUES ($1,$2::date,$3,$4,$5,$6,$7,$8,'{"heart_zone_minutes":39,"hr_minutes_awake":340,"hr_minutes":730}')`,
		r.user, day.Format(time.DateOnly), d.Steps, d.RestingHR, d.Night.Minutes, d.Night.Start, d.Night.End, scoring.ModelVersion); err != nil {
		t.Fatal(err)
	}
}

// R2-2 (Codex #311 r2): a rescore scores oldest first, so for a while the newest days are still rows of an older model.
// A week that was never stored must not be computed from such a window, and the headline must not be derived from it:
// the first read during the rescore used to save up to 12 weeks (and serve a live age) from mixed rows.
func TestAgeFirstReadDuringAPartialRescoreSavesNothing(t *testing.T) {
	r := newAgeRebuildRoute(t)
	// 80 days before the newest closed week's Sunday: in the 91-day window of each of the 12 weeks a first read
	// evaluates (Sunday-77 .. Sunday), so none of them is rescored.
	r.setDayModel(t, ageTestSunday.AddDate(0, 0, -80), "2026.11.1")

	got := r.get(t, r.now)
	if n := r.stored(t); n != 0 {
		t.Errorf("%d weeks stored from windows that hold an unrescored day, want 0", n)
	}
	if got.Status != "locked" || got.Age != nil || got.Locked == nil || got.Locked.Reason != "not_enough_data" {
		t.Errorf("headline status=%s age=%v locked=%+v; want locked not_enough_data and no age", got.Status, got.Age, got.Locked)
	}
	if got.Window != nil || (got.Locked != nil && got.Locked.Progress != nil) {
		t.Errorf("window=%+v progress=%+v; want none derived from the mixed rows", got.Window, got.Locked)
	}
	if len(got.History) != 0 {
		t.Errorf("history has %d weeks, want 0", len(got.History))
	}

	// The rescore reaches the day: the next read stores the 12 weeks and answers live.
	r.setDayModel(t, ageTestSunday.AddDate(0, 0, -80), scoring.ModelVersion)
	got = r.get(t, r.now)
	if n := r.stored(t); n != 12 || got.Age == nil || got.Window == nil || len(got.History) != 12 {
		t.Errorf("after the rescore: %d stored, age=%v, window=%v, %d in the history; want 12, a live age and 12",
			n, got.Age, got.Window, len(got.History))
	}
}

// R2-2: the unrescored day lies after the newest closed week, so only yesterday's window is mixed. The stored week's own
// window is rescored and stays as it is; the headline is that week, in the held shape, and nothing is derived live.
func TestAgeUnrescoredDaysAfterTheLastClosedWeekHoldTheHeadline(t *testing.T) {
	r := newAgeRebuildRoute(t)
	r.get(t, r.now) // stores the 12 weeks ending on or before ageTestSunday
	if n := r.stored(t); n != 12 {
		t.Fatalf("setup: %d stored weeks, want 12", n)
	}
	for i := 1; i <= 2; i++ {
		r.addDay(t, ageTestSunday.AddDate(0, 0, i))
	}
	r.setDayModel(t, ageTestSunday.AddDate(0, 0, 1), "2026.11.1")

	// Wednesday: yesterday is Tuesday, the newest closed week still ends on ageTestSunday.
	got := r.get(t, ageTestSunday.AddDate(0, 0, 3))
	if n := r.stored(t); n != 12 {
		t.Errorf("%d stored weeks, want the 12 untouched", n)
	}
	if len(got.History) != 12 {
		t.Fatalf("history has %d weeks, want 12", len(got.History))
	}
	week := got.History[0]
	if week.WeekEnd != ageTestSunday.Format(time.DateOnly) {
		t.Fatalf("newest history week ends %s, want %s", week.WeekEnd, ageTestSunday.Format(time.DateOnly))
	}
	if got.Locked != nil || got.Age == nil || *got.Age != week.Age || got.Status != week.Status ||
		got.ModelVersion == nil || *got.ModelVersion != week.ModelVersion {
		t.Errorf("headline status=%s age=%v locked=%+v; want the stored week's status and age", got.Status, got.Age, got.Locked)
	}
	if got.Window != nil || got.Trend != nil || len(got.Options) != 0 {
		t.Errorf("window=%v trend=%v options=%d; want none of the live fields while held", got.Window, got.Trend, len(got.Options))
	}
}
