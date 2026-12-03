package store

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// score stores the first recovery of the local day `back` days ago, with a night of sleep unless sleep is 0,
// and returns what UpsertDailyScore reported (the commit the morning push is announced from).
func (r coachLogRig) score(back, sleep int) ScoreWrite {
	r.t.Helper()
	recovery := 70
	row := model.DailyScore{Day: r.date(back), Recovery: &recovery}
	if sleep > 0 {
		row.SleepActualMin = &sleep
	}
	w, err := r.st.UpsertDailyScore(r.t.Context(), r.user, ScoreRow{DailyScore: row, LocalToday: r.date(0)})
	if err != nil {
		r.t.Fatal(err)
	}
	return w
}

// marker is the day's due marker as stored; ok is false when there is none.
func (r coachLogRig) marker(day string) (due time.Time, trigger string, emitted *time.Time, ok bool) {
	r.t.Helper()
	err := r.db.QueryRow(r.t.Context(), `SELECT due_at,trigger,emitted_at FROM coach_decision_due WHERE user_id=$1 AND day=$2::date`,
		r.user, day).Scan(&due, &trigger, &emitted)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		r.t.Fatal(err)
	}
	return due, trigger, emitted, err == nil
}

// failedMorning stores local today's first recovery (the commit the morning push is announced from),
// then runs the morning hook's enqueue with an outbox insert that fails, so its transaction (pending work,
// outbox row, emitted_at) rolls back and the hook only logs. It returns today. The due marker is the one
// thing that stays: the score wrote it (D361 item 2), unemitted, and the caller asserts what the sweep does next.
func (r coachLogRig) failedMorning() string {
	r.t.Helper()
	today := r.date(0)
	if w := r.score(0, 420); !w.FirstRecovery {
		r.t.Fatal("the score write was not today's first recovery, the test would prove nothing")
	}
	outboxDown := errors.New("outbox insert failed")
	if err := r.st.EnqueueCoachDue(r.t.Context(), r.user, today, nil, "scored", func(pgx.Tx) error { return outboxDown }); !errors.Is(err, outboxDown) {
		r.t.Fatalf("the morning enqueue returned %v, want the outbox error", err)
	}
	if _, _, emitted, ok := r.marker(today); !ok || emitted != nil || len(r.pending()) != 0 {
		r.t.Fatal("after the failed enqueue the score's marker must stay unemitted and no work may be pending")
	}
	return today
}

// sweep is the end-of-day sweep's call for day: due = local midnight after it, as cmd/scoring's coachDue
// sends it. It returns how often the outbox insert ran.
func (r coachLogRig) sweep(day string) int {
	r.t.Helper()
	emits := 0
	end := civilDay(day).AddDate(0, 0, 1)
	if err := r.st.EnqueueCoachDue(r.t.Context(), r.user, day, &end, model.CoachDueEndOfDay,
		func(pgx.Tx) error { emits++; return nil }); err != nil {
		r.t.Fatal(err)
	}
	return emits
}

func (r coachLogRig) kinds(day string) (row, outcome bool) {
	r.t.Helper()
	for _, work := range r.pending() {
		if work.Day == day {
			row = row || work.Kind == "row"
			outcome = outcome || work.Kind == "outcome"
		}
	}
	return row, outcome
}

// X1 (high). Today's first recovery is committed, the morning enqueue then fails and only logs;
// FirstRecovery never fires again, so the end-of-day sweep is the first call that writes the due marker,
// and it writes due = midnight. D361: the due moment is fixed at the morning score, a grant given after
// it must not admit that day. Here the account's grant does not name the log at the score, and a naming
// grant arrives at noon (modelled as: after the score, before the sweep).
func TestCoachFailedMorningEnqueueDoesNotAdmitALaterGrant(t *testing.T) {
	r := newCoachLogRig(t)
	r.grant("X") // current at the score, does not name the log
	today := r.failedMorning()
	r.grant("B") // names the log, granted after the score
	granted := r.current().GrantedAt

	r.sweep(today)

	if row, _ := r.kinds(today); row || r.count("coach_decisions") != 0 {
		t.Fatal("a grant given after the morning score admitted today's decision row through the end-of-day marker")
	}
	var due time.Time
	err := r.db.QueryRow(t.Context(), `SELECT due_at FROM coach_decision_due WHERE user_id=$1 AND day=$2::date`, r.user, today).Scan(&due)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		t.Fatal(err)
	}
	if err == nil && !due.Before(granted) {
		t.Fatalf("the due marker is %s, not before the later grant at %s: the due moment moved past the score", due, granted)
	}
}

// X1 guard (green before and after a fix). Same failed morning, but the naming grant is 10 days older
// than the score (the rig's grant A), so the end-of-day retry still admits the row and emits once.
func TestCoachFailedMorningEnqueueStillAdmitsAnEarlierGrant(t *testing.T) {
	r := newCoachLogRig(t)
	today := r.failedMorning()

	if emits := r.sweep(today); emits != 1 {
		t.Fatalf("the end-of-day retry emitted %d times, want once", emits)
	}
	if row, _ := r.kinds(today); !row {
		t.Fatal("the end-of-day retry did not admit the row for a grant older than the score")
	}
}

// X5 (medium). Day D has a decision row. The user's flag is then turned off and no morning event comes for
// D+1. The sweep for D+1 returns early on the flag (EnqueueCoachDue: `else if trigger == end_of_day`), so
// no outcome for D is ever admitted and D stays without an outcome. The flag gates new rows only: D+1
// gets no row and no row work, D gets its outcome.
func TestCoachFlagOffStillFinalizesTheExistingDecision(t *testing.T) {
	r := newCoachLogRig(t)
	d, next := r.date(2), r.date(1)
	r.enqueue(2, model.CoachDueEndOfDay)
	r.write(r.pending()[0], r.current(), "hold")
	if len(r.rows()) != 1 || len(r.pending()) != 0 {
		t.Fatal("setup: day D must have its row and no work left")
	}
	if _, _, err := r.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagTodayRecommendation, Enabled: false,
		AllowUserIDs: []uuid.UUID{r.user}}); err != nil {
		t.Fatal(err)
	}

	// CoachDueCandidates does not read the flag: D+1 is listed for the sweep (the skip for a flag-off
	// account is in cmd/scoring's coachDue, which has no injectable policy list, see the hand-back).
	candidates, err := r.st.CoachDueCandidates(t.Context(), []string{"A"})
	if err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, c := range candidates {
		listed = listed || c.User == r.user && c.Day == next
	}
	if !listed {
		t.Fatalf("CoachDueCandidates does not list (user, %s) for a flag-off account", next)
	}

	r.sweep(next)

	for _, work := range r.pending() {
		if work.Kind != "outcome" {
			t.Fatalf("flag off admitted %+v: only the outcome of an existing decision may be admitted", work)
		}
		strain := 11.0
		if err := r.st.WriteCoachOutcome(t.Context(), r.user, work, r.current(), r.st.CoachDecisionNames,
			model.CoachOutcome{Strain: &strain}); err != nil {
			t.Fatal(err)
		}
	}
	rows := r.rows()
	if len(rows) != 1 || rows[0].Day != d {
		t.Fatalf("decision rows = %+v, want exactly day %s: the flag must not admit a row for %s", rows, d, next)
	}
	if rows[0].Outcome == nil {
		t.Fatalf("day %s kept no outcome: the end-of-day sweep for %s skipped the account because its flag is off", d, next)
	}
	if row, _ := r.kinds(next); row || len(r.pending()) != 0 {
		t.Fatal("flag-off account has row work for the next day or work left over")
	}
}

// lateGrantAfterFailedMorning is Codex r2's scenario. Two policy versions name the log. D (yesterday) has its
// decision row, written under grant A. Then D+1's (today's) morning enqueue fails after the score committed its
// due marker, and the user accepts naming grant B (no withdrawal) after that due moment. The flag is set as
// asked before the failed morning. It returns D, D+1 and grant B, with the end-of-day sweep still to run.
func (r coachLogRig) lateGrantAfterFailedMorning(flagOn bool) (d, next string, grantB *model.Consent) {
	r.t.Helper()
	d = r.date(1)
	r.enqueue(1, model.CoachDueEndOfDay)
	r.write(r.pending()[0], r.current(), "hold")
	if len(r.rows()) != 1 || len(r.pending()) != 0 {
		r.t.Fatal("setup: day D must have its row and no work left")
	}
	if !flagOn {
		r.flagOff()
	}
	next = r.failedMorning()
	r.grant("B")
	grantB = r.current()
	if due, _, _, _ := r.marker(next); !grantB.GrantedAt.After(due) {
		r.t.Fatalf("setup: grant B at %s is not after D+1's due moment %s, the test would prove nothing", grantB.GrantedAt, due)
	}
	return d, next, grantB
}

// drainOutcomes writes the outcome of every pending outcome record under the grant that is current now, as the
// delivery does, and fails on any other kind of work.
func (r coachLogRig) drainOutcomes() {
	r.t.Helper()
	for _, work := range r.pending() {
		if work.Kind != "outcome" {
			r.t.Fatalf("admitted %+v: only an outcome may be admitted here", work)
		}
		strain := 11.0
		if err := r.st.WriteCoachOutcome(r.t.Context(), r.user, work, r.current(), r.st.CoachDecisionNames,
			model.CoachOutcome{Strain: &strain}); err != nil {
			r.t.Fatalf("the outcome of %s admitted under grant %d was refused: %v", work.Day, work.GrantID, err)
		}
	}
}

// Codex r2 on X5. The stored due moment (the grant given before it) governs a NEW row only. D's decision row
// survives under grant A; the grant B accepted after D+1's due moment must still finalize D, whatever its
// granted_at, and D+1 gets no row. D361: D finalizes under B.
func TestCoachLateGrantStillFinalizesTheSurvivingRow(t *testing.T) {
	r := newCoachLogRig(t)
	d, next, grantB := r.lateGrantAfterFailedMorning(false)

	r.sweep(next)

	if pending := r.pending(); len(pending) != 1 || pending[0].Day != d || pending[0].Kind != "outcome" || pending[0].GrantID != grantB.ID {
		t.Fatalf("pending after the sweep = %+v, want the outcome of %s under grant B (%d)", pending, d, grantB.ID)
	}
	r.drainOutcomes()

	rows := r.rows()
	if len(rows) != 1 || rows[0].Day != d {
		t.Fatalf("decision rows = %+v, want exactly day %s: the late grant must not admit a row for %s", rows, d, next)
	}
	if rows[0].Outcome == nil {
		t.Fatalf("day %s kept no outcome: the grant given after %s's due moment skipped it", d, next)
	}
	if row, outcome := r.kinds(next); row || outcome || len(r.pending()) != 0 {
		t.Fatal("work is left over or queued for the day of the late grant")
	}
	if _, _, emitted, ok := r.marker(next); !ok || emitted == nil {
		t.Fatal("the sweep did not settle the marker")
	}
}

// Guard (green before and after the fix) for the same scenario with the flag on: a grant given after D+1's
// due moment still admits no row for D+1, the cutoff governs new rows.
func TestCoachLateGrantAdmitsNoNewRowWithTheFlagOn(t *testing.T) {
	r := newCoachLogRig(t)
	d, next, _ := r.lateGrantAfterFailedMorning(true)

	r.sweep(next)
	r.drainOutcomes()

	if row, _ := r.kinds(next); row || r.count("coach_decision_pending") != 0 {
		t.Fatal("a grant given after the due moment admitted a row for the day")
	}
	if rows := r.rows(); len(rows) != 1 || rows[0].Day != d {
		t.Fatalf("decision rows = %+v, want exactly day %s", rows, d)
	}
}

func (r coachLogRig) flagOff() {
	r.t.Helper()
	if _, _, err := r.st.PutFlag(r.t.Context(), model.FeatureFlag{Key: model.FlagTodayRecommendation, Enabled: false,
		AllowUserIDs: []uuid.UUID{r.user}}); err != nil {
		r.t.Fatal(err)
	}
}

// X1: the score itself fixes the morning due moment (same statement as the first-recovery transition), whatever
// the flag and the consent, once, and only for the local today after a night with sleep.
func TestUpsertDailyScoreFixesTheMorningDueMarker(t *testing.T) {
	t.Run("first recovery of today", func(t *testing.T) {
		r := newCoachLogRig(t)
		if !r.score(0, 420).FirstRecovery {
			t.Fatal("not the first recovery")
		}
		due, trigger, emitted, ok := r.marker(r.date(0))
		if !ok || trigger != "scored" || emitted != nil || time.Since(due) > time.Minute || due.After(time.Now().Add(time.Minute)) {
			t.Fatalf("marker = %v %q %v %v, want one unemitted 'scored' marker at the score's clock", due, trigger, emitted, ok)
		}
		// A re-score is not the first recovery: the due moment never moves.
		if r.score(0, 400).FirstRecovery {
			t.Fatal("a re-score was the first recovery")
		}
		if again, _, _, _ := r.marker(r.date(0)); !again.Equal(due) {
			t.Fatalf("the due moment moved from %s to %s", due, again)
		}
	})
	t.Run("whatever the flag and the consent", func(t *testing.T) {
		r := newCoachLogRig(t)
		r.flagOff()
		if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
			t.Fatal(err)
		}
		r.score(0, 420)
		if _, _, _, ok := r.marker(r.date(0)); !ok {
			t.Fatal("no marker for an account with the flag off and no consent: the due moment is a fact about the day")
		}
	})
	for name, c := range map[string]struct{ back, sleep int }{
		"a night without sleep": {0, 0}, "a past day": {1, 420},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCoachLogRig(t)
			r.score(c.back, c.sleep)
			if _, _, _, ok := r.marker(r.date(c.back)); ok {
				t.Fatal("a marker was written for a score that is not a morning's")
			}
		})
	}
	t.Run("no recovery", func(t *testing.T) {
		r := newCoachLogRig(t)
		sleep := 420
		if _, err := r.st.UpsertDailyScore(t.Context(), r.user, ScoreRow{DailyScore: model.DailyScore{Day: r.date(0), SleepActualMin: &sleep}, LocalToday: r.date(0)}); err != nil {
			t.Fatal(err)
		}
		if _, _, _, ok := r.marker(r.date(0)); ok {
			t.Fatal("a marker was written before the first recovery")
		}
		if !r.score(0, 420).FirstRecovery {
			t.Fatal("the recovery that follows is the first one")
		}
		if _, _, _, ok := r.marker(r.date(0)); !ok {
			t.Fatal("the first recovery wrote no marker")
		}
	})
}

// X1: the retry that follows a failed morning enqueue emits once, admits against the score's due moment and
// settles the marker, so the next sweep has nothing to do.
func TestCoachFailedMorningRetryEmitsOnceAndSettles(t *testing.T) {
	r := newCoachLogRig(t)
	today := r.failedMorning()
	if emits := r.sweep(today); emits != 1 {
		t.Fatalf("the retry emitted %d times, want once", emits)
	}
	if _, _, emitted, _ := r.marker(today); emitted == nil {
		t.Fatal("the retry left the marker unemitted")
	}
	if emits := r.sweep(today); emits != 0 {
		t.Fatalf("a second sweep emitted %d times", emits)
	}
	if r.count("coach_decision_pending") != 1 {
		t.Fatalf("pending = %+v, want the one row of the day", r.pending())
	}
}

// X1: an unemitted marker keeps its day a candidate of the sweep until the enqueue settles it.
func TestCoachDueCandidatesListUnemittedMarkers(t *testing.T) {
	r := newCoachLogRig(t)
	yesterday := r.date(1)
	r.exec(`INSERT INTO coach_decision_due (user_id,day,due_at,trigger) VALUES ($1,$2::date,now()-interval '20 hours','scored')`, r.user, yesterday)
	listed := func() bool {
		t.Helper()
		all, err := r.st.CoachDueCandidates(t.Context(), []string{"A"})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range all {
			if c.User == r.user && c.Day == yesterday {
				return true
			}
		}
		return false
	}
	if !listed() {
		t.Fatal("a marker that was never emitted dropped its day from the sweep")
	}
	if emits := r.sweep(yesterday); emits != 1 || listed() {
		t.Fatalf("after the retry: emits %d, listed %v", emits, listed())
	}
}

// X5: with the flag off the marker is still fixed and the morning push still emits, but no row is queued;
// an end-of-day sweep that admits nothing emits nothing and still settles the marker.
func TestCoachFlagOffFixesTheMarkerAndQueuesNoRow(t *testing.T) {
	r := newCoachLogRig(t)
	r.flagOff()
	if emits := r.enqueue(0, "scored"); emits != 1 {
		t.Fatalf("the morning enqueue emitted %d times with the flag off, want once (the push)", emits)
	}
	if _, _, emitted, ok := r.marker(r.date(0)); !ok || emitted == nil || len(r.pending()) != 0 {
		t.Fatal("flag off: want a settled marker and no pending work")
	}
	yesterday := r.date(1)
	if emits := r.sweep(yesterday); emits != 0 {
		t.Fatalf("a flag-off sweep with nothing to admit emitted %d times", emits)
	}
	if _, _, emitted, ok := r.marker(yesterday); !ok || emitted == nil {
		t.Fatal("the flag-off sweep did not settle the marker, the account would be locked again on the next tick")
	}
	if r.sweep(yesterday) != 0 || len(r.pending()) != 0 {
		t.Fatal("a second flag-off sweep did work")
	}
}
