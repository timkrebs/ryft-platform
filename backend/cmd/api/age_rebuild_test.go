package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// RFT-186 (the architect's review of #306), through the route and the real store: 26 consecutive stored weeks, the
// check-in of the oldest week's Sunday deleted. That erases the 13 windows that hold it, and the 13 newer stored rows
// used to keep the read's range past them for good, although the daily data is sufficient. The next read must
// rebuild all 13, and the save that does clears the marker the delete left.
func TestAgeCheckinDeleteOnTheOldestWeeksSundayIsRebuilt(t *testing.T) {
	pool := testPool(t)
	ctx := t.Context()
	db := store.New(pool)
	user := uuid.New()
	current, err := db.EnsureUser(ctx, store.Identity{ID: user})
	if err != nil {
		t.Fatal(err)
	}
	adult := 1990
	if _, err := db.UpdateUser(ctx, user, model.UserPatch{BirthYear: &adult}, ptr(190)); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantConsent(ctx, user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.PutFlag(ctx, model.FeatureFlag{Key: model.FlagRyftAge, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	if current, _, err = db.GetUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	current.TZ = "UTC"
	h := &handler{st: db, log: logx.NewWriter(&lockedBuffer{}, "api", slog.LevelDebug), beta: config.Beta{Consent: config.ModeOff},
		agePolicyNames: model.NamesProfileBody, profilePolicyNames: func(string) bool { return false }}

	// The oldest of 26 weeks reads 90 days before its Sunday; one more day than that is slack.
	for i := range 7*25 + 92 {
		day := ageTestSunday.AddDate(0, 0, -i)
		d := ageTestDay(day)
		if _, err := pool.Exec(ctx, `INSERT INTO daily_scores
			(user_id,day,steps,rhr,sleep_actual_min,sleep_start,sleep_end,model_version,details)
			VALUES ($1,$2::date,$3,$4,$5,$6,$7,$8,'{"heart_zone_minutes":39,"hr_minutes_awake":340,"hr_minutes":730}')`,
			user, day.Format(time.DateOnly), d.Steps, d.RestingHR, d.Night.Minutes, d.Night.Start, d.Night.End, scoring.ModelVersion); err != nil {
			t.Fatal(err)
		}
	}
	get := func(now time.Time) model.RyftAge {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, agePath, nil)
		req = req.WithContext(auth.WithUser(req.Context(), current))
		out := httptest.NewRecorder()
		h.getAgeAt(out, req, now)
		var got model.RyftAge
		if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &got) != nil {
			t.Fatalf("GET %s at %s: %d %s", agePath, now.Format(time.DateOnly), out.Code, out.Body)
		}
		return got
	}
	stored := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}

	// A week of reads at a time: the first stores 12 weeks, every later one adds the week that closed since.
	now := ageTestSunday.AddDate(0, 0, 1)
	for k := 14; k >= 0; k-- {
		get(now.AddDate(0, 0, -7*k))
	}
	if n := stored(); n != 26 {
		t.Fatalf("setup: %d stored weeks, want 26", n)
	}

	wake := ageTestSunday.AddDate(0, 0, -7*25)
	day := wake.Format(time.DateOnly)
	if _, err := pool.Exec(ctx, `INSERT INTO recovery_checkins
		(user_id,wake_date,bedtime,wake_time,tz_offset_sec,perceived_sleep_quality,perceived_freshness,
		 soreness,sleep_duration_min,recovery_score,components,model_version)
		VALUES ($1,$2::date,$3,$4,0,6,6,false,480,65,'{}',$5)`,
		user, day, wake.Add(-2*time.Hour), wake.Add(6*time.Hour), scoring.ModelVersion); err != nil {
		t.Fatal(err)
	}
	noScore := func(store.CheckinFacts) store.CheckinResult { return store.CheckinResult{} }
	if err := db.DeleteCheckin(ctx, user, day, now, noScore); err != nil {
		t.Fatal(err)
	}
	if n := stored(); n != 13 {
		t.Fatalf("the delete left %d weeks, want 13", n)
	}

	got := get(now)
	if n := stored(); n != 26 || len(got.History) != 26 {
		t.Errorf("after the next read: %d stored weeks, %d in the history; want 26 and 26", n, len(got.History))
	}
	if len(got.History) > 0 && got.History[len(got.History)-1].WeekEnd != day {
		t.Errorf("the oldest week served is %s, want the rebuilt %s", got.History[len(got.History)-1].WeekEnd, day)
	}
	var marker *string
	if err := pool.QueryRow(ctx, `SELECT age_rebuild_from::text FROM users WHERE id=$1`, user).Scan(&marker); err != nil || marker != nil {
		t.Errorf("rebuild marker after the rebuild: %v %v, want none", marker, err)
	}
}
