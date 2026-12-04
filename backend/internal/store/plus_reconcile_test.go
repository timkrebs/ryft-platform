package store

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/storekit"
)

// What PlusReconcileItems selects, row by row (D378): the period is the latest one (bought 30 hours ago); times are
// relative to now.
//   - B2 review CR13: a purchase Apple last reported in billing retry (status 3) stays in until its status changes;
//   - CR17: a renewal counts only when signed at or after the period began, and a purchase marked as asked within
//     the last 20 hours is held back.
func TestPlusReconcileItemsRowByRow(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	user := uuid.New()
	seedUser(t, st, pool, user)
	token, err := st.PlusToken(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	renew := 1
	type renewal struct {
		signed, grace time.Duration // grace 0: none
	}
	cases := []struct {
		id       string
		status   int           // Apple's status API answered with it; 0: only a notification
		answered time.Duration // when it answered
		expires  time.Duration
		revoked  bool
		renewal  *renewal
		marked   time.Duration // the reconcile last asked about it; 0: never
		want     bool
		why      string
	}{
		{"10", 3, -time.Hour, -6 * time.Hour, false, nil, 0, true, "billing retry, answered after the end: kept until the status changes"},
		{"11", 3, -time.Hour, 5 * time.Hour, false, nil, 0, true, "billing retry inside the period"},
		{"12", 2, -time.Hour, -6 * time.Hour, false, nil, 0, false, "expired, answered after the end"},
		{"13", 1, -time.Hour, -6 * time.Hour, false, nil, 0, false, "active, answered after the end"},
		{"14", 3, -time.Hour, -6 * time.Hour, true, nil, 0, false, "billing retry but refunded"},
		{"15", 3, -time.Hour, -6 * time.Hour, false, nil, -19 * time.Hour, false, "billing retry, asked 19 hours ago"},
		{"16", 3, -time.Hour, -6 * time.Hour, false, nil, -21 * time.Hour, true, "billing retry, asked 21 hours ago"},

		{"20", 1, -time.Hour, -6 * time.Hour, false, &renewal{-40 * time.Hour, 5 * time.Hour}, 0, false, "the renewal was signed before the period: its grace does not count"},
		{"21", 1, -time.Hour, -6 * time.Hour, false, &renewal{-8 * time.Hour, 5 * time.Hour}, 0, true, "the renewal belongs to the period: its grace has not ended"},
		{"22", 1, -time.Hour, -6 * time.Hour, false, &renewal{-30 * time.Hour, 5 * time.Hour}, 0, true, "the renewal was signed as the period began"},
		{"23", 1, -time.Hour, -6 * time.Hour, false, &renewal{-8 * time.Hour, -2 * time.Hour}, 0, false, "the grace ended before Apple answered"},

		{"30", 0, 0, 5 * time.Hour, false, nil, -19 * time.Hour, false, "asked 19 hours ago"},
		{"31", 0, 0, 5 * time.Hour, false, nil, -20 * time.Hour, false, "asked exactly 20 hours ago"},
		{"32", 0, 0, 5 * time.Hour, false, nil, -21 * time.Hour, true, "asked 21 hours ago"},
		{"33", 0, 0, 5 * time.Hour, false, nil, 0, true, "never asked"},
	}
	for _, tc := range cases {
		p := storekit.Transaction{OriginalID: tc.id, ID: tc.id + "1", Product: "plus", Environment: "Production", Ownership: "PURCHASED", Token: token.String(),
			PurchaseDate: now.Add(-30 * time.Hour).UnixMilli(), SignedDate: now.Add(-12 * time.Hour).UnixMilli(), ExpiresDate: now.Add(tc.expires).UnixMilli()}
		if tc.revoked {
			p.RevocationDate = now.Add(-7 * time.Hour).UnixMilli()
		}
		var r *storekit.Renewal
		if tc.renewal != nil {
			r = &storekit.Renewal{OriginalID: tc.id, SignedDate: now.Add(tc.renewal.signed).UnixMilli(), AutoRenewStatus: &renew, GraceEnd: now.Add(tc.renewal.grace).UnixMilli()}
		}
		evidence, at := PlusEvidence{Notification: true}, now.Add(-9*time.Hour)
		if tc.status != 0 {
			evidence, at = PlusEvidence{Status: tc.status}, now.Add(tc.answered)
		}
		if _, err = st.RecordPlus(ctx, p, r, evidence, at); err != nil {
			t.Fatalf("%s: %v", tc.id, err)
		}
		if owner, err := st.BindPlus(ctx, p); err != nil || owner != user {
			t.Fatalf("setup %s: bind: %v, %v", tc.id, owner, err)
		}
		if tc.marked != 0 {
			if err = st.MarkPlusReconciled(ctx, tc.id, now.Add(tc.marked)); err != nil {
				t.Fatal(err)
			}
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
	for _, tc := range cases {
		if got[tc.id] != tc.want {
			t.Errorf("purchase %s (%s) in the reconcile: %v, want %v", tc.id, tc.why, got[tc.id], tc.want)
		}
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

// RFT-144 Codex r2 finding 7, in the store: an answer about an older period leaves a newer ended one in the
// reconcile; an answer about that period (or a newer one) after its end takes it out.
func TestPlusAnswerRetiresOnlyThePeriodItCovers(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	user := uuid.New()
	seedUser(t, st, pool, user)
	token, err := st.PlusToken(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	period := func(id string, bought, ends time.Duration) storekit.Transaction {
		return storekit.Transaction{OriginalID: "70", ID: id, Product: "plus", Environment: "Production", Ownership: "PURCHASED", Token: token.String(),
			PurchaseDate: now.Add(bought).UnixMilli(), SignedDate: now.Add(bought).UnixMilli(), ExpiresDate: now.Add(ends).UnixMilli()}
	}
	t1, t2 := period("701", -50*time.Hour, -26*time.Hour), period("702", -26*time.Hour, -2*time.Hour)
	for _, p := range []storekit.Transaction{t1, t2} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{Notification: true}, now.Add(-30*time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err = st.BindPlus(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	in := func() bool {
		items, err := st.PlusReconcileItems(ctx, now, 100)
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(items, func(it PlusReconcileItem) bool { return it.ID == "70" })
	}
	if !in() {
		t.Fatal("setup: T2 ended and Apple never answered: the purchase is asked")
	}
	if _, err = st.RecordPlus(ctx, t1, nil, PlusEvidence{Status: 2}, now.Add(-time.Hour)); err != nil { // stale: T1
		t.Fatal(err)
	}
	if !in() {
		t.Fatal("an answer about T1 retired T2")
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_purchases WHERE original_id='70' AND apple_answered_at IS NULL`); n != 1 {
		t.Fatal("an answer about an older period counted as Apple's answer for the purchase")
	}
	if _, err = st.RecordPlus(ctx, t2, nil, PlusEvidence{Status: 2}, now.Add(-time.Hour)); err != nil { // T2, after its end
		t.Fatal(err)
	}
	if in() {
		t.Fatal("Apple's answer about T2 after its end left the purchase in the reconcile")
	}
}

// B2 review CR12, in the store: a definite not-found counts as Apple's answer and marks the purchase as asked.
func TestMarkPlusNotFoundCountsAsAnAnswer(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	user := uuid.New()
	seedUser(t, st, pool, user)
	token, err := st.PlusToken(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	p := storekit.Transaction{OriginalID: "40", ID: "401", Product: "plus", Environment: "Production", Ownership: "PURCHASED", Token: token.String(),
		PurchaseDate: now.Add(-30 * time.Hour).UnixMilli(), SignedDate: now.Add(-12 * time.Hour).UnixMilli(), ExpiresDate: now.Add(-6 * time.Hour).UnixMilli()}
	if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{Status: 1}, now.Add(-10*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BindPlus(ctx, p); err != nil {
		t.Fatal(err)
	}
	in := func(at time.Time) bool {
		items, err := st.PlusReconcileItems(ctx, at, 100)
		if err != nil {
			t.Fatal(err)
		}
		return len(items) == 1 && items[0].ID == "40"
	}
	if !in(now) {
		t.Fatal("setup: Apple's last answer came before the end: the purchase is asked")
	}
	if err = st.MarkPlusNotFound(ctx, "40", now); err != nil {
		t.Fatal(err)
	}
	if in(now.Add(21 * time.Hour)) {
		t.Fatal("a purchase Apple answered not found after its end is still asked")
	}
}
