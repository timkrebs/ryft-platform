package main

import (
	"bytes"
	"crypto/rand"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/appstoreapi"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/storekit"
	"github.com/timkrebs/ryft/internal/storekit/storekittest"
)

func TestPlusGrantValidation(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, reason string
		offset       time.Duration
		valid        bool
	}{
		{"past", "support", -time.Second, false},
		{"at limit", "founder", 730 * 24 * time.Hour, true},
		{"beyond limit", "press", 730*24*time.Hour + time.Second, false},
		{"unknown reason", "gift", time.Hour, false},
		{"future", "tester", time.Hour, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := validPlusGrant(now.Add(tc.offset), now, tc.reason, nil); got != tc.valid {
				t.Fatal(got)
			}
		})
	}
	for _, n := range []int{200, 201} {
		note := strings.Repeat("ä", n)
		if validPlusGrant(now.Add(time.Hour), now, "other", &note) != (n == 200) {
			t.Fatalf("note length %d", n)
		}
	}
}

func TestPlusSupportLinkOwnershipTimeoutResumeAndReconcile(t *testing.T) {
	for _, mode := range []string{"resume", "reconcile", "expire"} {
		t.Run(mode, func(t *testing.T) {
			h, chain, now := plusFixture(t)
			h.st = store.New(testPool(t))
			h.plusClock = func() time.Time { return now }
			a, b, c := plusTestUser(t, h), plusTestUser(t, h), plusTestUser(t, h)
			ta, err := h.st.PlusToken(t.Context(), a.ID)
			if err != nil {
				t.Fatal(err)
			}
			tb, err := h.st.PlusToken(t.Context(), b.ID)
			if err != nil {
				t.Fatal(err)
			}
			p := storekittest.Transaction(now)
			p["appAccountToken"] = ta.String()
			tx, err := h.plusVerifier.Transaction(chain.Sign(t, p), now)
			if err != nil {
				t.Fatal(err)
			}
			stub := &plusAppleStub{status: appstoreapi.Status{Transaction: tx, State: 1}, failAfterSet: true}
			var logs bytes.Buffer
			h.log = slog.New(slog.NewJSONHandler(&logs, nil))
			adminMux := adminRoutes(h, adminOptions{Key: testAdminKey, Limiter: wide(), Timeout: 5 * time.Second})
			admins := httpx.Instrument(h.log, httpx.NewClientKeys(1), redactPrivatePath(adminMux))
			link := func(user model.User) answer {
				return do(admins, "POST", "/v1/admin/users/"+user.ID.String()+"/plus/link", testAdminKey, `{"order_id":"MQ00000001"}`)
			}
			if got := link(b); got.status != 501 {
				t.Fatalf("without key: %d", got.status)
			}
			h.plusApple = stub
			if got := link(b); got.status != 409 || stub.writes != 0 {
				t.Fatalf("live Apple owner: %d, writes %d", got.status, stub.writes)
			}
			stub.status.Transaction.Token = ""
			stub.status.Transaction.SignedDate++
			if got := link(b); got.status != 502 || stub.writes != 1 {
				t.Fatalf("unknown result: %d, writes %d", got.status, stub.writes)
			}
			if got, err := h.plusEntitlement(t.Context(), b.ID, now); err != nil || got.Active {
				t.Fatal("pending link gave Plus")
			}
			if got := link(c); got.status != 409 || stub.writes != 1 {
				t.Fatalf("second target: %d", got.status)
			}
			if mode == "resume" {
				if got := link(b); got.status != 200 || stub.writes != 1 {
					t.Fatalf("resume: %d, writes %d", got.status, stub.writes)
				}
			} else {
				day := now.Truncate(24 * time.Hour).Add(30 * time.Hour)
				if mode == "expire" {
					day = day.AddDate(0, 0, 8)
					stub.unavailable = true
				}
				h.plusClock = func() time.Time { return day }
				if err = h.reconcilePlus(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
			pool := h.st
			_, links, _, err := pool.PlusAdminHistory(t.Context(), b.ID)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "expire" {
				if len(links) != 1 || links[0].State != "failed" {
					t.Fatal("pending link did not expire")
				}
			} else {
				purchases, _, err := pool.PlusFacts(t.Context(), b.ID)
				if err != nil || len(links) != 0 || len(purchases) != 1 || stub.status.Transaction.Token != tb.String() {
					t.Fatal("link did not complete for target")
				}
			}
			audits, err := pool.AuditSince(t.Context(), now.Add(-time.Hour), 100)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(logs.String(), "MQ00000001") {
				t.Fatal("order ID in logs")
			}
			for _, entry := range audits {
				if strings.Contains(string(entry.Details), "MQ00000001") {
					t.Fatal("order ID in audit")
				}
			}
		})
	}
}

// Apple's answer for the order can be an older period that names nobody, while a later period of the same
// subscription already carries another live account's token: the link has to refuse before it writes to Apple
// (RFT-144 Codex r1 X1, D365's order of answers). Codex r2 finding 5: the same when a still later period names
// nobody, as the app's rule decides (the latest later period with a live token).
func TestPlusSupportLinkRefusesWhenALaterRecordedPeriodNamesAnotherAccount(t *testing.T) {
	for _, tokenlessAfter := range []bool{false, true} {
		name := "the later period is the latest"
		if tokenlessAfter {
			name = "a tokenless period follows it"
		}
		t.Run(name, func(t *testing.T) { plusLinkBehindALaterPeriod(t, tokenlessAfter) })
	}
}

func plusLinkBehindALaterPeriod(t *testing.T, tokenlessAfter bool) {
	pool := testPool(t)
	h, chain, now := plusFixture(t)
	h.st = store.New(pool)
	a, b := plusTestUser(t, h), plusTestUser(t, h)
	if _, err := h.st.PlusToken(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	tb, err := h.st.PlusToken(t.Context(), b.ID)
	if err != nil {
		t.Fatal(err)
	}
	stale, err := h.plusVerifier.Transaction(chain.Sign(t, storekittest.Transaction(now)), now) // period "2", names nobody
	if err != nil {
		t.Fatal(err)
	}
	next := storekittest.Transaction(now)
	next["transactionId"], next["purchaseDate"], next["expiresDate"], next["appAccountToken"] = "3", now.Add(-30*time.Minute).UnixMilli(), now.Add(24*time.Hour).UnixMilli(), tb.String()
	stored := []map[string]any{next}
	if tokenlessAfter {
		last := storekittest.Transaction(now)
		last["transactionId"], last["purchaseDate"], last["expiresDate"] = "4", now.Add(-10*time.Minute).UnixMilli(), now.Add(24*time.Hour).UnixMilli()
		stored = append(stored, last)
	}
	for _, fields := range stored {
		later, err := h.plusVerifier.Transaction(chain.Sign(t, fields), now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = h.st.RecordPlus(t.Context(), later, nil, store.PlusEvidence{}, now); err != nil { // RecordPlus never binds
			t.Fatal(err)
		}
	}
	stub := &plusAppleStub{status: appstoreapi.Status{Transaction: stale, State: 1}}
	h.plusApple = stub
	adminMux := adminRoutes(h, adminOptions{Key: testAdminKey, Limiter: wide(), Timeout: 5 * time.Second})
	admins := httpx.Instrument(h.log, httpx.NewClientKeys(1), redactPrivatePath(adminMux))

	got := do(admins, "POST", "/v1/admin/users/"+a.ID.String()+"/plus/link", testAdminKey, `{"order_id":"MQ00000001"}`)
	if got.status != 409 || got.code() != model.CodePlusOtherAccount {
		t.Errorf("link: %d %s, want 409 %s", got.status, got.body, model.CodePlusOtherAccount)
	}
	if stub.writes != 0 {
		t.Errorf("the link wrote the account's token to Apple %d time(s) although a later period names another account", stub.writes)
	}
	if purchases, _, err := h.st.PlusFacts(t.Context(), a.ID); err != nil || len(purchases) != 0 {
		t.Errorf("the account holds %d purchase(s) (%v), want none", len(purchases), err)
	}
	var holder string
	if err = pool.QueryRow(t.Context(), `SELECT COALESCE(user_id::text,'') FROM plus_purchases WHERE original_id=$1`, stale.OriginalID).Scan(&holder); err != nil || holder == a.ID.String() {
		t.Errorf("the purchase is bound to the linked account (holder %q, %v)", holder, err)
	}
}

// The operator audit is append-only and outlives the account, so it never holds Apple's transaction references
// (RFT-144 Codex r1 X4): after the account is deleted nothing of the purchase is left anywhere.
func TestPlusSupportLinkLeavesNoTransactionReferenceInTheAuditAfterDeletion(t *testing.T) {
	pool := testPool(t)
	h, chain, now := plusFixture(t)
	h.st = store.New(pool)
	a := plusTestUser(t, h)
	const original, transaction = "2000000412345", "2000000412399"
	p := storekittest.Transaction(now)
	p["originalTransactionId"], p["transactionId"] = original, transaction
	tx, err := h.plusVerifier.Transaction(chain.Sign(t, p), now)
	if err != nil {
		t.Fatal(err)
	}
	stub := &plusAppleStub{status: appstoreapi.Status{Transaction: tx, State: 1}}
	h.plusApple = stub
	adminMux := adminRoutes(h, adminOptions{Key: testAdminKey, Limiter: wide(), Timeout: 5 * time.Second})
	admins := httpx.Instrument(h.log, httpx.NewClientKeys(1), redactPrivatePath(adminMux))
	path := "/v1/admin/users/" + a.ID.String() + "/plus"
	link := func() {
		t.Helper()
		if got := do(admins, "POST", path+"/link", testAdminKey, `{"order_id":"MQ00000001"}`); got.status != 200 {
			t.Fatalf("setup: link: %d %s", got.status, got.body)
		}
	}
	link()
	if got := do(admins, "POST", path+"/purchases/"+original+"/unbind", testAdminKey, ""); got.status != 204 {
		t.Fatalf("setup: unbind: %d %s", got.status, got.body)
	}
	link()
	if err = h.st.DeleteUser(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}

	audits, err := h.st.AuditSince(t.Context(), now.Add(-time.Hour), 100)
	if err != nil || len(audits) == 0 {
		t.Fatalf("audit: %d entries (%v)", len(audits), err)
	}
	for _, entry := range audits {
		for _, id := range []string{original, transaction} {
			if strings.Contains(string(entry.Details), id) {
				t.Errorf("audit entry %q holds the transaction reference %s: %s", entry.Action, id, entry.Details)
			}
		}
	}
	for _, table := range []string{"plus_purchases", "plus_transactions", "plus_renewals", "plus_links", "plus_notifications"} {
		var n int
		query := `SELECT count(*) FROM ` + table + ` WHERE original_id=$1`
		if table == "plus_transactions" {
			query += ` OR transaction_id=$2`
		}
		args := []any{original}
		if table == "plus_transactions" {
			args = append(args, transaction)
		}
		if err = pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s still holds %d row(s) of the deleted account's purchase (%v)", table, n, err)
		}
	}
}

// D362 and D365 rule 1 (the owner's decisions of 2026-12-04): deleting the account leaves one keyed hash of its
// purchase, and while it exists a live account's token binds nothing: the submission answers 409 plus_unlinked, a
// notification stays unbound, and support's link binds the purchase and removes the hash.
func TestPlusErasedPurchaseWaitsForSupportsLink(t *testing.T) {
	pool := testPool(t)
	h, chain, now := plusFixture(t)
	key := make([]byte, 32) // made at run time: no secret-looking literal in the repository
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	h.st = store.New(pool).WithPlusErasureKey(key)
	enablePlus(t, h, nil)
	a, c := plusTestUser(t, h), plusTestUser(t, h)
	ta, err := h.st.PlusToken(t.Context(), a.ID)
	if err != nil {
		t.Fatal(err)
	}
	tc, err := h.st.PlusToken(t.Context(), c.ID)
	if err != nil {
		t.Fatal(err)
	}
	const original = "2000000412345"
	first := storekittest.Transaction(now)
	first["originalTransactionId"], first["transactionId"], first["appAccountToken"] = original, "2000000412399", ta.String()
	if w := sendPlusTransaction(h, a, chain.Sign(t, first)); w.Code != 200 || !strings.Contains(w.Body.String(), `"active":true`) {
		t.Fatalf("setup: the purchase: %d %s", w.Code, w.Body)
	}
	if err = h.st.DeleteUser(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	hashes := func() int {
		var n int
		if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM plus_erased`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	holder := func() (user *uuid.UUID) {
		if err := pool.QueryRow(t.Context(), `SELECT user_id FROM plus_purchases WHERE original_id=$1`, original).Scan(&user); err != nil {
			t.Fatal(err)
		}
		return user
	}
	if hashes() != 1 {
		t.Fatalf("%d hash rows after the deletion, want 1", hashes())
	}

	next := storekittest.Transaction(now)
	next["originalTransactionId"], next["transactionId"], next["appAccountToken"] = original, "2000000412400", tc.String()
	next["purchaseDate"] = now.Add(-30 * time.Minute).UnixMilli()
	signed := chain.Sign(t, next)
	if w := sendPlusTransaction(h, c, signed); w.Code != 409 || !strings.Contains(w.Body.String(), model.CodePlusUnlinked) {
		t.Fatalf("a later period with a live token: %d %s, want 409 %s", w.Code, w.Body, model.CodePlusUnlinked)
	}
	if holder() != nil {
		t.Fatal("the submission bound an erased purchase")
	}
	notice := storekittest.Notification(now, signed, "")
	notice["notificationUUID"] = uuid.NewString()
	if w := sendPlusNotice(h, chain.Sign(t, notice)); w.Code != 200 {
		t.Fatalf("notification: %d", w.Code)
	}
	var outcome string
	if err = pool.QueryRow(t.Context(), `SELECT outcome FROM plus_notifications WHERE notification_uuid=$1`, notice["notificationUUID"]).Scan(&outcome); err != nil || outcome != "unbound" {
		t.Fatalf("notification outcome %q (%v), want unbound", outcome, err)
	}
	if holder() != nil {
		t.Fatal("the notification bound an erased purchase")
	}
	if got, err := h.plusEntitlement(t.Context(), c.ID, now); err != nil || got.Active {
		t.Fatalf("entitlement before the link: %+v (%v)", got, err)
	}

	tx, err := h.plusVerifier.Transaction(signed, now)
	if err != nil {
		t.Fatal(err)
	}
	h.plusApple = &plusAppleStub{status: appstoreapi.Status{Transaction: tx, State: 1}}
	adminMux := adminRoutes(h, adminOptions{Key: testAdminKey, Limiter: wide(), Timeout: 5 * time.Second})
	admins := httpx.Instrument(h.log, httpx.NewClientKeys(1), redactPrivatePath(adminMux))
	got := do(admins, "POST", "/v1/admin/users/"+c.ID.String()+"/plus/link", testAdminKey, `{"order_id":"MQ00000001"}`)
	if got.status != 200 || !strings.Contains(got.body, `"active":true`) {
		t.Fatalf("link: %d %s", got.status, got.body)
	}
	if user := holder(); user == nil || *user != c.ID {
		t.Fatalf("the link left the purchase with %v, want %v", user, c.ID)
	}
	if hashes() != 0 {
		t.Fatalf("%d hash rows after the link, want none", hashes())
	}
}

func TestPlusAdminGrantReplacementRevokeAndUnbind(t *testing.T) {
	h, _, now := plusFixture(t)
	h.st = store.New(testPool(t))
	user := plusTestUser(t, h)
	path := "/v1/admin/users/" + user.ID.String() + "/plus"
	var logs bytes.Buffer
	h.log = slog.New(slog.NewJSONHandler(&logs, nil))
	adminMux := adminRoutes(h, adminOptions{Key: testAdminKey, Limiter: wide(), Timeout: 5 * time.Second})
	admins := httpx.Instrument(h.log, httpx.NewClientKeys(1), redactPrivatePath(adminMux))
	for _, offset := range []time.Duration{time.Hour, 2 * time.Hour} {
		got := do(admins, "POST", path, testAdminKey, fmt.Sprintf(`{"reason":"support","until":%q,"note":"private operator note"}`, now.Add(offset).Format(time.RFC3339)))
		if got.status != 200 || !strings.Contains(got.body, `"source":"grant"`) || strings.Contains(got.body, "private operator note") {
			t.Fatalf("grant: %d", got.status)
		}
	}
	for range 2 {
		if got := do(admins, "POST", path+"/revoke", testAdminKey, `{"reason":"support"}`); got.status != 204 {
			t.Fatalf("revoke: %d", got.status)
		}
	}
	grants, _, _, err := h.st.PlusAdminHistory(t.Context(), user.ID)
	if err != nil || len(grants) != 2 {
		t.Fatalf("grant history: %v", err)
	}
	reasons := map[string]bool{}
	for _, g := range grants {
		if g.EndedReason != nil {
			reasons[*g.EndedReason] = true
		}
	}
	if !reasons["replaced"] || !reasons["revoked"] {
		t.Fatal("missing history outcomes")
	}
	for _, want := range []int{404, 204, 404} {
		if want == 204 {
			token, err := h.st.PlusToken(t.Context(), user.ID)
			if err != nil {
				t.Fatal(err)
			}
			tx := storekit.Transaction{OriginalID: "1", ID: "2", Ownership: "PURCHASED", Environment: "Production", Product: "plus.monthly",
				PurchaseDate: now.UnixMilli(), SignedDate: now.UnixMilli(), Token: token.String()}
			if _, err = h.st.RecordPlus(t.Context(), tx, nil, store.PlusEvidence{}, now); err != nil {
				t.Fatal(err)
			}
			if _, err = h.st.BindPlus(t.Context(), tx); err != nil {
				t.Fatal(err)
			}
		}
		if got := do(admins, "POST", path+"/purchases/1/unbind", testAdminKey, ""); got.status != want {
			t.Fatalf("unbind: %d, want %d", got.status, want)
		}
	}
	audits, err := h.st.AuditSince(t.Context(), now.Add(-time.Hour), 100)
	if err != nil || len(audits) != 7 {
		t.Fatalf("audit: %d (%v)", len(audits), err)
	}
	if strings.Contains(logs.String(), "private operator note") {
		t.Fatal("grant note in logs")
	}
	for _, entry := range audits {
		if strings.Contains(string(entry.Details), "private operator note") {
			t.Fatal("grant note in audit")
		}
	}
}

func TestPlusTickPurgesWithoutAppleKey(t *testing.T) {
	h, chain, now := plusFixture(t)
	pool := testPool(t)
	h.st = store.New(pool)
	steps := h.plusTicks()
	if len(steps) != 1 || steps[0].Name != "plus purge" {
		t.Fatal("reconcile ran without key")
	}
	if w := sendPlusNotice(h, chain.Sign(t, storekittest.Notification(now, chain.Sign(t, storekittest.Transaction(now)), ""))); w.Code != 200 {
		t.Fatal(w.Code)
	}
	h.plusClock = func() time.Time { return now.AddDate(0, 0, 31) }
	if err := steps[0].Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	var notifications, purchases int
	count := func() {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT (SELECT count(*) FROM plus_notifications),(SELECT count(*) FROM plus_purchases)`).Scan(&notifications, &purchases); err != nil {
			t.Fatal(err)
		}
	}
	count()
	if notifications != 0 || purchases != 1 {
		t.Fatal("30-day notification purge also purged purchase")
	}
	h.plusClock = func() time.Time { return now.AddDate(0, 0, 60) }
	if err := steps[0].Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	count()
	if purchases != 0 {
		t.Fatal("60-day purchase purge kept an unbound purchase")
	}
}
