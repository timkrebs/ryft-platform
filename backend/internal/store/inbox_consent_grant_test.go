package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

// The provider inbox admits an item under the grant that is current when the hook stores it, and the consumer must
// honour that admission later (D320): a grant that a clock step dated ahead of wall time, a withdrawal that
// followed, and a policy upgrade must not change which revisions apply. These tests assert behaviour only (the
// consumer's outcome and the inbox row's end state), never how the admission is remembered.

// admitAndApply stores one sleep item for the account through the hook and applies it through the consumer's path
// (ApplyDirect, which locks the inbox row and rechecks consent against policy). It returns the apply's outcome and
// the inbox row's id.
func admitAndApply(t *testing.T, st *Store, pool *pgxpool.Pool, u uuid.UUID, rec string) (DirectOutcome, int64) {
	t.Helper()
	id := admitSleep(t, st, pool, rec)
	return applySleep(t, st, u, id, rec), id
}

// admitSleep stores one sleep item for provider user p1 and returns its inbox id.
func admitSleep(t *testing.T, st *Store, pool *pgxpool.Pool, rec string) int64 {
	t.Helper()
	if got := store1(t, st, item("sleep", rec, "p1", 1, `{"v":1}`)); got != HookStored {
		t.Fatalf("admit %s: %s, want %s", rec, got, HookStored)
	}
	return inboxID(t, pool, "sleep", rec)
}

// applySleep runs the consumer's apply for an inbox row stored by admitSleep.
func applySleep(t *testing.T, st *Store, u uuid.UUID, id int64, rec string) DirectOutcome {
	t.Helper()
	r := nightRecord(u, id, time.Now().Add(-10*time.Hour).UTC().Truncate(time.Second), model.RecordFinal, "core")
	r.RecordID = rec
	r.MinPolicy = policy
	got, err := st.ApplyDirect(context.Background(), r)
	if err != nil {
		t.Fatalf("apply %s: %v", rec, err)
	}
	return got.Outcome
}

// stepClockBack models a database clock that stepped back: the account's withdrawal is dated an hour ahead of
// wall time, so the regrant that must follow it (consentEventAtSQL) is dated ahead of wall time too.
func stepClockBack(t *testing.T, pool *pgxpool.Pool, u uuid.UUID) {
	t.Helper()
	tag, err := pool.Exec(context.Background(), `UPDATE consents SET revoked_at = clock_timestamp() + interval '1 hour'
		WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NOT NULL`, u)
	if err != nil || tag.RowsAffected() == 0 {
		t.Fatalf("step the clock: %d rows, %v", tag.RowsAffected(), err)
	}
}

func inboxEnd(t *testing.T, pool *pgxpool.Pool, id int64) (state, code string, payload bool) {
	t.Helper()
	var errCode *string
	if err := pool.QueryRow(context.Background(), `SELECT state, error, payload IS NOT NULL FROM provider_inbox WHERE id=$1`, id).
		Scan(&state, &errCode, &payload); err != nil {
		t.Fatal(err)
	}
	if errCode != nil {
		code = *errCode
	}
	return state, code, payload
}

// Codex, #276 round 3: a regrant after a clock step is dated ahead of wall time because it must follow the latest
// withdrawal. The hook admits the item under that grant, but the consumer required granted_at <= received_at (the
// wall clock) and dropped the payload as no_consent. An identical redelivery is a duplicate, so the data was lost.
// The item must apply: it was admitted under a grant that is still active.
func TestInboxRegrantAfterClockStep(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	if err := st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	stepClockBack(t, pool, u)
	if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
		t.Fatal(err)
	}
	var ahead bool
	if err := pool.QueryRow(ctx, `SELECT granted_at > clock_timestamp() FROM consents
		WHERE user_id=$1 AND revoked_at IS NULL`, u).Scan(&ahead); err != nil || !ahead {
		t.Fatalf("the regrant is not dated ahead of wall time (%v, %v): the clock step is not modelled", ahead, err)
	}
	out, id := admitAndApply(t, st, pool, u, "n1")
	if out != DirectApplied {
		t.Fatalf("an item admitted under the active regrant: %q, want %q", out, DirectApplied)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND record_id='sleep:n1'`, u); n != 1 {
		t.Fatalf("direct rows: %d, want 1", n)
	}
	if state, code, payload := inboxEnd(t, pool, id); state != "processed" || code != "" || payload {
		t.Fatalf("inbox row: state=%q error=%q payload=%v", state, code, payload)
	}
}

// A revision admitted before a withdrawal is never revived by the regrant that follows: the withdrawal revokes the
// grant it was admitted under. Also when the regrant is dated ahead of wall time by a clock step.
func TestInboxRevisionNotRevivedByRegrant(t *testing.T) {
	for _, scenario := range []string{"regrant", "regrant after a clock step"} {
		t.Run(scenario, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := context.Background()
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			id := admitSleep(t, st, pool, "n1")
			if err := st.RevokeConsent(ctx, u); err != nil {
				t.Fatal(err)
			}
			if scenario != "regrant" {
				stepClockBack(t, pool, u)
			}
			if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
				t.Fatal(err)
			}
			if out := applySleep(t, st, u, id, "n1"); out != DirectNoConsent {
				t.Fatalf("a revision admitted before the withdrawal: %q, want %q", out, DirectNoConsent)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`, u); n != 0 {
				t.Fatalf("direct rows: %d, want 0", n)
			}
			if state, code, payload := inboxEnd(t, pool, id); state != "dropped" || code != "no_consent" || payload {
				t.Fatalf("inbox row: state=%q error=%q payload=%v", state, code, payload)
			}
			// A revision admitted after the regrant applies.
			if out, _ := admitAndApply(t, st, pool, u, "n2"); out != DirectApplied {
				t.Fatalf("a revision admitted after the regrant: %q, want %q", out, DirectApplied)
			}
		})
	}
}

// A re-push admitted after a withdrawal and regrant carries the new grant: the earlier revision's grant being
// revoked does not drop the new revision of the same record.
func TestInboxRepushAfterRegrantApplies(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	id := admitSleep(t, st, pool, "n1")
	if err := st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
		t.Fatal(err)
	}
	if got := store1(t, st, item("sleep", "n1", "p1", 2, `{"v":2}`)); got != HookUpdated {
		t.Fatalf("re-push: %s", got)
	}
	r := nightRecord(u, id, time.Now().Add(-10*time.Hour).UTC().Truncate(time.Second), model.RecordFinal, "core")
	r.Revision = 2
	r.MinPolicy = policy
	if got, err := st.ApplyDirect(ctx, r); err != nil || got.Outcome != DirectApplied {
		t.Fatalf("the second revision: %+v %v", got, err)
	}
}

// A later grant without a withdrawal (a policy upgrade) leaves the earlier grant unrevoked, so a revision admitted
// under it still applies.
func TestInboxRevisionSurvivesPolicyUpgrade(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	u := newAccount(t, st)
	connectAs(t, st, u, "p1")
	id := admitSleep(t, st, pool, "n1")
	if err := st.GrantConsent(ctx, u, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	if out := applySleep(t, st, u, id, "n1"); out != DirectApplied {
		t.Fatalf("a revision admitted before a policy upgrade: %q, want %q", out, DirectApplied)
	}
	if state, code, payload := inboxEnd(t, pool, id); state != "processed" || code != "" || payload {
		t.Fatalf("inbox row: state=%q error=%q payload=%v", state, code, payload)
	}
}

// A row stored before migration 0074, or by an ingest revision rolled back since, has no grant id: the consumer
// falls back to the earlier rule (the current grant must date from before the row arrived). The column is cleared
// by SQL to model such a row.
func TestInboxRowWithoutGrantKeepsTheTimeRule(t *testing.T) {
	for _, scenario := range []string{"grant before arrival", "regrant after arrival"} {
		t.Run(scenario, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := context.Background()
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			id := admitSleep(t, st, pool, "n1")
			if _, err := pool.Exec(ctx, `UPDATE provider_inbox SET consent_id = NULL WHERE id=$1`, id); err != nil {
				t.Fatal(err)
			}
			want := DirectApplied
			if scenario == "regrant after arrival" {
				want = DirectNoConsent
				if err := st.RevokeConsent(ctx, u); err != nil {
					t.Fatal(err)
				}
				if err := st.GrantConsent(ctx, u, policy, nil); err != nil {
					t.Fatal(err)
				}
			}
			if out := applySleep(t, st, u, id, "n1"); out != want {
				t.Fatalf("a row without a grant id, %s: %q, want %q", scenario, out, want)
			}
		})
	}
}

func TestInboxRollbackChecksAdmittingPolicy(t *testing.T) {
	for _, admission := range []string{"2026-12-17", "2026-12-08"} {
		t.Run(admission, func(t *testing.T) {
			st, pool := testStore(t)
			ctx := t.Context()
			u := newAccount(t, st)
			connectAs(t, st, u, "p1")
			if err := st.GrantConsent(ctx, u, admission, nil); err != nil {
				t.Fatal(err)
			}
			// Model an older ingest replica writing the current grant id even under the narrower policy.
			var id int64
			if err := pool.QueryRow(ctx, `INSERT INTO provider_inbox
				(provider, kind, record_id, user_id, payload, payload_sha256, consent_id)
				SELECT 'fake','sleep','rollback',$1,'{}',sha256('{}'::bytea),id FROM (`+currentConsentSQL+`) g
				RETURNING id`, u).Scan(&id); err != nil {
				t.Fatal(err)
			}
			if err := st.GrantConsent(ctx, u, "2026-12-08", nil); err != nil {
				t.Fatal(err)
			}
			want, wantState, wantCode, wantSegments := DirectApplied, "processed", "", 1
			if admission == "2026-12-17" {
				want, wantState, wantCode, wantSegments = DirectNoConsent, "dropped", "no_consent", 0
			}
			if got := applySleep(t, st, u, id, "rollback"); got != want {
				t.Fatalf("apply outcome %q, want %q", got, want)
			}
			if state, code, payload := inboxEnd(t, pool, id); state != wantState || code != wantCode || payload {
				t.Fatalf("inbox state=%q error=%q payload=%v", state, code, payload)
			}
			if n := countRows(t, pool, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='direct'`, u); n != wantSegments {
				t.Fatalf("direct segments %d, want %d", n, wantSegments)
			}
		})
	}
}
