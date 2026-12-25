package main

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/model"
)

// Beta 19 proof, the numbers matrix (docs/work/2026-12-25-beta19-proof/numbers.md §1–§2), through PostgreSQL and the
// api's routes: the same night on the day and the sleep range, a zone change in the profile, and the same day on the
// day list and the day detail. The days are scored by the real engine from stored segments and samples, as a sync
// and its scoring event would (loadRig). Opt-in like every Postgres test (RYFT_TEST_POSTGRES_URL).

const beta19Zone = "Europe/Berlin"

// beta19Days are the seeded wake days, oldest first: a full sleep week ending on beta19Day.
var beta19Days = []string{"2026-11-29", "2026-11-30", "2026-12-01", "2026-12-02", "2026-12-03", "2026-12-04", "2026-12-05"}

const beta19Day = "2026-12-05"

// beta19Asleep is each seeded night's asleep minutes: 23:00–07:00 Berlin less 15 minutes awake.
const beta19Asleep = 465

// beta19Rig is a loadRig whose account lives in Europe/Berlin, with a staged night ending on every one of
// beta19Days, steps, active energy and 45 minutes of heart rate each evening, all scored by the engine.
func beta19Rig(t *testing.T) loadRig {
	t.Helper()
	lr := newLoadRig(t)
	lr.exec(`UPDATE users SET tz=$2 WHERE id=$1`, lr.user, beta19Zone)
	loc, err := time.LoadLocation(beta19Zone)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	var segs []model.SleepSegment
	var samples []model.Sample
	for _, day := range beta19Days {
		d, err := time.ParseInLocation(dayLayout, day, loc)
		if err != nil {
			t.Fatal(err)
		}
		at := func(h, m int) time.Time { return time.Date(d.Year(), d.Month(), d.Day(), h, m, 0, 0, loc) }
		seg := func(from, to time.Time, stage string) model.SleepSegment {
			return model.SleepSegment{Start: from, End: to, Stage: stage, Source: "Watch"}
		}
		segs = append(segs,
			seg(at(-1, 0), at(1, 0), model.SleepCore), // 23:00 the evening before (hour −1 normalises to it)
			seg(at(1, 0), at(2, 30), model.SleepDeep),
			seg(at(2, 30), at(3, 30), model.SleepREM),
			seg(at(3, 30), at(3, 45), model.SleepAwake),
			seg(at(3, 45), at(7, 0), model.SleepCore),
		)
		samples = append(samples,
			model.Sample{Type: model.SampleSteps, Start: at(12, 0), End: at(12, 0), Value: 4000, Unit: "count", Source: "Watch"},
			model.Sample{Type: model.SampleActiveEnergy, Start: at(12, 0), End: at(12, 0), Value: 250, Unit: "kcal", Source: "Watch"},
		)
		lr.heartRate("Watch", everyMinute(at(18, 0), at(18, 45))...)
	}
	if _, err := lr.st.UpsertSleep(ctx, lr.user, segs); err != nil {
		t.Fatal(err)
	}
	if _, err := lr.st.UpsertSamples(ctx, lr.user, samples); err != nil {
		t.Fatal(err)
	}
	lr.score(beta19Days...)
	return lr
}

// TestBeta19SameNightOnDayAndSleepRange: the night of beta19Day is the same on GET /v1/days/{day} and on
// GET /v1/sleep?range=week&to={day}: sleep.total_min = score.sleep_actual_min = the range night's total_min (465,
// the asleep minutes), and the whole night summary (times, in bed, efficiency, stages, quality, restorative)
// agrees; score.sleep_quality is the night's quality, and sleep_performance is the same on the day list. Every
// seeded night appears exactly once in the week.
func TestBeta19SameNightOnDayAndSleepRange(t *testing.T) {
	lr := beta19Rig(t)
	var detail model.DayDetail
	lr.call(lr.user, http.MethodGet, "/v1/days/"+beta19Day, nil, 200, &detail)
	var week model.SleepRange
	lr.call(lr.user, http.MethodGet, "/v1/sleep?range=week&to="+beta19Day, nil, 200, &week)
	var rows []model.DailyScore
	lr.call(lr.user, http.MethodGet, "/v1/days?from="+beta19Day+"&to="+beta19Day, nil, 200, &rows)

	score := detail.Score
	if detail.Sleep == nil || score.SleepActualMin == nil || score.SleepQuality == nil || score.SleepPerformance == nil {
		t.Fatalf("%s: want a scored night, got sleep %+v, score %+v", beta19Day, detail.Sleep, score)
	}
	if *score.SleepActualMin != beta19Asleep || detail.Sleep.TotalMin != beta19Asleep {
		t.Errorf("day route: sleep_actual_min %d, sleep.total_min %d; want both %d", *score.SleepActualMin, detail.Sleep.TotalMin, beta19Asleep)
	}
	if *score.SleepQuality != detail.Sleep.Quality {
		t.Errorf("day route: score.sleep_quality %d, sleep.quality %d", *score.SleepQuality, detail.Sleep.Quality)
	}
	slept := 0
	for _, bar := range detail.Sleep.Segments {
		if bar.Stage != model.StageAwake {
			slept += int(bar.End.Sub(bar.Start).Minutes())
		}
	}
	if slept != detail.Sleep.TotalMin {
		t.Errorf("day route: the hypnogram's sleep bars add up to %d min, total_min is %d", slept, detail.Sleep.TotalMin)
	}

	if week.Nights != len(beta19Days) || len(week.Days) != len(beta19Days) {
		t.Fatalf("week to %s: %d nights, %d days; want %d", beta19Day, week.Nights, len(week.Days), len(beta19Days))
	}
	seen := map[string]int{}
	var night *model.SleepDay
	for k := range week.Days {
		seen[week.Days[k].Day]++
		if week.Days[k].Day == beta19Day {
			night = &week.Days[k]
		}
	}
	for _, day := range beta19Days {
		if seen[day] != 1 {
			t.Errorf("week: %s appears %d times, want once", day, seen[day])
		}
	}
	if night == nil {
		t.Fatalf("week: no night for %s", beta19Day)
	}
	if night.TotalMin != *score.SleepActualMin || night.Quality != *score.SleepQuality {
		t.Errorf("week night: total_min %d, quality %d; the day's score: %d, %d", night.TotalMin, night.Quality, *score.SleepActualMin, *score.SleepQuality)
	}
	if got, want := asJSON(t, night.SleepSummary), asJSON(t, detail.Sleep.SleepSummary); got != want {
		t.Errorf("the night differs:\n  /v1/sleep:      %s\n  /v1/days/{day}: %s", got, want)
	}
	if !reflect.DeepEqual(night.NapMin, score.NapMin) || !reflect.DeepEqual(night.Consistency, score.SleepConsistency) {
		t.Errorf("week night: nap %v, consistency %v; the day's score: %v, %v", night.NapMin, night.Consistency, score.NapMin, score.SleepConsistency)
	}

	if len(rows) != 1 || !reflect.DeepEqual(rows[0].SleepPerformance, score.SleepPerformance) ||
		!reflect.DeepEqual(rows[0].SleepQuality, score.SleepQuality) || !reflect.DeepEqual(rows[0].SleepActualMin, score.SleepActualMin) {
		t.Errorf("GET /v1/days: %+v; want the day route's sleep_performance %d, quality %d, actual %d",
			rows, *score.SleepPerformance, *score.SleepQuality, *score.SleepActualMin)
	}
}

// TestBeta19ZoneChangeLeavesPastDaysAlone: PATCH /v1/me from Europe/Berlin to America/Los_Angeles saves the zone and
// leaves every stored past day as it was (day, recovery, sleep_actual_min, model_version, computed_at), queues
// nothing (no score_queue or outbox row), and GET /v1/days over the past week serves each day exactly once, with the
// same stored values, before and after.
func TestBeta19ZoneChangeLeavesPastDaysAlone(t *testing.T) {
	lr := beta19Rig(t)
	first, last := beta19Days[0], beta19Days[len(beta19Days)-1]
	stored := func() []string {
		t.Helper()
		rows, err := lr.pool.Query(context.Background(), `SELECT to_char(day,'YYYY-MM-DD') || '|' || coalesce(recovery::text, '-') || '|' ||
			coalesce(sleep_actual_min::text, '-') || '|' || coalesce(model_version, '-') || '|' || computed_at::text
			FROM daily_scores WHERE user_id=$1 ORDER BY day`, lr.user)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var s string
			if err := rows.Scan(&s); err != nil {
				t.Fatal(err)
			}
			out = append(out, s)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	queued := func() int {
		t.Helper()
		return countRowsAPI(t, lr.recoveryRig, `SELECT (SELECT count(*) FROM score_queue WHERE user_id=$1) + (SELECT count(*) FROM outbox WHERE user_id=$1)`, lr.user)
	}
	type servedDay struct {
		Day            string
		Recovery       *int
		SleepActualMin *int
		ModelVersion   *string
		ComputedAt     time.Time
	}
	served := func() []servedDay {
		t.Helper()
		var rows []model.DailyScore
		lr.call(lr.user, http.MethodGet, "/v1/days?from="+first+"&to="+last, nil, 200, &rows)
		seen := map[string]int{}
		out := make([]servedDay, 0, len(rows))
		for _, r := range rows {
			seen[r.Day]++
			out = append(out, servedDay{r.Day, r.Recovery, r.SleepActualMin, r.ModelVersion, r.ComputedAt.UTC()})
		}
		for _, day := range beta19Days {
			if seen[day] != 1 {
				t.Errorf("GET /v1/days: %s served %d times, want once", day, seen[day])
			}
		}
		if len(rows) != len(beta19Days) {
			t.Errorf("GET /v1/days: %d rows, want %d", len(rows), len(beta19Days))
		}
		return out
	}

	rowsBefore, queuedBefore, servedBefore := stored(), queued(), served()
	if len(rowsBefore) != len(beta19Days) {
		t.Fatalf("seeded %d stored days, want %d: %v", len(rowsBefore), len(beta19Days), rowsBefore)
	}
	var me model.User
	lr.call(lr.user, http.MethodPatch, "/v1/me", map[string]any{"tz": "America/Los_Angeles"}, 200, &me)
	if me.TZ != "America/Los_Angeles" {
		t.Fatalf("PATCH /v1/me: tz %q, want America/Los_Angeles", me.TZ)
	}
	if after := stored(); !reflect.DeepEqual(after, rowsBefore) {
		t.Errorf("stored days changed with the zone:\n  before %v\n  after  %v", rowsBefore, after)
	}
	if n := queued(); n != queuedBefore {
		t.Errorf("the zone change queued work: %d score_queue + outbox rows, %d before", n, queuedBefore)
	}
	if after := served(); !reflect.DeepEqual(after, servedBefore) {
		t.Errorf("GET /v1/days changed with the zone:\n  before %+v\n  after  %+v", servedBefore, after)
	}
}

// TestBeta19DayListAndDayDetailServeTheSameScore: for each of three scored days, GET /v1/days?from&to (one range
// across all three) and GET /v1/days/{day} serve the same DailyScore, field for field as JSON, apart from drivers
// (day detail only).
func TestBeta19DayListAndDayDetailServeTheSameScore(t *testing.T) {
	lr := beta19Rig(t)
	days := beta19Days[len(beta19Days)-3:]
	var rows []model.DailyScore
	lr.call(lr.user, http.MethodGet, "/v1/days?from="+days[0]+"&to="+days[len(days)-1], nil, 200, &rows)
	if len(rows) != len(days) {
		t.Fatalf("GET /v1/days: %d rows, want %d", len(rows), len(days))
	}
	for k, day := range days {
		if rows[k].Day != day {
			t.Fatalf("GET /v1/days: row %d is %s, want %s", k, rows[k].Day, day)
		}
		var detail model.DayDetail
		lr.call(lr.user, http.MethodGet, "/v1/days/"+day, nil, 200, &detail)
		if detail.Score.SleepActualMin == nil || *detail.Score.SleepActualMin != beta19Asleep {
			t.Errorf("%s: sleep_actual_min %v, want a scored night of %d", day, detail.Score.SleepActualMin, beta19Asleep)
		}
		list, one := sharedScore(t, rows[k]), sharedScore(t, detail.Score)
		if !reflect.DeepEqual(list, one) {
			for key := range mergeKeys(list, one) {
				if a, b := asJSON(t, list[key]), asJSON(t, one[key]); a != b {
					t.Errorf("%s: %s is %s on GET /v1/days, %s on GET /v1/days/{day}", day, key, a, b)
				}
			}
		}
	}
}

// sharedScore is a served DailyScore as its JSON object, without the detail-only fields.
func sharedScore(t *testing.T, d model.DailyScore) map[string]any {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "drivers")
	return m
}

func mergeKeys(a, b map[string]any) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
