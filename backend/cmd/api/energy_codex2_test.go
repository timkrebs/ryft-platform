package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// Codex's second round on #270 (D310).

// The optional reads of net energy, the diary's (flags and totals) and the weigh-in's, share one deadline: a day route
// waits optionalReadTimeout at most for all of them together, not once per read. Both are blocked here by a lock on
// feature_flags (the diary's flags read and the weigh-in's sync.fitness_types read): with a deadline per read the
// route waited twice.
func TestDayEnergyOptionalReadsShareOneDeadline(t *testing.T) {
	var h *handler
	rig := newNutritionRig(t, func(x *handler) { h = x })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	lock, err := rig.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(context.Background()) }()
	if _, err := lock.Exec(ctx, `LOCK TABLE feature_flags IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	birth, sex := 1990, "female"
	user := model.User{ID: uuid.New(), BirthYear: &birth, Sex: &sex,
		Consent: &model.Consent{ID: 1, PolicyVersion: "2026-11-28"}} // names profile body data: the weigh-in is read
	if !namesProfileBody(user) {
		t.Fatal("the test needs a consent that names profile body data")
	}
	const day = "2026-11-01"
	rows := []model.DailyScore{{Day: day}} // no measured resting total: the estimate is needed
	now := time.Date(2026, time.November, 2, 12, 0, 0, 0, time.UTC)

	start := time.Now()
	if err := h.withDayEnergy(ctx, user, day, day, now, rows); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > optionalReadTimeout+optionalReadTimeout/2 {
		t.Fatalf("the optional reads took %v, want one deadline of %v for all of them", took, optionalReadTimeout)
	}
	if rows[0].Energy == nil || rows[0].Energy.IntakeKcal != nil || rows[0].Energy.RestingKcal != nil {
		t.Fatal("intake and the estimate must read as unknown when their reads ran out of time")
	}
	logs := rig.logs.String()
	for _, line := range []string{"net energy: diary totals unavailable", "net energy: weight unavailable"} {
		if strings.Count(logs, line) != 1 {
			t.Fatalf("want the warn line %q once", line)
		}
	}
}
