package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The provider inbox, ingest's side (D257, design 7.2 to 7.4; migration 0042): the hook stores one row per
// provider record with its event in the same transaction, the consumer applies it, the tick keeps it.

// MaxPendingPerUser is how many pending inbox rows an account may hold (review S5): a day's real traffic is a few
// records, so more is a stuck consumer or a forged flood. Link maintenance notices can enter a full inbox.
const MaxPendingPerUser = 500

// Inbox retention (design 7.4).
const (
	InboxRepublishAfter = time.Hour
	InboxExpireAfter    = 7 * 24 * time.Hour
	InboxKeepDone       = 30 * 24 * time.Hour // processed and dropped: the dedupe window
	InboxKeepFailed     = 7 * 24 * time.Hour
	InboxKeepHeld       = InboxExpireAfter + InboxKeepFailed
	// MaxInboxAttempts is how many deliveries a row gets before it is failed (the topology's 20).
	MaxInboxAttempts = 20
)

// HookItem is one item of a verified push, bounded by the hook.
type HookItem struct {
	Kind, RecordID, ProviderUserID string
	Version                        int64
	Payload                        []byte                      // the item's JSON
	Covers                         func(string, []string) bool // required for Garmin data, checked under the link lock
}

// HookOutcome is what became of one item (ryft_connect_push_items_total).
type HookOutcome string

// The item outcomes.
const (
	HookStored      HookOutcome = "stored"
	HookUpdated     HookOutcome = "updated"
	HookDuplicate   HookOutcome = "duplicate"
	HookStale       HookOutcome = "stale"
	HookUnknownUser HookOutcome = "unknown_user"
	HookNotShared   HookOutcome = "not_shared"
	HookNoConsent   HookOutcome = "no_consent"
	HookCollision   HookOutcome = "id_collision"
	HookOverCap     HookOutcome = "over_cap"
	HookBadItem     HookOutcome = "bad_item" // the database refused the item as data (P2-17)
)

// StoreInbox is the hook's write. It resolves the items' provider users to accounts with a live link, drops the
// health deliveries without a current eligible grant at or above minPolicy (D259, D433), and in one transaction
// inserts or updates one inbox row per item, with the inbox.received event of each new or changed row written by
// emit in that transaction. Link notices require the live link but no grant. The outcomes line up with items.
// The conflict update is guarded by user_id (S1), by the payload's digest (an identical re-push is a no-op) and by
// the version (a lower one is stale, except an undated permission notice).
func (s *Store) StoreInbox(ctx context.Context, provider, minPolicy string, gate model.ConnectGate, items []HookItem,
	emit func(tx pgx.Tx, ev model.InboxReceivedEvent) error) ([]HookOutcome, error) {
	out := make([]HookOutcome, len(items))
	if len(items) == 0 {
		return out, nil
	}
	puids := make([]string, 0, len(items))
	for _, it := range items {
		puids = append(puids, it.ProviderUserID)
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Follow confirm's lock order: owner apply locks first, in UUID order, then the live link rows.
		// The first read identifies whom to lock. The locked read below must still resolve to those same owners.
		const lookupOwners = ` FROM connections
			WHERE provider=$1 AND provider_user_id = ANY($2) AND status IN ('connected','needs_reauth')`
		rows, err := tx.Query(ctx, `SELECT provider_user_id, user_id`+lookupOwners+` ORDER BY user_id`, provider, puids)
		if err != nil {
			return err
		}
		candidates := map[string]uuid.UUID{}
		var users []uuid.UUID
		var locks pgx.Batch
		var puid string
		var uid uuid.UUID
		if _, err := pgx.ForEachRow(rows, []any{&puid, &uid}, func() error {
			candidates[puid] = uid
			users = append(users, uid)
			locks.Queue(lockApply, uid)
			return nil
		}); err != nil {
			return err
		}
		owner := map[string]uuid.UUID{}
		shared := map[string][]string{}
		consented := map[uuid.UUID]int64{} // the grant (consents.id) each qualifying account is admitted under (D320)
		pending := map[uuid.UUID]int{}
		if len(users) > 0 {
			if err := tx.SendBatch(ctx, &locks).Close(); err != nil {
				return err
			}
			rows, err = tx.Query(ctx, `SELECT provider_user_id, user_id, permissions`+lookupOwners+` AND user_id = ANY($3) ORDER BY user_id FOR SHARE`, provider, puids, users)
			if err != nil {
				return err
			}
			var permissions []string
			if _, err := pgx.ForEachRow(rows, []any{&puid, &uid, &permissions}, func() error {
				if candidates[puid] == uid {
					owner[puid] = uid
					shared[puid] = permissions
				}
				return nil
			}); err != nil {
				return err
			}
			// Consent withdrawal takes the same apply lock. Check the current consent after taking the locks, in
			// currentConsentSQL's order. An item is admitted under that grant and carries its id (D320).
			if rows, err = tx.Query(ctx, `SELECT t.u, c.id FROM unnest($1::uuid[]) AS t(u)
				JOIN LATERAL (SELECT id, policy_version FROM consents
				  WHERE user_id = t.u AND kind='health_processing' AND revoked_at IS NULL
				  ORDER BY granted_at DESC, id DESC LIMIT 1) c ON c.policy_version >= $2 AND `+connectConsentSQL("c.policy_version", "$5::text", "t.u", "$3", "$4"),
				users, minPolicy, gate.Versions(provider, false), gate.Versions(provider, true), provider); err != nil {
				return err
			}
			var grant int64
			if _, err := pgx.ForEachRow(rows, []any{&uid, &grant}, func() error { consented[uid] = grant; return nil }); err != nil {
				return err
			}
			if rows, err = tx.Query(ctx, `SELECT user_id, count(*) FROM provider_inbox WHERE user_id = ANY($1) AND state='pending' GROUP BY 1`, users); err != nil {
				return err
			}
			var n int
			if _, err := pgx.ForEachRow(rows, []any{&uid, &n}, func() error { pending[uid] = n; return nil }); err != nil {
				return err
			}
		}
		counted := copyCounts(pending)
		for i, it := range items {
			u, ok := owner[it.ProviderUserID]
			grant, granted := consented[u]
			notice := connect.LinkNotice(provider, it.Kind)
			switch {
			case !ok:
				out[i] = HookUnknownUser
				continue
			case !granted && !notice, gate.PreviewOn(provider) && !gate.PreviewKind(it.Kind):
				out[i] = HookNoConsent
				continue
			case provider == "garmin" && !notice && (it.Covers == nil || !it.Covers(it.Kind, shared[it.ProviderUserID])):
				out[i] = HookNotShared
				continue
			case counted[u] >= MaxPendingPerUser && !notice:
				out[i] = HookOverCap
				continue
			}
			o, err := storeOne(ctx, tx, provider, u, grant, it, emit)
			if err != nil {
				return err
			}
			if o == HookStored || o == HookUpdated {
				counted[u]++
			}
			out[i] = o
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// storeOne is storeItem in a savepoint: an item the database refuses as data (a JSON escape jsonb cannot hold, such as
// a lone surrogate: SQLSTATE class 22) is rolled back alone and counted bad_item, so one bad item neither fails the
// push nor, as a 503, makes the provider send it again for ever (P2-17). Any other error ends the transaction.
func storeOne(ctx context.Context, tx pgx.Tx, provider string, user uuid.UUID, grant int64, it HookItem,
	emit func(tx pgx.Tx, ev model.InboxReceivedEvent) error) (HookOutcome, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return "", err
	}
	o, err := storeItem(ctx, sp, provider, user, grant, it, emit)
	if err != nil {
		_ = sp.Rollback(ctx)
		var pg *pgconn.PgError
		if errors.As(err, &pg) && strings.HasPrefix(pg.Code, "22") {
			return HookBadItem, nil
		}
		return "", err
	}
	return o, sp.Commit(ctx)
}

func copyCounts(m map[uuid.UUID]int) map[uuid.UUID]int {
	c := make(map[uuid.UUID]int, len(m))
	for k, v := range m {
		c[k] = v
	}
	return c
}

// storeItem writes one item under grant, the consents.id it was admitted under (D320). Every new or changed
// revision carries the grant that was current when the hook stored it, and the consumer applies it only while that
// grant remains eligible (lockInbox). The caller holds the account's apply lock.
func storeItem(ctx context.Context, tx pgx.Tx, provider string, user uuid.UUID, grant int64, it HookItem,
	emit func(tx pgx.Tx, ev model.InboxReceivedEvent) error) (HookOutcome, error) {
	sum := sha256.Sum256(it.Payload)
	var id int64
	var revision int
	var inserted bool
	err := tx.QueryRow(ctx, `INSERT INTO provider_inbox (provider, kind, record_id, user_id, version, payload, payload_sha256, received_at, consent_id)
		VALUES ($1,$2,$3,$4,$5,$6::jsonb,$7,statement_timestamp(),NULLIF($8::bigint,0))
		ON CONFLICT (provider, kind, record_id) DO UPDATE SET version=EXCLUDED.version, revision=provider_inbox.revision + 1,
		  payload=EXCLUDED.payload, payload_sha256=EXCLUDED.payload_sha256, state='pending', received_at=EXCLUDED.received_at,
		  processed_at=NULL, attempts=0, error=NULL, consent_id=EXCLUDED.consent_id
		WHERE provider_inbox.user_id = EXCLUDED.user_id AND provider_inbox.payload_sha256 <> EXCLUDED.payload_sha256
		  AND (EXCLUDED.version >= provider_inbox.version OR (EXCLUDED.kind='permissions' AND EXCLUDED.version=0))
		RETURNING id, revision, (xmax = 0)`, provider, it.Kind, it.RecordID, user, it.Version, string(it.Payload), sum[:], grant).
		Scan(&id, &revision, &inserted)
	if errors.Is(err, pgx.ErrNoRows) {
		return classify(ctx, tx, provider, user, it, sum)
	}
	if err != nil {
		return "", fmt.Errorf("inbox insert: %w", err)
	}
	if emit != nil {
		if err := emit(tx, model.InboxReceivedEvent{InboxID: id, UserID: user, Provider: provider, Kind: it.Kind, Revision: revision}); err != nil {
			return "", err
		}
	}
	if inserted {
		return HookStored, nil
	}
	return HookUpdated, nil
}

// classify says why the guarded upsert touched nothing: another account's row, an identical payload, or a lower
// version.
func classify(ctx context.Context, tx pgx.Tx, provider string, user uuid.UUID, it HookItem, sum [32]byte) (HookOutcome, error) {
	var owner uuid.UUID
	var version int64
	var stored []byte
	if err := tx.QueryRow(ctx, `SELECT user_id, version, payload_sha256 FROM provider_inbox WHERE provider=$1 AND kind=$2 AND record_id=$3`,
		provider, it.Kind, it.RecordID).Scan(&owner, &version, &stored); err != nil {
		return "", fmt.Errorf("inbox classify: %w", err)
	}
	switch {
	case owner != user:
		return HookCollision, nil
	case string(stored) == string(sum[:]):
		return HookDuplicate, nil
	}
	return HookStale, nil
}

// ---- the consumer's reads and writes ------------------------------------------------------------------------------

// InboxItem is an inbox row as the consumer reads it.
type InboxItem struct {
	ID       int64
	UserID   uuid.UUID
	Provider string
	Kind     string
	RecordID string
	Version  int64
	Revision int    // bumped by each re-push of the record: the apply must still find the revision it read
	Payload  []byte // nil once processed or dropped
	State    string
	Attempts int
	// Blocked is the account's block (D469), read with the row (InboxRow only): the consumer holds a blocked
	// account's rows pending, untouched, until the unblock.
	Blocked bool
	// ReceivedAt is the revision's receipt (HeldDirect only): with ID the drain's cursor.
	ReceivedAt time.Time
}

// InboxRow loads a row with its account's block; ErrNotFound when it is gone (deleted by a disconnect).
func (s *Store) InboxRow(ctx context.Context, id int64) (InboxItem, error) {
	var it InboxItem
	var raw *string
	err := s.pool.QueryRow(ctx, `SELECT i.id, i.user_id, i.provider, i.kind, i.record_id, i.version, i.revision, i.payload::text,
		i.state, i.attempts, EXISTS (SELECT 1 FROM users u WHERE u.id = i.user_id AND u.blocked_at IS NOT NULL)
		FROM provider_inbox i WHERE i.id=$1`, id).
		Scan(&it.ID, &it.UserID, &it.Provider, &it.Kind, &it.RecordID, &it.Version, &it.Revision, &raw, &it.State, &it.Attempts, &it.Blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return InboxItem{}, ErrNotFound
	}
	if raw != nil {
		it.Payload = []byte(*raw)
	}
	return it, err
}

// PendingDirect lists up to limit pending sleep and hrv rows of (user, provider) other than except, oldest first,
// with their payloads: the rows the consumer may store in the same transaction as the one it holds (DirectRecord.Also).
// Rows past MaxInboxAttempts are left to their own delivery.
func (s *Store) PendingDirect(ctx context.Context, user uuid.UUID, provider string, except int64, limit int) ([]InboxItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, user_id, provider, kind, record_id, version, revision, payload::text, state, attempts
		FROM provider_inbox WHERE user_id=$1 AND provider=$2 AND state='pending' AND id <> $3 AND kind IN ('sleep','hrv')
		  AND payload IS NOT NULL AND attempts < $5
		ORDER BY received_at, id LIMIT $4`, user, provider, except, limit, MaxInboxAttempts-1)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (InboxItem, error) {
		var it InboxItem
		var raw *string
		if err := r.Scan(&it.ID, &it.UserID, &it.Provider, &it.Kind, &it.RecordID, &it.Version, &it.Revision, &raw, &it.State, &it.Attempts); err != nil {
			return InboxItem{}, err
		}
		if raw != nil {
			it.Payload = []byte(*raw)
		}
		return it, nil
	})
}

// DropHeldStale drops one held row whose record has nothing left inside the window (the screen's "stale", D468 step
// 3 review): held to dropped/stale at its revision, payload gone. It says whether the row moved; a row no longer
// held, at another revision (a re-push since), or of a blocked account (D469: a block loses nothing), is left alone.
func (s *Store) DropHeldStale(ctx context.Context, id int64, revision int) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE provider_inbox SET state='dropped', error='stale', payload=NULL, processed_at=now()
		WHERE id=$1 AND revision=$2 AND state='held'
		  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = provider_inbox.user_id AND u.blocked_at IS NOT NULL)`, id, revision)
	if err != nil {
		return false, fmt.Errorf("drop held: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}

// HeldDirect lists up to limit held sleep and hrv rows of provider with their payloads, of kinds (a subset of sleep
// and hrv), of accounts that are not blocked (D469), oldest received first, after the cursor (after.ReceivedAt,
// after.ID; the zero InboxItem starts at the beginning): the rows the tick drains through ApplyHeld (D468 step 3).
func (s *Store) HeldDirect(ctx context.Context, provider string, kinds []string, after InboxItem, limit int) ([]InboxItem, error) {
	rows, err := s.pool.Query(ctx, `SELECT i.id, i.user_id, i.provider, i.kind, i.record_id, i.version, i.revision, i.payload::text, i.state,
			i.attempts, i.received_at
		FROM provider_inbox i WHERE i.provider=$1 AND i.state='held' AND i.kind = ANY($2::text[]) AND i.kind IN ('sleep','hrv')
		  AND i.payload IS NOT NULL AND (i.received_at, i.id) > ($3::timestamptz, $4::bigint)
		  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = i.user_id AND u.blocked_at IS NOT NULL)
		ORDER BY i.received_at, i.id LIMIT $5`, provider, kinds, after.ReceivedAt, after.ID, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (InboxItem, error) {
		var it InboxItem
		var raw *string
		if err := r.Scan(&it.ID, &it.UserID, &it.Provider, &it.Kind, &it.RecordID, &it.Version, &it.Revision, &raw, &it.State, &it.Attempts, &it.ReceivedAt); err != nil {
			return InboxItem{}, err
		}
		if raw != nil {
			it.Payload = []byte(*raw)
		}
		return it, nil
	})
}

// BumpInboxAttempt counts one delivery of the pending revision. A replaced or finished revision returns ErrNotFound.
func (s *Store) BumpInboxAttempt(ctx context.Context, id int64, revision int) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `UPDATE provider_inbox SET attempts = attempts + 1
		WHERE id=$1 AND revision=$2 AND state='pending' RETURNING attempts`, id, revision).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return n, err
}

// FinishInbox closes the pending revision and returns ErrNotFound if it has since changed. A dropped row's payload
// goes immediately. The purge deletes failed payloads after seven days.
func (s *Store) FinishInbox(ctx context.Context, id int64, revision int, state, code string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE provider_inbox SET state=$3, error=$4, processed_at=now(),
		payload = CASE WHEN $3 = 'failed' THEN payload ELSE NULL END
		WHERE id=$1 AND revision=$2 AND state='pending'`, id, revision, state, code)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// ---- the tick's sweeps --------------------------------------------------------------------------------------------

// RepublishInbox writes the inbox.received event again for up to limit pending rows older than InboxRepublishAfter
// (an event lost or a consumer that never got to it), oldest first, in one transaction. The consumer is idempotent.
// A blocked account's rows are left out (D469: held until the unblock, then the next tick sends them again), except a
// deregistration: the end of a link is never held by a block.
func (s *Store) RepublishInbox(ctx context.Context, limit int, emit func(tx pgx.Tx, ev model.InboxReceivedEvent) error) (int, error) {
	n := 0
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id, i.user_id, i.provider, i.kind, i.revision FROM provider_inbox i
			WHERE i.state='pending' AND i.received_at < now() - $1::interval
			  AND (i.kind = 'deregistration' OR NOT EXISTS (SELECT 1 FROM users u WHERE u.id = i.user_id AND u.blocked_at IS NOT NULL))
			ORDER BY i.received_at LIMIT $2 FOR UPDATE OF i SKIP LOCKED`,
			fmt.Sprintf("%d seconds", int(InboxRepublishAfter.Seconds())), limit)
		if err != nil {
			return err
		}
		evs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.InboxReceivedEvent, error) {
			var ev model.InboxReceivedEvent
			return ev, r.Scan(&ev.InboxID, &ev.UserID, &ev.Provider, &ev.Kind, &ev.Revision)
		})
		if err != nil {
			return err
		}
		for _, ev := range evs {
			if err := emit(tx, ev); err != nil {
				return err
			}
		}
		n = len(evs)
		return nil
	})
	return n, err
}

// ExpireInbox fails the pending rows older than InboxExpireAfter (code expired), at most limit. A blocked account's
// rows are held, not expired (D469: a block never loses the account's data), and an account deletion still removes
// them. The caller skips the expiry while connections is paused. The age counts from the release of a hold
// (hold_released_at, set by the unblock and the resume) when there was one, so the hold never counts: a released
// row has the full InboxExpireAfter again.
func (s *Store) ExpireInbox(ctx context.Context, limit int) (int64, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE provider_inbox SET state='failed', error='expired', processed_at=now()
		WHERE state='pending' AND COALESCE(hold_released_at, received_at) < now() - $1::interval
		  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = provider_inbox.user_id AND u.blocked_at IS NOT NULL)
		  AND id IN (SELECT i.id FROM provider_inbox i WHERE i.state='pending' AND COALESCE(i.hold_released_at, i.received_at) < now() - $1::interval
		    AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = i.user_id AND u.blocked_at IS NOT NULL) LIMIT $2)`,
		fmt.Sprintf("%d seconds", int(InboxExpireAfter.Seconds())), limit)
	return tag.RowsAffected(), err
}

// PurgeInbox deletes processed and dropped rows InboxKeepDone after they left pending, and failed rows
// InboxKeepFailed after, and held rows InboxKeepHeld after receipt, at most limit of each; it returns how many of each state.
func (s *Store) PurgeInbox(ctx context.Context, limit int) (map[string]int64, error) {
	out := map[string]int64{}
	for state, keep := range map[string]time.Duration{"processed": InboxKeepDone, "dropped": InboxKeepDone, "failed": InboxKeepFailed, "held": InboxKeepHeld} {
		// The outer statement re-checks state and age: a row that was processed or re-pushed while it waited for a lock
		// is not the row the sub-select chose (P2-27).
		age := "processed_at"
		if state == "held" {
			age = "received_at"
		}
		tag, err := s.pool.Exec(ctx, `DELETE FROM provider_inbox WHERE state=$1 AND `+age+` < now() - $2::interval
			AND id IN (SELECT id FROM provider_inbox WHERE state=$1 AND `+age+` < now() - $2::interval LIMIT $3)`, state, fmt.Sprintf("%d seconds", int(keep.Seconds())), limit)
		if err != nil {
			return out, err
		}
		out[state] = tag.RowsAffected()
	}
	return out, nil
}

// InboxAges are the ages in seconds of the oldest pending, held and failed rows (0 when none), and how many
// failed rows there are.
type InboxAges struct {
	Pending, Failed, Held float64
	FailedRows            int
	HeldRows              int // held sleep and hrv rows with a payload: what the Garmin drain would apply (D468)
}

// InboxAges reads the inbox's ages for the tick's gauges.
func (s *Store) InboxAges(ctx context.Context) (InboxAges, error) {
	var a InboxAges
	var p, f, h *float64
	err := s.pool.QueryRow(ctx, `SELECT
		(SELECT extract(epoch FROM now() - min(received_at)) FROM provider_inbox WHERE state='pending'),
		(SELECT extract(epoch FROM now() - min(processed_at)) FROM provider_inbox WHERE state='failed'),
		(SELECT extract(epoch FROM now() - min(received_at)) FROM provider_inbox WHERE state='held'),
		(SELECT count(*) FROM provider_inbox WHERE state='failed'),
		(SELECT count(*) FROM provider_inbox WHERE state='held' AND kind IN ('sleep','hrv') AND payload IS NOT NULL)`).Scan(&p, &f, &h, &a.FailedRows, &a.HeldRows)
	if h != nil {
		a.Held = *h
	}
	if p != nil {
		a.Pending = *p
	}
	if f != nil {
		a.Failed = *f
	}
	return a, err
}

// ReadGarminShapes runs GarminShapes in its own READ ONLY transaction and always rolls it back (D468).
func (s *Store) ReadGarminShapes(ctx context.Context, user uuid.UUID, parseFailures bool, visit func(string, []byte) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	return GarminShapes(ctx, tx, user, parseFailures, visit)
}

// ErrNotReadOnly means GarminShapes was handed a transaction that could write.
var ErrNotReadOnly = errors.New("store: transaction is not read only")

// GarminShapes streams one account's retained items to the operator's in-memory replacement step.
// The caller never receives an account identifier or a record key as a filename.
// With parseFailures only the items that failed with error 'parse' are visited.
// Every read runs in tx, which must be read only (BEGIN READ ONLY, D468): a pooler in transaction mode drops
// startup parameters, but a transaction pins one server connection. The caller rolls tx back, never commits.
func GarminShapes(ctx context.Context, tx pgx.Tx, user uuid.UUID, parseFailures bool, visit func(string, []byte) error) error {
	var readOnly string
	if err := tx.QueryRow(ctx, `SELECT current_setting('transaction_read_only')`).Scan(&readOnly); err != nil {
		return err
	}
	if readOnly != "on" {
		return ErrNotReadOnly
	}
	rows, err := tx.Query(ctx, `SELECT kind,payload::text FROM provider_inbox
		WHERE provider='garmin' AND user_id=$1 AND state IN ('held','pending','failed') AND payload IS NOT NULL
		  AND (NOT $2::bool OR (state='failed' AND error='parse'))
		ORDER BY kind, id`, user, parseFailures)
	if err != nil {
		return err
	}
	var kind string
	var raw []byte
	_, err = pgx.ForEachRow(rows, []any{&kind, &raw}, func() error { return visit(kind, raw) })
	return err
}
