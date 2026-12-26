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

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The owner-run replay of one account's Garmin rows that failed with error 'parse' (D468 step 3, cmd/garmin-replay).
// Only rows of provider garmin, the one account, state failed, error parse, with a payload, are ever read for the
// replay or moved: never a held, processed or dropped row, another error, another account or provider.

// replayRows selects the replay's rows and the seconds until each would expire once pending again (ExpireInbox's
// age: from hold_released_at when set, else received_at; $2 is InboxExpireAfter), by the database's clock; the
// caller adds FOR UPDATE when it moves them.
const replayRows = `SELECT id, kind, extract(epoch FROM COALESCE(hold_released_at, received_at) + $2::interval - now())::float8
	FROM provider_inbox
	WHERE provider='garmin' AND user_id=$1 AND state='failed' AND error='parse' AND payload IS NOT NULL ORDER BY id`

// ReplayMinLeft is the least time before the earliest row expires at which the replay still runs: the tick that
// republishes the rows also expires them (republish first, expire after), so a row needs at least one consume
// after its republish, with retries, before its expiry.
const ReplayMinLeft = 2 * time.Hour

// ReplayState is the replay's rows: their count by kind, the time left before the earliest would expire (with at
// least one row), whether the account is blocked (D469: the replay refuses), and Unranked: the account's held
// Garmin sleep rows at version 0, stored before the hook ranked sleep (SRE R4). Until the drain applies them, a
// provisional copy of such a night outranks it in the inbox, so the switch goes on soon after the deploy. Held hrv
// rows are left out: hrv is unranked (version 0 without a change time) before and after, the last arrival wins.
type ReplayState struct {
	Counts   map[string]int
	Left     time.Duration
	Blocked  bool
	Unranked int
}

// ReplayReady says whether counts are what the replay moves: exactly one hrv and one sleep row.
func ReplayReady(counts map[string]int) bool {
	return len(counts) == 2 && counts[connect.KindHRV] == 1 && counts[connect.KindSleep] == 1
}

// Ready is ReplayReady with at least ReplayMinLeft before the earliest expiry, for an account that is not blocked.
func (r ReplayState) Ready() bool {
	return ReplayReady(r.Counts) && r.Left >= ReplayMinLeft && !r.Blocked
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

func replayCounts(ctx context.Context, tx pgx.Tx, query string, user uuid.UUID) (ReplayState, []int64, error) {
	rows, err := tx.Query(ctx, query, user, fmt.Sprintf("%d seconds", int(InboxExpireAfter.Seconds())))
	if err != nil {
		return ReplayState{}, nil, err
	}
	st := ReplayState{Counts: map[string]int{}}
	var ids []int64
	var id int64
	var kind string
	var left float64
	_, err = pgx.ForEachRow(rows, []any{&id, &kind, &left}, func() error {
		if d := time.Duration(left * float64(time.Second)); len(ids) == 0 || d < st.Left {
			st.Left = d
		}
		st.Counts[kind]++
		ids = append(ids, id)
		return nil
	})
	if err != nil {
		return st, nil, err
	}
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM users WHERE id=$1 AND blocked_at IS NOT NULL),
		(SELECT count(*) FROM provider_inbox WHERE provider='garmin' AND user_id=$1 AND state='held' AND kind='sleep' AND version=0)`,
		user).Scan(&st.Blocked, &st.Unranked)
	return st, ids, err
}

// GarminReplayCheck counts the account's failed/parse Garmin rows with a payload by kind, with the time left before
// the earliest would expire, read only.
func (s *Store) GarminReplayCheck(ctx context.Context, user uuid.UUID) (ReplayState, error) {
	var st ReplayState
	err := s.readOnlyTx(ctx, func(tx pgx.Tx) error {
		var err error
		st, _, err = replayCounts(ctx, tx, replayRows, user)
		return err
	})
	return st, err
}

// GarminReplayApply moves the account's failed/parse Garmin rows back to pending in one transaction, only when
// they are exactly one hrv and one sleep row (ReplayReady): revision+1 (a new revision, its own event), attempts 0,
// error and processed_at cleared; payload, received_at and hold_released_at untouched. Clearing processed_at drops
// the failed row's 7-day purge clock, but the row is pending again, and a pending row expires at its receipt plus
// InboxExpireAfter (ExpireInbox). The replay refuses under ReplayMinLeft before that, so the payload is kept no
// longer than that expiry and the failed row's 7-day purge after it, as for any delivery. The held rows' 14 days
// from receipt are not touched. It writes no event: the tick's RepublishInbox sends inbox.received for pending rows
// received over InboxRepublishAfter ago, which these are. For a blocked account, under ReplayMinLeft before the
// earliest expiry, or with other rows, it rolls back, nothing changes (moved false). A second run finds no such
// row: nothing changes.
func (s *Store) GarminReplayApply(ctx context.Context, user uuid.UUID) (st ReplayState, moved bool, err error) {
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var ids []int64
		var err error
		if st, ids, err = replayCounts(ctx, tx, replayRows+` FOR UPDATE`, user); err != nil {
			return err
		}
		if !st.Ready() {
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
		return st, false, nil
	}
	if err != nil {
		return st, false, err
	}
	return st, moved, nil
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
	// The nights (effect.md, "Needed changes"): the distinct scoring nights (NightRule.Window) the sleep records
	// that would be written fall in; of them New with no non-direct night, Wins where the Garmin night beats the
	// best non-direct source under scoring's own pick (NightRule.Pick). Replaces counts the sleep records that
	// would delete a stored Garmin record (replaceOverlap), Stale the provisional ones over a stored final record
	// (nothing written, in no night). NightChanges is New + Wins: the days whose night changes.
	Nights, New, Wins, Replaces, Stale, NightChanges int
	HRVStored                                        int // HRV records that would be stored; no score reads them before step 4
}

// NightRule is scoring's night, passed in (internal/scoring imports store): Window is the span a segment must end
// in to count for the local day starting at day (scoring.NightWindow), Pick keeps one source's segments of a night
// (scoring.DedupSleepSources: most asleep minutes, then most minutes, then the name that sorts first).
type NightRule struct {
	Window func(day time.Time) (from, to time.Time)
	Pick   func([]model.SleepSegment) []model.SleepSegment
}

// nightDay is the scoring day (a local date in loc) whose night window holds end, or "" for an end in the
// afternoon (a nap: no night).
func (r NightRule) nightDay(end time.Time, loc *time.Location) (string, time.Time, bool) {
	d := end.In(loc).Format(time.DateOnly)
	for range 2 {
		start, err := time.ParseInLocation(time.DateOnly, d, loc)
		if err != nil {
			return "", time.Time{}, false
		}
		if from, to := r.Window(start); !end.Before(from) && end.Before(to) {
			return d, start, true
		}
		d = start.AddDate(0, 0, 1).Format(time.DateOnly)
	}
	return "", time.Time{}, false
}

// garminNights fills e's night counts from the parsed sleep records (id order), read only in tx.
func garminNights(ctx context.Context, tx pgx.Tx, user uuid.UUID, loc *time.Location, rule NightRule, sleeps []connect.Records, e *GarminEffect) error {
	const provider = "garmin"
	source := connect.SourceName(provider)
	prefix := connect.RecordKey(connect.KindSleep, "")
	type night struct {
		start time.Time
		segs  []model.SleepSegment
	}
	nights := map[string]night{}
	for _, rec := range sleeps {
		lo, hi := span(DirectRecord{Sleep: rec.Sleep})
		args := []any{user, provider, lo, hi, hi.Add(connect.MaxSpan), prefix}
		var final, overlap bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (`+sleepOverlapSQL+` AND record_state='final'), EXISTS (`+sleepOverlapSQL+`)`,
			args...).Scan(&final, &overlap); err != nil {
			return err
		}
		if final && rec.NightState != model.RecordFinal {
			e.Stale++ // replaceOverlap's stale: nothing written
			continue
		}
		if overlap {
			e.Replaces++
		}
		d, start, ok := rule.nightDay(hi, loc)
		if !ok {
			continue
		}
		segs := make([]model.SleepSegment, 0, len(rec.Sleep))
		for _, x := range rec.Sleep {
			x.Source = source // as insertDirect stores it
			segs = append(segs, x)
		}
		nights[d] = night{start: start, segs: segs} // a later record of the night replaces the earlier (replaceOverlap)
	}
	for _, d := range slices.Sorted(maps.Keys(nights)) {
		n := nights[d]
		from, to := rule.Window(n.start)
		rows, err := tx.Query(ctx, `SELECT start_at, end_at, stage, source FROM sleep_segments
			WHERE user_id=$1 AND origin IS DISTINCT FROM 'direct' AND end_at >= $2 AND end_at < $3`, user, from, to)
		if err != nil {
			return err
		}
		var others []model.SleepSegment
		var x model.SleepSegment
		if _, err := pgx.ForEachRow(rows, []any{&x.Start, &x.End, &x.Stage, &x.Source}, func() error {
			others = append(others, x)
			return nil
		}); err != nil {
			return err
		}
		e.Nights++
		if len(others) == 0 {
			e.New++
			continue
		}
		mine := others
		for _, x := range n.segs {
			if !x.End.Before(from) && x.End.Before(to) { // as SplitDay: the segments ending in the night window
				mine = append(mine, x)
			}
		}
		if kept := rule.Pick(mine); len(kept) > 0 && kept[0].Source == source {
			e.Wins++
		}
	}
	e.NightChanges = e.New + e.Wins
	return nil
}

// parsed is parse's records and whether it accepted the payload; the reason is not kept (it may name a field).
func parsed(parse func(kind string, raw []byte) (connect.Records, error), kind, raw string) (connect.Records, bool) {
	rec, err := parse(kind, []byte(raw))
	return rec, err == nil
}

// GarminReplayEffect counts, read only, what the account's held sleep/hrv rows and failed/parse rows (with a
// payload) would change, parsing each payload with parse in memory and placing the nights with rule. Nothing is
// returned but counts. The rows are taken in id order, as the drain applies them; ranking is against what is
// stored, not against an earlier row of the same run.
func (s *Store) GarminReplayEffect(ctx context.Context, user uuid.UUID, parse func(kind string, raw []byte) (connect.Records, error), rule NightRule) (GarminEffect, error) {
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
		var sleeps []connect.Records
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
				sleeps = append(sleeps, rec)
			}
			if kind == connect.KindHRV && len(rec.Samples) > 0 {
				e.HRVStored++
			}
			return nil
		}); err != nil {
			return err
		}
		if err := garminNights(ctx, tx, user, loc, rule, sleeps, &e); err != nil {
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
