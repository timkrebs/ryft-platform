package store

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/storekit"
)

// RFT-144 Codex r2 finding 5: support's link applies the app's rule (D365 rule 1) relative to Apple's verified
// transaction, at the finish as at the begin: a later period with another live account's token names the owner even
// when a still later period names nobody. Here both are stored while Apple writes the token: the finish refuses and
// binds nothing.
func TestPlusLinkFinishSeesALiveTokenBehindALaterTokenlessPeriod(t *testing.T) {
	st, pool := testStore(t)
	ctx, now := t.Context(), time.Now().UTC().Truncate(time.Millisecond)
	a, b := uuid.New(), uuid.New()
	seedUser(t, st, pool, a)
	seedUser(t, st, pool, b)
	tb, err := st.PlusToken(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	const original = "3000000400001"
	stale := plusPeriod(original, "3000000400011", "", now, 50*time.Hour) // Apple's answer: an older period naming nobody
	if _, err = st.RecordPlus(ctx, stale, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	audit := AuditEntry{KeyFingerprint: "test", Action: "POST test", Status: 202}
	if _, err = st.BeginPlusLinks(ctx, a, []storekit.Transaction{stale}, audit, now); err != nil {
		t.Fatalf("begin: nothing names another account yet: %v", err)
	}
	for _, p := range []storekit.Transaction{
		plusPeriod(original, "3000000400012", tb.String(), now, 20*time.Hour), // b's own period
		plusPeriod(original, "3000000400013", "", now, 2*time.Hour),           // a later one naming nobody
	} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	if err = st.FinishPlusLink(ctx, a, original, true, now, nil); !errors.Is(err, ErrPlusOwner) {
		t.Fatalf("finish: %v, want ErrPlusOwner", err)
	}
	if holder, _ := plusHolder(t, pool, original); holder != uuid.Nil {
		t.Fatalf("the refused link bound the purchase to %v", holder)
	}
	var state string
	if err = pool.QueryRow(ctx, `SELECT state FROM plus_links WHERE original_id=$1`, original).Scan(&state); err != nil || state != "failed" {
		t.Fatalf("link state %q (%v), want failed", state, err)
	}
}
