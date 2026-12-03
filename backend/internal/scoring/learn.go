package scoring

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/metrics"
)

// The weekly sleep-baseline estimate (docs/SCORING.md → Sleep, D67).
const (
	learnHour    = 4                  // Sunday from 04:00 local time
	learnEvery   = 6 * 24 * time.Hour // an estimate younger than this is this week's
	learnDays    = 30                 // scored days the estimate looks at
	learnRescore = 7                  // days rescored when the baseline in use moves
)

// Outcomes of LearnBaseline (the metric's label).
const (
	LearnApplied      = "applied"
	LearnKept         = "kept"
	LearnInsufficient = "insufficient"
)

// LearnDue says whether the weekly estimate is due: now is the user's local
// time, learnedAt the last estimate (nil: none yet).
func LearnDue(now time.Time, learnedAt *time.Time) bool {
	if now.Weekday() != time.Sunday || now.Hour() < learnHour {
		return false
	}
	return learnedAt == nil || now.Sub(*learnedAt) >= learnEvery
}

// LearnBaseline estimates the user's sleep baseline from the last 30 calendar
// days up to today (local) and stores it; with too few nights it keeps the stored
// one (ReconcileLearnedBase drops it in the rescore). When the baseline in use moves (the
// user did not set it by hand), the last 7 days are rescored with it here,
// oldest first, so the need and debt chain through the new value.
func (e *Engine) LearnBaseline(ctx context.Context, userID uuid.UUID, today string) (outcome string, err error) {
	defer func() {
		if err != nil {
			outcome = "error"
		}
		metrics.SleepBaseLearned.WithLabelValues(outcome).Inc()
	}()
	d, err := time.Parse("2006-01-02", today)
	if err != nil {
		return "", fmt.Errorf("bad day %q: %w", today, err)
	}
	minutes, ok, err := e.learnedBase(ctx, userID, today)
	if err != nil {
		return "", err
	}
	if !ok {
		return LearnInsufficient, nil
	}
	changed, err := e.st.SetLearnedBase(ctx, userID, minutes)
	if err != nil {
		return "", err
	}
	// Not the minutes: a person's usual sleep is a health value.
	e.log.InfoContext(ctx, "sleep baseline learned", "applied", changed)
	if !changed {
		return LearnKept, nil
	}
	from := d.AddDate(0, 0, -(learnRescore - 1)).Format("2006-01-02")
	if err := e.ComputeRange(ctx, userID, from, today); err != nil {
		return "", fmt.Errorf("rescore after learning: %w", err)
	}
	return LearnApplied, nil
}

// learnedBase runs LearnedSleepBase on the learnDays dates through today, read with the day before them, whose
// strain decides the oldest night (D341).
func (e *Engine) learnedBase(ctx context.Context, userID uuid.UUID, today string) (int, bool, error) {
	tomorrow := addDays(today, 1)
	if tomorrow == "" {
		return 0, false, fmt.Errorf("bad day %q", today)
	}
	hist, err := e.st.ScoreHistory(ctx, userID, tomorrow, learnDays+1)
	if err != nil {
		return 0, false, err
	}
	minutes, ok := LearnedSleepBase(today, hist)
	return minutes, ok, nil
}

// LearnWindowFrom is the first date ReconcileLearnedBase rescores for today: the learner's 30 dates and the day
// before them ("" for a bad day).
func LearnWindowFrom(today string) string { return addDays(today, -learnDays) }

// LearnReset is ReconcileLearnedBase's outcome when a learned base the measured nights cannot confirm went back to
// the default.
const LearnReset = "reset"

// ReconcileLearnedBase is the rescore job's first step for an account (D340). A base an older model learned may rest
// on nights the learner no longer counts (phone estimates), and the weekly estimate keeps a stored base when it
// finds too few nights. So the learner's window (learnDays dates through today and the day before) is rescored with
// the base in use, and the estimate runs on those rows: a confirmed estimate is stored as LearnBaseline stores it
// (LearnApplied, LearnKept); an unconfirmed one is dropped and an automatic base goes back to the default (LearnReset,
// or LearnInsufficient when that changes nothing). A base set by hand is never changed. It rescores nothing else: the
// job's range follows, scored with the reconciled base. Every step sets absolute values from the rows it reads, so a
// retry is safe; but the window is scored with the base in use before the estimate, and that base moves recovery
// through sleep performance, so a rerun after the range was scored with a new base reconciles from those rows and can
// end on another base for an account whose nights sit at the recovery threshold.
func (e *Engine) ReconcileLearnedBase(ctx context.Context, userID uuid.UUID, today string) (string, error) {
	from := LearnWindowFrom(today)
	if from == "" {
		return "", fmt.Errorf("bad day %q", today)
	}
	if err := e.ComputeRangeChunk(ctx, userID, from, today); err != nil {
		return "", fmt.Errorf("rescore the learning window: %w", err)
	}
	minutes, ok, err := e.learnedBase(ctx, userID, today)
	if err != nil {
		return "", err
	}
	var changed bool
	outcome := LearnInsufficient
	if ok {
		if changed, err = e.st.SetLearnedBase(ctx, userID, minutes); err != nil {
			return "", err
		}
		outcome = LearnKept
		if changed {
			outcome = LearnApplied
		}
	} else {
		if changed, err = e.st.ResetLearnedBase(ctx, userID); err != nil {
			return "", err
		}
		if changed {
			outcome = LearnReset
		}
	}
	// Not the minutes: a person's usual sleep is a health value.
	e.log.InfoContext(ctx, "sleep baseline reconciled", "outcome", outcome)
	return outcome, nil
}
