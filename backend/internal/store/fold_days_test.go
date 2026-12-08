package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/scoring/workoutdup"
)

// The tests of this file need no database.

// The days a fold queues for a removed copy are the dates the copy overlapped (model.LocalDatesOverlapping), besides
// its start, the day after for the sleep need and, with a session on it, the day before (Codex round 2 on #271,
// finding 3). Europe/Berlin springs forward on 2026-03-29, a 23-hour day: a copy from 23:30 CET on the 28th to
// 01:00 CEST on the 30th covers all of it, and start, start + 24 h (00:30 CEST on the 30th) and the end miss it.
func TestPlanFoldQueuesEveryDateTheRemovedCopyOverlaps(t *testing.T) {
	start := time.Date(2026, 3, 28, 22, 30, 0, 0, time.UTC) // 23:30 CET
	end := time.Date(2026, 3, 29, 23, 0, 0, 0, time.UTC)    // 01:00 CEST on the 30th
	older, newer := uuid.New(), uuid.New()
	rows := []foldRow{
		{Copy: workoutdup.Copy{ID: older, Source: "W", Activity: "hiking", Start: start, End: end, CreatedAt: start}},
		{Copy: workoutdup.Copy{ID: newer, Source: "W", Activity: "hiking", Start: start.Add(time.Second), End: end, CreatedAt: start.Add(time.Hour)}},
	}
	plan, err := planFold(context.Background(), rows, FoldScope{}, berlin)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Groups) != 1 || !slices.Equal(plan.drop, []uuid.UUID{older}) {
		t.Fatalf("groups %v drop %v, want one group dropping the older upload", plan.Groups, plan.drop)
	}
	if want := []string{"2026-03-28", "2026-03-29", "2026-03-30"}; !slices.Equal(plan.days, want) {
		t.Errorf("days = %v, want %v", plan.days, want)
	}

	// With a session on the removed copy the day before joins them.
	rows[0].hasSession = true
	if plan, err = planFold(context.Background(), rows, FoldScope{}, berlin); err != nil {
		t.Fatal(err)
	}
	if want := []string{"2026-03-27", "2026-03-28", "2026-03-29", "2026-03-30"}; !slices.Equal(plan.days, want) {
		t.Errorf("with a session: days = %v, want %v", plan.days, want)
	}
}
