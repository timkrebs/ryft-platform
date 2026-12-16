package main

import (
	"encoding/json"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/localday"
	"github.com/timkrebs/ryft/internal/model"
)

func TestSyncStatusImportCoverageMatchesDiagnostic(t *testing.T) {
	rg := newSyncRig(t)
	ctx := t.Context()
	u, other := rg.user(), rg.user()
	const tz = "Europe/Berlin"
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rg.st.UpdateUser(ctx, u, model.UserPatch{TZ: ptr(tz)}, nil); err != nil {
		t.Fatal(err)
	}
	localNow := time.Now().In(loc)
	if localNow.Hour() == 23 && localNow.Minute() == 59 || localNow.Hour() == 0 && localNow.Minute() == 0 {
		t.Skip("within a minute of Berlin midnight: today would change under the test")
	}
	year, month, day := localNow.Date()
	today := time.Date(year, month, day, 0, 0, 0, 0, loc)
	first := today.AddDate(0, 0, -399)
	old, tomorrow := first.AddDate(0, 0, -1), today.AddDate(0, 0, 1)
	// Berlin's latest autumn clock change is within the window. The late sample on that
	// 25-hour day and the one at the next midnight must land on different local days.
	transition := func(year int) time.Time {
		end := time.Date(year, time.October, 31, 0, 0, 0, 0, loc)
		return end.AddDate(0, 0, -int(end.Weekday()))
	}
	fall := transition(year)
	if !fall.AddDate(0, 0, 1).Before(today) {
		fall = transition(year - 1)
	}
	late := time.Date(fall.Year(), fall.Month(), fall.Day(), 23, 59, 0, 0, loc)
	afterFall := fall.AddDate(0, 0, 1)

	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := rg.pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	night := func(user uuid.UUID, day time.Time, minutes *int) {
		t.Helper()
		exec(`INSERT INTO daily_scores (user_id, day, sleep_actual_min) VALUES ($1, $2::date, $3)`,
			user, day.Format(time.DateOnly), minutes)
	}
	workout := func(user uuid.UUID, at time.Time, source string, duplicate *uuid.UUID) uuid.UUID {
		t.Helper()
		id := uuid.New()
		exec(`INSERT INTO workouts (id, user_id, start_at, end_at, activity, source, duplicate_of)
			VALUES ($1, $2, $3, $4, 'running', $5, $6)`, id, user, at, at.Add(time.Hour), source, duplicate)
		return id
	}
	sample := func(user uuid.UUID, kind string, at time.Time, bpm float64) {
		t.Helper()
		exec(`INSERT INTO samples (user_id, type, start_at, end_at, value) VALUES ($1, $2, $3, $3, $4)`, user, kind, at, bpm)
	}
	// Two nights, plus a nap-only day with a zero-minute score and a day with a null score.
	nap := first.AddDate(0, 0, 7).Add(13 * time.Hour)
	exec(`INSERT INTO sleep_segments (user_id, start_at, end_at, stage) VALUES ($1, $2, $3, 'asleep')`, u, nap, nap.Add(20*time.Minute))
	night(u, nap, ptr(0))
	night(u, first.AddDate(0, 0, 8), nil)
	night(u, first, ptr(400))
	night(u, fall, ptr(410))
	night(u, old, ptr(420))
	night(u, tomorrow, ptr(420))
	night(other, nap, ptr(420))

	primary := workout(u, first, "source-a", nil)
	workout(u, first, "source-b", &primary)
	workout(u, today, "source-a", nil)
	workout(u, today.Add(time.Hour), "source-a", nil)
	workout(u, first.Add(-time.Minute), "source-a", nil)
	workout(u, tomorrow, "source-a", nil)
	workout(other, nap, "source-a", nil)

	// Give most days a stream of usable readings. Keep the boundary days, the days with
	// invalid readings, and the two DST fixtures separate so ordinary readings cannot mask them.
	exec(`INSERT INTO samples (user_id, type, start_at, end_at, value)
		SELECT $1, 'heart_rate', reading.start_at, reading.start_at, 65
		FROM generate_series($2::date::timestamp, $3::date::timestamp, interval '1 day') AS d(midnight)
		CROSS JOIN generate_series(0, 59) AS m(minute_offset)
		CROSS JOIN LATERAL (SELECT (d.midnight + interval '12 hours' + m.minute_offset * interval '1 minute')
			AT TIME ZONE $6 AS start_at) AS reading
		WHERE d.midnight::date NOT IN ($2::date, $2::date + 2, $2::date + 3, $2::date + 4, $4::date, $5::date)`,
		u, first.Format(time.DateOnly), today.Format(time.DateOnly), fall.Format(time.DateOnly), afterFall.Format(time.DateOnly), tz)
	// Many samples on the first covered day still count once. Include both usable endpoints.
	exec(`INSERT INTO samples (user_id, type, start_at, end_at, value)
		SELECT $1, 'heart_rate', start_at, start_at, 25
		FROM generate_series($2::timestamptz, $2::timestamptz + interval '10 minutes', interval '1 second') AS g(start_at)`, u, first)
	sample(u, "heart_rate", late, 71)
	sample(u, "heart_rate", afterFall, 250)
	sample(u, "heart_rate", first.Add(-time.Second), 72)
	sample(u, "heart_rate", tomorrow, 73)
	sample(u, "heart_rate", first.AddDate(0, 0, 2), 0)
	sample(u, "heart_rate", first.AddDate(0, 0, 3), 300)
	sample(u, "resting_hr", first.AddDate(0, 0, 4), 60)
	sample(other, "heart_rate", first.AddDate(0, 0, 2), 74)

	if err := rg.st.TouchDevice(ctx, u, uuid.New(), "Phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := rg.st.TouchDevice(ctx, other, uuid.New(), "Phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	todayKey := today.Format(time.DateOnly)
	want := model.ImportCoverage{From: ptr(first.Format(time.DateOnly)), To: &todayKey,
		SleepNights: 2, Workouts: 3, HeartRateDays: 397, Complete: true}
	checkImportCoverageDiagnostic(t, rg, u, tz, todayKey, "", rg.status(u).ImportCoverage, want)
	// Switch accounts without evicting the first account's cached response.
	if got := rg.status(other).ImportCoverage; got == nil || got.SleepNights != 1 || got.Workouts != 1 || got.HeartRateDays != 1 {
		t.Fatalf("second account coverage = %+v", got)
	}
	providerUser := rg.link(u, "garmin", model.ConnectionConnected)
	rg.deliver("garmin", providerUser, time.Minute)
	// The provider flag is dark until the account is allow-listed.
	checkImportCoverageDiagnostic(t, rg, u, tz, todayKey, "", rg.status(u).ImportCoverage, want)
	rg.flag("garmin", u)
	want.Complete = false
	checkImportCoverageDiagnostic(t, rg, u, tz, todayKey, "garmin", rg.status(u).ImportCoverage, want)
}

func TestSyncStatusImportCoverageRepeatedMidnight(t *testing.T) {
	rg := newSyncRig(t)
	ctx := t.Context()
	u := rg.user()
	const tz = "America/Havana"
	loc, err := time.LoadLocation(tz)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rg.st.UpdateUser(ctx, u, model.UserPatch{TZ: ptr(tz)}, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().In(loc)
	if now.Hour() == 23 && now.Minute() == 59 || now.Hour() == 0 && now.Minute() == 0 {
		t.Skip("within a minute of Havana midnight: today would change under the test")
	}
	year, month, day := now.Date()
	first := localday.DayStartIn(year, month, day-399, loc)
	tomorrow := localday.DayStartIn(year, month, day+1, loc)
	var repeated time.Time
	// Find a transition from the end of the first midnight hour back to the start of the second.
	for at := first; at.Before(tomorrow); {
		_, next := at.ZoneBounds()
		if next.IsZero() || !next.Before(tomorrow) {
			break
		}
		if next.Hour() == 0 && next.Add(-time.Second).Hour() == 0 {
			repeated = next.Add(-30 * time.Minute)
			break
		}
		at = next
	}
	if repeated.IsZero() {
		t.Fatal("Havana's import window must contain a repeated midnight")
	}
	for _, at := range []time.Time{first.Add(-time.Second), repeated, tomorrow} {
		if _, err := rg.pool.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value)
			VALUES ($1, 'heart_rate', $2, $2, 70)`, u, at); err != nil {
			t.Fatal(err)
		}
		if _, err := rg.pool.Exec(ctx, `INSERT INTO workouts (id, user_id, start_at, end_at, activity, source)
			VALUES ($1, $2, $3, $4, 'running', 'source-a')`, uuid.New(), u, at, at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := rg.st.TouchDevice(ctx, u, uuid.New(), "Phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	repeatedDay := repeated.Format(time.DateOnly)
	want := model.ImportCoverage{From: &repeatedDay, To: &repeatedDay, Workouts: 1, HeartRateDays: 1, Complete: true}
	checkImportCoverageDiagnostic(t, rg, u, tz, now.Format(time.DateOnly), "", rg.status(u).ImportCoverage, want)
}

func checkImportCoverageDiagnostic(t *testing.T, rg *syncRig, u uuid.UUID, tz, today, providers string, got *model.ImportCoverage, want model.ImportCoverage) {
	t.Helper()
	// Run the operator's brute-force SQL, using query parameters in place of psql variables.
	raw, err := os.ReadFile("../../../docs/work/2026-12-16-k3-import-coverage/diagnostic.sql")
	if err != nil {
		t.Fatal(err)
	}
	_, sql, ok := strings.Cut(string(raw), "\nWITH params AS (")
	if !ok {
		t.Fatal("diagnostic query not found")
	}
	query := strings.NewReplacer(":'user_id'", "$1", ":'tz'", "$2", ":'today'", "$3",
		":'consent_mode'", "$4", ":'listed_providers'", "$5").Replace("WITH params AS (" + sql)
	var diagnostic model.ImportCoverage
	err = rg.pool.QueryRow(t.Context(), query, u, tz, today, string(rg.h.beta.Consent), providers).
		Scan(&diagnostic.From, &diagnostic.To, &diagnostic.SleepNights, &diagnostic.Workouts, &diagnostic.HeartRateDays, &diagnostic.Complete)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(diagnostic, want) {
		t.Fatalf("diagnostic coverage = %+v, want %+v", diagnostic, want)
	}
	if !reflect.DeepEqual(got, &diagnostic) {
		t.Fatalf("route coverage = %+v, diagnostic = %+v", got, diagnostic)
	}
}

func TestSyncStatusImportCoverageCompletion(t *testing.T) {
	rg := newSyncRig(t)
	ctx := t.Context()
	u := rg.user(true)
	const olderPolicy = "2026-11-28"
	if err := rg.st.GrantConsent(ctx, u, olderPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if got := rg.status(u).ImportCoverage; got != nil {
		t.Fatalf("before upload: %+v, want null", got)
	}
	if err := rg.st.TouchDevice(ctx, u, uuid.New(), "Phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	st := rg.status(u)
	checkImportCoverageDiagnostic(t, rg, u, "UTC", st.Today.Day, "", st.ImportCoverage, model.ImportCoverage{Complete: true})
	if st.Gate == nil || *st.Gate != model.CodeConsentRequired || len(st.PendingDays) != 0 {
		t.Fatalf("older grant: gate %v, pending days %d, want consent_required and an empty queue", st.Gate, len(st.PendingDays))
	}
	day := syncDay(90)
	rg.queue(u, day, time.Minute)
	st = rg.status(u)
	if st.ImportCoverage == nil || st.ImportCoverage.Complete || st.Freshness != model.FreshnessCurrent {
		t.Fatalf("an old queued day blocks coverage completion: %+v, freshness %q", st.ImportCoverage, st.Freshness)
	}
	rg.scored(u, day)
	if got := rg.status(u).ImportCoverage; got == nil || !got.Complete {
		t.Fatalf("scored: %+v, want complete", got)
	}
	if err := rg.st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	// The completed result is still cached. The next request sees the withdrawn consent.
	readStatus := func() model.SyncStatus {
		t.Helper()
		w := rg.do(u, http.MethodGet, "/v1/me/sync", nil)
		var status model.SyncStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || w.Code != http.StatusOK {
			t.Fatalf("status: %d (%v)", w.Code, err)
		}
		return status
	}
	st = readStatus()
	if st.ImportCoverage == nil || st.ImportCoverage.Complete || len(st.PendingDays) != 0 {
		t.Fatalf("withdrawn consent blocks completion with an empty queue: %+v", st.ImportCoverage)
	}
	checkImportCoverageDiagnostic(t, rg, u, "UTC", st.Today.Day, "", st.ImportCoverage, model.ImportCoverage{})
	if err := rg.st.GrantConsent(ctx, u, olderPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if st = readStatus(); st.ImportCoverage == nil || !st.ImportCoverage.Complete {
		t.Fatalf("regranted consent admits scoring again: %+v", st.ImportCoverage)
	}
	if err := rg.st.GrantConsent(ctx, u, rg.h.beta.PrivacyPolicyVersion, nil); err != nil {
		t.Fatal(err)
	}
	if st = readStatus(); st.Gate != nil || st.Sources[0].Status != model.SyncSourceOK {
		t.Fatal("the current grant clears the upload gate while scoring remains admitted")
	}
}

func TestSyncStatusImportCoverageReadFailure(t *testing.T) {
	rg := newSyncRig(t)
	u := rg.user()
	if _, err := rg.pool.Exec(t.Context(), `ALTER TABLE samples RENAME COLUMN value TO fixture_value`); err != nil {
		t.Fatal(err)
	}
	if got := rg.status(u).ImportCoverage; got != nil {
		t.Fatalf("before upload: %+v, want null", got)
	}
	if err := rg.st.TouchDevice(t.Context(), u, uuid.New(), "Phone", nil, nil); err != nil {
		t.Fatal(err)
	}
	forgetSyncStatus(u)
	if w := rg.do(u, http.MethodGet, "/v1/me/sync", nil); w.Code != http.StatusInternalServerError {
		t.Fatalf("failed coverage read: HTTP %d, want 500", w.Code)
	}
	if _, err := rg.pool.Exec(t.Context(), `ALTER TABLE samples RENAME COLUMN fixture_value TO value`); err != nil {
		t.Fatal(err)
	}
	// A failed read must leave the next request free to retry, without an explicit cache eviction.
	w := rg.do(u, http.MethodGet, "/v1/me/sync", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("retry after coverage read failed: HTTP %d, want 200", w.Code)
	}
}
