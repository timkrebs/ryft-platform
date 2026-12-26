package store

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func TestDeliveryStateMapping(t *testing.T) {
	for _, tt := range []struct {
		state    string
		attempts int
		want     string
	}{
		{"pending", 0, model.DeliveryPending},
		{"pending", 1, model.DeliveryProcessing},
		{"pending", MaxInboxAttempts, model.DeliveryProcessing},
		{"held", 0, model.DeliveryHeld},
		{"failed", 3, model.DeliveryFailed},
		{"processed", 1, model.DeliveryApplied},
		{"something_new", 0, model.DeliveryPending},
	} {
		if got := DeliveryState(tt.state, tt.attempts); got != tt.want {
			t.Errorf("DeliveryState(%q, %d) = %q, want %q", tt.state, tt.attempts, got, tt.want)
		}
	}
}

// D468 step 3b, as ryft_api (migration 0123's column grants): per (provider, kind) the latest kept non-dropped row,
// the newest processed time of processed rows, nothing of another account, and nothing the purge is due for.
func TestDeliveries(t *testing.T) {
	_, pool := testStore(t)
	ctx := context.Background()
	admin := New(pool)
	u, v, empty := newAccount(t, admin), newAccount(t, admin), newAccount(t, admin)
	base := time.Now().UTC().Truncate(time.Second)
	ago := func(d time.Duration) time.Time { return base.Add(-d) }
	n := 0
	ins := func(user uuid.UUID, provider, kind, state string, attempts int, received time.Time, processed *time.Time) {
		t.Helper()
		n++
		var payload *string
		if state == "pending" || state == "failed" || state == "held" {
			p := `{}`
			payload = &p
		}
		if _, err := pool.Exec(ctx, `INSERT INTO provider_inbox (provider, kind, record_id, user_id, state, attempts, received_at, processed_at, payload, payload_sha256)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9::jsonb,'\x0000000000000000000000000000000000000000000000000000000000000000')`,
			provider, kind, "r"+uuid.NewString()[:8], user, state, attempts, received, processed, payload); err != nil {
			t.Fatal(err)
		}
	}
	at := func(d time.Duration) *time.Time { x := ago(d); return &x }

	// fake: sleep's newest row is dropped behind an older applied one; hrv moved failed → processing; a newer
	// deregistration notice processed last does not count.
	ins(u, "fake", "sleep", "processed", 1, ago(3*time.Hour), at(3*time.Hour-time.Minute))
	ins(u, "fake", "sleep", "dropped", 1, ago(time.Hour), at(time.Hour))
	ins(u, "fake", "hrv", "processed", 1, ago(10*time.Hour), at(9*time.Hour))
	ins(u, "fake", "hrv", "failed", 20, ago(5*time.Hour), at(5*time.Hour))
	ins(u, "fake", "hrv", "pending", 2, ago(30*time.Minute), nil)
	ins(u, "fake", "deregistration", "processed", 1, ago(time.Minute), at(0))
	// garmin: held (with a newer processed_at than any processed row) and a fresh pending; never applied.
	ins(u, "garmin", "sleep", "held", 1, ago(2*time.Hour), at(10*time.Minute))
	ins(u, "garmin", "hrv", "pending", 0, ago(20*time.Minute), nil)
	ins(u, "garmin", "daily", "processed", 1, ago(15*time.Minute), at(14*time.Minute))
	// tie: the same receipt time, the higher id wins.
	ins(u, "tie", "sleep", "failed", 1, ago(time.Hour), at(time.Hour))
	ins(u, "tie", "sleep", "processed", 1, ago(time.Hour), at(50*time.Minute))
	// aged: the failed row is past its 7 days, the held one past its 14, a processed one past 30.
	ins(u, "aged", "sleep", "processed", 1, ago(20*24*time.Hour), at(20*24*time.Hour))
	ins(u, "aged", "sleep", "failed", 1, ago(9*24*time.Hour), at(8*24*time.Hour))
	ins(u, "aged", "hrv", "held", 0, ago(15*24*time.Hour), at(15*24*time.Hour))
	ins(u, "aged", "hrv", "processed", 1, ago(32*24*time.Hour), at(31*24*time.Hour))
	// gone: only dropped rows and rows past retention: no entry at all.
	ins(u, "gone", "sleep", "dropped", 1, ago(time.Hour), at(time.Hour))
	ins(u, "gone", "hrv", "failed", 1, ago(9*24*time.Hour), at(8*24*time.Hour))
	// another account's newer rows on the same providers.
	ins(v, "fake", "sleep", "failed", 1, ago(time.Minute), at(time.Minute))
	ins(v, "fake", "hrv", "processed", 1, ago(time.Minute), at(30*time.Second))

	api := asPushRole(t, pool, "ryft_api")
	got, err := api.Deliveries(ctx, u)
	if err != nil {
		t.Fatalf("as ryft_api: %v", err)
	}
	want := map[string]*model.ConnectionDeliveries{
		"fake": {State: model.DeliveriesKnown, LastAppliedAt: at(3*time.Hour - time.Minute), Kinds: []model.DeliveryKindState{
			{Kind: "hrv", State: model.DeliveryProcessing, At: ago(30 * time.Minute)},
			{Kind: "sleep", State: model.DeliveryApplied, At: ago(3 * time.Hour)},
		}},
		"garmin": {State: model.DeliveriesKnown, Kinds: []model.DeliveryKindState{
			{Kind: "hrv", State: model.DeliveryPending, At: ago(20 * time.Minute)},
			{Kind: "sleep", State: model.DeliveryHeld, At: ago(2 * time.Hour)},
		}},
		"tie": {State: model.DeliveriesKnown, LastAppliedAt: at(50 * time.Minute), Kinds: []model.DeliveryKindState{
			{Kind: "sleep", State: model.DeliveryApplied, At: ago(time.Hour)},
		}},
		"aged": {State: model.DeliveriesKnown, LastAppliedAt: at(20 * 24 * time.Hour), Kinds: []model.DeliveryKindState{
			{Kind: "sleep", State: model.DeliveryApplied, At: ago(20 * 24 * time.Hour)},
		}},
	}
	if !reflect.DeepEqual(got, want) {
		for p, d := range got {
			t.Logf("got %s: %+v", p, *d)
		}
		t.Fatal("deliveries differ from the expected state")
	}

	if got, err := api.Deliveries(ctx, v); err != nil || len(got) != 1 || len(got["fake"].Kinds) != 2 ||
		got["fake"].Kinds[0].State != model.DeliveryApplied || got["fake"].Kinds[1].State != model.DeliveryFailed {
		t.Fatalf("the other account: %+v %v", got, err)
	}
	if got, err := api.Deliveries(ctx, empty); err != nil || len(got) != 0 {
		t.Fatalf("an account without deliveries: %+v %v", got, err)
	}
}
