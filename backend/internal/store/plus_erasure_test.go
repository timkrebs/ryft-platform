package store

import (
	"bytes"
	"crypto/rand"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/storekit"
)

// plusTestKey makes an erasure key at run time: no secret-looking literal in the repository.
func plusTestKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

// The hash is 32 bytes, stable for a key and an ID, different for another key or ID, and absent without a key
// (so nothing counts as erased and nothing is kept).
func TestPlusErasureHashIsKeyedAndOptional(t *testing.T) {
	st := New(nil).WithPlusErasureKey(plusTestKey(t))
	other := New(nil).WithPlusErasureKey(plusTestKey(t))
	h := st.plusHash(erasedOriginal)
	if len(h) != 32 || !bytes.Equal(h, st.plusHash(erasedOriginal)) {
		t.Fatalf("hash of %d bytes, stable %v", len(h), bytes.Equal(h, st.plusHash(erasedOriginal)))
	}
	if bytes.Equal(h, st.plusHash(erasedFirst)) || bytes.Equal(h, other.plusHash(erasedOriginal)) {
		t.Fatal("the hash does not depend on the ID and the key")
	}
	if got := New(nil).plusHash(erasedOriginal); got != nil {
		t.Fatalf("a store without a key hashes: %x", got)
	}
	if erased, err := New(nil).plusErased(t.Context(), nil, erasedOriginal); err != nil || erased {
		t.Fatalf("a store without a key reads a purchase as erased: %v, %v", erased, err)
	}
	if err := New(nil).forgetPlusErasure(t.Context(), nil, erasedOriginal); err != nil {
		t.Fatalf("a store without a key forgets hashes: %v", err)
	}
}

var plusTables = []string{"plus_tokens", "plus_purchases", "plus_transactions", "plus_renewals", "plus_grants", "plus_notifications", "plus_links", "plus_erased"}

func plusRowCount(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// plusHolder is the account a purchase is bound to; uuid.Nil when unbound, and ok false when no record exists.
func plusHolder(t *testing.T, pool *pgxpool.Pool, original string) (holder uuid.UUID, ok bool) {
	t.Helper()
	var user *uuid.UUID
	err := pool.QueryRow(t.Context(), `SELECT user_id FROM plus_purchases WHERE original_id=$1`, original).Scan(&user)
	if err != nil {
		return uuid.Nil, false
	}
	if user != nil {
		holder = *user
	}
	return holder, true
}

const (
	erasedOriginal = "2000000412345"
	erasedFirst    = "2000000412399"
	erasedNext     = "2000000412400"
)

func erasedPeriods(now time.Time, ta, tc uuid.UUID) (first, next storekit.Transaction) {
	first = storekit.Transaction{OriginalID: erasedOriginal, ID: erasedFirst, Product: "plus", Environment: "Production", Ownership: "PURCHASED",
		Token: ta.String(), PurchaseDate: now.Add(-2 * time.Hour).UnixMilli(), SignedDate: now.Add(-2 * time.Hour).UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli()}
	next = first
	next.ID, next.Token, next.PurchaseDate, next.SignedDate = erasedNext, tc.String(), now.Add(-time.Hour).UnixMilli(), now.Add(-time.Hour).UnixMilli()
	return first, next
}

// D362 (RFT-144 Codex r1 X4 and the owner's decisions): deleting the account erases every raw identifier of its
// purchase and leaves one keyed hash; while it exists no token binds the purchase, and support's link removes it.
func TestPlusErasureHashKeepsAnErasedPurchaseFromTheNextSender(t *testing.T) {
	st, pool := testStore(t)
	st.WithPlusErasureKey(plusTestKey(t))
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, c := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, c)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	tc, err := st.PlusToken(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	first, next := erasedPeriods(now, ta, tc)
	if _, err = st.RecordPlus(ctx, first, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if owner, err := st.BindPlus(ctx, first); err != nil || owner != a {
		t.Fatalf("setup: bind: %v, %v", owner, err)
	}
	if err = st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}

	for _, table := range plusTables {
		var raw string
		if err = pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(t)),'[]')::text FROM `+table+` t`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{erasedOriginal, erasedFirst} {
			if strings.Contains(raw, id) {
				t.Errorf("%s still holds %s after the deletion", table, id)
			}
		}
	}
	var hash []byte
	if err = pool.QueryRow(ctx, `SELECT hash FROM plus_erased`).Scan(&hash); err != nil || !bytes.Equal(hash, st.plusHash(erasedOriginal)) {
		t.Fatalf("erasure hash: %x, %v", hash, err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != 1 {
		t.Fatalf("%d hash rows, want 1", n)
	}

	// Another account sends a later period with its own live token: nothing binds, not by a submission, not by
	// a notification's bind, not by the reconcile's.
	state, err := st.RecordPlus(ctx, next, nil, PlusEvidence{}, now)
	if err != nil || state.Candidate != uuid.Nil || state.Owner != uuid.Nil {
		t.Fatalf("record: %+v, %v: a live token named an owner of an erased purchase", state, err)
	}
	if owner, err := st.BindPlus(ctx, next); err != nil || owner != uuid.Nil {
		t.Fatalf("bind: %v, %v", owner, err)
	}
	state, err = st.BindPlusFor(ctx, next, c, func(PlusState) bool { return true })
	if err != nil || state.Candidate != uuid.Nil || state.Owner != uuid.Nil {
		t.Fatalf("bind for the sender: %+v, %v", state, err)
	}
	if holder, ok := plusHolder(t, pool, erasedOriginal); !ok || holder != uuid.Nil {
		t.Fatalf("the purchase is held by %v (record %v), want unbound", holder, ok)
	}

	// Support's link binds it and removes the hash.
	audit := AuditEntry{KeyFingerprint: "test", Action: "POST test", Status: 202}
	if _, err = st.BeginPlusLinks(ctx, c, []storekit.Transaction{next}, audit, now); err != nil {
		t.Fatal(err)
	}
	if err = st.FinishPlusLink(ctx, c, erasedOriginal, true, now, nil); err != nil {
		t.Fatal(err)
	}
	if holder, _ := plusHolder(t, pool, erasedOriginal); holder != c {
		t.Fatalf("the link left the purchase with %v, want %v", holder, c)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != 0 {
		t.Fatalf("%d hash rows after the link, want none", n)
	}

	// Deleting the account that holds it again leaves the hash again.
	if err = st.DeleteUser(ctx, c); err != nil {
		t.Fatal(err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != 1 {
		t.Fatalf("%d hash rows after the second deletion, want 1", n)
	}
}

// Without the key nothing is hashed: the deletion leaves no row and the next sender's live token binds as before.
func TestPlusDeletionWithoutErasureKeyLeavesNoHash(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, c := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, c)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	tc, err := st.PlusToken(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	first, next := erasedPeriods(now, ta, tc)
	if _, err = st.RecordPlus(ctx, first, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BindPlus(ctx, first); err != nil {
		t.Fatal(err)
	}
	if err = st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != 0 {
		t.Fatalf("%d hash rows without a key", n)
	}
	if _, err = st.RecordPlus(ctx, next, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if owner, err := st.BindPlus(ctx, next); err != nil || owner != c {
		t.Fatalf("bind without a key: %v, %v", owner, err)
	}
}

// A merge moves the purchases before it erases the source account, so it leaves no hash; the account that keeps
// them leaves one when it is deleted.
func TestPlusMergeLeavesNoErasureHash(t *testing.T) {
	st, pool := testStore(t)
	st.WithPlusErasureKey(plusTestKey(t))
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	first, _ := erasedPeriods(now, ta, ta)
	if _, err = st.RecordPlus(ctx, first, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BindPlus(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err = st.MergeUsers(ctx, a, b, false); err != nil {
		t.Fatal(err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != 0 {
		t.Fatalf("the merge left %d hash rows", n)
	}
	if holder, _ := plusHolder(t, pool, erasedOriginal); holder != b {
		t.Fatalf("the purchase follows the merge to %v, want %v", holder, b)
	}
	if err = st.DeleteUser(ctx, b); err != nil {
		t.Fatal(err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != 1 {
		t.Fatalf("%d hash rows after deleting the account that kept it, want 1", n)
	}
}

// RFT-144 Codex r1 X1: the link refuses before it writes to Apple when a later stored period names another live
// account, and the bind's own transaction checks again: a token stored after the link began fails the link.
func TestPlusLinkChecksTheLatestStoredTokenUnderTheLock(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	tb, err := st.PlusToken(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	stale, later := erasedPeriods(now, uuid.Nil, ta)
	stale.Token = "" // Apple's answer: an older period that names nobody
	audit := AuditEntry{KeyFingerprint: "test", Action: "POST test", Status: 202}
	for _, p := range []storekit.Transaction{stale, later} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.BeginPlusLinks(ctx, b, []storekit.Transaction{stale}, audit, now); !errors.Is(err, ErrPlusOwner) {
		t.Fatalf("link to another account than the later period's: %v, want ErrPlusOwner", err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_links`); n != 0 {
		t.Fatalf("a refused link left %d link rows", n)
	}
	if _, err = st.BeginPlusLinks(ctx, a, []storekit.Transaction{stale}, audit, now); err != nil {
		t.Fatalf("link to the later period's own account: %v", err)
	}
	if err = st.FinishPlusLink(ctx, a, erasedOriginal, true, now, nil); err != nil {
		t.Fatal(err)
	}

	// A second purchase: the link begins cleanly, then another account's token is stored on a later period.
	const other = "2000000499999"
	pending := stale
	pending.OriginalID, pending.ID = other, other+"1"
	if _, err = st.RecordPlus(ctx, pending, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BeginPlusLinks(ctx, a, []storekit.Transaction{pending}, audit, now); err != nil {
		t.Fatal(err)
	}
	named := pending
	named.ID, named.Token, named.PurchaseDate, named.SignedDate = other+"2", tb.String(), pending.PurchaseDate+1000, pending.SignedDate+1000
	if _, err = st.RecordPlus(ctx, named, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if err = st.FinishPlusLink(ctx, a, other, true, now, nil); !errors.Is(err, ErrPlusOwner) {
		t.Fatalf("finish: %v, want ErrPlusOwner", err)
	}
	if holder, _ := plusHolder(t, pool, other); holder != uuid.Nil {
		t.Fatalf("the failed link bound the purchase to %v", holder)
	}
	var state string
	if err = pool.QueryRow(ctx, `SELECT state FROM plus_links WHERE original_id=$1`, other).Scan(&state); err != nil || state != "failed" {
		t.Fatalf("link state %q (%v), want failed", state, err)
	}
}

// RFT-144 Codex r1 X3: a bound purchase whose period (or billing grace) has ended stays in the reconcile until
// Apple answered successfully after that end; a revoked one does not.
func TestPlusReconcileItemsKeepAnEndedPeriodUntilAppleAnswersAfterIt(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	user := uuid.New()
	seedUser(t, st, pool, user)
	token, err := st.PlusToken(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	renew := 1
	type caseRow struct {
		id       string
		status   bool          // the status API answered
		answered time.Duration // when, relative to now
		revoked  bool
		grace    time.Duration // the billing grace end, 0 for none
		want     bool
	}
	expires := -6 * time.Hour
	for _, tc := range []caseRow{
		{"10", false, 0, false, 0, true},                          // ended, only a notification: Apple was never asked
		{"20", true, -10 * time.Hour, false, 0, true},             // answered before the end
		{"30", true, -time.Hour, false, 0, false},                 // answered after the end
		{"40", true, -10 * time.Hour, true, 0, false},             // ended, and refunded
		{"50", true, -3 * time.Hour, false, -time.Hour, true},     // answered after the period but before its grace ended
		{"60", true, -30 * time.Minute, false, -time.Hour, false}, // answered after the grace ended
	} {
		p := storekit.Transaction{OriginalID: tc.id, ID: tc.id + "1", Product: "plus", Environment: "Production", Ownership: "PURCHASED", Token: token.String(),
			PurchaseDate: now.Add(-30 * time.Hour).UnixMilli(), SignedDate: now.Add(-12 * time.Hour).UnixMilli(), ExpiresDate: now.Add(expires).UnixMilli()}
		if tc.revoked {
			p.RevocationDate = now.Add(-7 * time.Hour).UnixMilli()
		}
		var r *storekit.Renewal
		if tc.grace != 0 {
			r = &storekit.Renewal{OriginalID: tc.id, SignedDate: now.Add(-8 * time.Hour).UnixMilli(), AutoRenewStatus: &renew, BillingRetry: true, GraceEnd: now.Add(tc.grace).UnixMilli()}
		}
		evidence, at := PlusEvidence{Notification: true}, now.Add(-9*time.Hour)
		if tc.status {
			evidence, at = PlusEvidence{Status: 1}, now.Add(tc.answered)
		}
		if _, err = st.RecordPlus(ctx, p, r, evidence, at); err != nil {
			t.Fatal(err)
		}
		if owner, err := st.BindPlus(ctx, p); err != nil || owner != user {
			t.Fatalf("setup %s: bind: %v, %v", tc.id, owner, err)
		}
	}
	items, err := st.PlusReconcileItems(ctx, now, 100)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, it := range items {
		got[it.ID] = true
	}
	for id, want := range map[string]bool{"10": true, "20": true, "30": false, "40": false, "50": true, "60": false} {
		if got[id] != want {
			t.Errorf("purchase %s in the reconcile: %v, want %v", id, got[id], want)
		}
	}

	// A failed call is marked as asked, which holds it back for 20 hours, but does not count as an answer.
	if err = st.MarkPlusReconciled(ctx, "20", now.Add(-21*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_purchases WHERE original_id='20' AND apple_answered_at < $1`, now.Add(expires)); n != 1 {
		t.Fatal("marking the purchase as asked moved apple_answered_at")
	}
	items, err = st.PlusReconcileItems(ctx, now, 100)
	if err != nil || !slices.ContainsFunc(items, func(it PlusReconcileItem) bool { return it.ID == "20" }) {
		t.Fatalf("a purchase whose call failed left the reconcile: %v, %v", items, err)
	}
}
