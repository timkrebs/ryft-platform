package store

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/storekit"
)

func TestPlusTokenAndAtomicBinding(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	first, err := st.PlusToken(ctx, a)
	if err != nil || first.Version() != 4 {
		t.Fatalf("token: %v", err)
	}
	again, err := st.PlusToken(ctx, a)
	if err != nil || again != first {
		t.Fatal("token changed")
	}
	second, err := st.PlusToken(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	tx := storekit.Transaction{OriginalID: "1", ID: "2", Product: "plus", Environment: "Production", Ownership: "PURCHASED", PurchaseDate: now.UnixMilli(), SignedDate: now.UnixMilli(), Token: first.String()}
	if _, err := st.RecordPlus(ctx, tx, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if got, err := st.BindPlus(ctx, tx); err != nil || got != a {
		t.Fatalf("first bind: %v", err)
	}
	// B2 review CR4: two later periods, recorded first, each with another live token, bound at once. The later
	// period by purchaseDate wins whichever bind runs first, and both binds answer the winner.
	mid, last := tx, tx
	mid.ID, mid.PurchaseDate, mid.Token = "3", tx.PurchaseDate+1000, first.String()
	last.ID, last.PurchaseDate, last.Token = "4", tx.PurchaseDate+2000, second.String()
	for _, p := range []storekit.Transaction{mid, last} {
		if _, err := st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	// The earlier of the two, bound alone, already goes to the later period's owner: a bind always follows the
	// newest recorded period with a live token (latestPlusToken), so an older one can never win.
	if owner, err := st.BindPlus(ctx, mid); err != nil || owner != b {
		t.Fatalf("earlier period bound alone: %v, %v", owner, err)
	}
	var wg sync.WaitGroup
	got := make([]uuid.UUID, 2)
	for i, p := range []storekit.Transaction{mid, last} {
		wg.Go(func() {
			owner, err := st.BindPlus(ctx, p)
			if err != nil {
				t.Error(err)
			}
			got[i] = owner
		})
	}
	wg.Wait()
	var owner uuid.UUID
	if err := pool.QueryRow(ctx, `SELECT user_id FROM plus_purchases WHERE original_id='1'`).Scan(&owner); err != nil || owner != b {
		t.Fatalf("owner %v, want the later period's (%v): %v", owner, b, err)
	}
	if got[0] != b || got[1] != b {
		t.Fatalf("binds answered %v, want both %v", got, b)
	}
	// An old period Apple signs again (a restore) never moves the binding back.
	tx.SignedDate += 1000
	if got, err := st.BindPlus(ctx, tx); err != nil || got != b {
		t.Fatalf("old period moved binding: %v", err)
	}
}

func TestPlusConfirmationPerPeriod(t *testing.T) {
	st, _ := testStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	tx := storekit.Transaction{OriginalID: "1", ID: "3", Product: "plus", Environment: "Production", Ownership: "PURCHASED", PurchaseDate: now.Add(-48 * time.Hour).UnixMilli(), SignedDate: now.UnixMilli()}
	send := func(tx storekit.Transaction, e PlusEvidence) PlusState {
		t.Helper()
		state, err := st.RecordPlus(t.Context(), tx, nil, e, now)
		if err != nil {
			t.Fatal(err)
		}
		return state
	}
	if p := send(tx, PlusEvidence{}).Purchase.Periods; len(p) != 1 || p[0].Confirmed {
		t.Fatal("late period confirmed")
	}
	if p := send(tx, PlusEvidence{}).Purchase.Periods; p[0].Confirmed {
		t.Fatal("resend confirmed period")
	}
	t1 := tx
	t1.ID = "2"
	t1.PurchaseDate--
	t1.SignedDate++
	send(t1, PlusEvidence{Notification: true})
	for _, p := range send(tx, PlusEvidence{}).Purchase.Periods {
		if p.ID == "3" && p.Confirmed {
			t.Fatal("older period confirmed later one")
		}
	}
	tx.SignedDate++
	for _, p := range send(tx, PlusEvidence{Notification: true}).Purchase.Periods {
		if p.ID == "3" && !p.Confirmed {
			t.Fatal("later notification did not confirm period")
		}
	}
}

func TestPlusLifecycleMergeDeleteAndOperatorExport(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	first, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	second, err := st.PlusToken(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	purchase := storekit.Transaction{OriginalID: "1", ID: "2", Product: "plus", Ownership: "PURCHASED", Environment: "Production", Token: first.String(),
		PurchaseDate: now.UnixMilli(), SignedDate: now.UnixMilli()}
	if _, err = st.RecordPlus(ctx, purchase, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BindPlus(ctx, purchase); err != nil {
		t.Fatal(err)
	}
	for i, user := range []uuid.UUID{a, b} {
		end := now.Add(time.Hour * time.Duration(2-i))
		if err := st.WritePlusGrant(ctx, user, &end, "support", nil, PlusActor{Kind: "key", Key: "key"}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.MergeUsers(ctx, a, b, false); err != nil {
		t.Fatal(err)
	}
	facts, err := st.PlusFacts(ctx, b)
	if err != nil || len(facts.Purchases) != 1 || facts.Grant == nil || !facts.Grant.Equal(now.Add(2*time.Hour)) {
		t.Fatalf("merge: %v", err)
	}
	if own, err := st.PlusToken(ctx, b); err != nil || own != second {
		t.Fatal("merge rotated the destination token")
	}
	raw, err := os.ReadFile("../../../docs/OPERATIONS.md")
	if err != nil {
		t.Fatal(err)
	}
	_, query, ok := strings.Cut(string(raw), "-- plus account export\n")
	if !ok {
		t.Fatal("missing operator export")
	}
	query, _, ok = strings.Cut(query, "\n```")
	if !ok {
		t.Fatal("missing end of operator export")
	}
	query = strings.ReplaceAll(query, "'<user-id>'::uuid", "$1::uuid")
	var exported map[string][]json.RawMessage
	if err = pool.QueryRow(ctx, query, b).Scan(&exported); err != nil {
		t.Fatal(err)
	}
	if len(exported["tokens"]) != 2 || len(exported["purchases"]) != 1 || len(exported["transactions"]) != 1 || len(exported["grants"]) != 2 {
		t.Fatal("incomplete export")
	}
	for _, g := range exported["grants"] {
		if strings.Contains(string(g), "actor") || strings.Contains(string(g), "_kind") {
			t.Fatal("the export names the operator of a grant")
		}
	}
	if err := st.DeleteUser(ctx, b); err != nil {
		t.Fatal(err)
	}
	if err = pool.QueryRow(ctx, query, b).Scan(&exported); err != nil {
		t.Fatal(err)
	}
	for _, rows := range exported {
		if len(rows) != 0 {
			t.Fatal("purchase records survived account deletion")
		}
	}
}

func TestPlusRefundReversalSurvivesRestoreOfTheRevocation(t *testing.T) {
	st, _ := testStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	tx := storekit.Transaction{OriginalID: "1", ID: "2", Product: "plus", Ownership: "PURCHASED", Environment: "Production",
		PurchaseDate: now.Add(-time.Hour).UnixMilli(), SignedDate: now.UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli(), RevocationDate: now.UnixMilli()}
	send := func(e PlusEvidence) bool {
		t.Helper()
		state, err := st.RecordPlus(t.Context(), tx, nil, e, now)
		if err != nil {
			t.Fatal(err)
		}
		return state.Purchase.Periods[0].RevokedAt != nil
	}
	if !send(PlusEvidence{Notification: true}) {
		t.Fatal("refund did not revoke the period")
	}
	tx.SignedDate += 1000
	if send(PlusEvidence{Notification: true, RefundReversed: true}) {
		t.Fatal("refund reversal did not restore the period")
	}
	tx.SignedDate += 1000
	if send(PlusEvidence{}) {
		t.Fatal("re-signed old revocation undid the refund reversal")
	}
	tx.RevocationDate = tx.SignedDate
	tx.SignedDate++
	if !send(PlusEvidence{Notification: true}) {
		t.Fatal("a later revocation did not end the period")
	}
}

// B2 review CR2: the reconcile's batch takes the longest-unchecked bound purchases first, at most limit of them,
// and none asked about within 20 hours.
func TestPlusReconcileBatch(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := uuid.New()
	seedUser(t, st, pool, user)
	token, err := st.PlusToken(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, id := range []string{"10", "20", "30"} {
		p := storekit.Transaction{OriginalID: id, ID: id + "1", Product: "plus", Environment: "Production", Ownership: "PURCHASED",
			PurchaseDate: now.Add(-time.Hour).UnixMilli(), SignedDate: now.UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli(), Token: token.String()}
		if _, err := st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
		if owner, err := st.BindPlus(ctx, p); err != nil || owner != user {
			t.Fatalf("bind %s: %v", id, err)
		}
	}
	ids := func(limit int) []string {
		t.Helper()
		items, err := st.PlusReconcileItems(ctx, now, limit)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, it := range items {
			out = append(out, it.ID)
		}
		return out
	}
	if got := ids(2); len(got) != 2 || got[0] != "10" || got[1] != "20" {
		t.Fatalf("first batch %v", got)
	}
	if err := st.MarkPlusReconciled(ctx, "10", now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.MarkPlusReconciled(ctx, "20", now.Add(-21*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// 30 was never asked (first), 20 was asked 21 h ago (next), 10 an hour ago (not today).
	if got := ids(10); len(got) != 2 || got[0] != "30" || got[1] != "20" {
		t.Fatalf("after marking %v", got)
	}
}

// B2 review CR1: Apple reverses a refund at t2, our first answer to REFUND_REVERSED is a 503, the app sends the
// transaction re-signed at t3 > t2 without a revocationDate, and Apple's retry (signed t2) arrives last. The newest
// version wins, the retry changes nothing, and a reversal never clears a refund dated after it.
func TestPlusNewerVersionWithoutRevocationEndsTheRefund(t *testing.T) {
	st, _ := testStore(t)
	now := time.Now().UTC().Truncate(time.Millisecond)
	tx := storekit.Transaction{OriginalID: "1", ID: "2", Product: "plus", Ownership: "PURCHASED", Environment: "Production",
		PurchaseDate: now.Add(-time.Hour).UnixMilli(), SignedDate: now.UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli(), RevocationDate: now.UnixMilli()}
	revoked := func(tx storekit.Transaction, e PlusEvidence) bool {
		t.Helper()
		state, err := st.RecordPlus(t.Context(), tx, nil, e, now)
		if err != nil {
			t.Fatal(err)
		}
		return state.Purchase.Periods[0].RevokedAt != nil
	}
	if !revoked(tx, PlusEvidence{Notification: true}) {
		t.Fatal("refund did not revoke the period")
	}
	reversal := tx
	reversal.SignedDate = now.Add(2 * time.Second).UnixMilli()
	reversal.RevocationDate = 0
	resigned := reversal
	resigned.SignedDate = now.Add(3 * time.Second).UnixMilli()
	if revoked(resigned, PlusEvidence{}) {
		t.Fatal("a newer version without revocationDate kept the refund")
	}
	if revoked(reversal, PlusEvidence{Notification: true, RefundReversed: true}) {
		t.Fatal("the late reversal revoked the period again")
	}
	second := resigned
	second.SignedDate = now.Add(5 * time.Second).UnixMilli()
	second.RevocationDate = now.Add(4 * time.Second).UnixMilli()
	// Sent by the app, so no Apple evidence is newer than the old reversal: only the reversal's own date
	// (revoked_at <= its signedDate) keeps it from clearing this refund below.
	if !revoked(second, PlusEvidence{}) {
		t.Fatal("a second refund did not revoke the period")
	}
	if !revoked(reversal, PlusEvidence{Notification: true, RefundReversed: true}) {
		t.Fatal("an earlier reversal cleared a later refund")
	}
}

func TestPlusSandboxTesterMergeAndErasure(t *testing.T) {
	for _, tc := range []struct {
		name                 string
		fromListed, toListed bool
		want                 string
	}{
		{"from only", true, false, "source"},
		{"to only", false, true, "destination"},
		{"both", true, true, "destination"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, db := testStore(t)
			ctx := t.Context()
			from, to := uuid.New(), uuid.New()
			seedUser(t, st, db, from)
			seedUser(t, st, db, to)
			for _, row := range []struct {
				id     uuid.UUID
				listed bool
				reason string
			}{{from, tc.fromListed, "source"}, {to, tc.toListed, "destination"}} {
				if row.listed {
					if _, err := db.Exec(ctx, `INSERT INTO plus_sandbox_testers (user_id, reason, added_by)
						VALUES ($1,$2,'test')`, row.id, row.reason); err != nil {
						t.Fatal(err)
					}
				}
			}
			if _, err := st.MergeUsers(ctx, from, to, false); err != nil {
				t.Fatal(err)
			}
			var reason string
			if err := db.QueryRow(ctx, `SELECT reason FROM plus_sandbox_testers WHERE user_id=$1`, to).Scan(&reason); err != nil || reason != tc.want {
				t.Fatalf("surviving tester reason = %q, want %q: %v", reason, tc.want, err)
			}
			if err := st.DeleteUser(ctx, to); err != nil {
				t.Fatal(err)
			}
			var count int
			if err := db.QueryRow(ctx, `SELECT count(*) FROM plus_sandbox_testers WHERE user_id IN ($1,$2)`, from, to).Scan(&count); err != nil || count != 0 {
				t.Fatalf("tester records survived erasure: %d, %v", count, err)
			}
		})
	}
}
