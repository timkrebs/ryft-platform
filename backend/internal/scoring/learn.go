package scoring

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

// The weekly sleep-baseline estimate (docs/SCORING.md → Sleep, D67).
const (
	learnHour    = 4                  // Sunday from 04:00 local time
	learnEvery   = 6 * 24 * time.Hour // an estimate younger than this is this week's
	learnDays    = 30                 // scored days the estimate looks at
	learnRescore = 7                  // days rescored when the baseline in use moves
)

// Outcomes of LearnBaseline (the metric's label), and of ReconcileLearnedBase as the store keeps them.
const (
	LearnApplied      = store.BaseApplied
	LearnKept         = store.BaseKept
	LearnInsufficient = store.BaseInsufficient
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
	// What admission required, rechecked when the estimate is stored (ReconcileLearnedBase does the same): with the
	// consent check on, the grant read here (the callers admit the account first, Engine.Admits), and none stores nothing.
	// A grant withdrawn since (the erasure of health data on request) stores nothing: the weekly pass never writes a learned need back
	// after a withdrawal.
	user, _, err := e.st.GetUser(ctx, userID)
	if err != nil {
		return "", err
	}
	var grant *model.Consent
	if e.consent == config.ModeOn {
		// No current grant (a withdrawal between the caller's admission and this read) leaves nothing to recheck, so
		// nothing is stored.
		if user.Consent == nil {
			return LearnInsufficient, nil
		}
		grant = user.Consent
	}
	minutes, ok, err := e.learnedBase(ctx, userID, today)
	if err != nil {
		return "", err
	}
	if !ok {
		return LearnInsufficient, nil
	}
	changed, err := e.st.SetLearnedBaseUnder(ctx, userID, minutes, grant)
	if errors.Is(err, store.ErrConsentChanged) {
		return LearnInsufficient, nil
	}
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

// afterReconcileWindow, nil outside tests, runs in ReconcileLearnedBase between the window's rescore and the decision.
var afterReconcileWindow func(userID uuid.UUID)

// LearnReset is ReconcileLearnedBase's outcome when a learned base the measured nights cannot confirm went back to
// the default.
const LearnReset = store.BaseReset

// ReconcileLearnedBase is the rescore job's first step for an account (D340), decided once per ModelVersion. A base
// an older model learned may rest on nights the learner no longer counts (phone estimates), and the weekly estimate
// keeps a stored base when it finds too few nights. So the learner's window (learnDays dates through today and the
// day before) is rescored with the base in use, and the estimate runs on those rows: a confirmed estimate is stored as
// LearnBaseline stores it (LearnApplied, LearnKept); an unconfirmed one is dropped and an automatic base goes back to
// the default (LearnReset, or LearnInsufficient when that changes nothing). A base set by hand is never changed. It
// rescores nothing else: the job's range follows, scored with the reconciled base.
//
// The outcome is stored with the base, in one statement, for ModelVersion (store.ReconcileSleepBase). A decision
// already stored for ModelVersion is returned as it is, without the window, the estimate or a write: a retry, or a
// rerun after the range was scored with the new base, would otherwise learn from rows scored with that base, and the
// base moves recovery through sleep performance, so an account whose nights sit at the recovery threshold could end on
// another base. The store checks the decision again under the row lock, so of two concurrent runs one decides. The
// next model version reconciles afresh; the weekly LearnBaseline does not look at the decision.
//
// The account is admitted as a day is (ErrNoConsent); the estimate and the write run under the withdrawal lock, and
// with the consent check on they need the grant that admitted the account to be still the current one (ErrNoConsent
// otherwise, and nothing changes).
func (e *Engine) ReconcileLearnedBase(ctx context.Context, userID uuid.UUID, today string) (string, error) {
	from, tomorrow := LearnWindowFrom(today), addDays(today, 1)
	if from == "" || tomorrow == "" {
		return "", fmt.Errorf("bad day %q", today)
	}
	// Admission as the job checks it (Admits); the window's days count a warn-mode refusal themselves.
	user, _, err := e.st.GetUser(ctx, userID)
	if err != nil {
		return "", err
	}
	if !e.Admits(user) {
		return "", ErrNoConsent
	}
	decidedFor, outcome, err := e.st.SleepBaseReconciled(ctx, userID)
	if err != nil {
		return "", err
	}
	if decidedFor == ModelVersion {
		e.log.InfoContext(ctx, "sleep baseline reconciled", "outcome", outcome, "repeat", true)
		return outcome, nil
	}
	if err := e.ComputeRangeChunk(ctx, userID, from, today); err != nil {
		return "", fmt.Errorf("rescore the learning window: %w", err)
	}
	if afterReconcileWindow != nil {
		afterReconcileWindow(userID)
	}
	// What admission required, rechecked: with the consent check on, the grant it saw; otherwise nothing.
	var grant *model.Consent
	if e.consent == config.ModeOn {
		grant = user.Consent
	}
	outcome, decided, err := e.st.ReconcileSleepBase(ctx, userID, store.BaseReconcile{
		Model: ModelVersion, Grant: grant, Before: tomorrow, Days: learnDays + 1,
		Estimate: func(hist []store.History) (int, bool) { return LearnedSleepBase(today, hist) },
	})
	if errors.Is(err, store.ErrConsentChanged) {
		return "", ErrNoConsent
	}
	if err != nil {
		return "", err
	}
	// Not the minutes: a person's usual sleep is a health value.
	e.log.InfoContext(ctx, "sleep baseline reconciled", "outcome", outcome, "repeat", !decided)
	return outcome, nil
}
