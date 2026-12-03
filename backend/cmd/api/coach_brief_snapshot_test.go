package main

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// afterQueryTrace runs its hook once, when the first statement that contains every one of match has ended.
type afterQueryTrace struct {
	mu    sync.Mutex
	match []string
	hook  func()
}

type tracedSQL struct{}

func (a *afterQueryTrace) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	return context.WithValue(ctx, tracedSQL{}, data.SQL)
}

func (a *afterQueryTrace) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	sql, _ := ctx.Value(tracedSQL{}).(string)
	a.mu.Lock()
	hook := a.hook
	for _, part := range a.match {
		if !strings.Contains(sql, part) {
			hook = nil
		}
	}
	if hook != nil {
		a.hook = nil
	}
	a.mu.Unlock()
	if hook != nil {
		hook()
	}
}

func (a *afterQueryTrace) arm(hook func()) {
	a.mu.Lock()
	a.hook = hook
	a.mu.Unlock()
}

// A check-in is hidden once a wearable night exists for its day. The brief reads the scores and the check-ins
// together: a wearable score that commits between two separate reads must not leave the day with neither input.
func TestCoachBriefMorningInputsComeFromOneSnapshot(t *testing.T) {
	pool := testPool(t)
	trace := &afterQueryTrace{match: []string{"calibrating_reason", "FROM daily_scores d WHERE"}}
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = trace
	traced, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	rig := &recoveryRig{now: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
	rig.nutritionRig = newNutritionRigOnPool(t, pool, func(h *handler) {
		h.st = store.New(traced)
		h.coachingClock = func() time.Time { return rig.now }
	})
	if err := db.Seed(t.Context(), pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	u := rig.user()
	ctx := t.Context()
	for _, key := range []string{model.FlagTodayRecommendation, model.FlagRecoveryCheckin} {
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{u}}); err != nil {
			t.Fatal(err)
		}
	}
	day := rig.now.Format(time.DateOnly)
	yesterday := rig.now.AddDate(0, 0, -1).Format(time.DateOnly)
	// calibrating defaults to true (0001): a wearable recovery without calibrating=false reads as short_history.
	const wearable = `INSERT INTO daily_scores(user_id,day,recovery,strain,sleep_actual_min,sleep_has_stages,details,
		calibrating,baseline_days,baseline_hrv_days,baseline_rhr_days) VALUES ($1,$2,$3,5.2,470,true,'{}',false,7,7,7)`
	if _, err := rig.pool.Exec(ctx, wearable, u, yesterday, 70); err != nil {
		t.Fatal(err)
	}
	rig.call(u, http.MethodPut, checkins+day, night(day, 7, 6), 200, nil)

	// Today's wearable night commits right after the brief read the scores.
	fired := false
	trace.arm(func() {
		fired = true
		if _, err := rig.pool.Exec(ctx, wearable, u, day, 40); err != nil {
			t.Error(err)
		}
	})
	var brief model.CoachBrief
	rig.call(u, http.MethodGet, coachBriefPath, nil, 200, &brief)
	if !fired {
		t.Fatal("the scores query was not seen")
	}
	if brief.Day != day || brief.Stale {
		t.Fatalf("the brief fell back to %s (stale %v) with today's check-in stored", brief.Day, brief.Stale)
	}
}
