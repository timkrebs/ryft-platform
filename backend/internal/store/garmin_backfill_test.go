package store

import (
	"testing"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// D475: refusals and other calls must not hide an earlier accepted (or unanswered)
// request within the supported history window. Both the dry-run read and the claim
// transaction need the same complete, account-scoped history.
func TestBackfillRequestsBeyondFiveHundredRows(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user, other := uuid.New(), uuid.New()

	// The same earlier call has a claim and an answer. One other request has no answer.
	_, err := pool.Exec(ctx, `
		INSERT INTO admin_audit (at, key_fingerprint, action, target_user, status, request_id, details)
		VALUES
		(now() - interval '100 days', 'test', 're-delivery', $1::uuid, 0, 'old-accepted',
		 jsonb_build_object('op', $3::text, 'type', 'sleep', 'from', '2026-01-01', 'to', '2026-01-02',
		 'state', 'requested', 'dry_run', false)),
		(now() - interval '100 days' + interval '1 second', 'test', 're-delivery', $1::uuid, 200, 'old-accepted',
		 jsonb_build_object('op', $3::text, 'type', 'sleep', 'from', '2026-01-01', 'to', '2026-01-02',
		 'state', 'accepted', 'dry_run', false)),
		(now() - interval '99 days', 'test', 're-delivery', $1::uuid, 0, 'old-unanswered',
		 jsonb_build_object('op', $3::text, 'type', 'hrv', 'from', '2026-01-01', 'to', '2026-01-02',
		 'state', 'requested', 'dry_run', false)),
		(now() - interval '401 days', 'test', 're-delivery', $1::uuid, 0, 'outside-window',
		 jsonb_build_object('op', $3::text, 'state', 'requested', 'dry_run', false)),
		(now(), 'test', 're-delivery', $2::uuid, 0, 'other-account',
		 jsonb_build_object('op', $3::text, 'state', 'requested', 'dry_run', false)),
		(now(), 'test', 're-delivery', $1::uuid, 200, 'dry-run',
		 jsonb_build_object('op', $3::text, 'state', 'ready', 'dry_run', true)),
		(now(), 'test', 'other-op', $1::uuid, 200, 'other-op',
		 jsonb_build_object('op', 'unrelated', 'state', 'accepted', 'dry_run', false))
	`, user, other, BackfillOp)
	if err != nil {
		t.Fatal(err)
	}
	// The old LIMIT 500 discards all three relevant rows after these newer refusals.
	_, err = pool.Exec(ctx, `
		INSERT INTO admin_audit (key_fingerprint, action, target_user, status, request_id, details)
		SELECT 'test', 're-delivery', $1::uuid, 200, 'refusal-' || n::text,
		       jsonb_build_object('op', $2::text, 'type', 'sleep', 'from', '2026-01-01', 'to', '2026-01-02',
		       'state', 'already_requested', 'dry_run', false)
		FROM generate_series(1, 501) AS n
	`, user, BackfillOp)
	if err != nil {
		t.Fatal(err)
	}

	check := func(rows []BackfillRequest) bool {
		t.Helper()
		if len(rows) != 504 {
			t.Errorf("history rows: got %d, want 504", len(rows))
			return false
		}
		// Newest first: the answer and its claim are available to the route's fold.
		for i, want := range []struct{ id, state string }{
			{"old-unanswered", model.BackfillRequested},
			{"old-accepted", model.BackfillAccepted},
			{"old-accepted", model.BackfillRequested},
		} {
			r := rows[501+i]
			if r.RequestID != want.id || r.State != want.state || r.From != "2026-01-01" || r.To != "2026-01-02" {
				t.Errorf("history row %d: got %+v, want %s %s", i, r, want.id, want.state)
				return false
			}
		}
		return true
	}
	rows, err := st.BackfillRequests(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	check(rows)

	// A refused claim writes nothing and must receive precisely the same history under the advisory lock.
	decided := false
	claimed, err := st.ClaimBackfill(ctx, user, func(rows []BackfillRequest) bool {
		decided = check(rows)
		return false
	}, AuditEntry{KeyFingerprint: "test", Action: "re-delivery", TargetUser: &user, RequestID: "new-claim",
		Details: map[string]any{"op": BackfillOp, "type": "sleep", "state": model.BackfillRequested, "dry_run": false}})
	if err != nil || claimed || !decided {
		t.Fatalf("claim: got claimed=%t decided=%t err=%v", claimed, decided, err)
	}
	var written int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit WHERE request_id='new-claim'`).Scan(&written); err != nil || written != 0 {
		t.Fatalf("refused claim wrote %d rows: %v", written, err)
	}
}
