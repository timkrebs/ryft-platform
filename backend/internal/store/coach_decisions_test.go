package store

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

type coachLogRig struct {
	t    *testing.T
	st   *Store
	db   *pgxpool.Pool
	user uuid.UUID
}

func newCoachLogRig(t *testing.T) coachLogRig {
	t.Helper()
	st, pool := testStore(t)
	r := coachLogRig{t: t, st: st, db: pool, user: uuid.New()}
	st.CoachLogNames = func(version string) bool { return version == "A" || version == "B" }
	r.exec(`INSERT INTO users (id,tz) VALUES ($1,'UTC')`, r.user)
	if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagTodayRecommendation, Enabled: true,
		AllowUserIDs: []uuid.UUID{r.user}}); err != nil {
		t.Fatal(err)
	}
	r.grant("A")
	r.exec(`UPDATE consents SET granted_at=now()-interval '10 days' WHERE user_id=$1`, r.user)
	return r
}

func (r coachLogRig) exec(query string, args ...any) {
	r.t.Helper()
	if _, err := r.db.Exec(r.t.Context(), query, args...); err != nil {
		r.t.Fatal(err)
	}
}

// date is the test user's local date `back` days ago by the database clock in the user's zone (UTC), the
// clock admitCoachDue compares with, never the test process's: a Go date and the database's can differ
// around midnight and on a machine with another zone.
func (r coachLogRig) date(back int) string {
	r.t.Helper()
	var day string
	if err := r.db.QueryRow(r.t.Context(), `SELECT ((clock_timestamp() AT TIME ZONE tz)::date - $2::int)::text FROM users WHERE id=$1`,
		r.user, back).Scan(&day); err != nil {
		r.t.Fatal(err)
	}
	return day
}

func (r coachLogRig) grant(version string) {
	r.t.Helper()
	if err := r.st.GrantConsent(r.t.Context(), r.user, version, nil); err != nil {
		r.t.Fatal(err)
	}
}

func (r coachLogRig) current() *model.Consent {
	r.t.Helper()
	u, err := r.st.CoachSubject(r.t.Context(), r.user)
	if err != nil {
		r.t.Fatal(err)
	}
	return u.Consent
}

func (r coachLogRig) enqueue(back int, trigger string) int {
	r.t.Helper()
	emits := 0
	var at *time.Time
	if trigger == model.CoachDueEndOfDay {
		day := civilDay(r.date(back))
		end := day.AddDate(0, 0, 1)
		at = &end
	}
	err := r.st.EnqueueCoachDue(r.t.Context(), r.user, r.date(back), at, trigger, func(pgx.Tx) error { emits++; return nil })
	if err != nil {
		r.t.Fatal(err)
	}
	return emits
}

func (r coachLogRig) pending() []CoachPending {
	r.t.Helper()
	work, err := r.st.CoachPending(r.t.Context(), r.user, r.date(0))
	if err != nil {
		r.t.Fatal(err)
	}
	return work
}

func (r coachLogRig) rows() []model.CoachDecision {
	r.t.Helper()
	rows, err := r.st.CoachDecisions(r.t.Context(), r.user, r.date(399), r.date(0))
	if err != nil {
		r.t.Fatal(err)
	}
	return rows
}

func (r coachLogRig) write(work CoachPending, grant *model.Consent, stance string) {
	r.t.Helper()
	if err := r.st.WriteCoachDecision(r.t.Context(), r.user, work, grant, r.st.CoachDecisionNames,
		model.CoachDecision{Brief: model.CoachBrief{Day: work.Day, Stance: stance}, ModelVersion: "test", CoachingVersion: "test"}); err != nil {
		r.t.Fatal(err)
	}
}

func (r coachLogRig) count(table string) int {
	r.t.Helper()
	var n int
	if err := r.db.QueryRow(r.t.Context(), "SELECT count(*) FROM "+table+" WHERE user_id=$1", r.user).Scan(&n); err != nil {
		r.t.Fatal(err)
	}
	return n
}

func TestEnqueueCoachDueFixesTheDueMoment(t *testing.T) {
	r := newCoachLogRig(t)
	if r.enqueue(0, "scored") != 1 || r.enqueue(0, model.CoachDueEndOfDay) != 0 ||
		r.enqueue(2, "scored") != 1 || r.count("coach_decision_due") != 1 || len(r.pending()) != 1 {
		t.Fatal("morning and sweep must share one due marker and late scoring cannot admit another")
	}
}

// The sweep takes the account lock only for a (user, day) that has no due marker: the candidates are the
// last three local days, today excluded, minus the marked ones, for accounts whose grant names the log.
func TestCoachDueCandidatesSkipMarkedDays(t *testing.T) {
	r := newCoachLogRig(t)
	days := func(user uuid.UUID, versions ...string) []string {
		t.Helper()
		all, err := r.st.CoachDueCandidates(t.Context(), versions)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, c := range all {
			if c.User == user {
				out = append(out, c.Day)
			}
		}
		return out
	}
	if got, want := days(r.user, "A"), []string{r.date(3), r.date(2), r.date(1)}; !slices.Equal(got, want) {
		t.Fatalf("candidates = %v, want %v", got, want)
	}
	r.enqueue(2, model.CoachDueEndOfDay) // marks date(2)
	if got, want := days(r.user, "A"), []string{r.date(3), r.date(1)}; !slices.Equal(got, want) {
		t.Fatalf("candidates after a marker = %v, want %v", got, want)
	}
	if got := days(r.user, "other"); len(got) != 0 {
		t.Fatalf("a grant that does not name the log is a candidate: %v", got)
	}
	if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	if got := days(r.user, "A"); len(got) != 0 {
		t.Fatalf("a withdrawn account is a candidate: %v", got)
	}
}

func TestEnqueueRefusesGrantAfterDue(t *testing.T) {
	r := newCoachLogRig(t)
	r.grant("B")
	r.enqueue(2, model.CoachDueEndOfDay)
	if len(r.pending()) != 0 || r.count("coach_decision_due") != 1 {
		t.Fatal("the late grant admitted old work or the due marker was lost")
	}
}

func TestCoachLogWithdrawRegrantReplay(t *testing.T) {
	r := newCoachLogRig(t)
	r.enqueue(2, model.CoachDueEndOfDay)
	work, original := r.pending()[0], r.current()
	r.write(work, original, "hold")
	if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	r.grant("B")
	r.write(work, original, "ease")
	r.enqueue(2, model.CoachDueEndOfDay)
	r.enqueue(2, "scored")
	if len(r.rows()) != 0 || len(r.pending()) != 0 {
		t.Fatal("an erased day was admitted again")
	}
}

func TestCoachLogOutcomeAcrossReconsent(t *testing.T) {
	r := newCoachLogRig(t)
	r.enqueue(2, model.CoachDueEndOfDay)
	r.write(r.pending()[0], r.current(), "hold")
	r.enqueue(1, model.CoachDueEndOfDay)
	r.grant("B")
	work, grant := r.pending()[0], r.current()
	if work.Kind != "outcome" || work.GrantID != grant.ID {
		t.Fatal("re-consent lost the pending outcome")
	}
	for _, value := range []float64{10, 14} {
		if err := r.st.WriteCoachOutcome(t.Context(), r.user, work, grant, r.st.CoachDecisionNames,
			model.CoachOutcome{Strain: &value}); err != nil {
			t.Fatal(err)
		}
	}
	if rows := r.rows(); len(rows) != 1 || rows[0].Outcome == nil || *rows[0].Outcome.Strain != 10 || rows[0].Outcome.FinalAt.IsZero() {
		t.Fatal("the outcome replay changed the original")
	}
}

func TestCoachLogReplayWritesNothingNew(t *testing.T) {
	r := newCoachLogRig(t)
	r.enqueue(0, "scored")
	work, grant := r.pending()[0], r.current()
	r.write(work, grant, "hold")
	r.write(work, grant, "ease")
	if rows := r.rows(); len(rows) != 1 || rows[0].Brief.Stance != "hold" || len(r.pending()) != 0 {
		t.Fatal("delivery did not consume the pending record idempotently")
	}
}

// The write re-reads the account under the lock. Two things can have moved since the brief was
// computed under grant A: a withdrawal (the pending record is gone, so the write is a no-op) and a
// new grant B of a naming version (the pending record still exists, rebound to B, and only the grant
// check refuses: the brief was computed under A).
func TestCoachLogRecheckUnderLock(t *testing.T) {
	decision := func(day string) model.CoachDecision {
		return model.CoachDecision{Brief: model.CoachBrief{Day: day, Stance: "hold"}, ModelVersion: "test", CoachingVersion: "test"}
	}
	t.Run("withdrawal", func(t *testing.T) {
		r := newCoachLogRig(t)
		r.enqueue(0, "scored")
		work, grant := r.pending()[0], r.current()
		if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
			t.Fatal(err)
		}
		r.write(work, grant, "hold")
		if len(r.rows()) != 0 || len(r.pending()) != 0 {
			t.Fatal("withdrawal between compute and write admitted a row or kept the work")
		}
	})
	t.Run("a new grant", func(t *testing.T) {
		r := newCoachLogRig(t)
		r.enqueue(0, "scored")
		work, grantA := r.pending()[0], r.current()
		r.grant("B") // the same naming policy, no withdrawal: the rebind moves the pending work to B
		grantB := r.current()
		if grantB.ID == grantA.ID {
			t.Fatal("the second grant did not become current, the test would prove nothing")
		}
		if pending := r.pending(); len(pending) != 1 || pending[0].GrantID != grantB.ID {
			t.Fatalf("pending after the grant = %+v, want the one record rebound to B", pending)
		}
		err := r.st.WriteCoachDecision(t.Context(), r.user, work, grantA, r.st.CoachDecisionNames, decision(work.Day))
		if !errors.Is(err, errCoachPendingChanged) {
			t.Fatalf("a brief computed under A written under B: err = %v, want errCoachPendingChanged", err)
		}
		if r.count("coach_decisions") != 0 || len(r.pending()) != 1 {
			t.Fatal("the refused write left a row or consumed the pending work")
		}
		// The redelivery reads the work and the grant again and writes under B.
		r.write(r.pending()[0], r.current(), "hold")
		var written int64
		if err := r.db.QueryRow(t.Context(), `SELECT grant_id FROM coach_decisions WHERE user_id=$1 AND day=$2::date`,
			r.user, work.Day).Scan(&written); err != nil || written != grantB.ID || len(r.pending()) != 0 {
			t.Fatalf("redelivery: grant_id %d (%v), pending %d, want B's %d and none", written, err, len(r.pending()), grantB.ID)
		}
	})
}

func TestOutcomeNeverInserts(t *testing.T) {
	r := newCoachLogRig(t)
	grant := r.current()
	r.exec(`INSERT INTO coach_decision_pending(user_id,day,kind,grant_id) VALUES ($1,$2,'outcome',$3)`, r.user, r.date(1), grant.ID)
	if err := r.st.WriteCoachOutcome(t.Context(), r.user, r.pending()[0], grant, r.st.CoachDecisionNames, model.CoachOutcome{}); err != nil {
		t.Fatal(err)
	}
	if len(r.rows()) != 0 || len(r.pending()) != 0 {
		t.Fatal("an orphan outcome must be consumed without writing a decision")
	}
}

func TestCoachLogRefusesDayOlderThan399(t *testing.T) {
	r := newCoachLogRig(t)
	grant := r.current()
	r.exec(`INSERT INTO coach_decision_pending(user_id,day,kind,grant_id) VALUES ($1,$2,'row',$3)`, r.user, r.date(400), grant.ID)
	r.write(r.pending()[0], grant, "hold")
	if len(r.pending()) != 0 || r.count("coach_decisions") != 0 {
		t.Fatal("expired pending work was not discarded")
	}
}

func TestCoachLogRetention(t *testing.T) {
	r := newCoachLogRig(t)
	grant := r.current()
	for _, days := range []int{399, 400} {
		r.exec(`INSERT INTO coach_decisions (user_id,day,brief,model_version,coaching_version,grant_id)
			VALUES ($1,$2,'{}','test','test',$3)`, r.user, r.date(days), grant.ID)
		r.exec(`INSERT INTO coach_decision_pending(user_id,day,kind,grant_id) VALUES ($1,$2,'row',$3)`, r.user, r.date(days), grant.ID)
	}
	if err := r.st.PruneCoachLog(t.Context()); err != nil {
		t.Fatal(err)
	}
	if r.count("coach_decisions") != 1 || r.count("coach_decision_pending") != 1 ||
		len(r.rows()) != 1 || r.rows()[0].Day != r.date(399) {
		t.Fatal("retention did not keep precisely the export window")
	}
}

func TestPruneGuardrailClaims(t *testing.T) {
	r := newCoachLogRig(t)
	for _, back := range []int{60, 61, 62, 200} {
		r.exec(`INSERT INTO notifications_sent(user_id,day,category) VALUES ($1,$2,'COACH_GUARDRAIL')`, r.user, r.date(back))
	}
	r.exec(`INSERT INTO notifications_sent(user_id,day,category) VALUES ($1,$2,'MORNING_SCORE')`, r.user, r.date(200))
	if err := r.st.PruneCoachLog(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := r.db.Query(t.Context(), `SELECT day::text||'/'||category FROM notifications_sent WHERE user_id=$1 ORDER BY day DESC`, r.user)
	if err != nil {
		t.Fatal(err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	want := []string{r.date(60) + "/COACH_GUARDRAIL", r.date(61) + "/COACH_GUARDRAIL", r.date(200) + "/MORNING_SCORE"}
	if err != nil || !slices.Equal(kept, want) {
		t.Fatalf("claims kept = %v (%v), want %v", kept, err, want)
	}
}

func TestRevokeDeletesLogKeepsMarkers(t *testing.T) {
	r := newCoachLogRig(t)
	r.enqueue(2, model.CoachDueEndOfDay)
	r.write(r.pending()[0], r.current(), "hold")
	r.enqueue(1, model.CoachDueEndOfDay)
	r.exec(`INSERT INTO notifications_sent(user_id,day,category) VALUES ($1,current_date,'COACH_GUARDRAIL'),($1,current_date,'MORNING_SCORE')`, r.user)
	if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	if len(r.rows()) != 0 || len(r.pending()) != 0 || r.count("coach_decision_due") != 2 || r.count("notifications_sent") != 1 {
		t.Fatal("withdrawal did not erase exactly the coach's logged values, work and claim")
	}
}

func TestGrantRebindsOrDropsPending(t *testing.T) {
	r := newCoachLogRig(t)
	r.enqueue(0, "scored")
	r.grant("B")
	if pending := r.pending(); len(pending) != 1 || pending[0].GrantID != r.current().ID {
		t.Fatal("the naming grant did not rebind the pending work")
	}
	r.grant("unnamed")
	if len(r.pending()) != 0 {
		t.Fatal("an unnamed grant kept pending work")
	}
}

func TestMergeCoachLog(t *testing.T) {
	for _, naming := range []bool{false, true} {
		r := newCoachLogRig(t)
		target := r
		target.user = uuid.New()
		target.exec(`INSERT INTO users(id,tz) VALUES($1,'UTC')`, target.user)
		if naming {
			target.grant("A")
		}
		for _, offset := range []int{1, 2} {
			r.exec(`INSERT INTO coach_decisions (user_id,day,brief,model_version,coaching_version,grant_id)
				VALUES ($1,$2,'{"stance":"ease"}','test','test',$3)`, r.user, r.date(offset), r.current().ID)
		}
		if naming {
			target.exec(`INSERT INTO coach_decisions (user_id,day,brief,model_version,coaching_version,grant_id)
				VALUES ($1,$2,'{"stance":"hold"}','test','test',$3)`, target.user, target.date(1), target.current().ID)
		}
		r.enqueue(0, "scored")
		result, err := r.st.MergeUsers(t.Context(), r.user, target.user, false)
		if err != nil {
			t.Fatal(err)
		}
		for _, table := range []string{"coach_decisions", "coach_decision_pending", "coach_decision_due"} {
			if !slices.ContainsFunc(result.Tables, func(entry MergeTable) bool { return entry.Table == table }) {
				t.Fatalf("merge report missing %s", table)
			}
		}
		rows := target.rows()
		if !naming && len(rows) != 0 || naming && (len(rows) != 2 || rows[0].Brief.Stance != "ease" || rows[1].Brief.Stance != "hold") ||
			len(target.pending()) != 0 || target.count("coach_decision_due") != 0 {
			t.Fatal("incorrect merge of decision rows or pending work")
		}
		if naming {
			var id int64
			if err := target.db.QueryRow(t.Context(), `SELECT grant_id FROM coach_decisions WHERE user_id=$1 AND day=$2`,
				target.user, target.date(2)).Scan(&id); err != nil || id != target.current().ID {
				t.Fatal("moved row does not name target grant", err)
			}
		}
	}
}

func TestNewCoachingVersionSeeds(t *testing.T) {
	if coachingModelVersion != "1.3.0" {
		t.Fatalf("coaching version = %q", coachingModelVersion)
	}
	for _, version := range []string{"1.2.0", "1.3.0"} {
		if got := latestFrozenTDEE(map[string]frozenCoachDay{"2026-11-18": {tdee: 2600, version: version}}, civilDay("2026-11-19"), false); got != 2600 {
			t.Fatalf("version %s gave forecast %g", version, got)
		}
	}
}

func TestClaimGuardrailAcrossDaysAndWithdrawal(t *testing.T) {
	r := newCoachLogRig(t)
	grant := r.current()
	claim := func(day, since int, open, want bool) {
		t.Helper()
		got, err := r.st.ClaimGuardrail(t.Context(), r.user, r.date(day), r.date(since), open, grant)
		if got != want || err != nil {
			t.Fatalf("guardrail claim = %t, %v, want %t", got, err, want)
		}
	}
	claim(60, 60, false, true)
	claim(0, 13, true, false)
	claim(1, 1, false, true)
	claim(0, 1, false, false)
	if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	claim(0, 1, false, false)
	if r.count("notifications_sent") != 0 {
		t.Fatal("withdrawal left a coach claim")
	}
}
