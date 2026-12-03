package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/storekit"
)

// plusPeriod is a verified PURCHASED period of the original transaction, started age ago and running an hour more.
func plusPeriod(original, id, token string, now time.Time, age time.Duration) storekit.Transaction {
	at := now.Add(-age)
	return storekit.Transaction{OriginalID: original, ID: id, Product: "plus", Environment: "Production", Ownership: "PURCHASED", Token: token,
		PurchaseDate: at.UnixMilli(), SignedDate: at.UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli()}
}

// B2 review r1 SR9: deleting the account erases every raw identifier it holds, also in purchases it does not own:
// an unbound purchase whose transactions carry its token is deleted (and hashed with a key), and another account's
// purchase loses the token on those transactions. SR8: the hash row holds nothing else.
func TestPlusDeletionErasesPurchasesThatOnlyCarryTheAccountsToken(t *testing.T) {
	const (
		bound     = "3000000100001"
		carried   = "3000000100002"
		others    = "3000000100003"
		bystander = "3000000100004"
	)
	for _, keyed := range []bool{true, false} {
		name := "without a key"
		if keyed {
			name = "with a key"
		}
		t.Run(name, func(t *testing.T) {
			st, pool := testStore(t)
			if keyed {
				st.WithPlusErasureKey(plusTestKey(t))
			}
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
			record := func(p storekit.Transaction, bind bool) {
				t.Helper()
				if _, err := st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
					t.Fatal(err)
				}
				if bind {
					if _, err := st.BindPlus(ctx, p); err != nil {
						t.Fatal(err)
					}
				}
			}
			record(plusPeriod(bound, "3000000100011", ta.String(), now, 2*time.Hour), true)    // bound to the account
			record(plusPeriod(carried, "3000000100012", ta.String(), now, 2*time.Hour), false) // unbound, carries its token
			record(plusPeriod(others, "3000000100031", ta.String(), now, 50*time.Hour), false) // bound to b: an older period carries it
			record(plusPeriod(others, "3000000100032", tb.String(), now, 2*time.Hour), true)   // and the current one is b's own
			record(plusPeriod(bystander, "3000000100041", "", now, 2*time.Hour), false)        // unbound, names nobody
			if holder, _ := plusHolder(t, pool, others); holder != b {
				t.Fatalf("setup: the purchase is held by %v, want %v", holder, b)
			}

			if err = st.DeleteUser(ctx, a); err != nil {
				t.Fatal(err)
			}

			for _, table := range plusTables {
				var raw string
				if err = pool.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(t)),'[]')::text FROM `+table+` t`).Scan(&raw); err != nil {
					t.Fatal(err)
				}
				for _, id := range []string{bound, carried, "3000000100011", "3000000100012", ta.String()} {
					if strings.Contains(raw, id) {
						t.Errorf("%s still holds %s after the deletion", table, id)
					}
				}
			}
			if _, ok := plusHolder(t, pool, carried); ok {
				t.Error("the unbound purchase that carried the token is still stored")
			}
			if holder, ok := plusHolder(t, pool, others); !ok || holder != b {
				t.Errorf("the other account's purchase: held by %v (record %v), want %v", holder, ok, b)
			}
			if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_transactions WHERE transaction_id='3000000100031' AND app_account_token IS NULL`); n != 1 {
				t.Error("the other account's old period still holds the deleted account's token")
			}
			if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_transactions WHERE transaction_id='3000000100032' AND app_account_token=$1`, tb); n != 1 {
				t.Error("the other account's own token was touched")
			}
			if _, ok := plusHolder(t, pool, bystander); !ok {
				t.Error("an unbound purchase that never named the account was deleted")
			}

			want := 0
			if keyed {
				want = 2 // the bound purchase and the unbound one that carried the token
			}
			if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased`); n != want {
				t.Errorf("%d hash rows, want %d", n, want)
			}
			if keyed {
				for _, id := range []string{bound, carried} {
					if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased WHERE hash=$1`, st.plusHash(id)); n != 1 {
						t.Errorf("no hash of %s", id)
					}
				}
				for _, id := range []string{others, bystander} {
					if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_erased WHERE hash=$1`, st.plusHash(id)); n != 0 {
						t.Errorf("a hash of %s, which was not erased", id)
					}
				}
			}
			// SR8: nothing next to the hash says when it was made.
			if n := plusRowCount(t, pool, `SELECT count(*) FROM information_schema.columns WHERE table_name='plus_erased' AND column_name<>'hash'`); n != 0 {
				t.Errorf("plus_erased has %d columns besides the hash", n)
			}
		})
	}
}

// B2 review r1 CR14: the link's begin and its finish anchor on the same period, the latest by purchase_at. An older
// period that names a live account does not decide when a later one names nobody.
func TestPlusLinkBeginAndFinishAnchorOnTheLatestPeriod(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = st.PlusToken(ctx, b); err != nil {
		t.Fatal(err)
	}
	const original = "3000000200001"
	older := plusPeriod(original, "3000000200011", ta.String(), now, 50*time.Hour)
	latest := plusPeriod(original, "3000000200012", "", now, 2*time.Hour)
	for _, p := range []storekit.Transaction{older, latest} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	audit := AuditEntry{KeyFingerprint: "test", Action: "POST test", Status: 202}
	if _, err = st.BeginPlusLinks(ctx, b, []storekit.Transaction{latest}, audit, now); err != nil {
		t.Fatalf("begin: the later period names nobody: %v", err)
	}
	if err = st.FinishPlusLink(ctx, b, original, true, now, nil); err != nil {
		t.Fatalf("finish: the same anchor must not refuse what begin allowed: %v", err)
	}
	if holder, _ := plusHolder(t, pool, original); holder != b {
		t.Fatalf("the link left the purchase with %v, want %v", holder, b)
	}

	// The reverse: the latest period names another live account; begin and finish both refuse b.
	const named = "3000000200002"
	first := plusPeriod(named, "3000000200021", "", now, 50*time.Hour)
	second := plusPeriod(named, "3000000200022", ta.String(), now, 2*time.Hour)
	for _, p := range []storekit.Transaction{first, second} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.BeginPlusLinks(ctx, b, []storekit.Transaction{first}, audit, now); !errors.Is(err, ErrPlusOwner) {
		t.Fatalf("begin with the latest period naming another account: %v, want ErrPlusOwner", err)
	}
}
