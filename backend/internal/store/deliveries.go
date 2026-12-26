package store

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The delivery state per connection and kind, the api's read of the provider inbox (D468 step 3b; Connection.deliveries,
// migration 0123). It reads kind, state, attempts, received_at and processed_at only: never payload, record_id or error.

// DeliveryKinds are the inbox kinds the app sees, in the UserSource.kinds vocabulary. Link notices (deregistration,
// permissions) and the provisional kinds (daily, activity) are no deliveries the app is told about.
var DeliveryKinds = []string{connect.KindHRV, connect.KindSleep}

// deliveriesSQL is, for one account, the latest kept non-dropped row per (provider, kind) by receipt, with the newest
// processed_at of the provider's processed rows within InboxKeepDone. A row counts as kept until the purge is due for
// it (PurgeInbox's ages): pending always, held from received_at, processed and failed from processed_at. A dropped row
// is never read, so it never decides a kind's state; a held row's processed_at never counts as applied.
const deliveriesSQL = `WITH kept AS (
	SELECT id, provider, kind, state, attempts, received_at, processed_at FROM provider_inbox
	WHERE user_id = $1 AND kind = ANY($2)
	  AND (state = 'pending'
	    OR (state = 'held' AND received_at > now() - $3::interval)
	    OR (state = 'processed' AND processed_at > now() - $4::interval)
	    OR (state = 'failed' AND processed_at > now() - $5::interval)))
SELECT DISTINCT ON (k.provider, k.kind) k.provider, k.kind, k.state, k.attempts, k.received_at,
	(SELECT max(a.processed_at) FROM kept a WHERE a.provider = k.provider AND a.state = 'processed')
FROM kept k ORDER BY k.provider, k.kind, k.received_at DESC, k.id DESC`

// DeliveryState maps an inbox row's state and attempts to DeliveryKindState.state. A state the inbox does not have
// reads as pending, as the app reads one it does not know.
func DeliveryState(inboxState string, attempts int) string {
	switch inboxState {
	case "pending":
		if attempts > 0 {
			return model.DeliveryProcessing
		}
		return model.DeliveryPending
	case "held":
		return model.DeliveryHeld
	case "failed":
		return model.DeliveryFailed
	case "processed":
		return model.DeliveryApplied
	}
	return model.DeliveryPending
}

func interval(d time.Duration) string { return fmt.Sprintf("%d seconds", int(d.Seconds())) }

// Deliveries reads the delivery state of all the account's connections in one query, keyed by provider. A provider
// without a kept delivery has no entry (the caller shows it as known and empty). Every entry is known, its kinds
// sorted by kind; the times are UTC, in seconds.
func (s *Store) Deliveries(ctx context.Context, user uuid.UUID) (map[string]*model.ConnectionDeliveries, error) {
	rows, err := s.pool.Query(ctx, deliveriesSQL, user, DeliveryKinds,
		interval(InboxKeepHeld), interval(InboxKeepDone), interval(InboxKeepFailed))
	if err != nil {
		return nil, err
	}
	out := map[string]*model.ConnectionDeliveries{}
	var provider, kind, state string
	var attempts int
	var received time.Time
	var applied *time.Time
	if _, err := pgx.ForEachRow(rows, []any{&provider, &kind, &state, &attempts, &received, &applied}, func() error {
		d := out[provider]
		if d == nil {
			d = model.NoDeliveries()
			if applied != nil {
				t := applied.UTC().Truncate(time.Second)
				d.LastAppliedAt = &t
			}
			out[provider] = d
		}
		d.Kinds = append(d.Kinds, model.DeliveryKindState{Kind: kind, State: DeliveryState(state, attempts),
			At: received.UTC().Truncate(time.Second)})
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}
