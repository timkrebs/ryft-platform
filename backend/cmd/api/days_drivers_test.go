package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
)

func TestDriverRowsUseServedScore(t *testing.T) {
	const day = "2026-12-16"
	score := model.DailyScore{
		Day: day, HRVms: ptrTo(68.0), RHR: ptrTo(53.0), SleepPerformance: ptrTo(91),
		Strain: ptrTo(7.0), RespRate: ptrTo(14.2),
		Details: map[string]any{"rhr_carried": true, "sleep_in_bed_only": true},
	}
	history := make([]store.DriverDay, 0, 15)
	today, err := time.Parse(dayLayout, day)
	if err != nil {
		t.Fatal(err)
	}
	for daysAgo := 15; daysAgo >= 2; daysAgo-- {
		history = append(history, store.DriverDay{
			Day: today.AddDate(0, 0, -daysAgo).Format(dayLayout), HRV: ptrTo(52.0), HRVMetric: "rmssd",
		})
	}
	history = append(history, store.DriverDay{Day: "2026-12-15", Strain: ptrTo(13.4)})
	reread := store.DriverDay{
		Day: day, HRV: ptrTo(40.0), HRVMetric: "rmssd", RHR: ptrTo(55.0),
		SleepPerformance: ptrTo(80), Strain: ptrTo(9.0), RespRate: ptrTo(18.0),
	}
	for _, tt := range []struct {
		name      string
		input     []store.DriverDay
		hrvMetric string
		usual     *model.DriverUsual
		position  *string
	}{
		{"replaced day", append(slices.Clone(history), reread), "rmssd", &model.DriverUsual{Low: 52, High: 52, Days: 14}, ptrTo("above")},
		{"missing day", history, "sdnn", nil, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			original := slices.Clone(tt.input)
			rows := driverRowsWithServedScore(score, tt.input)
			if len(rows) != len(history)+1 || !slices.Equal(rows[:len(history)], history) {
				t.Fatal("expected unchanged history and one requested-day row")
			}
			if !slices.Equal(tt.input, original) {
				t.Fatal("input rows were modified")
			}
			wantDay := store.DriverDay{
				Day: day, HRV: score.HRVms, HRVMetric: tt.hrvMetric, RHR: score.RHR, RHRCarried: true,
				SleepPerformance: score.SleepPerformance, SleepInBedOnly: true, Strain: score.Strain, RespRate: score.RespRate,
			}
			if got := rows[len(history)]; !reflect.DeepEqual(got, wantDay) {
				t.Errorf("requested-day row = %+v, want %+v", got, wantDay)
			}
			wantDrivers := []model.Driver{
				{Metric: "hrv", Value: 68, Unit: "ms", Usual: tt.usual, Position: tt.position},
				{Metric: "sleep_performance", Value: 91, Unit: "percent"},
				{Metric: "strain_previous_day", Value: 13.4, Unit: "strain"},
				{Metric: "resp_rate", Value: 14.2, Unit: "per_min"},
			}
			if got := scoring.Drivers(day, rows); !reflect.DeepEqual(got, wantDrivers) {
				t.Errorf("drivers = %+v, want %+v", got, wantDrivers)
			}
		})
	}
}

func TestDayDriversResponse(t *testing.T) {
	pool := testPool(t)
	ctx := context.Background()
	const day, unscored = "2026-11-27", "2026-11-28"
	st := store.New(pool)
	user, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, hrv_ms)
		SELECT $1::uuid, DATE '2026-11-27' - days_ago, CASE WHEN days_ago = 0 THEN 68 ELSE 52 END
		FROM generate_series(0, 14) AS g(days_ago)`, user.ID); err != nil {
		t.Fatal(err)
	}

	var log bytes.Buffer
	h := &handler{log: logx.NewWriter(&log, "api", slog.LevelWarn)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/days", h.days)
	mux.HandleFunc("GET /v1/days/{day}", h.day)

	var reads int
	var failure string
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = driverQueryTracer(func(ctx context.Context, data pgx.TraceQueryStartData) context.Context {
		if !strings.Contains(data.SQL, "day >= $2::date - 31") {
			return ctx
		}
		reads++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > optionalReadTimeout {
			t.Error("DriverDays needs its own optional read deadline")
			return ctx
		}
		switch failure {
		case "read_error":
			// Fail just this query while leaving the request and its other reads live.
			failed, cancel := context.WithCancel(ctx)
			cancel()
			return failed
		case "deadline":
			<-ctx.Done()
		}
		return ctx
	})
	traced, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	h.st = store.New(traced)

	get := func(t *testing.T, path string, out any) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		logCtx, fields := logx.NewContext(req.Context())
		fields.UserID = user.ID.String()
		mux.ServeHTTP(rec, asUser(req.WithContext(logCtx), user))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d %s", path, rec.Code, rec.Body.String())
		}
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
	getDetail := func(t *testing.T, date string) (map[string]any, map[string]any) {
		t.Helper()
		var detail map[string]any
		get(t, "/v1/days/"+date, &detail)
		score, ok := detail["score"].(map[string]any)
		if !ok {
			t.Fatalf("missing score on %s", date)
		}
		return detail, score
	}

	good, score := getDetail(t, day)
	want := []any{map[string]any{
		"metric": "hrv", "value": 68.0, "unit": "ms",
		"usual": map[string]any{"low": 52.0, "high": 52.0, "days": 14.0}, "position": "above",
	}}
	if !reflect.DeepEqual(score["drivers"], want) || reads != 1 {
		t.Fatalf("scored detail = %+v, driver reads = %d, want %+v and one read", score["drivers"], reads, want)
	}
	delete(score, "drivers")

	t.Run("placeholder", func(t *testing.T) {
		_, score := getDetail(t, unscored)
		if !reflect.DeepEqual(score["drivers"], []any{}) || reads != 1 {
			t.Errorf("placeholder drivers = %+v, driver reads = %d, want [] without another read", score["drivers"], reads)
		}
	})
	t.Run("list", func(t *testing.T) {
		var scores []map[string]any
		get(t, "/v1/days?from="+day+"&to="+day, &scores)
		if len(scores) != 1 {
			t.Fatalf("list has %d scores, want one", len(scores))
		}
		if _, ok := scores[0]["drivers"]; ok || reads != 1 {
			t.Errorf("list includes drivers = %v, driver reads = %d", ok, reads)
		}
	})
	t.Run("short history", func(t *testing.T) {
		_, score := getDetail(t, "2026-11-13")
		want := []any{map[string]any{
			"metric": "hrv", "value": 52.0, "unit": "ms", "usual": nil, "position": nil,
		}}
		if !reflect.DeepEqual(score["drivers"], want) {
			t.Errorf("short history drivers = %+v, want %+v", score["drivers"], want)
		}
	})
	for _, reason := range []string{"read_error", "deadline"} {
		t.Run(reason, func(t *testing.T) {
			log.Reset()
			failure = reason
			before := reads
			detail, score := getDetail(t, day)
			if _, ok := score["drivers"]; ok || !reflect.DeepEqual(detail, good) {
				t.Error("driver read failure should omit drivers and preserve the rest of the response")
			}
			if reads != before+1 {
				t.Errorf("driver reads = %d, want %d", reads, before+1)
			}
			var warning map[string]any
			if err := json.Unmarshal(log.Bytes(), &warning); err != nil {
				t.Fatalf("expected one warning, could not decode it: %v", err)
			}
			if warning["level"] != "WARN" || warning["msg"] != "drivers unavailable" || warning["reason"] != reason {
				t.Errorf("unexpected warning message or reason for %s", reason)
			}
			for key := range warning {
				switch key {
				case "time", "level", "service", "msg", "reason":
				default:
					t.Errorf("unexpected driver warning field %q", key)
				}
			}
		})
	}
}

type driverQueryTracer func(context.Context, pgx.TraceQueryStartData) context.Context

func (trace driverQueryTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return trace(ctx, data)
}

func (driverQueryTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}
