package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/appstoreapi"
	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
	"github.com/timkrebs/ryft/internal/storekit/storekittest"
)

func plusFixture(t *testing.T) (*handler, storekittest.Chain, time.Time) {
	t.Helper()
	now := time.Now().UTC().Truncate(time.Millisecond)
	chain := storekittest.New(t, now, storekittest.Options{})
	h := quietHandler()
	h.plusVerifier = storekit.WithRoot(chain.Root, "dev.timkrebs.ryft", []string{"plus.monthly"})
	h.plusConfig = config.Plus{Public: config.DefaultPlusConfig(), Sandbox: "allowlist"}
	h.plusClock = func() time.Time { return now }
	return h, chain, now
}

func TestPlusWebhookRefusals(t *testing.T) {
	h, chain, now := plusFixture(t)
	tx := chain.Sign(t, storekittest.Transaction(now))
	stale := metrics.PlusRejected.WithLabelValues("stale")
	before := count(stale)
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"outer wrong kind", fmt.Sprintf(`{"signedPayload":%q}`, tx), 400},
		{"invalid JSON", `{`, 400},
		{"missing payload", `{}`, 400},
		{"too large", strings.Repeat(" ", (64<<10)+1), 413},
		{"stale", fmt.Sprintf(`{"signedPayload":%q}`, chain.Sign(t, storekittest.Notification(now.AddDate(0, 0, -31), "", ""))), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			h.plusWebhook(w, httptest.NewRequest(http.MethodPost, "/v1/webhooks/app-store", strings.NewReader(tc.body)))
			if w.Code != tc.status {
				t.Fatalf("status %d, want %d", w.Code, tc.status)
			}
		})
	}
	if count(stale) != before+1 {
		t.Fatal("stale notification was not counted")
	}
}

func TestPlusWebhookCommitPrivacyAndProcessing(t *testing.T) {
	pool := testPool(t)
	h, chain, now := plusFixture(t)
	h.st = store.New(pool)
	user, err := h.st.EnsureUser(t.Context(), store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	token, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	purchase := storekittest.Transaction(now)
	purchase["appAccountToken"] = token.String()
	purchase["price"], purchase["currency"], purchase["storefront"] = 987654321, "privacyCurrency", "privacyStorefront"
	renewal := storekittest.Renewal(now)
	renewal["currency"], renewal["renewalPrice"] = "privacyRenewalCurrency", 987654322
	tx, ri := chain.Sign(t, purchase), chain.Sign(t, renewal)
	payload := chain.Sign(t, storekittest.Notification(now, tx, ri))
	req := func(payload string) int {
		w := httptest.NewRecorder()
		h.plusWebhook(w, httptest.NewRequest(http.MethodPost, "/v1/webhooks/app-store", strings.NewReader(fmt.Sprintf(`{"signedPayload":%q,"future":true}`, payload))))
		return w.Code
	}
	for range 2 {
		if req(payload) != http.StatusOK {
			t.Fatal("valid or duplicate failed")
		}
	}
	got, err := h.plusEntitlement(t.Context(), user.ID, now)
	if err != nil || !got.Active {
		t.Fatalf("renewal without bundle: %v", err)
	}
	var id uuid.UUID
	if err := pool.QueryRow(t.Context(), `SELECT id FROM plus_notifications`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"plus_notifications", "plus_transactions", "plus_purchases", "plus_renewals", "plus_tokens", "plus_grants", "plus_links", "outbox"} {
		var raw []byte
		if err := pool.QueryRow(t.Context(), `SELECT COALESCE(jsonb_agg(to_jsonb(t)),'[]') FROM `+table+` t`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		for _, value := range []string{tx, ri, payload, "987654321", "987654322", "privacyCurrency", "privacyRenewalCurrency", "privacyStorefront"} {
			if bytes.Contains(raw, []byte(value)) {
				t.Fatalf("private payload in %s", table)
			}
		}
	}
	if err = h.consumePlus(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	var processed time.Time
	if err = pool.QueryRow(t.Context(), `SELECT processed_at FROM plus_notifications WHERE id=$1`, id).Scan(&processed); err != nil {
		t.Fatal(err)
	}
	h.plusClock = func() time.Time { return now.Add(time.Second) }
	if err = h.consumePlus(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	var after time.Time
	if err = pool.QueryRow(t.Context(), `SELECT processed_at FROM plus_notifications WHERE id=$1`, id).Scan(&after); err != nil || !after.Equal(processed) {
		t.Fatal("duplicate processed twice")
	}
}

func TestPlusTransactionsVerifyAndStoreBeforeOwnerAnswer(t *testing.T) {
	pool := testPool(t)
	h, chain, now := plusFixture(t)
	h.st = store.New(pool)
	a, err := h.st.EnsureUser(t.Context(), store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	b, err := h.st.EnsureUser(t.Context(), store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	request := func(u model.User, fn http.HandlerFunc, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		r := httptest.NewRequest(http.MethodPost, "/v1/me/plus/transactions", bytes.NewReader(raw))
		w := httptest.NewRecorder()
		fn(w, r.WithContext(auth.WithUser(r.Context(), u)))
		return w
	}
	if w := request(a, h.plusToken, nil); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if _, _, err = h.st.PutFlag(t.Context(), model.FeatureFlag{Key: plusFlag, Enabled: true, RolloutPct: 100}); err != nil {
		t.Fatal(err)
	}
	token, err := h.st.PlusToken(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := storekittest.Transaction(now)
	send := func(u model.User, tx, renewal string) *httptest.ResponseRecorder {
		return request(u, h.plusTransactions, map[string]string{"signed_transaction": tx, "signed_renewal_info": renewal})
	}
	tx := chain.Sign(t, p)
	for _, u := range []model.User{a, b} {
		w := send(u, tx, "")
		if w.Code != 409 || !strings.Contains(w.Body.String(), model.CodePlusUnlinked) {
			t.Fatalf("unbound: %d", w.Code)
		}
	}
	family := storekittest.Transaction(now)
	family["transactionId"], family["originalTransactionId"], family["inAppOwnershipType"] = "4", "3", "FAMILY_SHARED"
	if w := send(a, chain.Sign(t, family), ""); w.Code != 200 {
		t.Fatalf("unbound family sharing: %d", w.Code)
	}
	late := storekittest.Transaction(now)
	late["transactionId"], late["originalTransactionId"], late["purchaseDate"], late["appAccountToken"] = "6", "5", now.Add(-48*time.Hour).UnixMilli(), token.String()
	if w := send(b, chain.Sign(t, late), ""); w.Code != 409 || !strings.Contains(w.Body.String(), model.CodePlusOtherAccount) {
		t.Fatalf("unconfirmed other owner: %d", w.Code)
	}
	wrong := storekittest.Renewal(now)
	wrong["environment"] = "Sandbox"
	if w := send(a, tx, chain.Sign(t, wrong)); w.Code != 422 {
		t.Fatalf("mismatched renewal info: %d", w.Code)
	}
	if w := send(a, chain.Sign(t, storekittest.Notification(now, tx, "")), ""); w.Code != 422 {
		t.Fatalf("wrong kind: %d", w.Code)
	}
	p["appAccountToken"] = strings.ToUpper(token.String())
	p["signedDate"] = now.Add(time.Millisecond).UnixMilli()
	if w := send(a, chain.Sign(t, p), ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("uppercase token: %d %s", w.Code, w.Body)
	}
}

type plusAppleStub struct {
	status        appstoreapi.Status
	unavailable   bool
	notFound      bool // Apple knows no such subscription
	writes, reads int
	failAfterSet  bool
}

func (s *plusAppleStub) Configured() bool { return true }
func (s *plusAppleStub) Status(context.Context, string, string) (appstoreapi.Status, error) {
	s.reads++
	if s.unavailable {
		return appstoreapi.Status{}, appstoreapi.ErrUnavailable
	}
	if s.notFound {
		return appstoreapi.Status{}, appstoreapi.ErrNotFound
	}
	return s.status, nil
}
func (s *plusAppleStub) Lookup(context.Context, string) ([]storekit.Transaction, error) {
	return []storekit.Transaction{s.status.Transaction}, nil
}
func (s *plusAppleStub) SetToken(_ context.Context, _, _, token string) error {
	s.writes++
	s.status.Transaction.Token = token
	s.status.Transaction.SignedDate++
	if s.failAfterSet {
		return appstoreapi.ErrUnavailable
	}
	return nil
}

// D365 step 4 (the owner's decision of 2026-12-04): asked about an unconfirmed purchase, Apple answers that it knows
// no such subscription. The route answers 409 plus_purchase_not_found, nothing unlocks or binds, the facts stay
// unconfirmed, and a resend asks Apple again.
func TestPlusAppleNotFoundAnswersPurchaseNotFound(t *testing.T) {
	pool := testPool(t)
	h, chain, now := plusFixture(t)
	h.st = store.New(pool)
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	old := storekittest.Transaction(now)
	old["purchaseDate"], old["appAccountToken"] = now.Add(-48*time.Hour).UnixMilli(), own.String()
	jws := chain.Sign(t, old)
	stub := &plusAppleStub{notFound: true}
	h.plusApple = stub
	counter := metrics.PlusTransactions.WithLabelValues("not_found")
	before := count(counter)
	for i := 1; i <= 2; i++ {
		w := sendPlusTransaction(h, user, jws)
		var body model.APIError
		if w.Code != 409 || json.Unmarshal(w.Body.Bytes(), &body) != nil || body.Code == nil || *body.Code != model.CodePlusPurchaseNotFound {
			t.Fatalf("send %d: %d %s, want 409 %s", i, w.Code, w.Body, model.CodePlusPurchaseNotFound)
		}
		if stub.reads != i {
			t.Fatalf("send %d: Apple was asked %d time(s), want %d", i, stub.reads, i)
		}
	}
	if got := count(counter); got != before+2 {
		t.Fatalf("not_found outcome counted %v times, want 2", got-before)
	}
	if got, err := h.plusEntitlement(t.Context(), user.ID, now); err != nil || got.Active {
		t.Fatalf("entitlement %+v (%v), want none", got, err)
	}
	var confirmed bool
	var holder *uuid.UUID
	if err = pool.QueryRow(t.Context(), `SELECT t.confirmed,p.user_id FROM plus_transactions t JOIN plus_purchases p USING (original_id)`).Scan(&confirmed, &holder); err != nil {
		t.Fatal(err)
	}
	if confirmed || holder != nil {
		t.Fatalf("confirmed %v, bound to %v: nothing may be confirmed or bound", confirmed, holder)
	}
}

func TestPlusNoHistoryAndProvisionalExpiry(t *testing.T) {
	for _, tc := range []struct {
		name          string
		age, expiry   time.Duration
		state         int
		active, grace bool
	}{
		{"old refunded", 48 * time.Hour, time.Hour, 5, false, false},
		{"provisional expiry in grace", time.Hour, -time.Minute, 4, true, true},
		{"confirmed expired", time.Hour, -time.Minute, 2, false, false},
		{"fresh activates", time.Hour, time.Hour, 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, chain, now := plusFixture(t)
			h.st = store.New(testPool(t))
			user := plusTestUser(t, h)
			enablePlus(t, h, nil)
			own, err := h.st.PlusToken(t.Context(), user.ID)
			if err != nil {
				t.Fatal(err)
			}
			p := storekittest.Transaction(now)
			p["purchaseDate"], p["expiresDate"], p["appAccountToken"] = now.Add(-tc.age).UnixMilli(), now.Add(tc.expiry).UnixMilli(), own.String()
			jws := chain.Sign(t, p)
			tx, err := h.plusVerifier.Transaction(jws, now)
			if err != nil {
				t.Fatal(err)
			}
			renew := 1
			stub := &plusAppleStub{unavailable: true, status: appstoreapi.Status{Transaction: tx, State: tc.state}}
			if tc.grace {
				stub.status.Renewal = &storekit.Renewal{AutoRenewStatus: &renew, BillingRetry: true, GraceEnd: now.Add(time.Hour).UnixMilli(), SignedDate: now.UnixMilli()}
			}
			h.plusApple = stub
			if tc.name != "fresh activates" {
				for range 2 {
					w := sendPlusTransaction(h, user, jws)
					if w.Code != 503 || w.Header().Get("Retry-After") == "" {
						t.Fatalf("unavailable: %d", w.Code)
					}
				}
				got, err := h.plusEntitlement(t.Context(), user.ID, now)
				if err != nil || got.Active {
					t.Fatalf("unconfirmed transaction unlocked Plus: %v", err)
				}
				stub.unavailable = false
			}
			w := sendPlusTransaction(h, user, jws)
			var got model.Plus
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Active != tc.active || got.InGrace != tc.grace {
				t.Fatalf("answer: %d %s", w.Code, w.Body)
			}
			if tc.name == "fresh activates" && stub.reads != 0 {
				t.Fatal("fresh purchase asked Apple")
			}
		})
	}
}

func TestPlusPerPeriodD365(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := storekittest.Transaction(now)
	p["purchaseDate"], p["appAccountToken"] = now.Add(-48*time.Hour).UnixMilli(), own.String()
	t2 := chain.Sign(t, p)
	if w := sendPlusTransaction(h, user, t2); w.Code != 503 {
		t.Fatalf("T2: %d", w.Code)
	}
	p["transactionId"], p["purchaseDate"] = "1", now.Add(-72*time.Hour).UnixMilli()
	h.plusClock = func() time.Time { return now.Add(time.Second) }
	n := storekittest.Notification(now.Add(time.Second), chain.Sign(t, p), "")
	if w := sendPlusNotice(h, chain.Sign(t, n)); w.Code != 200 {
		t.Fatalf("T1 notification: %d", w.Code)
	}
	if w := sendPlusTransaction(h, user, t2); w.Code != 503 {
		t.Fatalf("T1 confirmed T2: %d", w.Code)
	}
	if p, err := h.plusEntitlement(t.Context(), user.ID, now); err != nil || p.Active {
		t.Fatalf("T1 unlocked T2: %v", err)
	}
	n["notificationUUID"] = "00000000-0000-4000-8000-000000000002"
	n["data"].(map[string]any)["signedTransactionInfo"] = t2
	if w := sendPlusNotice(h, chain.Sign(t, n)); w.Code != 200 {
		t.Fatalf("T2 notification: %d", w.Code)
	}
	if w := sendPlusTransaction(h, user, t2); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("T2 after Apple: %d %s", w.Code, w.Body)
	}
}

// Billing retry belongs to the period it was signed for (RFT-144 Codex r1 X2): the renewal info Apple signed for
// the period before does not hold back a fresh period the account sends without renewal info of its own.
func TestPlusBillingRetryOfAnEarlierPeriodDoesNotHoldBackTheNextPeriod(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	failedAt := now.Add(-5 * time.Hour)
	t1 := storekittest.Transaction(now)
	t1["signedDate"], t1["purchaseDate"], t1["expiresDate"], t1["appAccountToken"] = failedAt.UnixMilli(), now.Add(-30*time.Hour).UnixMilli(), now.Add(-6*time.Hour).UnixMilli(), own.String()
	retry := storekittest.Renewal(now)
	retry["signedDate"], retry["isInBillingRetryPeriod"] = failedAt.UnixMilli(), true
	n := storekittest.Notification(failedAt, chain.Sign(t, t1), chain.Sign(t, retry))
	n["notificationType"] = "DID_FAIL_TO_RENEW"
	if w := sendPlusNotice(h, chain.Sign(t, n)); w.Code != 200 {
		t.Fatalf("setup: billing retry notification: %d", w.Code)
	}
	if got, err := h.plusEntitlement(t.Context(), user.ID, now); err != nil || got.Active {
		t.Fatalf("setup: T1 in billing retry must not count: %+v %v", got, err)
	}
	t2 := storekittest.Transaction(now)
	t2["transactionId"], t2["purchaseDate"], t2["expiresDate"], t2["appAccountToken"] = "3", now.Add(-2*time.Hour).UnixMilli(), now.Add(22*time.Hour).UnixMilli(), own.String()
	w := sendPlusTransaction(h, user, chain.Sign(t, t2))
	var got model.Plus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("T2: %d %s", w.Code, w.Body)
	}
	if !got.Active || got.InGrace || !got.WillRenew {
		t.Fatalf("T2 sent without renewal info: %s, want active, not in grace, will renew", w.Body)
	}
}

// A subscription Apple last confirmed as running, whose period ended locally, is still asked about: the renewal
// may have been charged without a notification reaching us (RFT-144 Codex r1 X3).
func TestPlusReconcileAsksAboutAConfirmedPurchaseAfterItsLocalExpiry(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := storekittest.Transaction(now)
	p["appAccountToken"] = own.String()
	t1, err := h.plusVerifier.Transaction(chain.Sign(t, p), now)
	if err != nil {
		t.Fatal(err)
	}
	stub := &plusAppleStub{status: appstoreapi.Status{Transaction: t1, State: 1}}
	h.plusApple = stub
	if w := sendPlusTransaction(h, user, chain.Sign(t, p)); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("setup: T1: %d %s", w.Code, w.Body)
	}
	if err = h.reconcilePlus(t.Context()); err != nil || stub.reads != 1 {
		t.Fatalf("setup: the first reconcile confirms T1: reads %d, %v", stub.reads, err)
	}

	later := now.Add(25 * time.Hour) // T1 ended an hour into it, and the purchase was last asked about more than 20 hours ago
	h.plusClock = func() time.Time { return later }
	renewal := storekittest.Transaction(later)
	renewal["transactionId"], renewal["purchaseDate"], renewal["expiresDate"], renewal["appAccountToken"] = "3", now.Add(time.Hour).UnixMilli(), later.Add(24*time.Hour).UnixMilli(), own.String()
	t2, err := h.plusVerifier.Transaction(chain.Sign(t, renewal), later)
	if err != nil {
		t.Fatal(err)
	}
	stub.status = appstoreapi.Status{Transaction: t2, State: 1}
	reads := stub.reads
	if err = h.reconcilePlus(t.Context()); err != nil {
		t.Fatal(err)
	}
	if stub.reads <= reads {
		t.Fatal("the reconcile did not ask Apple about a purchase whose confirmed period ended locally")
	}
	if got, err := h.plusEntitlement(t.Context(), user.ID, later); err != nil || !got.Active {
		t.Fatalf("the renewal Apple reported was not taken: %+v %v", got, err)
	}
}

// RFT-144 Codex r2 finding 7: Apple's answer retires only the period it covers or an older one. A stale answer (the
// period before) that comes after a newer period ended leaves the newer one in the reconcile, so the next eligible
// tick asks again and finds the renewal a lost notification never brought.
func TestPlusReconcileKeepsANewerEndedPeriodAfterAStaleAnswer(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	ctx := t.Context()
	own, err := h.st.PlusToken(ctx, user.ID)
	if err != nil {
		t.Fatal(err)
	}
	period := func(id string, signed, bought, ends time.Time) storekit.Transaction {
		t.Helper()
		f := storekittest.Transaction(signed)
		f["transactionId"], f["purchaseDate"], f["expiresDate"], f["appAccountToken"] = id, bought.UnixMilli(), ends.UnixMilli(), own.String()
		tx, err := h.plusVerifier.Transaction(chain.Sign(t, f), signed)
		if err != nil {
			t.Fatal(err)
		}
		return tx
	}
	first := storekittest.Transaction(now) // T1: bought an hour ago, ends in an hour
	first["appAccountToken"] = own.String()
	jws := chain.Sign(t, first)
	t1, err := h.plusVerifier.Transaction(jws, now)
	if err != nil {
		t.Fatal(err)
	}
	stub := &plusAppleStub{status: appstoreapi.Status{Transaction: t1, State: 1}}
	h.plusApple = stub
	if w := sendPlusTransaction(h, user, jws); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("setup: T1: %d %s", w.Code, w.Body)
	}
	if err = h.reconcilePlus(ctx); err != nil || stub.reads != 1 {
		t.Fatalf("setup: the first reconcile answers for T1: reads %d, %v", stub.reads, err)
	}
	// T2 by Apple's notification: bought as T1 ended, ended an hour later.
	renewed := now.Add(time.Hour)
	t2 := period("3", renewed, renewed, now.Add(2*time.Hour))
	if _, err = h.st.RecordPlus(ctx, t2, nil, store.PlusEvidence{Notification: true}, renewed); err != nil {
		t.Fatal(err)
	}

	at := now.Add(25 * time.Hour) // T2 ended 23 hours ago; the purchase was last asked about 25 hours ago
	h.plusClock = func() time.Time { return at }
	stub.status = appstoreapi.Status{Transaction: t1, State: 2} // Apple's first answer after T2's end is stale: T1
	if err = h.reconcilePlus(ctx); err != nil || stub.reads != 2 {
		t.Fatalf("setup: the reconcile asks after T2's end: reads %d, %v", stub.reads, err)
	}

	at = at.Add(21 * time.Hour) // the next eligible tick: Apple now reports T3, the renewal after T2
	stub.status = appstoreapi.Status{Transaction: period("4", at, now.Add(2*time.Hour), at.Add(24*time.Hour)), State: 1}
	if err = h.reconcilePlus(ctx); err != nil {
		t.Fatal(err)
	}
	if stub.reads != 3 {
		t.Fatalf("Apple was asked %d time(s), want 3: the stale answer about T1 retired T2", stub.reads)
	}
	if got, err := h.plusEntitlement(ctx, user.ID, at); err != nil || !got.Active {
		t.Fatalf("the renewal after T2 was not taken: %+v %v", got, err)
	}
}

// B2 review CR12: an ended purchase Apple answers 404 for (a sandbox reset) is Apple's answer, so the reconcile stops
// asking after it; a failed call (unavailable, a retryable 404) is not, and the purchase is asked again.
func TestPlusReconcileTakesADefiniteNotFoundForAnEndedPurchaseAsAnAnswer(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := storekittest.Transaction(now)
	p["appAccountToken"] = own.String()
	t1, err := h.plusVerifier.Transaction(chain.Sign(t, p), now)
	if err != nil {
		t.Fatal(err)
	}
	stub := &plusAppleStub{status: appstoreapi.Status{Transaction: t1, State: 1}}
	h.plusApple = stub
	if w := sendPlusTransaction(h, user, chain.Sign(t, p)); w.Code != 200 {
		t.Fatalf("setup: T1: %d %s", w.Code, w.Body)
	}
	if err = h.reconcilePlus(t.Context()); err != nil || stub.reads != 1 {
		t.Fatalf("setup: the first reconcile confirms T1: reads %d, %v", stub.reads, err)
	}
	at := now.Add(25 * time.Hour) // T1 ended 24 hours ago; Apple's last answer came before its end
	step := func(label string, wantReads int) {
		t.Helper()
		h.plusClock = func() time.Time { return at }
		before := stub.reads
		if err := h.reconcilePlus(t.Context()); err != nil {
			t.Fatalf("%s: %v", label, err)
		}
		if got := stub.reads - before; got != wantReads {
			t.Fatalf("%s: Apple was asked %d time(s), want %d", label, got, wantReads)
		}
		at = at.Add(21 * time.Hour) // past the 20-hour hold-back
	}
	stub.unavailable = true
	step("a failed call", 1)
	step("asked again after it", 1)
	stub.unavailable, stub.notFound = false, true
	step("Apple answers not found", 1)
	step("after the answer", 0)
	step("and the day after", 0)
}

func TestPlusSandboxAllowlistAndReadIsolation(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	enablePlus(t, h, []uuid.UUID{user.ID})
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := storekittest.Transaction(now)
	p["appAccountToken"], p["environment"] = own.String(), "Sandbox"
	jws := chain.Sign(t, p)
	if w := sendPlusTransaction(h, user, jws); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":false`) {
		t.Fatalf("flag membership opened sandbox Plus: %d %s", w.Code, w.Body)
	}
	key := uuid.NewString()
	mux := adminRoutes(h, adminOptions{Key: key, Timeout: time.Second})
	testerPath := "/v1/admin/plus/sandbox-testers/" + user.ID.String()
	if got := do(mux, http.MethodPut, testerPath, key, `{"reason":"review fixture"}`); got.status != http.StatusNoContent {
		t.Fatalf("add tester: %+v", got)
	}
	if w := sendPlusTransaction(h, user, jws); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("listed sandbox: %d %s", w.Code, w.Body)
	}
	read := func(fn http.HandlerFunc) map[string]any {
		r := httptest.NewRequest(http.MethodGet, "/v1/me", nil)
		w := httptest.NewRecorder()
		fn(w, r.WithContext(auth.WithUser(r.Context(), user)))
		var body map[string]any
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatalf("read: %d %s", w.Code, w.Body)
		}
		delete(body, "evaluated_at")
		return body
	}
	with, conf := read(h.me), read(h.remoteConfig)
	if got := do(mux, http.MethodDelete, testerPath, key, ""); got.status != http.StatusNoContent {
		t.Fatalf("remove tester: %+v", got)
	}
	without, conf2 := read(h.me), read(h.remoteConfig)
	if with["plus"].(map[string]any)["active"] != true || without["plus"].(map[string]any)["active"] != false {
		t.Fatal("removing the tester did not end sandbox Plus")
	}
	for _, pair := range [][2]map[string]any{{with, without}, {conf, conf2}} {
		delete(pair[0], "plus")
		delete(pair[1], "plus")
		if !reflect.DeepEqual(pair[0], pair[1]) {
			t.Fatal("Plus changed a field outside plus")
		}
	}
	p["transactionId"], p["originalTransactionId"], p["environment"] = "4", "3", "Production"
	if w := sendPlusTransaction(h, user, chain.Sign(t, p)); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("production purchase: %d %s", w.Code, w.Body)
	}
}

func TestPlusBetaPurchaseForUnlistedAccount(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	h.plusConfig.Sandbox = "beta"
	user := plusTestUser(t, h)
	enablePlus(t, h, nil)
	own, err := h.st.PlusToken(t.Context(), user.ID)
	if err != nil {
		t.Fatal(err)
	}
	p := storekittest.Transaction(now)
	p["appAccountToken"], p["environment"] = own.String(), "Sandbox"
	w := sendPlusTransaction(h, user, chain.Sign(t, p))
	var entitlement model.Plus
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &entitlement) != nil ||
		!entitlement.Active || entitlement.Environment == nil || *entitlement.Environment != "sandbox" {
		t.Fatalf("beta purchase: %d %s", w.Code, w.Body)
	}
	_, _, err = h.st.PutFlag(t.Context(), model.FeatureFlag{Key: plusFlag, Enabled: false, RolloutPct: 100})
	if err != nil {
		t.Fatal(err)
	}
	entitlement, err = h.plusEntitlement(t.Context(), user.ID, now)
	if err != nil || !entitlement.Active {
		t.Fatalf("purchase switch stopped Plus: %+v, %v", entitlement, err)
	}
}

func TestPlusSandboxCutoverWithPurchasesDisabled(t *testing.T) {
	h, chain, now := plusFixture(t)
	h.st = store.New(testPool(t))
	h.plusConfig.Sandbox = "beta"
	enablePlus(t, h, nil)
	sandbox, paid := plusTestUser(t, h), plusTestUser(t, h)
	for _, purchase := range []struct {
		user                       model.User
		environment, original, txn string
	}{
		{sandbox, "Sandbox", "1", "2"},
		{paid, "Production", "3", "4"},
	} {
		token, err := h.st.PlusToken(t.Context(), purchase.user.ID)
		if err != nil {
			t.Fatal(err)
		}
		p := storekittest.Transaction(now)
		p["appAccountToken"], p["environment"] = token.String(), purchase.environment
		p["originalTransactionId"], p["transactionId"] = purchase.original, purchase.txn
		if w := sendPlusTransaction(h, purchase.user, chain.Sign(t, p)); w.Code != http.StatusOK {
			t.Fatalf("bind %s purchase: %d %s", purchase.environment, w.Code, w.Body)
		}
	}
	if _, _, err := h.st.PutFlag(t.Context(), model.FeatureFlag{Key: plusFlag, Enabled: false, RolloutPct: 100}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"beta", "allowlist", "beta"} {
		h.plusConfig.Sandbox = mode
		got, err := h.plusEntitlement(t.Context(), sandbox.ID, now)
		if err != nil || got.Active != (mode == "beta") {
			t.Fatalf("%s sandbox entitlement: %+v, %v", mode, got, err)
		}
		got, err = h.plusEntitlement(t.Context(), paid.ID, now)
		if err != nil || !got.Active || got.Environment == nil || *got.Environment != "production" {
			t.Fatalf("%s paid entitlement: %+v, %v", mode, got, err)
		}
	}
}

func TestPlusWebhookInvalidUnknownDBAndLogPrivacy(t *testing.T) {
	h, chain, now := plusFixture(t)
	var logs bytes.Buffer
	h.log = slog.New(slog.NewJSONHandler(&logs, nil))
	p := storekittest.Transaction(now)
	p["transactionId"], p["originalTransactionId"], p["appAccountToken"] = "apple-transaction", "apple-original", "00000000-0000-4000-8000-000000000002"
	renewal := storekittest.Renewal(now)
	renewal["originalTransactionId"], renewal["environment"] = "apple-original", "Sandbox"
	tx, ri := chain.Sign(t, p), chain.Sign(t, renewal)
	n := storekittest.Notification(now, tx, ri)
	outer := chain.Sign(t, n)
	w := sendPlusNotice(h, outer)
	if w.Code != 503 || w.Header().Get("Retry-After") == "" {
		t.Fatalf("DB unavailable: %d", w.Code)
	}
	for _, value := range []string{"apple-transaction", "apple-original", p["appAccountToken"].(string), n["notificationUUID"].(string), tx, ri, outer} {
		if strings.Contains(logs.String(), value) {
			t.Fatal("private Apple data in log")
		}
	}
	t.Run("commit situations", func(t *testing.T) {
		pool := testPool(t)
		h.st = store.New(pool)
		if w := sendPlusNotice(h, tx); w.Code != 400 {
			t.Fatalf("outer kind: %d", w.Code)
		}
		var count int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM plus_notifications`).Scan(&count); err != nil || count != 0 {
			t.Fatal("outer failure was stored")
		}
		for _, tc := range []struct{ kind, tx, renewal, id, want string }{
			{"DID_RENEW", tx, ri, "00000000-0000-4000-8000-000000000011", "invalid"},
			{"DID_RENEW", ri, "", "00000000-0000-4000-8000-000000000012", "invalid"},
			{"FUTURE_TYPE", tx, ri, "00000000-0000-4000-8000-000000000013", "ignored"},
		} {
			n := storekittest.Notification(now, tc.tx, tc.renewal)
			n["notificationUUID"], n["notificationType"] = tc.id, tc.kind
			if w := sendPlusNotice(h, chain.Sign(t, n)); w.Code != 200 {
				t.Fatalf("receive %s: %d", tc.kind, w.Code)
			}
			var outcome string
			if err := pool.QueryRow(t.Context(), `SELECT outcome FROM plus_notifications WHERE notification_uuid=$1`, uuid.MustParse(tc.id)).Scan(&outcome); err != nil || outcome != tc.want {
				t.Fatalf("outcome %q, want %q (%v)", outcome, tc.want, err)
			}
		}
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM plus_transactions`).Scan(&count); err != nil || count != 0 {
			t.Fatal("invalid inner facts were stored")
		}
	})
}

func plusTestUser(t *testing.T, h *handler) model.User {
	t.Helper()
	user, err := h.st.EnsureUser(t.Context(), store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	return user
}

func enablePlus(t *testing.T, h *handler, list []uuid.UUID) {
	t.Helper()
	_, _, err := h.st.PutFlag(t.Context(), model.FeatureFlag{Key: plusFlag, Enabled: true, RolloutPct: 100, AllowUserIDs: list})
	if err != nil {
		t.Fatal(err)
	}
}

func sendPlusTransaction(h *handler, u model.User, jws string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/v1/me/plus/transactions", strings.NewReader(fmt.Sprintf(`{"signed_transaction":%q}`, jws)))
	w := httptest.NewRecorder()
	h.plusTransactions(w, r.WithContext(auth.WithUser(r.Context(), u)))
	return w
}

func sendPlusNotice(h *handler, jws string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.plusWebhook(w, httptest.NewRequest(http.MethodPost, "/v1/webhooks/app-store", strings.NewReader(fmt.Sprintf(`{"signedPayload":%q}`, jws))))
	return w
}
