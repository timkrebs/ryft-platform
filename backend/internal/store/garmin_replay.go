package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The owner-run replay of one account's Garmin rows that failed with error 'parse' (D468 step 3, cmd/garmin-replay).
// Only rows of provider garmin, the one account, state failed, error parse, with a payload, are ever read for the
// replay or moved: never a held, processed or dropped row, another error, another account or provider.

// replayRows selects the replay's rows; the caller adds FOR UPDATE when it moves them.
const replayRows = `SELECT id, kind FROM provider_inbox
	WHERE provider='garmin' AND user_id=$1 AND state='failed' AND error='parse' AND payload IS NOT NULL ORDER BY id`

// ReplayReady says whether counts are what the replay moves: exactly one hrv and one sleep row.
func ReplayReady(counts map[string]int) bool {
	return len(counts) == 2 && counts[connect.KindHRV] == 1 && counts[connect.KindSleep] == 1
}

// readOnlyTx runs fn in one READ ONLY transaction it checks (transaction_read_only) and always rolls back (D468:
// a pooler in transaction mode drops startup parameters, a transaction pins one server connection).
func (s *Store) readOnlyTx(ctx context.Context, fn func(pgx.Tx) error) error {
	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var readOnly string
	if err := tx.QueryRow(ctx, `SELECT current_setting('transaction_read_only')`).Scan(&readOnly); err != nil {
		return err
	}
	if readOnly != "on" {
		return ErrNotReadOnly
	}
	return fn(tx)
}

func replayCounts(ctx context.Context, tx pgx.Tx, query string, user uuid.UUID) (map[string]int, []int64, error) {
	rows, err := tx.Query(ctx, query, user)
	if err != nil {
		return nil, nil, err
	}
	counts := map[string]int{}
	var ids []int64
	var id int64
	var kind string
	_, err = pgx.ForEachRow(rows, []any{&id, &kind}, func() error {
		counts[kind]++
		ids = append(ids, id)
		return nil
	})
	return counts, ids, err
}

// GarminReplayCheck counts the account's failed/parse Garmin rows with a payload by kind, read only.
func (s *Store) GarminReplayCheck(ctx context.Context, user uuid.UUID) (map[string]int, error) {
	var counts map[string]int
	err := s.readOnlyTx(ctx, func(tx pgx.Tx) error {
		var err error
		counts, _, err = replayCounts(ctx, tx, replayRows, user)
		return err
	})
	return counts, err
}

// GarminReplayApply moves the account's failed/parse Garmin rows back to pending in one transaction, only when
// they are exactly one hrv and one sleep row (ReplayReady): revision+1 (a new revision, its own event), attempts 0,
// error and processed_at cleared; payload, received_at and hold_released_at untouched, so no window is extended
// (the expiry and the purge keep their dates). It writes no event: the tick's RepublishInbox sends inbox.received
// for pending rows received over InboxRepublishAfter ago, which these are. Otherwise it rolls back, nothing changes
// (moved false).
// A second run finds no such row: nothing changes.
func (s *Store) GarminReplayApply(ctx context.Context, user uuid.UUID) (counts map[string]int, moved bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var ids []int64
		var err error
		if counts, ids, err = replayCounts(ctx, tx, replayRows+` FOR UPDATE`, user); err != nil {
			return err
		}
		if !ReplayReady(counts) {
			return errReplayNotReady // rolled back: nothing changed
		}
		tag, err := tx.Exec(ctx, `UPDATE provider_inbox SET state='pending', revision=revision+1, attempts=0, error=NULL, processed_at=NULL
			WHERE id = ANY($1) AND provider='garmin' AND user_id=$2 AND state='failed' AND error='parse' AND payload IS NOT NULL`, ids, user)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != int64(len(ids)) {
			return errReplayChanged // rolled back: nothing changed
		}
		moved = true
		return nil
	})
	if errors.Is(err, errReplayNotReady) {
		return counts, false, nil
	}
	if err != nil {
		return counts, false, err
	}
	return counts, moved, nil
}

var (
	errReplayNotReady = errors.New("store: the replay's rows are not one hrv and one sleep row")
	errReplayChanged  = errors.New("store: the replay's rows changed under the lock")
)

// GarminEffect is what applying the account's held and failed/parse Garmin rows would touch: counts only.
type GarminEffect struct {
	HeldSleep, HeldHRV, FailedParse int
	Unparsed                        int // rows the adapter refuses: they change nothing
	Days                            int // distinct local days (the account's zone) the records would queue
	WithNight, WithHRV              int // of those, days with a non-direct night ending that day, a non-direct HRV sample that day
	Final, Provisional              int // the sleep records' night state
}

// parsed is parse's records and whether it accepted the payload; the reason is not kept (it may name a field).
func parsed(parse func(kind string, raw []byte) (connect.Records, error), kind, raw string) (connect.Records, bool) {
	rec, err := parse(kind, []byte(raw))
	return rec, err == nil
}

// GarminReplayEffect counts, read only, what the account's held sleep/hrv rows and failed/parse rows (with a
// payload) would change, parsing each payload with parse in memory. Nothing is returned but counts.
func (s *Store) GarminReplayEffect(ctx context.Context, user uuid.UUID, parse func(kind string, raw []byte) (connect.Records, error)) (GarminEffect, error) {
	var e GarminEffect
	err := s.readOnlyTx(ctx, func(tx pgx.Tx) error {
		loc, err := userLoc(ctx, tx, user)
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT kind, state, payload::text FROM provider_inbox
			WHERE provider='garmin' AND user_id=$1 AND payload IS NOT NULL AND kind IN ('sleep','hrv')
			  AND (state='held' OR (state='failed' AND error='parse')) ORDER BY id`, user)
		if err != nil {
			return err
		}
		days := newDaySet(loc, nil)
		var kind, state, raw string
		if _, err := pgx.ForEachRow(rows, []any{&kind, &state, &raw}, func() error {
			switch {
			case state == "failed":
				e.FailedParse++
			case kind == connect.KindSleep:
				e.HeldSleep++
			default:
				e.HeldHRV++
			}
			rec, ok := parsed(parse, kind, raw)
			if !ok {
				e.Unparsed++ // a refused row changes nothing: counted, not an error
				return nil
			}
			// The days storeDirect would queue: a night's end, a sample's start (and the next day for a spilling type).
			for _, x := range rec.Sleep {
				days.addTime(x.End)
			}
			for _, x := range rec.Samples {
				days.addTime(x.Start)
				if model.SampleSpillsToNextDay(x.Type) {
					days.addTime(x.Start.Add(24 * time.Hour))
				}
			}
			if len(rec.Sleep) > 0 {
				if rec.NightState == model.RecordFinal {
					e.Final++
				} else {
					e.Provisional++
				}
			}
			return nil
		}); err != nil {
			return err
		}
		for _, d := range days.sorted() {
			start, err := time.ParseInLocation(time.DateOnly, d, loc)
			if err != nil {
				return err
			}
			end := start.AddDate(0, 0, 1)
			var night, hrv bool
			if err := tx.QueryRow(ctx, `SELECT
				EXISTS (SELECT 1 FROM sleep_segments WHERE user_id=$1 AND origin IS DISTINCT FROM 'direct' AND end_at >= $2 AND end_at < $3),
				EXISTS (SELECT 1 FROM samples WHERE user_id=$1 AND origin IS DISTINCT FROM 'direct' AND type = ANY($4::text[])
					AND start_at >= $2 AND start_at < $3)`,
				user, start, end, []string{model.SampleHRVSDNN, model.SampleHRVRMSSD}).Scan(&night, &hrv); err != nil {
				return err
			}
			e.Days++
			if night {
				e.WithNight++
			}
			if hrv {
				e.WithHRV++
			}
		}
		return nil
	})
	return e, err
}
