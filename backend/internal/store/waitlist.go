package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// WaitlistEnd is exclusive, including for previously confirmed addresses.
func WaitlistEnd() time.Time { return time.Date(2027, 1, 19, 0, 0, 0, 0, time.UTC) }

// WaitlistEntry contains only the notice evidence, destination and token digests.
type WaitlistEntry struct {
	Address, Locale, Notice string
	Confirm, Remove         [32]byte
}

const waitlistLimit = 12

// ErrWaitlistBusy means the shared one-minute mail budget is exhausted.
var ErrWaitlistBusy = errors.New("waitlist mail budget exhausted")

// reserveWaitlist serializes admission, never network I/O. Only new reservations
// spend the budget. The transition to launch persists even for an empty queue.
func (s *Store) reserveWaitlist(ctx context.Context, now time.Time, launch bool, reserve func(pgx.Tx) (bool, error)) error {
	if !now.Before(WaitlistEnd()) {
		return nil
	}
	var busy bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var closed bool
		var attempts int
		if err := tx.QueryRow(ctx, `SELECT launched, CASE WHEN window_start > $1 THEN attempts ELSE 0 END
	 FROM ryft_waitlist.campaign WHERE singleton FOR UPDATE`, now.Add(-time.Minute)).Scan(&closed, &attempts); err != nil {
			return err
		}
		if closed && !launch {
			return nil
		}
		if launch && !closed {
			if _, err := tx.Exec(ctx, `UPDATE ryft_waitlist.campaign SET launched=true`); err != nil {
				return err
			}
		}
		if attempts >= waitlistLimit {
			busy = true
			return nil
		}
		ok, err := reserve(tx)
		if err != nil || !ok {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE ryft_waitlist.campaign SET attempts=$1, window_start=CASE WHEN $1=1 THEN $2 ELSE window_start END`, attempts+1, now)
		return err
	})
	if err == nil && busy {
		return ErrWaitlistBusy
	}
	return err
}

// JoinWaitlist reserves one confirmation per canonical address. Even a failed
// mail attempt cannot be used to refresh the 24-hour window or replace tokens.
func (s *Store) JoinWaitlist(ctx context.Context, e WaitlistEntry, now time.Time) (bool, error) {
	var joined bool
	err := s.reserveWaitlist(ctx, now, false, func(tx pgx.Tx) (bool, error) {
		tag, err := tx.Exec(ctx, `INSERT INTO ryft_waitlist.entries
		 (address,locale,notice,requested_at,confirm_hash,remove_hash)
		 VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (address) DO NOTHING`,
			strings.ToLower(e.Address), e.Locale, e.Notice, now, e.Confirm[:], e.Remove[:])
		joined = tag.RowsAffected() == 1
		return joined, err
	})
	return joined && err == nil, err
}

// ConfirmWaitlist consumes the confirmation digest once. Removal stays live.
func (s *Store) ConfirmWaitlist(ctx context.Context, digest [32]byte, now time.Time) (bool, error) {
	if !now.Before(WaitlistEnd()) {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE ryft_waitlist.entries SET confirmed_at=$1, confirm_hash=NULL
	 WHERE confirm_hash=$2 AND requested_at>$3 AND confirmed_at IS NULL`, now, digest[:], now.Add(-24*time.Hour))
	return tag.RowsAffected() == 1, err
}

// RemoveWaitlist erases either state, including a claim waiting to dispatch.
func (s *Store) RemoveWaitlist(ctx context.Context, digest [32]byte) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ryft_waitlist.entries WHERE remove_hash=$1`, digest[:])
	return err
}

// ClaimWaitlist commits before dispatch. A crash or uncertain commit cannot
// cause a second delivery. No caller receives an uncommitted reservation.
func (s *Store) ClaimWaitlist(ctx context.Context, now time.Time) (string, error) {
	var address string
	err := s.reserveWaitlist(ctx, now, true, func(tx pgx.Tx) (bool, error) {
		err := tx.QueryRow(ctx, `UPDATE ryft_waitlist.entries SET claimed_at=$1
		 WHERE address=(SELECT address FROM ryft_waitlist.entries
		 WHERE confirmed_at IS NOT NULL AND claimed_at IS NULL AND (retry_at IS NULL OR retry_at<=$1)
		 ORDER BY confirmed_at,address LIMIT 1 FOR UPDATE SKIP LOCKED) RETURNING address`, now).Scan(&address)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		return err == nil, err
	})
	if err != nil {
		return "", err
	}
	return address, nil
}

// DispatchWaitlist orders withdrawal and handoff on the recipient row. send
// must be time bounded and return true ONLY on definite non-delivery. Rollback
// leaves the durable claim intact, never eligible for another attempt.
func (s *Store) DispatchWaitlist(ctx context.Context, address string, clock func() time.Time, send func(string, string) bool) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var locale string
		err := tx.QueryRow(ctx, `SELECT locale FROM ryft_waitlist.entries
		 WHERE address=$1 AND claimed_at IS NOT NULL FOR UPDATE`, address).Scan(&locale)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		now := clock() // after acquiring the recipient lock
		if now.Before(WaitlistEnd()) && send(address, locale) {
			_, err = tx.Exec(ctx, `UPDATE ryft_waitlist.entries SET claimed_at=NULL,retry_at=$2 WHERE address=$1`, address, now.Add(time.Hour))
		} else {
			_, err = tx.Exec(ctx, `DELETE FROM ryft_waitlist.entries WHERE address=$1`, address)
		}
		return err
	})
}

// PurgeWaitlist removes expired requests and abandoned (possibly sent) claims.
func (s *Store) PurgeWaitlist(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM ryft_waitlist.entries
	 WHERE $1 OR (confirmed_at IS NULL AND requested_at<=$2) OR claimed_at<=$3`,
		!now.Before(WaitlistEnd()), now.Add(-24*time.Hour), now.Add(-15*time.Minute))
	return err
}
