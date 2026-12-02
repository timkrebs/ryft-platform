package main

import (
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/ryftage"
	"github.com/timkrebs/ryft/internal/scoring"
)

// The rescore job covers RescoreDays dates in chunks the engine accepts (scoring.MaxRangeDays, D22): consecutive,
// oldest first, no gap and no overlap, exactly [today-days+1, today].
func TestRescoreChunksCoverTheRangeExactly(t *testing.T) {
	today := time.Date(2026, 12, 2, 13, 30, 0, 0, time.UTC)
	for _, days := range []int{1, 2, 7, scoring.MaxRangeDays - 1, scoring.MaxRangeDays, scoring.MaxRangeDays + 1, ryftage.RescoreDays} {
		chunks := rescoreChunks(today, days)
		next := today.AddDate(0, 0, -(days - 1))
		covered := 0
		for i, c := range chunks {
			from, err := time.Parse(time.DateOnly, c.from)
			if err != nil {
				t.Fatal(err)
			}
			to, err := time.Parse(time.DateOnly, c.to)
			if err != nil {
				t.Fatal(err)
			}
			n, err := scoring.RangeDays(c.from, c.to)
			if err != nil || n+1 > scoring.MaxRangeDays || n < 0 {
				t.Errorf("days=%d chunk %d %v holds %d dates (%v); the engine takes at most %d", days, i, c, n+1, err, scoring.MaxRangeDays)
			}
			if from.Format(time.DateOnly) != next.Format(time.DateOnly) {
				t.Errorf("days=%d chunk %d starts %s; want %s (a gap or an overlap)", days, i, c.from, next.Format(time.DateOnly))
			}
			covered += n + 1
			next = to.AddDate(0, 0, 1)
		}
		if want := today.AddDate(0, 0, 1).Format(time.DateOnly); next.Format(time.DateOnly) != want || covered != days {
			t.Errorf("days=%d: chunks end before %s with %d dates; want before %s with %d", days, next.Format(time.DateOnly), covered, want, days)
		}
	}
	chunks := rescoreChunks(today, ryftage.RescoreDays)
	if len(chunks) != 2 || chunks[0].from != "2025-09-04" || chunks[0].to != "2026-10-08" ||
		chunks[1].from != "2026-10-09" || chunks[1].to != "2026-12-02" {
		t.Errorf("455 days = %v; want 2025-09-04..2026-10-08 (400) and 2026-10-09..2026-12-02 (55)", chunks)
	}
}
