package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/storekit"
)

var plusTables = []string{"plus_tokens", "plus_purchases", "plus_transactions", "plus_renewals", "plus_grants", "plus_notifications", "plus_links", "plus_sandbox_testers"}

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

// plusPeriod is a verified PURCHASED period of the original transaction, started age ago and running an hour more.
func plusPeriod(original, id, token string, now time.Time, age time.Duration) storekit.Transaction {
	at := now.Add(-age)
	return storekit.Transaction{OriginalID: original, ID: id, Product: "plus", Environment: "Production", Ownership: "PURCHASED", Token: token,
		PurchaseDate: at.UnixMilli(), SignedDate: at.UnixMilli(), ExpiresDate: now.Add(time.Hour).UnixMilli()}
}

// plusLeftovers reports every Plus table that still holds one of the strings.
func plusLeftovers(t *testing.T, pool *pgxpool.Pool, values ...string) {
	t.Helper()
	for _, table := range plusTables {
		var raw string
		if err := pool.QueryRow(t.Context(), `SELECT COALESCE(jsonb_agg(to_jsonb(t)),'[]')::text FROM `+table+` t`).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		for _, v := range values {
			if strings.Contains(raw, v) {
				t.Errorf("%s still holds %s after the deletion", table, v)
			}
		}
	}
}

// D362 (the owner's decision of 2026-12-04): deleting the account erases everything Plus holds for it and keeps
// nothing in its place. A later account on the same Apple ID binds the still-paid purchase by the normal path.
func TestPlusDeletionErasesEverythingAndALaterAccountBindsAgain(t *testing.T) {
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
	const original = "2000000412345"
	first := plusPeriod(original, "2000000412399", ta.String(), now, 2*time.Hour)
	next := plusPeriod(original, "2000000412400", tc.String(), now, time.Hour)
	if _, err = st.RecordPlus(ctx, first, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if owner, err := st.BindPlus(ctx, first); err != nil || owner != a {
		t.Fatalf("setup: bind: %v, %v", owner, err)
	}
	// plus_sandbox_testers (0107) is a known table only because erasure removes the account's row (D414).
	if err = st.PutPlusSandboxTester(ctx, a, "App Review demo account", "test"); err != nil {
		t.Fatal(err)
	}
	if err = st.DeleteUser(ctx, a); err != nil {
		t.Fatal(err)
	}
	plusLeftovers(t, pool, original, first.ID, ta.String())
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_sandbox_testers WHERE user_id=$1`, a); n != 0 {
		t.Errorf("the erased account still has %d sandbox tester row(s)", n)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM pg_class WHERE relname::text LIKE 'plus\_%' AND relkind='r' AND relname::text <> ALL($1::text[])`, plusTables); n != 0 {
		t.Errorf("%d Plus table(s) besides the known ones: nothing may stand in for an erased purchase", n)
	}

	// The next period carries the later account's live token: it binds as any purchase does (D365 rule 1).
	if _, err = st.RecordPlus(ctx, next, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	state, err := st.BindPlusFor(ctx, next, c, func(PlusState, bool) bool { return true })
	if err != nil || state.Owner != c {
		t.Fatalf("bind for the later account: %+v, %v", state, err)
	}
}

// B2 review r1 SR9: deleting the account erases every raw identifier it holds, also in purchases it does not own:
// an unbound purchase whose periods carry its token is deleted, and another account's purchase loses the token on
// those periods.
func TestPlusDeletionErasesPurchasesThatOnlyCarryTheAccountsToken(t *testing.T) {
	const (
		bound     = "3000000100001"
		carried   = "3000000100002"
		others    = "3000000100003"
		bystander = "3000000100004"
	)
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

	plusLeftovers(t, pool, bound, carried, "3000000100011", "3000000100012", ta.String())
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
}

// A merge moves the purchases to the account it keeps; deleting that account erases them.
func TestPlusMergeMovesPurchasesAndTheDeletionErasesThem(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	const original = "2000000412345"
	first := plusPeriod(original, "2000000412399", ta.String(), now, 2*time.Hour)
	if _, err = st.RecordPlus(ctx, first, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BindPlus(ctx, first); err != nil {
		t.Fatal(err)
	}
	if _, err = st.MergeUsers(ctx, a, b, false); err != nil {
		t.Fatal(err)
	}
	if holder, _ := plusHolder(t, pool, original); holder != b {
		t.Fatalf("the purchase follows the merge to %v, want %v", holder, b)
	}
	if err = st.DeleteUser(ctx, b); err != nil {
		t.Fatal(err)
	}
	plusLeftovers(t, pool, original, first.ID, ta.String())
}

// RFT-144 Codex r2 finding 3: a purchase write and the account's deletion serialize on the account's token mapping.
// A write that records a purchase carrying the account's token, and commits while the deletion waits for it, leaves
// nothing behind: the deletion looks for the account's purchases only after that wait.
func TestPlusDeletionWaitsForAPurchaseWriteOnItsToken(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a := uuid.New()
	seedUser(t, st, pool, a)
	ta, err := st.PlusToken(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	const original = "3000000300001"
	p := plusPeriod(original, "3000000300011", ta.String(), now, time.Hour)

	writer, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = writer.Rollback(context.WithoutCancel(ctx)) }()
	if _, err = st.recordPlus(ctx, writer, p, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}

	deleted := make(chan error, 1)
	go func() { deleted <- st.DeleteUser(context.WithoutCancel(ctx), a) }()
	// The writer commits only once the deletion waits on a lock in this database.
	deadline := time.Now().Add(15 * time.Second)
	for {
		var waiting int
		if err = pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity
 WHERE datname=current_database() AND wait_event_type='Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		select {
		case err := <-deleted:
			t.Fatalf("the deletion finished (%v) while a purchase write on the account's token was open", err)
		default:
		}
		if time.Now().After(deadline) {
			t.Fatal("the deletion never waited for the purchase write")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err = writer.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-deleted:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the deletion did not finish after the write committed")
	}

	for _, check := range []struct {
		what, query string
		arg         any
	}{
		{"purchase", `SELECT count(*) FROM plus_purchases WHERE original_id=$1`, original},
		{"period", `SELECT count(*) FROM plus_transactions WHERE original_id=$1`, original},
		{"token reference", `SELECT count(*) FROM plus_transactions WHERE app_account_token=$1`, ta},
		{"token", `SELECT count(*) FROM plus_tokens WHERE token=$1`, ta},
	} {
		if n := plusRowCount(t, pool, check.query, check.arg); n != 0 {
			t.Errorf("the deletion left %d %s row(s) of the purchase written while it waited", n, check.what)
		}
	}
}
