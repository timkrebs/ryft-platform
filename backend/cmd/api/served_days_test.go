package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestDateRangeAtSkippedMidnight(t *testing.T) {
	loc, now := boundaryClock(t, "America/Santiago", "2026-10-05T00:30:00-03:00")
	for _, c := range []struct{ query, from, to string }{
		{"", "2026-09-06", "2026-10-05"},
		// The default from stays today − 29, whatever the to.
		{"?to=2026-09-06", "2026-09-06", "2026-09-06"},
		{"?to=2026-10-04", "2026-09-06", "2026-10-04"},
	} {
		from, to, err := dateRangeAt(httptest.NewRequest(http.MethodGet, "/v1/days"+c.query, nil), now.In(loc))
		if err != nil || from != c.from || to != c.to {
			t.Errorf("%s: got %s to %s (%v), want %s to %s", c.query, from, to, err, c.from, c.to)
		}
	}
}

func TestEndDaySkippedMidnight(t *testing.T) {
	loc, _ := boundaryClock(t, "America/Santiago", "2026-09-06T01:30:00-03:00")
	end, err := endDay(httptest.NewRequest(http.MethodGet, "/v1/sleep/range?to=2026-09-06", nil), loc)
	if err != nil || end.Format(dayLayout) != "2026-09-06" || end.AddDate(0, 0, -6).Format(dayLayout) != "2026-08-31" {
		t.Fatalf("week ending %v (%v), want 2026-08-31 to 2026-09-06", end, err)
	}
}

func TestTodayInSkippedMidnight(t *testing.T) {
	loc, now := boundaryClock(t, "America/Santiago", "2026-09-06T01:30:00-03:00")
	if got := todayIn(now, loc).Format(dayLayout); got != "2026-09-06" {
		t.Fatalf("today = %s, want 2026-09-06", got)
	}
}

func TestServedListsSkippedMidnight(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	st := store.New(pool)
	u, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	u, err = st.UpdateUser(ctx, u.ID, model.UserPatch{TZ: ptr("America/Santiago")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	h := &handler{st: st}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/days/{day}", h.day)
	mux.HandleFunc("GET /v1/workouts", h.workouts)
	mux.HandleFunc("GET /v1/sessions", h.sessions)
	get := func(t *testing.T, path string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, asUser(httptest.NewRequest(http.MethodGet, path, nil), u))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	for _, wall := range []string{"2026-09-05T23:30:00-04:00", "2026-09-06T01:30:00-03:00"} {
		loc, start := boundaryClock(t, "America/Santiago", wall)
		day := start.In(loc).Format(dayLayout)
		workout, session := uuid.New(), uuid.New()
		if _, err := st.UpsertWorkouts(ctx, u.ID, []model.Workout{{ID: workout, Start: start, End: start.Add(time.Minute), Activity: "running", Source: "Watch"}}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.SaveSession(ctx, u.ID, model.Session{ID: session, StartedAt: start, Status: model.SessionInProgress}); err != nil {
			t.Fatal(err)
		}
		defer func() {
			query := fmt.Sprintf("?from=%s&to=%s", day, day)
			t.Run("workouts/"+day, func(t *testing.T) {
				var rows []model.Workout
				get(t, "/v1/workouts"+query, &rows)
				if len(rows) != 1 || rows[0].ID != workout {
					t.Fatalf("got %+v, want the workout at %s", rows, wall)
				}
			})
			t.Run("sessions/"+day, func(t *testing.T) {
				var rows []model.SessionSummary
				get(t, "/v1/sessions"+query, &rows)
				if len(rows) != 1 || rows[0].ID != session {
					t.Fatalf("got %+v, want the session at %s", rows, wall)
				}
			})
			t.Run("day/"+day, func(t *testing.T) {
				var row model.DayDetail
				get(t, "/v1/days/"+day, &row)
				if row.Score.Day != day || len(row.Workouts) != 1 || row.Workouts[0].ID != workout {
					t.Fatalf("day %s, workouts %+v, want the workout at %s", row.Score.Day, row.Workouts, wall)
				}
			})
		}()
	}
}

// The Strain breakdown lists the sessions behind its stored muscular load: scoring's day (midnight as
// time.ParseInLocation answers it, 23:00 the evening before in Santiago on 2026-09-06), not the served civil
// day (the architect's review of #308, finding 2). A session at 23:30 on 09-05 feeds the stored 09-06 load.
func TestDayStrainSessionsScoringWindow(t *testing.T) {
	rig := newRecoveryRig(t)
	user := rig.user()
	ctx := context.Background()
	if _, err := rig.pool.Exec(ctx, `UPDATE users SET tz='America/Santiago' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	_, start := boundaryClock(t, "America/Santiago", "2026-09-05T23:30:00-04:00")
	session := uuid.New()
	if _, err := rig.st.SaveSession(ctx, user, model.Session{ID: session, StartedAt: start, Status: model.SessionInProgress}); err != nil {
		t.Fatal(err)
	}
	if err := rig.st.CompleteSession(ctx, user, session, store.Completion{EndedAt: start.Add(45 * time.Minute), MuscularTRIMP: 40}); err != nil {
		t.Fatal(err)
	}
	trimp := 40.0
	row := model.DailyScore{Day: "2026-09-06", State: model.StateCalibrating, ModelVersion: ptr(scoring.ModelVersion)}
	if _, err := rig.st.UpsertDailyScore(ctx, user, store.ScoreRow{DailyScore: row, Load: store.DayLoad{MuscularTRIMP: &trimp}}); err != nil {
		t.Fatal(err)
	}
	var out model.DayDetail
	rig.call(user, http.MethodGet, "/v1/days/2026-09-06", nil, http.StatusOK, &out)
	if out.Strain == nil || len(out.Strain.Sessions) != 1 || out.Strain.Sessions[0].ID != session {
		t.Fatalf("strain %+v, want the 23:30 session behind the stored muscular load", out.Strain)
	}
}

func TestVO2TilesSkippedMidnight(t *testing.T) {
	ctx := context.Background()
	st := store.New(testPool(t))
	u, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	u.Consent = grantConsentTo(t, st, u.ID, "2026-11-28")
	row := model.DailyScore{Day: "2026-08-30", State: model.StateCalibrating, ModelVersion: ptr(scoring.ModelVersion)}
	if _, err := st.UpsertDailyScore(ctx, u.ID, store.ScoreRow{DailyScore: row, ActiveGrant: u.Consent}); err != nil {
		t.Fatal(err)
	}
	loc, first := boundaryClock(t, "America/Santiago", "2026-09-05T23:30:00-04:00")
	_, last := boundaryClock(t, "America/Santiago", "2026-09-06T23:30:00-03:00")
	_, earlier := boundaryClock(t, "America/Santiago", "2026-08-30T12:00:00-04:00")
	for i, at := range []time.Time{earlier, first, last} {
		s := model.Sample{Type: model.SampleVO2Max, Start: at, End: at, Value: 30 + 5*float64(i), Unit: "ml/kg/min", Source: "Watch"}
		if _, err := st.UpsertSamples(ctx, u.ID, []model.Sample{s}); err != nil {
			t.Fatal(err)
		}
	}
	h := &handler{st: st}
	r := asUser(httptest.NewRequest(http.MethodGet, "/v1/days", nil), u)
	rows := []model.DailyScore{{Day: "2026-09-05"}, {Day: "2026-09-06"}}
	if err := h.withFitnessTiles(r, loc, rows); err != nil {
		t.Fatal(err)
	}
	for i, want := range []float64{35, 40} {
		if got := rows[i].VO2Max; got == nil || *got != want {
			t.Errorf("%s: VO₂ max = %v, want %g", rows[i].Day, got, want)
		}
	}
	if got := rows[1].VO2MaxDelta7D; got == nil || *got != 10 {
		t.Errorf("VO₂ delta = %v, want 10", got)
	}
}

func TestSleepPlannerHistoryEndSkippedMidnight(t *testing.T) {
	loc, now := boundaryClock(t, "America/Santiago", "2026-09-05T23:30:00-04:00")
	if got := coach.SleepPlanHistoryEnd(now.In(loc)); got != "2026-09-06" {
		t.Fatalf("exclusive history end = %s, want 2026-09-06", got)
	}
}
