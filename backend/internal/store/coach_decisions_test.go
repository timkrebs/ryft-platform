package store

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

type coachLogRig struct {
	t     *testing.T
	st    *Store
	db    *pgxpool.Pool
	user  uuid.UUID
	today time.Time
}

func newCoachLogRig(t *testing.T) coachLogRig {
	t.Helper()
	st, pool := testStore(t)
	r := coachLogRig{t: t, st: st, db: pool, user: uuid.New(), today: time.Now().UTC()}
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

func (r coachLogRig) date(back int) string { return r.today.AddDate(0, 0, -back).Format(time.DateOnly) }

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

func TestCoachLogRecheckUnderLock(t *testing.T) {
	r := newCoachLogRig(t)
	r.enqueue(0, "scored")
	work, grant := r.pending()[0], r.current()
	if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	r.write(work, grant, "hold")
	if len(r.rows()) != 0 {
		t.Fatal("withdrawal between compute and write admitted a row")
	}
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
		if got := latestFrozenTDEE(map[string]frozenCoachDay{"2026-11-18": {tdee: 2600, version: version}}, civilDay("2026-11-19")); got != 2600 {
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
