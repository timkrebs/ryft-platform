package main

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

// ageRebuildRoute is the route over the real store for an adult with consent and the flag, and sufficient daily rows
// for 26 weeks ending on ageTestSunday (the oldest week reads 90 days before its Sunday; one more day than that is
// slack).
type ageRebuildRoute struct {
	pool    *pgxpool.Pool
	db      *store.Store
	user    uuid.UUID
	current model.User
	h       *handler
	now     time.Time // the Monday after ageTestSunday
}

func newAgeRebuildRoute(t *testing.T) *ageRebuildRoute {
	t.Helper()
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
	r := &ageRebuildRoute{pool: pool, db: db, user: user, current: current, now: ageTestSunday.AddDate(0, 0, 1),
		h: &handler{st: db, log: logx.NewWriter(&lockedBuffer{}, "api", slog.LevelDebug), beta: config.Beta{Consent: config.ModeOff},
			agePolicyNames: model.NamesProfileBody, profilePolicyNames: func(string) bool { return false }}}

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
	return r
}

func (r *ageRebuildRoute) get(t *testing.T, now time.Time) model.RyftAge {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, agePath, nil)
	req = req.WithContext(auth.WithUser(req.Context(), r.current))
	out := httptest.NewRecorder()
	r.h.getAgeAt(out, req, now)
	var got model.RyftAge
	if out.Code != http.StatusOK || json.Unmarshal(out.Body.Bytes(), &got) != nil {
		t.Fatalf("GET %s at %s: %d %s", agePath, now.Format(time.DateOnly), out.Code, out.Body)
	}
	return got
}

func (r *ageRebuildRoute) stored(t *testing.T) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(t.Context(), `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, r.user).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (r *ageRebuildRoute) marker(t *testing.T) *string {
	t.Helper()
	var marker *string
	if err := r.pool.QueryRow(t.Context(), `SELECT age_rebuild_from::text FROM users WHERE id=$1`, r.user).Scan(&marker); err != nil {
		t.Fatal(err)
	}
	return marker
}

// store26Weeks reads a week at a time: the first stores 12 weeks, every later one adds the week that closed since.
func (r *ageRebuildRoute) store26Weeks(t *testing.T) {
	t.Helper()
	for k := 14; k >= 0; k-- {
		r.get(t, r.now.AddDate(0, 0, -7*k))
	}
	if n := r.stored(t); n != 26 {
		t.Fatalf("setup: %d stored weeks, want 26", n)
	}
}

// deleteOldestSundaysCheckin writes and deletes the check-in of the oldest stored week's Sunday: the 13 windows that
// hold it are erased and the marker names that week. It returns the date.
func (r *ageRebuildRoute) deleteOldestSundaysCheckin(t *testing.T) string {
	t.Helper()
	wake := ageTestSunday.AddDate(0, 0, -7*25)
	day := wake.Format(time.DateOnly)
	if _, err := r.pool.Exec(t.Context(), `INSERT INTO recovery_checkins
		(user_id,wake_date,bedtime,wake_time,tz_offset_sec,perceived_sleep_quality,perceived_freshness,
		 soreness,sleep_duration_min,recovery_score,components,model_version)
		VALUES ($1,$2::date,$3,$4,0,6,6,false,480,65,'{}',$5)`,
		r.user, day, wake.Add(-2*time.Hour), wake.Add(6*time.Hour), scoring.ModelVersion); err != nil {
		t.Fatal(err)
	}
	noScore := func(store.CheckinFacts) store.CheckinResult { return store.CheckinResult{} }
	if err := r.db.DeleteCheckin(t.Context(), r.user, day, r.now, noScore); err != nil {
		t.Fatal(err)
	}
	if n := r.stored(t); n != 13 {
		t.Fatalf("the delete left %d weeks, want 13", n)
	}
	return day
}

// RFT-186 (the architect's review of #306), through the route and the real store: 26 consecutive stored weeks, the
// check-in of the oldest week's Sunday deleted. That erases the 13 windows that hold it, and the 13 newer stored rows
// used to keep the read's range past them for good, although the daily data is sufficient. The next read must
// rebuild all 13, and the save that does clears the marker the delete left.
func TestAgeCheckinDeleteOnTheOldestWeeksSundayIsRebuilt(t *testing.T) {
	r := newAgeRebuildRoute(t)
	r.store26Weeks(t)
	day := r.deleteOldestSundaysCheckin(t)

	got := r.get(t, r.now)
	if n := r.stored(t); n != 26 || len(got.History) != 26 {
		t.Errorf("after the next read: %d stored weeks, %d in the history; want 26 and 26", n, len(got.History))
	}
	if len(got.History) > 0 && got.History[len(got.History)-1].WeekEnd != day {
		t.Errorf("the oldest week served is %s, want the rebuilt %s", got.History[len(got.History)-1].WeekEnd, day)
	}
	if marker := r.marker(t); marker != nil {
		t.Errorf("rebuild marker after the rebuild: %v, want none", *marker)
	}
}

// RFT-186 (review): a rebuild that meets a window holding a day row scored before ryftage.FirstZoneModel (2026.12.3)
// evaluates it on inputs that read as missing: the week may come back with no age and is not written. The save must
// then leave the marker, or the rescore that fixes those days finds the range ending at the oldest stored row and the
// erased weeks stay gone. Delete, read while a window day is from an older model (marker kept), rescore the day, read
// (the weeks are rebuilt and the marker cleared).
func TestAgeRebuildMarkerStaysWhileAWindowDayAwaitsItsRescore(t *testing.T) {
	r := newAgeRebuildRoute(t)
	r.store26Weeks(t)
	day := r.deleteOldestSundaysCheckin(t)

	// Ten days before the oldest erased week's Sunday: in the windows of its first 12 weeks, in no stored one.
	old := ageTestSunday.AddDate(0, 0, -7*25-10).Format(time.DateOnly)
	if _, err := r.pool.Exec(t.Context(), `UPDATE daily_scores SET model_version='2026.11.1' WHERE user_id=$1 AND day=$2::date`,
		r.user, old); err != nil {
		t.Fatal(err)
	}
	r.get(t, r.now)
	marker := r.marker(t)
	if marker == nil || *marker != day {
		t.Fatalf("rebuild marker while a window day awaits its rescore: %v, want %s", marker, day)
	}

	// The rescore.
	if _, err := r.pool.Exec(t.Context(), `UPDATE daily_scores SET model_version=$3 WHERE user_id=$1 AND day=$2::date`,
		r.user, old, scoring.ModelVersion); err != nil {
		t.Fatal(err)
	}
	got := r.get(t, r.now)
	if n := r.stored(t); n != 26 || len(got.History) != 26 {
		t.Errorf("after the rescore and the next read: %d stored weeks, %d in the history; want 26 and 26", n, len(got.History))
	}
	if marker := r.marker(t); marker != nil {
		t.Errorf("rebuild marker after the rebuild: %v, want none", *marker)
	}
}
