package store

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/storekit"
)

var linkAudit = AuditEntry{KeyFingerprint: "test", Action: "POST test", Status: 202}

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
	const original = "2000000412345"
	stale := plusPeriod(original, "2000000412399", "", now, 2*time.Hour) // Apple's answer: an older period that names nobody
	later := plusPeriod(original, "2000000412400", ta.String(), now, time.Hour)
	for _, p := range []storekit.Transaction{stale, later} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.BeginPlusLinks(ctx, b, []storekit.Transaction{stale}, linkAudit, now); !errors.Is(err, ErrPlusOwner) {
		t.Fatalf("link to another account than the later period's: %v, want ErrPlusOwner", err)
	}
	if n := plusRowCount(t, pool, `SELECT count(*) FROM plus_links`); n != 0 {
		t.Fatalf("a refused link left %d link rows", n)
	}
	if _, err = st.BeginPlusLinks(ctx, a, []storekit.Transaction{stale}, linkAudit, now); err != nil {
		t.Fatalf("link to the later period's own account: %v", err)
	}
	if err = st.FinishPlusLink(ctx, a, stale, true, now, nil); err != nil {
		t.Fatal(err)
	}

	// A second purchase: the link begins cleanly, then another account's token is stored on a later period.
	const other = "2000000499999"
	pending := plusPeriod(other, other+"1", "", now, 2*time.Hour)
	if _, err = st.RecordPlus(ctx, pending, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if _, err = st.BeginPlusLinks(ctx, a, []storekit.Transaction{pending}, linkAudit, now); err != nil {
		t.Fatal(err)
	}
	named := plusPeriod(other, other+"2", tb.String(), now, time.Hour)
	if _, err = st.RecordPlus(ctx, named, nil, PlusEvidence{}, now); err != nil {
		t.Fatal(err)
	}
	if err = st.FinishPlusLink(ctx, a, pending, true, now, nil); !errors.Is(err, ErrPlusOwner) {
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

// B2 review r1 CR14: the link's begin and its finish ask the same question about the same anchor. An older period
// that names a live account does not decide when Apple's answer is a later one naming nobody.
func TestPlusLinkBeginAndFinishAnchorOnTheSamePeriod(t *testing.T) {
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
	if _, err = st.BeginPlusLinks(ctx, b, []storekit.Transaction{latest}, linkAudit, now); err != nil {
		t.Fatalf("begin: the later period names nobody: %v", err)
	}
	if err = st.FinishPlusLink(ctx, b, latest, true, now, nil); err != nil {
		t.Fatalf("finish: the same anchor must not refuse what begin allowed: %v", err)
	}
	if holder, _ := plusHolder(t, pool, original); holder != b {
		t.Fatalf("the link left the purchase with %v, want %v", holder, b)
	}

	// The reverse: a later period names another live account; begin refuses b.
	const named = "3000000200002"
	first := plusPeriod(named, "3000000200021", "", now, 50*time.Hour)
	second := plusPeriod(named, "3000000200022", ta.String(), now, 2*time.Hour)
	for _, p := range []storekit.Transaction{first, second} {
		if _, err = st.RecordPlus(ctx, p, nil, PlusEvidence{}, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = st.BeginPlusLinks(ctx, b, []storekit.Transaction{first}, linkAudit, now); !errors.Is(err, ErrPlusOwner) {
		t.Fatalf("begin with a later period naming another account: %v, want ErrPlusOwner", err)
	}
}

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
	if _, err = st.BeginPlusLinks(ctx, a, []storekit.Transaction{stale}, linkAudit, now); err != nil {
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
	if err = st.FinishPlusLink(ctx, a, stale, true, now, nil); !errors.Is(err, ErrPlusOwner) {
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
