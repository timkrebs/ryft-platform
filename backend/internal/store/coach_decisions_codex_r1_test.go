package store

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// failedMorning stores local today's first recovery (the commit the morning push is announced from),
// then runs the morning hook's enqueue with an outbox insert that fails, so its transaction (due marker,
// pending work, outbox row) rolls back and the hook only logs. It returns today. Nothing of the enqueue
// may remain: the caller asserts what the sweep does next.
func (r coachLogRig) failedMorning() string {
	r.t.Helper()
	today := r.date(0)
	recovery, sleep := 70, 420
	w, err := r.st.UpsertDailyScore(r.t.Context(), r.user, ScoreRow{DailyScore: model.DailyScore{
		Day: today, Recovery: &recovery, SleepActualMin: &sleep}})
	if err != nil {
		r.t.Fatal(err)
	}
	if !w.FirstRecovery {
		r.t.Fatal("the score write was not today's first recovery, the test would prove nothing")
	}
	outboxDown := errors.New("outbox insert failed")
	if err := r.st.EnqueueCoachDue(r.t.Context(), r.user, today, nil, "scored", func(pgx.Tx) error { return outboxDown }); !errors.Is(err, outboxDown) {
		r.t.Fatalf("the morning enqueue returned %v, want the outbox error", err)
	}
	if r.count("coach_decision_due") != 0 || len(r.pending()) != 0 {
		r.t.Fatal("the failed morning enqueue left a marker or pending work, its transaction must roll back")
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
