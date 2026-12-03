package store

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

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
