package store

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// ScoreHistory's HasData is what dataColumns say, in the database: a stored
// row with none of them set has no data; setting any one of them, alone, gives
// it data; the columns left out (SpO2, naps, time in bed, a session's minutes)
// alone do not. Needs RYFT_TEST_POSTGRES_URL.
func TestScoreHistoryHasData(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day) VALUES ($1, '2026-10-01')`, id); err != nil {
		t.Fatal(err)
	}
	dataIn := func(set string) bool {
		t.Helper()
		if set != "" {
			if _, err := pool.Exec(ctx, `UPDATE daily_scores SET `+set+` = 1 WHERE user_id = $1`, id); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if _, err := pool.Exec(ctx, `UPDATE daily_scores SET `+set+` = NULL WHERE user_id = $1`, id); err != nil {
					t.Fatal(err)
				}
			}()
		}
		h, err := st.ScoreHistory(ctx, id, "2026-10-02", 30)
		if err != nil || len(h) != 1 {
			t.Fatalf("history %v %v", h, err)
		}
		return h[0].HasData
	}
	if dataIn("") {
		t.Fatal("a stored row without data has data")
	}
	for _, c := range append(slices.Clone(dataColumns), "sleep_actual_min") {
		if !dataIn(c) {
			t.Errorf("a row with only %s set has no data", c)
		}
	}
	for _, c := range []string{"spo2", "nap_min", "in_bed_min", "strength_min"} {
		if dataIn(c) {
			t.Errorf("a row with only %s set has data; it is not in dataColumns", c)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET sleep_actual_min = 427,
		details = '{"sleep_in_bed_only":true}' WHERE user_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if dataIn("") || !dataIn("rhr") {
		t.Error("in-bed-only sleep should count only when another input is present")
	}
	// A resting HR carried from the day before is that day's reading: alone it is no data (D434), and the history
	// marks it so the baseline leaves it out.
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET sleep_actual_min = NULL,
		details = '{"rhr_carried":true}' WHERE user_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if dataIn("rhr") || !dataIn("strain") {
		t.Error("a carried resting HR alone should not count as data")
	}
	if _, err := pool.Exec(ctx, `UPDATE daily_scores SET rhr = 53 WHERE user_id = $1`, id); err != nil {
		t.Fatal(err)
	}
	h, err := st.ScoreHistory(ctx, id, "2026-10-02", 30)
	if err != nil || len(h) != 1 || !h[0].RHRCarried || h[0].RHR == nil {
		t.Errorf("ScoreHistory should read the carried mark with the resting HR: %+v %v", h, err)
	}
}

// Every History field is a history input (UpsertDailyScore compares its
// column, so a change re-scores the days after it) or left out for a stated
// reason. A new field fails here until it is put in one of the two.
func TestHistoryInputsCoverHistory(t *testing.T) {
	inputs := map[string][]string{
		"HRV": {"hrv_ms"}, "HRVMetric": {"hrv_metric"}, "RHR": {"rhr"}, "RespRate": {"resp_rate"}, "Strain": {"strain"},
		"SleepNeedMin": {"sleep_need_min"}, "SleepActualMin": {"sleep_actual_min"},
		"SleepStart": {"sleep_start"}, "SleepEnd": {"sleep_end"},
		"NapMin": {"nap_min"}, // the next day's need subtracts this day's naps
		// calibrating_reason's window: whether one of dataColumns is set
		// (ScoreHistory's SQL is built from them). Each must be compared, by value
		// or by presence ("col IS NULL": the steps a day gains with every sync
		// change no later day), or a day gaining only that would move W without a
		// re-score of the days after it.
		"HasData":        {"sleep_actual_min", sleepInBedOnlyInput, rhrCarriedInput},
		"SleepInBedOnly": {sleepInBedOnlyInput},
		// A carried resting HR is not a baseline night (D434): a day turning from
		// carried to measured with the same value moves the baseline's N.
		"RHRCarried": {rhrCarriedInput},
	}
	for _, c := range dataColumns {
		switch {
		case slices.Contains(historyInputs, c):
			inputs["HasData"] = append(inputs["HasData"], c)
		case slices.Contains(historyInputs, c+" IS NULL"):
			inputs["HasData"] = append(inputs["HasData"], c+" IS NULL")
		default:
			t.Errorf("History.HasData reads %s, but historyInputs compares it neither by value nor by presence", c)
		}
	}
	// That ScoreHistory's SQL uses dataColumns: TestScoreHistoryHasData.
	leftOut := map[string]string{
		"Day":        "the key",
		"Recovery":   "follows from the baselines; the weekly sleep-baseline estimate reads it when it runs",
		"Efficiency": "the sleep planner reads it per request; no stored row is computed from it",
	}
	h := reflect.TypeOf(History{})
	for i := range h.NumField() {
		name := h.Field(i).Name
		_, in := inputs[name]
		_, out := leftOut[name]
		if in == out {
			t.Errorf("History.%s: a history input (historyInputs) or left out with a reason, exactly one", name)
		}
	}
	read := map[string]bool{}
	for field, columns := range inputs {
		for _, column := range columns {
			read[column] = true
			if !slices.Contains(historyInputs, column) {
				t.Errorf("History.%s is an input, but historyInputs has no %s", field, column)
			}
		}
	}
	if len(historyInputs) != len(read) {
		t.Errorf("historyInputs %v has columns no History field reads", historyInputs)
	}
	// The old row's CTE selects each column once, presence entries included.
	if got := inputColumns(historyInputs); !slices.Equal(got, []string{"hrv_ms", "hrv_metric", "rhr", "resp_rate", "strain",
		"sleep_need_min", "sleep_actual_min", "sleep_start", "sleep_end", "nap_min", "steps", "active_kcal", "resting_kcal", "details"}) {
		t.Errorf("inputColumns: %v", got)
	}
}

// UpsertDailyScore reports a change in a history input read from the details JSON: details.sleep_in_bed_only moves
// the sleep window of the days after it (dataColumns, ScoreHistory), while another details key (the hr minutes, the
// heart-zone minutes) changes none. Needs RYFT_TEST_POSTGRES_URL.
func TestUpsertDailyScoreInputsChangedFollowsInBedOnlyDetail(t *testing.T) {
	st, _ := testStore(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
		t.Fatal(err)
	}
	score := model.DailyScore{Day: "2026-12-01", Details: map[string]any{"hr_minutes": 300, "heart_zone_minutes": 20}}
	write := func() bool {
		t.Helper()
		w, err := st.UpsertDailyScore(ctx, id, ScoreRow{DailyScore: score})
		if err != nil {
			t.Fatal(err)
		}
		return w.InputsChanged
	}
	if !write() {
		t.Fatal("a new row is a change")
	}
	if write() {
		t.Error("the same row again changed an input")
	}
	score.Details = map[string]any{"hr_minutes": 300, "heart_zone_minutes": 20, "sleep_in_bed_only": true}
	if !write() {
		t.Error("details.sleep_in_bed_only flipped on, and no input changed")
	}
	score.Details = map[string]any{"hr_minutes": 410, "heart_zone_minutes": 45, "sleep_in_bed_only": true}
	if write() {
		t.Error("only the hr and heart-zone minutes changed, and an input did")
	}
	score.Details = map[string]any{"hr_minutes": 410, "heart_zone_minutes": 45}
	if !write() {
		t.Error("details.sleep_in_bed_only flipped off, and no input changed")
	}
}

// TestHRVTrendBaselineOnMissingReading pins the independent baseline read:
// the latest matching baseline can be on a gap, but an unlike method cannot
// supply either a point or a baseline. No point is invented for a missing night.
func TestHRVTrendBaselineOnMissingReading(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user, other := uuid.New(), uuid.New()
	for _, id := range []uuid.UUID{user, other} {
		if _, err := st.EnsureUser(ctx, Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, hrv_ms, hrv_metric, hrv_baseline_ms) VALUES
		($1,'2026-12-01',48,NULL,NULL),
		($1,'2026-12-02',NULL,NULL,48),
		($1,'2026-12-03',NULL,'rmssd',80),
		($1,'2026-12-04',NULL,'sdnn',NULL),
		($1,'2026-12-05',82,'rmssd',NULL),
		($1,'2026-12-06',NULL,'rmssd',81),
		($1,'2026-12-07',NULL,NULL,52),
		($1,'2026-12-08',NULL,'rmssd',90),
		($2,'2026-12-07',99,'rmssd',99)`, user, other); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, from, to string
		day            string
		value          float64
		baseline       float64 // zero means no baseline in this fixture
	}{
		{"legacy SDNN gap", "2026-12-01", "2026-12-04", "2026-12-01", 48, 48},
		{"first reading", "2026-12-01", "2026-12-01", "2026-12-01", 48, 0},
		{"RMSSD gap and newer SDNN baseline", "2026-12-01", "2026-12-07", "2026-12-05", 82, 81},
		{"RMSSD first reading", "2026-12-01", "2026-12-05", "2026-12-05", 82, 80},
		{"no method selected", "2026-12-02", "2026-12-04", "", 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			points, base, err := st.Trend(ctx, user, model.MetricHRV, tc.from, tc.to)
			if err != nil {
				t.Fatal(err)
			}
			if tc.day == "" {
				if len(points) != 0 {
					t.Fatalf("gap became a point: %v", points)
				}
			} else if len(points) != 1 || points[0].Day != tc.day || points[0].Value != tc.value {
				t.Fatalf("points = %v; want one point %s %v", points, tc.day, tc.value)
			}
			if tc.baseline == 0 {
				if base != nil {
					t.Fatalf("baseline = %v; want nil", *base)
				}
			} else if base == nil || *base != tc.baseline {
				t.Fatalf("baseline = %v; want %v", base, tc.baseline)
			}
		})
	}
}
