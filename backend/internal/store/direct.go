package store

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// What a direct connection stores and what its end deletes (D257, design 7.3 and 8). The rows are samples and
// sleep_segments like any other, with origin 'direct', the provider as vendor, the reserved source
// ryft-direct-<provider> and the record's key; the direct user_sources row names the same source.

// deleteDirectData deletes everything a connection received: the direct samples and sleep segments of (user,
// provider) and the direct user_sources rows, and adds the local days they touched. It is written once, for
// Disconnect, the confirm's replace and relink, and the deregistration notice (S2). The caller holds lockApply and
// queues the days.
func deleteDirectData(ctx context.Context, tx pgx.Tx, user uuid.UUID, provider string, days *daySet) error {
	var typ string
	var at time.Time
	if _, err := deleteRows(ctx, tx, "direct samples",
		`DELETE FROM samples WHERE user_id=$1 AND origin='direct' AND vendor=$2 RETURNING type, start_at`,
		[]any{user, provider}, []any{&typ, &at}, func() {
			days.addTime(at)
			if model.SampleSpillsToNextDay(typ) {
				days.addTime(at.Add(24 * time.Hour))
			}
		}); err != nil {
		return err
	}
	if _, err := deleteRows(ctx, tx, "direct sleep",
		`DELETE FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor=$2 RETURNING end_at`,
		[]any{user, provider}, []any{&at}, func() { days.addTime(at) }); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM user_sources WHERE user_id=$1 AND origin='direct' AND name=$2`,
		user, connect.SourceName(provider)); err != nil {
		return fmt.Errorf("delete direct source: %w", err)
	}
	return nil
}

// userLoc is the account's time zone, for the local days of rows.
func userLoc(ctx context.Context, tx pgx.Tx, user uuid.UUID) (*time.Location, error) {
	var tz string
	if err := tx.QueryRow(ctx, `SELECT tz FROM users WHERE id=$1`, user).Scan(&tz); err != nil {
		return nil, err
	}
	// The sync refuses a bad zone; a bad stored one must not stop a deletion, so it reads as UTC.
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc, nil
	}
	return time.UTC, nil
}

// DirectOutcome is what ApplyDirect and its siblings did with an inbox row.
type DirectOutcome string

// The outcomes of ApplyDirect and its siblings.
const (
	DirectHeld         DirectOutcome = "held"
	DirectApplied      DirectOutcome = "processed"
	DirectNotPending   DirectOutcome = "not_pending"   // already handled: a repeat of the event (D100)
	DirectNoConnection DirectOutcome = "no_connection" // the link ended meanwhile: the row is dropped
	DirectNoConsent    DirectOutcome = "no_consent"
	DirectNotShared    DirectOutcome = "not_shared"
	DirectStale        DirectOutcome = "stale"
	DirectBlocked      DirectOutcome = "blocked" // the account is blocked (D469): nothing changed, the row keeps its state
)

// DirectRecord is one parsed inbox record to store. The consumer has screened its rows (window, stages, types,
// span) and set nothing of Origin, Vendor, Source or RecordID: ApplyDirect stamps them.
type DirectRecord struct {
	InboxID int64
	// Revision is the row's revision the payload was read at (InboxItem.Revision): a re-push since then makes the
	// row another revision, and this apply is then a repeat of nothing (DirectNotPending; the new revision has its
	// own event, P2-12).
	Revision  int
	UserID    uuid.UUID
	Provider  string
	Kind      string
	RecordID  string                                       // the provider's record id (the inbox row's)
	Covers    func(kind string, permissions []string) bool // provider rule for this record and its batch
	Gate      model.ConnectGate
	MinPolicy string // consent must still meet this cutoff when the write lock is held
	Sleep     []model.SleepSegment
	Samples   []model.Sample
	// Series are the replaceable overnight sample types (connect.Records.Series),
	// present in the record or not. Stored points of these types are replaced, and deleted when the record omits
	// them; points of a type not named here are never touched by this record, so a switch turned off never deletes.
	Series []string
	// NightState is the provider's validation state of a night: model.RecordProvisional or RecordFinal.
	NightState string
	Loc        *time.Location
	// Emit runs in the transaction with the final days (the outbox insert of an ingested event, reason connect).
	Emit func(tx pgx.Tx, days []string) error
	// Also are further records of the same account and provider that ApplyDirect stores in the same transaction:
	// their days are queued with this record's and Emit runs once for all (P2-3: one event, not one per row, so a
	// big push does not put N events ahead of the account's next sync in scoring's per-user order). Their Emit is
	// not used. A row that is no longer pending by the time the lock is held (another delivery got there first) is
	// skipped; its own event finds it handled. At most MaxBatchRecords records; another record joins only while the
	// rows so far and its own stay within MaxBatchRows.
	Also []DirectRecord
	// ReplaceOverlap ranks the record against what is stored (D468 step 3, Garmin sleep and hrv only; the consumer
	// sets it): it replaces every earlier direct record of the same account, provider and kind whose rows overlap its
	// span, whole records, so two copies of one night never sum even under another record id. A provisional night
	// that overlaps a stored final one is not written at all (DirectStale): a final replaces a provisional or a final,
	// a provisional replaces a provisional, never the other way. A copy ranks by its inbox row's version and receipt
	// against the ones the stored rows carry (0132), so an older copy never replaces a newer one, also once the
	// stored record's inbox row is purged.
	ReplaceOverlap bool
}

// The bounds of one ApplyDirect transaction, which holds the account's apply lock (a sync's apply waits for it).
// MaxBatchRows bounds what Also adds, not the main record: that one is bound by the consumer's screen alone, at
// most connect.MaxRows rows plus connect.MaxSeriesRows per overnight series (600 + 2×1440 = 3480), and is then
// stored without others. So a transaction writes at most max(MaxBatchRows, 3480) rows.
const (
	MaxBatchRecords = 25
	MaxBatchRows    = 1500
)

// DirectResult is what ApplyDirect and ApplyDeregistration did, and the days they queued.
type DirectResult struct {
	Outcome DirectOutcome
	Days    []string
	// Also are the inbox ids of DirectRecord.Also that this transaction stored.
	Also []int64
	// NotShared are the other inbox rows dropped for lack of permission.
	NotShared []int64
	// Stale are the other inbox rows dropped stale: a provisional night over a stored final one (ReplaceOverlap).
	Stale []int64
}

// HoldDirect uses the apply lock and grant checks but never writes data, queues days or emits ingested.
// The locked revision keeps its original receipt time. ApplyHeld applies a held row later (D468 step 3).
func (s *Store) HoldDirect(ctx context.Context, r DirectRecord) (DirectOutcome, error) {
	var out DirectOutcome
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, r.UserID); err != nil {
			return err
		}
		o, err := lockInbox(ctx, tx, r.InboxID, r.Revision, r.UserID, r.Provider, r.Kind, r.MinPolicy, r.Gate, r.Covers)
		if err != nil || o != "" {
			out = o
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE connections SET last_data_at=now() WHERE user_id=$1 AND provider=$2`, r.UserID, r.Provider); err != nil {
			return fmt.Errorf("record held delivery: %w", err)
		}
		out = DirectHeld
		_, err = tx.Exec(ctx, `UPDATE provider_inbox SET state='held',processed_at=now() WHERE id=$1`, r.InboxID)
		return err
	})
	return out, err
}

// ApplyDirect stores one record in one transaction under the user's apply lock: the record's earlier rows go (the
// same record id, within the new rows' span plus 36 h each way), the new ones are inserted, the direct source is
// noted, last_data_at moves, the touched days (deleted and new) are queued, Emit runs and the inbox row becomes
// processed with its payload gone. A repeat of the event finds the row no longer pending and does nothing. A link
// that ended since the hook stored the row or a consent that no longer meets the cutoff drops the row instead. A
// record ranked stale (ReplaceOverlap) writes nothing: the row is dropped stale, no day is queued, Emit does not run.
func (s *Store) ApplyDirect(ctx context.Context, r DirectRecord) (DirectResult, error) {
	return s.applyDirect(ctx, r, "pending")
}

// ApplyHeld is ApplyDirect for a held row (D468 step 3, the tick's drain): the row, and every record of r.Also, must
// be held at the revision read, under the same consent, link and permission checks. A held row becomes processed
// with its payload gone, or dropped; never pending again (0120). A repeat finds it no longer held (DirectNotPending).
func (s *Store) ApplyHeld(ctx context.Context, r DirectRecord) (DirectResult, error) {
	return s.applyDirect(ctx, r, "held")
}

// heldLockWait is how long ApplyHeld waits for the account's apply lock (its lock_timeout) before the row stays
// held for the next tick: the drain runs inside the tick and must not wait behind a long sync (SRE R1).
const heldLockWait = 2 * time.Second

// ErrHeldBusy is ApplyHeld's lost wait for the apply lock (SQLSTATE 55P03): nothing changed, the row stays held.
var ErrHeldBusy = errors.New("store: the apply lock is busy")

// applyDirect is ApplyDirect and ApplyHeld: from is the state the inbox rows must be in.
func (s *Store) applyDirect(ctx context.Context, r DirectRecord, from string) (DirectResult, error) {
	var out DirectResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		out = DirectResult{}
		if from == "held" {
			if _, err := tx.Exec(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = '%dms'`, heldLockWait.Milliseconds())); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, lockApply, r.UserID)
		if pgErr := (*pgconn.PgError)(nil); from == "held" && errors.As(err, &pgErr) && pgErr.Code == "55P03" {
			return ErrHeldBusy
		}
		if err != nil {
			return err
		}
		// D469 at write time: an account blocked since the row was read changes nothing, the row keeps its state
		// (pending or held), no attempt, no drop, until the unblock. A deregistration is never held by a block (it
		// does not come here: ApplyDeregistration).
		if r.Kind != connect.KindDeregistration {
			var blocked bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND blocked_at IS NOT NULL)`, r.UserID).Scan(&blocked); err != nil {
				return fmt.Errorf("blocked: %w", err)
			}
			if blocked {
				out.Outcome = DirectBlocked
				return nil
			}
		}
		o, err := lockInboxIn(ctx, tx, from, r.InboxID, r.Revision, r.UserID, r.Provider, r.Kind, r.MinPolicy, r.Gate, r.Covers)
		if err != nil || o != "" {
			out.Outcome = o
			return err
		}
		days := newDaySet(r.Loc, nil)
		stale, err := storeDirect(ctx, tx, r, days)
		if err != nil {
			return err
		}
		if stale {
			// Nothing was written: no day, no event, and the others wait for their own delivery.
			out.Outcome = DirectStale
			return markInbox(ctx, tx, r.InboxID, "dropped", string(DirectStale))
		}
		rows := len(r.Sleep) + len(r.Samples)
		for _, x := range r.Also {
			if len(out.Also)+1 >= MaxBatchRecords || rows+len(x.Sleep)+len(x.Samples) > MaxBatchRows {
				break
			}
			if x.UserID != r.UserID || x.Provider != r.Provider || x.InboxID == r.InboxID {
				continue // not this account's: the caller's bug, never stored
			}
			if o, err := lockInboxIn(ctx, tx, from, x.InboxID, x.Revision, x.UserID, x.Provider, x.Kind, r.MinPolicy, r.Gate, r.Covers); err != nil {
				return err
			} else if o != "" {
				if o == DirectNotShared {
					out.NotShared = append(out.NotShared, x.InboxID)
				}
				continue
			}
			stale, err := storeDirect(ctx, tx, x, days)
			if err != nil {
				return err
			}
			if stale {
				out.Stale = append(out.Stale, x.InboxID)
				if err := markInbox(ctx, tx, x.InboxID, "dropped", string(DirectStale)); err != nil {
					return err
				}
				continue
			}
			rows += len(x.Sleep) + len(x.Samples)
			out.Also = append(out.Also, x.InboxID)
		}
		out.Days = days.sorted()
		if err := queueAndEmit(ctx, tx, r.UserID, out.Days, r.Emit); err != nil {
			return err
		}
		for _, id := range out.Also {
			if err := markInbox(ctx, tx, id, "processed", ""); err != nil {
				return err
			}
		}
		out.Outcome = DirectApplied
		return markInbox(ctx, tx, r.InboxID, "processed", "")
	})
	if err != nil {
		return DirectResult{}, err
	}
	return out, nil
}

// storeDirect writes one record's rows in tx (the caller holds the apply lock and has locked the inbox row): the
// record's earlier rows go, the new ones are inserted, the direct source is noted and last_data_at moves. The days
// they touch are added to days. stale (ReplaceOverlap only) means the record ranks below what is stored and nothing
// was written.
func storeDirect(ctx context.Context, tx pgx.Tx, r DirectRecord, days *daySet) (stale bool, err error) {
	key := connect.RecordKey(r.Kind, r.RecordID)
	lo, hi := span(r)
	var arr *arrival
	if r.ReplaceOverlap {
		// The locked inbox row's version and receipt at the revision read: what the applied rows carry (0132).
		arr = &arrival{}
		if err := tx.QueryRow(ctx, `SELECT version, received_at FROM provider_inbox WHERE id=$1`, r.InboxID).Scan(&arr.version, &arr.at); err != nil {
			return false, fmt.Errorf("arrival: %w", err)
		}
		if stale, err := replaceOverlap(ctx, tx, r, *arr, lo, hi, days); err != nil || stale {
			return stale, err
		}
	}
	return false, insertDirect(ctx, tx, r, arr, key, lo, hi, days)
}

// arrival is what a ranked record (ReplaceOverlap) carries onto its rows: its inbox row's version (for a night
// connect.NightRank<x> << NightRankShift | change time; for HRV the change time, 0 without one) and its receipt.
type arrival struct {
	version int64
	at      time.Time
}

// insertDirect is storeDirect's write: the record's own earlier rows go, the new ones are inserted. A ranked
// record's rows carry its arrival (record_version, record_received_at); any other record's rows carry none.
func insertDirect(ctx context.Context, tx pgx.Tx, r DirectRecord, arr *arrival, key string, lo, hi time.Time, days *daySet) error {
	var version *int64
	var received *time.Time
	if arr != nil {
		version, received = &arr.version, &arr.at
	}
	if err := replaceRecord(ctx, tx, r, key, lo.Add(-connect.MaxSpan), hi.Add(connect.MaxSpan), days); err != nil {
		return err
	}
	source := connect.SourceName(r.Provider)
	kinds := map[string]time.Time{}
	// One record is up to connect.MaxRows rows plus connect.MaxSeriesRows per overnight series (some 3500): the
	// inserts go as one pipelined batch per table, not a round trip each, so the apply lock is held for little
	// longer than the writes. Each statement is its own upsert, as before; the first failure fails the transaction.
	sleep := &pgx.Batch{}
	for _, x := range r.Sleep {
		sleep.Queue(`INSERT INTO sleep_segments (user_id, start_at, end_at, stage, source, origin, vendor, record_id, record_state,
			  record_version, record_received_at)
			VALUES ($1,$2,$3,$4,$5,'direct',$6,$7,NULLIF($8,''),$9,$10)
			ON CONFLICT (user_id, start_at, end_at, stage, source) DO UPDATE SET
			  origin='direct', vendor=EXCLUDED.vendor, record_id=EXCLUDED.record_id, record_state=EXCLUDED.record_state,
			  record_version=EXCLUDED.record_version, record_received_at=EXCLUDED.record_received_at`,
			r.UserID, x.Start, x.End, x.Stage, source, r.Provider, key, r.NightState, version, received)
		days.addTime(x.End)
		if x.End.After(kinds[model.KindSleep]) {
			kinds[model.KindSleep] = x.End
		}
	}
	if err := sendBatch(ctx, tx, sleep); err != nil {
		return fmt.Errorf("insert direct sleep: %w", err)
	}
	samples := &pgx.Batch{}
	for _, x := range r.Samples {
		samples.Queue(`INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source, origin, vendor, record_id,
			  record_version, record_received_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,'direct',$8,$9,$10,$11)
			ON CONFLICT (user_id, type, start_at, end_at, source) DO UPDATE SET
			  value=EXCLUDED.value, origin='direct', vendor=EXCLUDED.vendor, record_id=EXCLUDED.record_id,
			  record_version=EXCLUDED.record_version, record_received_at=EXCLUDED.record_received_at`,
			r.UserID, x.Type, x.Start, x.End, x.Value, x.Unit, source, r.Provider, key, version, received)
		days.addTime(x.Start)
		if model.SampleSpillsToNextDay(x.Type) {
			days.addTime(x.Start.Add(24 * time.Hour))
		}
		if k := model.SampleKinds[x.Type]; k != "" && x.End.After(kinds[k]) {
			kinds[k] = x.End
		}
	}
	if err := sendBatch(ctx, tx, samples); err != nil {
		return fmt.Errorf("insert direct sample: %w", err)
	}
	for kind, last := range kinds {
		if _, err := tx.Exec(ctx, `INSERT INTO user_sources (user_id, name, kind, last_seen, origin) VALUES ($1,$2,$3,$4,'direct')
			ON CONFLICT (user_id, name, kind) DO UPDATE SET last_seen = GREATEST(user_sources.last_seen, EXCLUDED.last_seen), origin='direct'`,
			r.UserID, source, kind, last); err != nil {
			return fmt.Errorf("direct source: %w", err)
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE connections SET last_data_at = now() WHERE user_id=$1 AND provider=$2`, r.UserID, r.Provider); err != nil {
		return fmt.Errorf("last data: %w", err)
	}
	return nil
}

// sendBatch is runBatch for the direct inserts: an empty batch sends nothing.
func sendBatch(ctx context.Context, tx pgx.Tx, b *pgx.Batch) error {
	if b.Len() == 0 {
		return nil
	}
	_, err := runBatch(ctx, tx, b)
	return err
}

// span is the first start and the last end of a record's rows.
func span(r DirectRecord) (lo, hi time.Time) {
	for _, x := range r.Sleep {
		lo, hi = widen(lo, hi, x.Start, x.End)
	}
	for _, x := range r.Samples {
		lo, hi = widen(lo, hi, x.Start, x.End)
	}
	return lo, hi
}

func widen(lo, hi, start, end time.Time) (time.Time, time.Time) {
	if lo.IsZero() || start.Before(lo) {
		lo = start
	}
	if end.After(hi) {
		hi = end
	}
	return lo, hi
}

// unreadSeries are the optional sample types a direct sleep record may carry behind a switch (D471, D472) that r's
// parser did not read.
func unreadSeries(r DirectRecord) []string {
	var out []string
	for _, t := range []string{model.SampleRespiratoryRate, model.SampleSpO2} {
		if !slices.Contains(r.Series, t) {
			out = append(out, t)
		}
	}
	return out
}

// sampleTypes are the types of r's samples, after extra (deduplicated, in order of first appearance).
func sampleTypes(r DirectRecord, extra []string) []string {
	types := slices.Clone(extra)
	for _, x := range r.Samples {
		if !slices.Contains(types, x.Type) {
			types = append(types, x.Type)
		}
	}
	return types
}

// replaceRecord deletes the record's earlier rows in [lo, hi], with the existing indexes (user_id leading), and
// adds their days. Of the samples only the types r carries or names in Series go: an overnight series whose switch
// is off keeps its stored points (D471, D472).
func replaceRecord(ctx context.Context, tx pgx.Tx, r DirectRecord, key string, lo, hi time.Time, days *daySet) error {
	var at time.Time
	var typ string
	if len(r.Sleep) > 0 {
		if _, err := deleteRows(ctx, tx, "replaced sleep",
			`DELETE FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND record_id=$3 AND end_at >= $4 AND end_at <= $5 RETURNING end_at`,
			[]any{r.UserID, r.Provider, key, lo, hi}, []any{&at}, func() { days.addTime(at) }); err != nil {
			return err
		}
	}
	if types := sampleTypes(r, r.Series); len(types) > 0 {
		if _, err := deleteRows(ctx, tx, "replaced samples",
			`DELETE FROM samples WHERE user_id=$1 AND type = ANY($2) AND start_at >= $3 AND start_at <= $4
			   AND origin='direct' AND vendor=$5 AND record_id=$6 RETURNING type, start_at`,
			[]any{r.UserID, types, lo, hi, r.Provider, key}, []any{&typ, &at}, func() {
				days.addTime(at)
				if model.SampleSpillsToNextDay(typ) {
					days.addTime(at.Add(24 * time.Hour))
				}
			}); err != nil {
			return err
		}
	}
	return nil
}

// sleepOverlapSQL is a stored direct sleep row of the kind overlapping [lo, hi]: $1 user, $2 provider, $3 lo, $4 hi,
// $5 hi+MaxSpan, $6 the kind's record key prefix. replaceOverlap ranks with it, GarminReplayEffect counts with it.
const sleepOverlapSQL = `SELECT 1 FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor=$2
	AND end_at > $3 AND end_at <= $5 AND start_at < $4 AND starts_with(record_id, $6::text)`

// The rank of a stored row is what the row itself carries (0132), never its inbox row, which the purge removes: its
// record_version and record_received_at. A row applied before 0132 that 0132 could not place (its inbox row gone,
// or not processed) has neither: it ranks as the lowest version of its rank (a night by record_state, provisional
// when unknown; samples 0) received at -infinity, before any real receipt. So it never blocks a copy with a known
// change time or any copy of equal version for ever (an HRV copy without a change time replaces it too), and a
// provisional still never replaces a final one.
var (
	storedSleepVersion = fmt.Sprintf(`COALESCE(s.record_version, (CASE WHEN s.record_state='final' THEN %d ELSE %d END)::bigint << %d)`,
		connect.NightRankFinal, connect.NightRankProvisional, connect.NightRankShift)
	storedSampleVersion = `COALESCE(s.record_version, 0)`
	storedReceived      = `COALESCE(s.record_received_at, '-infinity'::timestamptz)`
)

// outranks is the order of two arrivals: the stored row (version v, its receipt, its record key) outranks r
// (version, at, key) with a higher version, or the same version received later, or, received at the same instant, a
// greater record key (a fixed tie-break, never the order of the events). A record never outranks itself on a tie.
func outranks(v, version, at, key string) string {
	return `(` + v + ` > ` + version + ` OR (` + v + ` = ` + version + ` AND (` + storedReceived + ` > ` + at +
		` OR (` + storedReceived + ` = ` + at + ` AND s.record_id > ` + key + `))))`
}

// newerSleepSQL: an overlapping stored sleep row (sleepOverlapSQL's $1–$6) that outranks r ($7 r's version, $8 r's
// receipt, $10 r's record key).
var newerSleepSQL = `SELECT 1 FROM sleep_segments s
	WHERE s.user_id=$1 AND s.origin='direct' AND s.vendor=$2 AND s.end_at > $3 AND s.end_at <= $5 AND s.start_at < $4
	  AND starts_with(s.record_id, $6::text) AND ` + outranks(storedSleepVersion, "$7", "$8", "$10::text")

// newerSamplesSQL is newerSleepSQL for samples of r's types: $1 user, $2 types, $3 provider, $4 lo, $5 hi, $6
// lo-MaxSpan, $7 the key prefix, $8 r's version, $9 r's receipt, $10 r's record key.
var newerSamplesSQL = `SELECT 1 FROM samples s
	WHERE s.user_id=$1 AND s.type = ANY($2) AND s.origin='direct' AND s.vendor=$3 AND s.start_at >= $6 AND s.start_at <= $5
	  AND s.end_at >= $4 AND starts_with(s.record_id, $7::text) AND ` + outranks(storedSampleVersion, "$8", "$9", "$10::text")

// replaceOverlap ranks r against the stored direct records of the same account, provider and kind whose rows overlap
// [lo, hi] (DirectRecord.ReplaceOverlap, D468 step 3), by what the stored rows carry, whether or not their inbox rows
// are still there. r is stale (nothing is deleted or written) when, for sleep, a stored final row is in the span and
// r is not final; or when an overlapping stored row outranks r's arrival (newerSleepSQL, newerSamplesSQL: a higher
// version, or an equal one received later, so an older copy, a provisional after a final, or an older held copy
// drained late never replaces a newer one). A night is ranked by its sleep rows and then by its samples (its
// breathing and oxygen series may reach past the stored night's segments). Otherwise the overlapping records' rows go
// (every row with their record key; a record spans at most connect.MaxSpan, so the rows lie within [lo-MaxSpan,
// hi+MaxSpan], which keeps the indexes in use): for sleep their sleep segments, for samples only their samples of
// r's sample types. Their days are added.
func replaceOverlap(ctx context.Context, tx pgx.Tx, r DirectRecord, arr arrival, lo, hi time.Time, days *daySet) (bool, error) {
	from, to := lo.Add(-connect.MaxSpan), hi.Add(connect.MaxSpan)
	prefix := connect.RecordKey(r.Kind, "") // the kind's records only
	key := connect.RecordKey(r.Kind, r.RecordID)
	// Rank exactly the types that can be removed. A correction can omit an enabled
	// series and still overlap samples beyond another night's last segment.
	types := sampleTypes(r, r.Series)
	notFinal := r.NightState != model.RecordFinal
	var stale bool
	if len(r.Sleep) > 0 {
		if err := tx.QueryRow(ctx, `SELECT ($9::bool AND EXISTS (`+sleepOverlapSQL+` AND record_state='final')) OR EXISTS (`+newerSleepSQL+`)`,
			r.UserID, r.Provider, lo, hi, to, prefix, arr.version, arr.at, notFinal, key).Scan(&stale); err != nil {
			return false, fmt.Errorf("rank sleep: %w", err)
		}
	}
	if !stale && len(types) > 0 {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (`+newerSamplesSQL+`)`,
			r.UserID, types, r.Provider, lo, hi, from, prefix, arr.version, arr.at, key).Scan(&stale); err != nil {
			return false, fmt.Errorf("rank samples: %w", err)
		}
	}
	if stale {
		return true, nil
	}
	var at time.Time
	if len(r.Sleep) > 0 {
		removed := map[string]bool{}
		var oldKey string
		if _, err := deleteRows(ctx, tx, "overlapping sleep",
			`DELETE FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND end_at >= $5 AND end_at <= $6
			   AND record_id IN (SELECT record_id FROM sleep_segments WHERE user_id=$1 AND origin='direct' AND vendor=$2
			     AND end_at > $3 AND end_at <= $6 AND start_at < $4 AND starts_with(record_id, $7::text))
			 RETURNING end_at, record_id`,
			[]any{r.UserID, r.Provider, lo, hi, from, to, prefix}, []any{&at, &oldKey}, func() { days.addTime(at); removed[oldKey] = true }); err != nil {
			return false, err
		}
		// A corrected night may omit a series entirely or move the start past the old point. Delete by the replaced
		// record's identity, only the series the parser read (Series): a switch turned off never deletes.
		if len(removed) > 0 && len(r.Series) > 0 {
			if _, err := deleteRows(ctx, tx, "superseded sleep samples",
				`DELETE FROM samples WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND record_id=ANY($3)
             AND type = ANY($6) AND start_at >= $4 AND start_at <= $5 RETURNING start_at`,
				[]any{r.UserID, r.Provider, slices.Sorted(maps.Keys(removed)), from, to, r.Series}, []any{&at}, func() { days.addTime(at); days.addTime(at.Add(24 * time.Hour)) }); err != nil {
				return false, err
			}
		}
		// A series the parser did not read (its switch off) keeps its points, but under the superseded record they
		// would be orphans no later correction finds (it deletes by the record it replaces and by its own span). They
		// inherit r's identity and rank together, so an older delivery cannot replace them outside r's new span.
		if unread := unreadSeries(r); len(removed) > 0 && len(unread) > 0 {
			if _, err := tx.Exec(ctx, `UPDATE samples SET record_id=$6, record_version=$8, record_received_at=$9
				WHERE user_id=$1 AND origin='direct' AND vendor=$2
				AND record_id=ANY($3) AND type = ANY($7) AND start_at >= $4 AND start_at <= $5`,
				r.UserID, r.Provider, slices.Sorted(maps.Keys(removed)), from, to, key, unread, arr.version, arr.at); err != nil {
				return false, fmt.Errorf("relabel unread sleep samples: %w", err)
			}
		}
	}
	if len(types) > 0 {
		var typ string
		if _, err := deleteRows(ctx, tx, "overlapping samples",
			`DELETE FROM samples WHERE user_id=$1 AND type = ANY($2) AND origin='direct' AND vendor=$3 AND start_at >= $6 AND start_at <= $7
			   AND record_id IN (SELECT record_id FROM samples WHERE user_id=$1 AND type = ANY($2) AND origin='direct' AND vendor=$3
			     AND start_at >= $6 AND start_at <= $5 AND end_at >= $4 AND starts_with(record_id, $8::text))
			 RETURNING type, start_at`,
			[]any{r.UserID, types, r.Provider, lo, hi, from, to, prefix}, []any{&typ, &at}, func() {
				days.addTime(at)
				if model.SampleSpillsToNextDay(typ) {
					days.addTime(at.Add(24 * time.Hour))
				}
			}); err != nil {
			return false, err
		}
	}
	return false, nil
}

// lockInbox is lockInboxIn for a pending row: the consumer's lock.
func lockInbox(ctx context.Context, tx pgx.Tx, id int64, revision int, user uuid.UUID, provider, kind, minPolicy string, gate model.ConnectGate, covers func(string, []string) bool) (DirectOutcome, error) {
	return lockInboxIn(ctx, tx, "pending", id, revision, user, provider, kind, minPolicy, gate, covers)
}

// lockInboxIn reads the inbox row under lock and the link behind it; the row must be in state from ("pending", or
// "held" for ApplyHeld). "" means go on; DirectNotPending, the row is
// not in that state, or is no longer the revision the caller read (a repeat of the event, or a re-push since: the new
// revision has its own event); DirectNoConnection, the link is gone, revoked or has no provider user id any more and
// the row is now dropped. A row holds no provider user id (the hook resolved it to the account), so a link that was
// replaced by another provider account is told by the confirm's swap deleting the account's inbox rows, and by the
// hook's owner lookup holding the link's row (StoreInbox).
//
// Consent (D320): the current grant (currentConsentSQL's order) must pass the gate and meet minPolicy, and the revision must still
// stand under the grant the hook admitted it under. StoreInbox records that grant's consents.id on every revision
// it admits (provider_inbox.consent_id). That grant must also be unrevoked, pass the gate and meet
// minPolicy, including after a rollback to a naming policy (D433). The wall-clock received_at is
// not compared with granted_at: a regrant after a clock step is dated ahead of wall time, and the hook had
// admitted the revision under it. A withdrawal revokes every active grant, so a regrant never revives a revision
// admitted before it; a later grant without a withdrawal (a policy upgrade) leaves the admitting grant active.
// A row without a grant id (stored before migration 0074 or by an ingest revision rolled back since) keeps the
// time check on an eligible grant that predates arrival. Verified deregistrations only erase the bound link.
func lockInboxIn(ctx context.Context, tx pgx.Tx, from string, id int64, revision int, user uuid.UUID, provider, kind, minPolicy string, gate model.ConnectGate, covers func(string, []string) bool) (DirectOutcome, error) {
	var state string
	var rev int
	var consented bool
	eligible := connectConsentSQL("policy_version", "p.provider", "p.user_id", "$5", "$8")
	// Keep erasure available after withdrawal. Preview permissions must still pass the account gate (D459).
	bypassConsent := connect.LinkNotice(provider, kind) && (kind != connect.KindPermissions || !gate.PreviewOn(provider))
	preview := gate.Versions(provider, true)
	if !gate.PreviewKind(kind) {
		preview = nil
	}
	err := tx.QueryRow(ctx, `SELECT p.state, p.revision,
		($7::boolean OR (COALESCE((SELECT policy_version >= $4 AND `+eligible+` FROM consents
			WHERE user_id=$2 AND kind='health_processing' AND revoked_at IS NULL
			ORDER BY granted_at DESC, id DESC LIMIT 1), false)
		AND CASE WHEN p.consent_id IS NOT NULL
			THEN EXISTS (SELECT 1 FROM consents
				WHERE id=p.consent_id AND user_id=$2 AND kind='health_processing' AND revoked_at IS NULL
				AND policy_version >= $4 AND `+eligible+`)
			ELSE EXISTS (SELECT 1 FROM consents
				WHERE user_id=$2 AND kind='health_processing' AND revoked_at IS NULL
				AND policy_version >= $4 AND `+eligible+` AND granted_at <= p.received_at)
			END))
		FROM provider_inbox p
		WHERE p.id=$1 AND p.user_id=$2 AND p.provider=$3 AND p.kind=$6 FOR UPDATE OF p`, id, user, provider, minPolicy, gate.Versions(provider, false), kind, bypassConsent, preview).Scan(&state, &rev, &consented)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (state != from || rev != revision)) {
		return DirectNotPending, nil
	}
	if err != nil {
		return "", err
	}
	var status string
	var puid *string
	var permissions []string
	err = tx.QueryRow(ctx, `SELECT status, provider_user_id, permissions FROM connections
		WHERE user_id=$1 AND provider=$2 FOR UPDATE`, user, provider).Scan(&status, &puid, &permissions)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", err
	}
	if err != nil || status == model.ConnectionRevoked || puid == nil {
		if err := markInbox(ctx, tx, id, "dropped", "no_connection"); err != nil {
			return "", err
		}
		return DirectNoConnection, nil
	}
	if !consented {
		if err := markInbox(ctx, tx, id, "dropped", "no_consent"); err != nil {
			return "", err
		}
		return DirectNoConsent, nil
	}
	if kind != connect.KindDeregistration && kind != connect.KindPermissions && (covers == nil || !covers(kind, permissions)) {
		return DirectNotShared, markInbox(ctx, tx, id, "dropped", string(DirectNotShared))
	}
	return "", nil
}

// markInbox moves a row out of pending, with its payload gone and its code.
func markInbox(ctx context.Context, tx pgx.Tx, id int64, state, code string) error {
	_, err := tx.Exec(ctx, `UPDATE provider_inbox SET state=$2, error=NULLIF($3,''), payload=NULL, processed_at=now() WHERE id=$1`, id, state, code)
	if err != nil {
		return fmt.Errorf("mark inbox: %w", err)
	}
	return nil
}

// ApplyDeregistration is the provider's notice that the user removed RYFT: in one transaction under the apply
// lock the link becomes revoked / provider_revoked (provider user id and permissions cleared, S6), the direct data
// and the direct source go, the days are queued and Emit runs. Delete the notice with the rest of the
// inbox so its provider account key is free for a new owner. The tokens stay for api's purge.
func (s *Store) ApplyDeregistration(ctx context.Context, inboxID int64, revision int, user uuid.UUID, provider, minPolicy string, gate model.ConnectGate,
	emit func(tx pgx.Tx, days []string) error) (DirectResult, error) {
	var out DirectResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		o, err := lockInbox(ctx, tx, inboxID, revision, user, provider, connect.KindDeregistration, minPolicy, gate, nil)
		if err != nil || o != "" {
			out.Outcome = o
			return err
		}
		loc, err := userLoc(ctx, tx, user)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE connections SET status='revoked', status_reason='provider_revoked', provider_user_id=NULL,
			permissions='{}', permissions_at=NULL, status_at=now() WHERE user_id=$1 AND provider=$2`, user, provider); err != nil {
			return fmt.Errorf("revoke: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM provider_inbox WHERE user_id=$1 AND provider=$2`, user, provider); err != nil {
			return fmt.Errorf("delete inbox: %w", err)
		}
		days := newDaySet(loc, nil)
		if err := deleteDirectData(ctx, tx, user, provider, days); err != nil {
			return err
		}
		out.Days = days.sorted()
		if err := queueAndEmit(ctx, tx, user, out.Days, emit); err != nil {
			return err
		}
		out.Outcome = DirectApplied
		return nil
	})
	if err != nil {
		return DirectResult{}, err
	}
	return out, nil
}

// ApplyPermissions is the provider's notice of what the user now permits. missing says a permission RYFT needs is
// gone: a connected link becomes needs_reauth / permissions; with nothing missing a link that a permission change
// suspended becomes connected again. A needs_reauth for another reason (a failed refresh) is left alone. The list
// and status commit together. A change of provider account deletes the old inbox rows under the same lock.
func (s *Store) ApplyPermissions(ctx context.Context, inboxID int64, revision int, user uuid.UUID, provider, minPolicy string, gate model.ConnectGate, permissions []string, missing bool, covers func(string, []string) bool) (DirectOutcome, error) {
	var out DirectOutcome
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		o, err := lockInbox(ctx, tx, inboxID, revision, user, provider, connect.KindPermissions, minPolicy, gate, nil)
		if err != nil || o != "" {
			out = o
			return err
		}
		granted := slices.Clone(permissions)
		slices.Sort(granted)
		granted = slices.Compact(granted)
		if len(granted) > model.MaxProviderPermissions {
			return connect.ErrBadRecord
		}
		// The locked revision supplies the change time, in Unix seconds. Without one,
		// follow arrival order without moving the timestamp backwards (D451).
		tag, err := tx.Exec(ctx, `UPDATE connections c SET permissions=$3,
			permissions_at=CASE WHEN p.version=0 THEN GREATEST(c.permissions_at, p.received_at)
				ELSE to_timestamp(p.version) END
			FROM provider_inbox p WHERE c.user_id=$1 AND c.provider=$2 AND p.id=$4
			AND (p.version=0 OR c.permissions_at IS NULL OR to_timestamp(p.version)>c.permissions_at)`,
			user, provider, nonNil(granted), inboxID)
		if err != nil {
			return fmt.Errorf("store permissions: %w", err)
		}
		if tag.RowsAffected() == 0 {
			out = DirectStale
			return markInbox(ctx, tx, inboxID, "dropped", string(out))
		}
		// Only a notice that won the timestamp check can erase a held payload.
		// Losing optional sharing can leave the link connected.
		var withdrawn []string
		for _, kind := range []string{connect.KindSleep, connect.KindHRV, connect.KindDaily, connect.KindActivity} {
			if covers == nil || !covers(kind, granted) {
				withdrawn = append(withdrawn, kind)
			}
		}
		if len(withdrawn) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM provider_inbox WHERE user_id=$1 AND provider=$2
				AND state='held' AND kind=ANY($3::text[])`, user, provider, withdrawn); err != nil {
				return fmt.Errorf("delete unshared holds: %w", err)
			}
		}
		// Keep status_at when only the list changes. Ingest cannot read that column.
		if missing {
			_, err = tx.Exec(ctx, `UPDATE connections SET status='needs_reauth', status_reason='permissions', status_at=now()
				WHERE user_id=$1 AND provider=$2 AND status='connected'`, user, provider)
		} else {
			_, err = tx.Exec(ctx, `UPDATE connections SET status='connected', status_reason=NULL, status_at=now()
				WHERE user_id=$1 AND provider=$2 AND status='needs_reauth' AND status_reason='permissions'`, user, provider)
		}
		if err != nil {
			return fmt.Errorf("permissions: %w", err)
		}
		out = DirectApplied
		return markInbox(ctx, tx, inboxID, "processed", "")
	})
	return out, err
}
