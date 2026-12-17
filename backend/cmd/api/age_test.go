package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

const agePath = "/v1/age"

var ageTestSunday = time.Date(2026, 9, 13, 0, 0, 0, 0, time.UTC)

func ageTestDay(day time.Time) ryftage.Day {
	return ryftage.Day{
		Steps: 7427, RestingHR: ptr(68.9), ZoneMinutes: ptr(39), AwakeHR: 340, AllHR: 730,
		Night: &ryftage.Night{Minutes: 391, Start: day.Add(-time.Hour), End: day.Add(6 * time.Hour)},
	}
}

func TestAgeLiveAndHistoryDueWeeks(t *testing.T) {
	end := ageTestSunday.AddDate(0, 0, 2)
	user := model.User{ID: uuid.New(), BirthYear: ptr(1990)}
	snapshot := store.AgeSnapshot{Oldest: ageTestSunday.AddDate(0, 0, -77), Inputs: ryftage.Inputs{
		Profile: ryftage.Profile{BirthYear: *user.BirthYear}, Days: map[string]ryftage.Day{},
	}}
	for i := range 12*7 + ryftage.WindowDays {
		day := end.AddDate(0, 0, -i)
		snapshot.Days[day.Format(time.DateOnly)] = ageTestDay(day)
	}
	for i := range 2 {
		key := end.AddDate(0, 0, -i).Format(time.DateOnly)
		changed := snapshot.Days[key]
		changed.Steps = 15000
		snapshot.Days[key] = changed
	}
	now := end.AddDate(0, 0, 1)
	headline, first, err := ageResponse(user, snapshot, end, now)
	if err != nil || len(first.Weeks) != 12 || len(headline.History) != 12 || headline.Window.To == headline.History[0].WeekEnd ||
		*headline.Components[1].Value == *headline.History[0].Components[1].Value {
		t.Fatalf("expected 12 Sundays and a different live headline: %v", err)
	}

	snapshot.Weeks = first.Weeks
	repeat, again, err := ageResponse(user, snapshot, end, now.Add(time.Hour))
	if err != nil || len(again.Weeks)+len(again.Delete) != 0 ||
		!repeat.History[0].ComputedAt.Equal(headline.History[0].ComputedAt) {
		t.Fatalf("repeated read changed history: %v", err)
	}

	// A profile that changed without a PATCH (a HealthKit weight, sync.fitness_types, the body consent) leaves the
	// digest alone but changes the fitness component: every week is due again, and then none.
	profile := snapshot.Profile
	snapshot.Profile.BodyConsent, snapshot.Profile.Sex, snapshot.Profile.WeightKG = true, "female", ptr(70.0)
	_, refit, err := ageResponse(user, snapshot, end, now)
	if err != nil || len(refit.Weeks) != 12 {
		t.Fatalf("a changed fitness component did not make the weeks due: %v %d", err, len(refit.Weeks))
	}
	snapshot.Profile = profile

	key := ageTestSunday.Format(time.DateOnly)
	changed := snapshot.Days[key]
	changed.Steps++
	snapshot.Days[key] = changed
	_, late, err := ageResponse(user, snapshot, end, now)
	if err != nil || len(late.Weeks) != 1 || late.Weeks[0].WeekEnd != key {
		t.Fatalf("late data did not affect just its windows: %v", err)
	}
	snapshot.Days[key] = ageTestDay(ageTestSunday)
	for i := range snapshot.Weeks {
		snapshot.Weeks[i].ModelVersion = "2026.11.1"
	}
	_, bumped, err := ageResponse(user, snapshot, end, now)
	if err != nil || len(bumped.Weeks) != 12 {
		t.Fatalf("version mismatch did not recompute the weeks: %v", err)
	}

	monday, _, err := ageResponse(user, snapshot, ageTestSunday, ageTestSunday.AddDate(0, 0, 1))
	if err != nil || monday.Window.To != monday.History[0].WeekEnd || *monday.Age != monday.History[0].Age ||
		*monday.Interval != *monday.History[0].Interval {
		t.Fatalf("Monday history and headline must coincide: %v", err)
	}
}

// D336: a weekly row needs year(week_end) − birth_year ≥ 19, whatever the headline's year. Born 2008, a week ending
// in 2026 is out (18) and one ending in 2027 is in (19); a stored row of a week that now fails the rule is deleted.
func TestAgeHistoryAppliesTheAdultRuleByWeekYear(t *testing.T) {
	end := time.Date(2027, 1, 25, 0, 0, 0, 0, time.UTC) // a Monday: the last closed week ends on Sunday 24 January
	user := model.User{ID: uuid.New(), BirthYear: ptr(2008)}
	last := ryftage.ClosedWeek(end)
	snapshot := store.AgeSnapshot{Oldest: last.AddDate(0, 0, -77), Inputs: ryftage.Inputs{
		Profile: ryftage.Profile{BirthYear: *user.BirthYear}, Days: map[string]ryftage.Day{},
	}}
	for i := range 12*7 + ryftage.WindowDays + 7 {
		day := end.AddDate(0, 0, -i)
		snapshot.Days[day.Format(time.DateOnly)] = ageTestDay(day)
	}
	stale := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
	snapshot.Weeks = []store.AgeWeekRow{{RyftAgeWeek: model.RyftAgeWeek{WeekEnd: stale}}}
	out, save, err := ageResponse(user, snapshot, end, end.AddDate(0, 0, 1))
	if err != nil || len(out.History) != 4 || len(save.Weeks) != 4 {
		t.Fatalf("expected the four 2027 weeks only: %v %d", err, len(out.History))
	}
	for _, week := range out.History {
		if !strings.HasPrefix(week.WeekEnd, "2027-") {
			t.Fatal("a week of the year the account turned 18 was computed")
		}
	}
	if len(save.Delete) != 1 || save.Delete[0] != stale {
		t.Fatalf("a stored week that fails the rule must be deleted: %v", save.Delete)
	}
}

func TestAgeHistoryRetainsAtMost52ClosedWeeks(t *testing.T) {
	end := ageTestSunday.AddDate(0, 0, 6)
	last := ryftage.ClosedWeek(end)
	oldest := last.AddDate(0, 0, -7*51)
	user := model.User{ID: uuid.New(), BirthYear: ptr(1990)}
	snapshot := store.AgeSnapshot{Oldest: oldest, Prune: true, Inputs: ryftage.Inputs{
		Profile: ryftage.Profile{BirthYear: *user.BirthYear}, Days: map[string]ryftage.Day{},
	}}
	for i := range 454 {
		d := end.AddDate(0, 0, -i)
		snapshot.Days[d.Format(time.DateOnly)] = ageTestDay(d)
	}
	out, save, err := ageResponse(user, snapshot, end, end.AddDate(0, 0, 1))
	if err != nil || len(out.History) != 52 || save.KeepFrom != oldest.Format(time.DateOnly) ||
		out.History[51].WeekEnd != save.KeepFrom || out.History[0].WeekEnd != last.Format(time.DateOnly) {
		t.Fatalf("unexpected 52-week boundary: %v", err)
	}
}

// D339: a stored week is neither rewritten nor deleted while its 91-day window still holds a day row scored before
// the input model (admitAgeDay drops such a day's resting HR, zone minutes and night, so the week would lock and be
// deleted). It is served as stored; weeks whose windows are fully rescored are re-evaluated as usual.
func TestAgeKeepsStoredWeeksUntilTheirWindowIsRescored(t *testing.T) {
	end := ageTestSunday.AddDate(0, 0, 6)
	last := ryftage.ClosedWeek(end)
	oldest := last.AddDate(0, 0, -7*(ryftage.HistoryWeeks-1))
	user := model.User{ID: uuid.New(), BirthYear: ptr(1990)}
	now := end.AddDate(0, 0, 1)

	// 455 dates of day rows, the oldest week's window start included; the first rescored date is the oldest one
	// that a rescore of the newest `rescored` dates has reached.
	snapshotWith := func(weeks []store.AgeWeekRow, rescored int) store.AgeSnapshot {
		s := store.AgeSnapshot{Oldest: oldest, Weeks: weeks, Unrescored: map[string]bool{}, Inputs: ryftage.Inputs{
			Profile: ryftage.Profile{BirthYear: *user.BirthYear}, Days: map[string]ryftage.Day{},
		}}
		for i := range ryftage.RescoreDays {
			day := end.AddDate(0, 0, -i)
			key := day.Format(time.DateOnly)
			if i < rescored {
				s.Days[key] = ageTestDay(day)
				continue
			}
			s.Days[key] = ryftage.Day{Steps: 7427} // what admitAgeDay leaves of a day scored by an older model
			s.Unrescored[key] = true
		}
		return s
	}

	_, first, err := ageResponse(user, snapshotWith(nil, ryftage.RescoreDays), end, now)
	if err != nil || len(first.Weeks) != ryftage.HistoryWeeks {
		t.Fatalf("setup: %d weeks, %v", len(first.Weeks), err)
	}
	stored := make([]store.AgeWeekRow, len(first.Weeks))
	for i, row := range first.Weeks {
		row.ModelVersion = "2026.11.1" // the previous model: due once the window is rescored
		stored[i] = row
	}

	t.Run("nothing rescored", func(t *testing.T) {
		out, save, err := ageResponse(user, snapshotWith(stored, 0), end, now)
		if err != nil || len(save.Delete) != 0 || len(save.Weeks) != 0 || len(out.History) != ryftage.HistoryWeeks {
			t.Fatalf("delete=%v rewritten=%d history=%d err=%v; want the 52 stored weeks served untouched",
				save.Delete, len(save.Weeks), len(out.History), err)
		}
		for i, week := range out.History {
			if week.WeekEnd != stored[i].WeekEnd {
				t.Fatalf("history[%d] = %s, want the stored %s", i, week.WeekEnd, stored[i].WeekEnd)
			}
		}
	})

	t.Run("a partial rescore", func(t *testing.T) {
		const rescored = 200
		want := map[string]bool{}
		for _, row := range stored {
			week, _ := time.Parse(time.DateOnly, row.WeekEnd)
			// The window [week-90, week] is rescored when its first date is among the newest 200 dates.
			if int(end.Sub(week.AddDate(0, 0, -(ryftage.WindowDays-1)))/(24*time.Hour)) < rescored {
				want[row.WeekEnd] = true
			}
		}
		if len(want) == 0 || len(want) == ryftage.HistoryWeeks {
			t.Fatalf("setup: %d of 52 weeks rescored; the case needs some of each", len(want))
		}
		out, save, err := ageResponse(user, snapshotWith(stored, rescored), end, now)
		if err != nil || len(save.Delete) != 0 || len(out.History) != ryftage.HistoryWeeks || len(save.Weeks) != len(want) {
			t.Fatalf("delete=%v rewritten=%d history=%d err=%v; want %d weeks rewritten, none deleted",
				save.Delete, len(save.Weeks), len(out.History), err, len(want))
		}
		for _, row := range save.Weeks {
			if !want[row.WeekEnd] {
				t.Errorf("week %s was rewritten while its window holds an unrescored day", row.WeekEnd)
			}
		}
	})

	t.Run("everything rescored", func(t *testing.T) {
		out, save, err := ageResponse(user, snapshotWith(stored, ryftage.RescoreDays), end, now)
		if err != nil || len(save.Delete) != 0 || len(save.Weeks) != ryftage.HistoryWeeks || len(out.History) != ryftage.HistoryWeeks {
			t.Fatalf("delete=%v rewritten=%d history=%d err=%v; want all 52 weeks re-evaluated", save.Delete, len(save.Weeks), len(out.History), err)
		}
	})
}

// Codex #311 r1: 2026.12.3 moved the resting-HR fallback behind Strain and the heart-zone minutes (D341's calendar
// window), so a day row of 2026.12.1 or 2026.12.2 holds a zone input the current model no longer gives. The route
// admits a row's inputs with the rule below (age.go): such a row is unrescored, and the week whose window holds one is
// served as stored (TestAgeKeepsStoredWeeksUntilTheirWindowIsRescored) until the rescore reaches all its days, so no
// week mixes the two fallbacks.
func TestAgeTreatsRowsBeforeTheZoneFallbackChangeAsUnrescored(t *testing.T) {
	admitted := func(version string) bool { return scoring.ModelAtLeast(version, ryftage.FirstZoneModel) }
	for version, want := range map[string]bool{
		"2026.11.3": false, "2026.12.1": false, "2026.12.2": false, "2026.12.3": true, "2027.1.1": true,
	} {
		if got := admitted(version); got != want {
			t.Errorf("a day row of %s admitted = %t, want %t", version, got, want)
		}
	}
	if !admitted(scoring.ModelVersion) {
		t.Errorf("a day row of the current model %s must be admitted", scoring.ModelVersion)
	}
}

// RFT-186 (review): the save clears users.age_rebuild_from only for a read that saw it and rebuilt every unstored week
// on rescored windows. An unstored week whose window holds an unrescored day may come back without an age and is not
// written; clearing then would end the range at the oldest stored row once the rescore fixes the day.
func TestAgeClearsTheRebuildMarkerOnlyWhenNoUnstoredWeekWaitsForARescore(t *testing.T) {
	end := ageTestSunday.AddDate(0, 0, 2)
	user := model.User{ID: uuid.New(), BirthYear: ptr(1990)}
	snapshotWith := func(rebuild bool, unrescored ...time.Time) store.AgeSnapshot {
		s := store.AgeSnapshot{Oldest: ageTestSunday.AddDate(0, 0, -77), Rebuild: rebuild, Inputs: ryftage.Inputs{
			Profile: ryftage.Profile{BirthYear: *user.BirthYear}, Days: map[string]ryftage.Day{},
		}}
		for i := range 12*7 + ryftage.WindowDays {
			day := end.AddDate(0, 0, -i)
			s.Days[day.Format(time.DateOnly)] = ageTestDay(day)
		}
		for _, day := range unrescored {
			if s.Unrescored == nil {
				s.Unrescored = map[string]bool{}
			}
			s.Unrescored[day.Format(time.DateOnly)] = true
		}
		return s
	}
	for _, tc := range []struct {
		name string
		in   store.AgeSnapshot
		want bool
	}{
		{"a marker, every window rescored", snapshotWith(true), true},
		{"a marker, an unstored week's window holds an unrescored day", snapshotWith(true, ageTestSunday.AddDate(0, 0, -30)), false},
		{"no marker", snapshotWith(false), false},
		{"no marker, an unrescored day", snapshotWith(false, ageTestSunday.AddDate(0, 0, -30)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, save, err := ageResponse(user, tc.in, end, end.AddDate(0, 0, 1))
			if err != nil || save.ClearRebuild != tc.want {
				t.Fatalf("ClearRebuild = %t (err %v), want %t", save.ClearRebuild, err, tc.want)
			}
		})
	}
}

func TestAgeReadFailureUsesFixedError(t *testing.T) {
	pool, err := pgxpool.New(t.Context(), "postgres://api@127.0.0.1:1/ryft")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	var logs strings.Builder
	h := &handler{st: store.New(pool), log: slog.New(slog.NewJSONHandler(&logs, nil))}
	req := httptest.NewRequest(http.MethodGet, agePath, nil)
	out := httptest.NewRecorder()
	h.getAge(out, req)
	if out.Code != 503 || out.Header().Get("Retry-After") != "5" ||
		!strings.Contains(out.Body.String(), "temporarily unavailable") || strings.Contains(out.Body.String(), "closed pool") {
		t.Fatalf("unexpected failure response %d: %s", out.Code, out.Body)
	}
	// One fixed line with a closed reason, at ERROR; the error itself (it can carry a value) is not logged (I-B10).
	var line map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(logs.String())), &line); err != nil {
		t.Fatalf("expected one log line, got %q: %v", logs.String(), err)
	}
	if line["msg"] != "ryft age unavailable" || line["reason"] != "flag" || line["level"] != "ERROR" || len(line) != 4 ||
		strings.Contains(logs.String(), "closed pool") {
		t.Fatalf("unexpected failure line: %s", logs.String())
	}
}

// A request the client abandoned is not a fault of the route: its closed reason is "canceled", at WARN (I-B5).
func TestAgeReadFailureOfAGoneClientIsCanceled(t *testing.T) {
	var logs strings.Builder
	h := &handler{log: slog.New(slog.NewJSONHandler(&logs, nil))}
	out := httptest.NewRecorder()
	h.ageReadFailed(context.Background(), out, ageReadSnapshot, fmt.Errorf("read: %w", context.Canceled))
	var line map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(logs.String())), &line); err != nil {
		t.Fatal(err)
	}
	if out.Code != 503 || line["reason"] != "canceled" || line["level"] != "WARN" {
		t.Fatalf("%d %s", out.Code, logs.String())
	}
}

// ageQueryTrace records the route's statements. onLock, when set, runs once just before the save sends lockApply:
// a write that commits after the route's read and before its save.
type ageQueryTrace struct {
	queries []string
	onLock  func()
}

func (a *ageQueryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	a.queries = append(a.queries, data.SQL)
	if hook := a.onLock; hook != nil && strings.Contains(data.SQL, "pg_advisory_xact_lock(7419005") {
		a.onLock = nil
		hook()
	}
	return ctx
}
func (*ageQueryTrace) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (a *ageQueryTrace) touches(table string) bool {
	for _, sql := range a.queries {
		if strings.Contains(sql, table) {
			return true
		}
	}
	return false
}

func TestAgeGatesAndSyntheticSmokeDays(t *testing.T) {
	pool := testPool(t)
	trace := &ageQueryTrace{}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = trace
	traced, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	db := store.New(pool)
	user := uuid.New()
	current, err := db.EnsureUser(t.Context(), store.Identity{ID: user})
	if err != nil {
		t.Fatal(err)
	}
	current.TZ = "UTC"
	adult, minor, turning18, turned19 := 1990, 2009, 2008, 2007
	logs := &lockedBuffer{}
	log := logx.NewWriter(logs, "api", slog.LevelDebug)
	h := &handler{st: store.New(traced), log: log, beta: config.Beta{Consent: config.ModeOff}}
	now := ageTestSunday.AddDate(0, 0, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+agePath, func(w http.ResponseWriter, r *http.Request) { h.getAgeAt(w, r, now) })
	srv := httpx.Instrument(log, nil, httpx.WithRoutes(mux))
	run := func(account model.User, status int, label string) *httptest.ResponseRecorder {
		t.Helper()
		trace.queries = nil
		req := httptest.NewRequest(http.MethodGet, agePath+"?unknown=ignored", nil)
		req = req.WithContext(auth.WithUser(req.Context(), account))
		out := httptest.NewRecorder()
		srv.ServeHTTP(out, req)
		if out.Code != status || (label != "" && !strings.Contains(out.Body.String(), label)) {
			t.Fatalf("got %d %s, expected %d and %q", out.Code, out.Body, status, label)
		}
		return out
	}
	flag := func(key string, on bool) {
		t.Helper()
		if _, _, err := db.PutFlag(t.Context(), model.FeatureFlag{Key: key, Enabled: on, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	noHealth := func() {
		t.Helper()
		for _, table := range []string{"daily_scores", "recovery_checkins", "samples", "ryft_age_weeks", "entitlement"} {
			if trace.touches(table) {
				t.Fatalf("gate read %s", table)
			}
		}
	}

	if out := run(current, 404, ""); errorCode(t, out.Body.Bytes()) != "" {
		t.Fatal("flag 404 carried a code")
	}
	noHealth()
	flag(model.FlagRyftAge, true)
	missingBirth := run(current, 200, "birth_year_missing")
	if !strings.Contains(missingBirth.Body.String(), `"history":[]`) {
		t.Fatalf("a missing birth year has an empty history: %s", missingBirth.Body)
	}
	noHealth()
	current.BirthYear = &minor
	unavailable := run(current, 200, "unavailable")
	if unavailable.Body.String() != `{"status":"unavailable"}` {
		t.Fatal("underage response had extra fields")
	}
	noHealth()
	// D336: year(window.to) − birth_year ≥ 19. In the year someone turns 18 (2008 in 2026) the route says
	// unavailable; from the year they turn 19 (2007 in 2026) it goes on to the consent check.
	current.BirthYear = &turning18
	run(current, 200, "unavailable")
	noHealth()
	now = time.Date(2027, 1, 1, 1, 0, 0, 0, time.UTC) // yesterday is 2026-12-31: still 18 for 2008
	run(current, 200, "unavailable")
	noHealth()
	now = time.Date(2027, 1, 2, 1, 0, 0, 0, time.UTC) // yesterday is 2027-01-01: 19, no gap on 1 January
	run(current, 403, "consent_required")
	noHealth()
	now = ageTestSunday.AddDate(0, 0, 1)
	current.BirthYear = &turned19
	run(current, 403, "consent_required")
	noHealth()
	current.BirthYear = &adult
	if got := errorCode(t, run(current, 403, "consent_required").Body.Bytes()); got != model.CodeConsentRequired {
		t.Fatal(got)
	}
	noHealth()
	if _, err := db.UpdateUser(t.Context(), user, model.UserPatch{BirthYear: &adult}, ptr(190)); err != nil {
		t.Fatal(err)
	}
	if err := db.GrantConsent(t.Context(), user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	current, _, err = db.GetUser(t.Context(), user)
	if err != nil {
		t.Fatal(err)
	}
	run(current, 403, "consent_required")
	noHealth()
	h.agePolicyNames = model.NamesProfileBody
	h.profilePolicyNames = func(string) bool { return false }
	locked := run(current, 200, "not_enough_data")
	if trace.touches("samples") || trace.touches("recovery_checkins") || trace.touches("entitlement") {
		t.Fatal("locked response read a separately gated input")
	}

	seed := func(from, to int) {
		t.Helper()
		for i := from; i < to; i++ {
			day := ageTestSunday.AddDate(0, 0, -i)
			d := ageTestDay(day)
			if _, err := pool.Exec(t.Context(), `INSERT INTO daily_scores
				(user_id,day,steps,rhr,sleep_actual_min,sleep_start,sleep_end,model_version,details)
				VALUES ($1,$2::date,$3,$4,$5,$6,$7,$8,'{"heart_zone_minutes":39,"hr_minutes_awake":340,"hr_minutes":730}')`,
				user, day.Format(time.DateOnly), d.Steps, d.RestingHR, d.Night.Minutes, d.Night.Start, d.Night.End, scoring.ModelVersion); err != nil {
				t.Fatal(err)
			}
		}
	}
	seed(0, 9) // Ten synthetic smoke days including today, which is outside the window.
	preliminary := run(current, 200, "preliminary")
	if trace.touches("samples") {
		t.Fatal("fitness read without covering consent")
	}
	seed(9, 32)
	h.profilePolicyNames = model.NamesProfileBody
	flag(model.FlagRecoveryCheckin, true)
	for _, i := range []int{0, 1} {
		day := ageTestSunday.AddDate(0, 0, -i)
		if _, err := pool.Exec(t.Context(), `INSERT INTO recovery_checkins
			(user_id,wake_date,bedtime,wake_time,tz_offset_sec,perceived_sleep_quality,perceived_freshness,
			 soreness,sleep_duration_min,recovery_score,components,model_version)
			VALUES ($1,$2::date,$3,$4,0,6,6,false,480,65,'{}',$5)`,
			user, day.Format(time.DateOnly), day.Add(-2*time.Hour), day.Add(6*time.Hour), scoring.ModelVersion); err != nil {
			t.Fatal(err)
		}
	}
	// The measured night wins on the first day. The second uses its check-in.
	if _, err := pool.Exec(t.Context(), `UPDATE daily_scores SET sleep_actual_min=NULL WHERE user_id=$1 AND day=$2::date`,
		user, ageTestSunday.AddDate(0, 0, -1).Format(time.DateOnly)); err != nil {
		t.Fatal(err)
	}
	full := run(current, 200, `"status":"ok"`)
	if !trace.touches("recovery_checkins") || !trace.touches("vo2max") {
		t.Fatal("enabled read omitted check-ins or fitness")
	}
	for _, response := range []*httptest.ResponseRecorder{preliminary, full} {
		var got model.RyftAge
		if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil || len(got.Components) != 6 || got.Delta == nil {
			t.Fatalf("expected six synthetic components: %v", err)
		}
		if response == full && (got.Components[2].Source == nil || *got.Components[2].Source != "both" ||
			got.Components[2].Value == nil || *got.Components[2].Value != 394) {
			t.Fatal("measured nights must take precedence over a check-in")
		}
		var sum int
		for _, component := range got.Components {
			sum += int(math.Round(component.Years * 10))
		}
		if sum != int(math.Round(*got.Delta*10)) {
			t.Fatal("components and delta disagree")
		}
	}
	// The transcript must hold none of the private values, even at debug level.
	for _, response := range []*httptest.ResponseRecorder{missingBirth, unavailable, locked, preliminary, full} {
		checkAgeLog(t, logs.String(), response.Body.Bytes())
	}

	// Codex round 1 (#293): with no week due, a withdrawal or a birth-year correction that commits after the read
	// still stops the health payload (the save rechecks both under lockApply on every answer), and a save that runs
	// out of its budget answers 503, never a history the database may not hold.
	var settled model.RyftAge
	if err := json.Unmarshal(run(current, 200, `"status":"ok"`).Body.Bytes(), &settled); err != nil || len(settled.History) == 0 {
		t.Fatalf("expected the committed history: %v", err)
	}
	var stored int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, user).Scan(&stored); err != nil ||
		stored != len(settled.History) {
		t.Fatalf("history %d, stored %d: %v", len(settled.History), stored, err)
	}
	noPayload := func(out *httptest.ResponseRecorder) {
		t.Helper()
		if strings.Contains(out.Body.String(), `"history"`) || strings.Contains(out.Body.String(), `"age"`) {
			t.Fatalf("a refused save sent a health value: %s", out.Body)
		}
	}
	trace.onLock = func() {
		if err := db.RevokeConsent(context.Background(), user); err != nil {
			t.Error(err)
		}
	}
	noPayload(run(current, 403, "consent_required"))
	if err := db.GrantConsent(t.Context(), user, "2026-11-28", nil); err != nil {
		t.Fatal(err)
	}
	if current, _, err = db.GetUser(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	trace.onLock = func() {
		if _, err := db.UpdateUser(context.Background(), user, model.UserPatch{BirthYear: &minor}, ptr(190)); err != nil {
			t.Error(err)
		}
	}
	if out := run(current, 200, "unavailable"); out.Body.String() != `{"status":"unavailable"}` {
		t.Fatalf("a birth year that fails the rule after the read: %s", out.Body)
	}
	if _, err := db.UpdateUser(t.Context(), user, model.UserPatch{BirthYear: &adult}, ptr(190)); err != nil {
		t.Fatal(err)
	}
	held, err := pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := held.Exec(t.Context(), `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`, user); err != nil {
		t.Fatal(err)
	}
	h.ageSaveBudget = 100 * time.Millisecond // inside the 500 ms lock wait: the budget ends the save
	noPayload(run(current, 503, "temporarily unavailable"))
	h.ageSaveBudget = 0
	if err := held.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), `"reason":"timeout"`) || !strings.Contains(logs.String(), `"reason":"not_adult"`) ||
		!strings.Contains(logs.String(), `"reason":"consent_changed"`) {
		t.Fatalf("expected the three save reasons: %s", logs.String())
	}

	options := muxOptions{log: log, verifier: nutritionVerifier{}, ready: func(context.Context) error { return nil },
		tick: http.NotFoundHandler(), gate: config.ModeOn, attest: config.AppAttest{Mode: config.ModeOff}, authMode: config.AuthAPIKey, clients: httpx.NewClientKeys(1)}
	gated := newMux(h, options)
	req := httptest.NewRequest(http.MethodGet, agePath, nil)
	req.Header.Set("Authorization", "Bearer "+user.String())
	beta := httptest.NewRecorder()
	gated.ServeHTTP(beta, req)
	if beta.Code != 403 || errorCode(t, beta.Body.Bytes()) != model.CodeInviteRequired {
		t.Fatalf("beta gate must run first: %d %s", beta.Code, beta.Body)
	}
}

func checkAgeLog(t *testing.T, logs string, body []byte) {
	t.Helper()
	var response model.RyftAge
	if err := json.Unmarshal(body, &response); err != nil {
		t.Fatal(err)
	}
	secrets := []string{response.Status, "birth_year", "chronological_age",
		"heart_zone_minutes", "interval", "components", "valid_weeks", "counted_days", "computed_at"}
	if response.Window != nil {
		secrets = append(secrets, response.Window.From, response.Window.To)
	}
	if response.Locked != nil {
		secrets = append(secrets, response.Locked.Reason)
	}
	for _, s := range secrets {
		if strings.Contains(logs, strconv.Quote(s)) {
			t.Fatalf("age data appeared in logs: %s", s)
		}
	}
	for line := range strings.SplitSeq(strings.TrimSpace(logs), "\n") {
		var fields map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			t.Fatal(err)
		}
		// The HTTP access line keeps its standard status, latency and byte count.
		// These are the only numeric log attributes the route may produce.
		for key, v := range fields {
			if len(v) == 0 || (v[0] != '-' && (v[0] < '0' || v[0] > '9')) {
				continue
			}
			switch key {
			case "status", "bytes", "dur_ms":
			default:
				t.Fatalf("unexpected numeric log attribute %s", key)
			}
		}
	}
}

func TestAgeWriteLogReasons(t *testing.T) {
	for err, want := range map[error]string{
		store.ErrAgeBusy: "busy", store.ErrAgeConsentChanged: "consent_changed", store.ErrAgeNotAdult: "not_adult",
		store.ErrAgeBirthYearChanged: "birth_year_changed", store.ErrAgeProfileChanged: "profile_changed",
		context.Canceled: "canceled", fmt.Errorf("RYFT Age store operation failed: %w", context.Canceled): "canceled",
		// The save's own budget ran out: a slow database reaches ryft_errors.
		context.DeadlineExceeded: "timeout", fmt.Errorf("RYFT Age store operation failed: %w", context.DeadlineExceeded): "timeout",
		errors.New("private row data"): "error",
	} {
		got, level := ageWriteFailure(err)
		if got != want || (level == slog.LevelError) != (want == "error" || want == "timeout") {
			t.Fatalf("got %s %s, want %s", got, level, want)
		}
	}
}

// 2026-12-17: a read during a history sync lost the apply lock and Sentry filed its designed 503 as an error. The
// Sentry middleware sends no event for a 503 marked expected and one for every other 5xx
// (internal/observability/sentry: TestUnexpectedUnavailableIsCaptured); the mark is what this pins per reason.
func TestAgeSaveFailedMarksLostRacesExpected(t *testing.T) {
	for _, tt := range []struct {
		err    error
		reason string
		status int
		marked bool
	}{
		{store.ErrAgeBusy, "busy", http.StatusServiceUnavailable, true},
		{store.ErrAgeBirthYearChanged, "birth_year_changed", http.StatusServiceUnavailable, true},
		{store.ErrAgeProfileChanged, "profile_changed", http.StatusServiceUnavailable, true},
		// The save's own budget ran out: a slow database stays an ERROR line and a Sentry event.
		{fmt.Errorf("RYFT Age store operation failed: %w", context.DeadlineExceeded), "timeout", http.StatusServiceUnavailable, false},
		{errors.New("private row data"), "error", http.StatusServiceUnavailable, false},
		{context.Canceled, "canceled", http.StatusServiceUnavailable, false},
		{store.ErrAgeConsentChanged, "consent_changed", http.StatusForbidden, false},
		{store.ErrAgeNotAdult, "not_adult", http.StatusOK, false},
	} {
		var logs strings.Builder
		h := &handler{log: slog.New(slog.NewJSONHandler(&logs, nil))}
		r := httptest.NewRequest(http.MethodGet, agePath, nil)
		marked := false
		r = r.WithContext(httpx.WithExpectedUnavailable(r.Context(), func() { marked = true }))
		w := httptest.NewRecorder()
		h.ageSaveFailed(r.Context(), w, r, tt.err)
		if w.Code != tt.status || marked != tt.marked {
			t.Errorf("%s: status %d marked expected %t, want %d %t", tt.reason, w.Code, marked, tt.status, tt.marked)
		}
		if tt.status == http.StatusServiceUnavailable && (w.Header().Get("Retry-After") != "5" ||
			!strings.Contains(w.Body.String(), "RYFT Age is temporarily unavailable")) {
			t.Errorf("%s: the 503 keeps Retry-After and its fixed text: %v %q", tt.reason, w.Header(), w.Body)
		}
		level := `"level":"WARN"`
		if tt.reason == "timeout" || tt.reason == "error" {
			level = `"level":"ERROR"`
		}
		if !strings.Contains(logs.String(), `"reason":"`+tt.reason+`"`) || !strings.Contains(logs.String(), level) ||
			strings.Contains(logs.String(), "private row data") {
			t.Errorf("%s: log %s", tt.reason, logs.String())
		}
	}
}

func TestAgeHeldLatestWeekSuppliesHeadline(t *testing.T) {
	end := ageTestSunday.AddDate(0, 0, 2)
	week := store.AgeWeekRow{RyftAgeWeek: model.RyftAgeWeek{
		WeekEnd: ageTestSunday.Format(time.DateOnly), Status: "preliminary", Age: 29.04, Delta: -0.96,
		ChronologicalAge: 30, Confidence: "medium", ModelVersion: "2026.11.3",
	}}
	snapshot := store.AgeSnapshot{Unrescored: map[string]bool{week.WeekEnd: true}}
	fresh := ryftage.Locked("not_enough_data", &model.RyftAgeWindow{})
	got := ageWithCommittedHistory(fresh, []store.AgeWeekRow{week}, snapshot, end)
	if got.Status != week.Status || got.Locked != nil || got.Age == nil || *got.Age != 29 ||
		got.ModelVersion == nil || *got.ModelVersion != week.ModelVersion || got.Window != nil ||
		got.Trend != nil || len(got.Options) != 0 || len(got.History) != 1 {
		t.Errorf("held headline status=%s locked=%t age=%v; want the held preliminary age, with no live window", got.Status, got.Locked != nil, got.Age)
	}
	for _, tc := range []struct {
		name      string
		committed []store.AgeWeekRow
		snapshot  store.AgeSnapshot
		end       time.Time
	}{
		{"missing from committed history", nil, snapshot, end},
		{"latest week fully rescored", []store.AgeWeekRow{week}, store.AgeSnapshot{}, end},
		{"only an older week held", []store.AgeWeekRow{week}, snapshot, end.AddDate(0, 0, 7)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ageWithCommittedHistory(fresh, tc.committed, tc.snapshot, tc.end)
			if got.Status != "locked" || got.Age != nil || got.Locked == nil {
				t.Fatalf("want live lock, got status=%s", got.Status)
			}
		})
	}
}
