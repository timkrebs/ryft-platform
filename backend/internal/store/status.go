package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

// namesAthleteStatus is the consent list the store's own status reads use (the Nutrition days, the guidance, the
// freeze). A variable so the package's tests can name a version before the January policy does; production never
// sets it.
var namesAthleteStatus = model.NamesAthleteStatus

// ErrAthleteStatusConsentRequired means the current policy grant covers no status write.
var ErrAthleteStatusConsentRequired = errors.New("athlete status consent required")

// A database error can quote a period's status and dates. Keep the cause for
// errors.Is/As (timeouts, deadlocks) and keep it out of the error string.
type statusStoreError struct{ cause error }

func (e statusStoreError) Error() string { return "athlete status store operation failed" }
func (e statusStoreError) Unwrap() error { return e.cause }

func todayRecommendationOn(ctx context.Context, q querier, user uuid.UUID) (bool, error) {
	f, err := scanFlag(q.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1`, model.FlagTodayRecommendation))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && flags.On(f, user), err
}

// TodayRecommendationEnabled evaluates the account's flag. A missing row is off.
func (s *Store) TodayRecommendationEnabled(ctx context.Context, user uuid.UUID) (bool, error) {
	return todayRecommendationOn(ctx, s.pool, user)
}

func statusPeriods(ctx context.Context, q querier, user uuid.UUID, from, to, policyVersion *string) ([]model.StatusPeriod, error) {
	rows, err := q.Query(ctx, `SELECT status, from_date::text, until_date::text, updated_at
		FROM athlete_status_periods WHERE user_id=$1
		AND ($2::date IS NULL OR until_date IS NULL OR until_date >= $2)
		AND ($3::date IS NULL OR from_date <= $3)
		AND ($4::text IS NULL OR $4 = (SELECT policy_version FROM (`+currentConsentSQL+`) AS grant_in_force))
		ORDER BY from_date DESC`, user, from, to, policyVersion)
	if err != nil {
		return nil, statusStoreError{err}
	}
	periods, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.StatusPeriod, error) {
		var p model.StatusPeriod
		err := r.Scan(&p.Status, &p.From, &p.Until, &p.UpdatedAt)
		p.UpdatedAt = p.UpdatedAt.UTC()
		return p, err
	})
	if err != nil {
		return nil, statusStoreError{err}
	}
	return periods, nil
}

// StatusPeriods returns the unclipped periods overlapping [from, to], newest first.
func (s *Store) StatusPeriods(ctx context.Context, user uuid.UUID, from, to string) ([]model.StatusPeriod, error) {
	return statusPeriods(ctx, s.pool, user, &from, &to, nil)
}

// ConsentedStatusPeriods uses the naming policy the caller checked only if it
// is still current in the same database snapshot that reads the periods.
func (s *Store) ConsentedStatusPeriods(ctx context.Context, user uuid.UUID, from, to, policyVersion string) ([]model.StatusPeriod, error) {
	return statusPeriods(ctx, s.pool, user, &from, &to, &policyVersion)
}

// AllStatusPeriods returns every stored period, newest first, regardless of flag or consent.
func (s *Store) AllStatusPeriods(ctx context.Context, user uuid.UUID) ([]model.StatusPeriod, error) {
	return statusPeriods(ctx, s.pool, user, nil, nil, nil)
}

// PutStatus paints a validated range. lockApply serializes it with other status
// writes, consent changes, account deletion and merges. grant is the consent the
// request was admitted under: a status other than normal lands only while that
// same grant row (by its immutable id, sameGrant) is current under the lock and
// its policy names the status (D332). The policy override is for exercising the
// paths before the first policy that names status ships.
func (s *Store) PutStatus(ctx context.Context, user uuid.UUID, grant *model.Consent, put model.StatusPut, today string, policyOverride ...func(string) bool) (model.StatusState, error) {
	var out model.StatusState
	namesStatus := namedUse(s.PrivacyPolicyVersion, namesAthleteStatus)
	if len(policyOverride) != 0 { // the API can supply its serving-policy check
		namesStatus = policyOverride[0]
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		if put.Status != model.StatusNormal {
			consent, err := currentConsent(ctx, tx, user)
			if err != nil {
				return err
			}
			if namesStatus == nil || grant == nil || !sameGrant(consent, grant) || !namesStatus(consent.PolicyVersion) {
				return ErrAthleteStatusConsentRequired
			}
		}
		periods, err := statusPeriods(ctx, tx, user, nil, nil, nil)
		if err != nil {
			return err
		}
		from := today
		if put.From != nil {
			from = *put.From
		}
		if err := paintStatus(ctx, tx, user, put.Status, from, put.Until, periods); err != nil {
			return err
		}
		periods, err = statusPeriods(ctx, tx, user, nil, nil, nil)
		if err == nil {
			out = model.StatusStateOn(periods, today)
		}
		return err
	})
	if err != nil && !errors.Is(err, ErrAthleteStatusConsentRequired) {
		err = statusStoreError{err}
	}
	return out, err
}

// joinStatus extends the paint back through contiguous, same-status periods
// before from (sick since Monday stays one period). Periods arrive newest
// first, so the closest one is visited first. It never extends past until:
// until ends the run (paintStatus drops a same-status remainder after it), so
// "sick until Dec 3" can end an open sick period.
func joinStatus(status, from string, periods []model.StatusPeriod) string {
	for _, p := range periods {
		if p.Status == status && p.From < from && (p.Until == nil || *p.Until >= shiftStatusDay(from, -1)) {
			from = p.From
		}
	}
	return from
}

func shiftStatusDay(day string, days int) string {
	d, _ := time.Parse(time.DateOnly, day) // validated input or a stored date
	return d.AddDate(0, 0, days).Format(time.DateOnly)
}

func paintStatus(ctx context.Context, tx pgx.Tx, user uuid.UUID, status, from string, until *string, periods []model.StatusPeriod) error {
	if status != model.StatusNormal {
		from = joinStatus(status, from, periods)
	}
	// Take this after the account lock so a writer that waited uses the
	// time of its write. Every changed row gets the same timestamp.
	var writtenAt time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&writtenAt); err != nil {
		return err
	}
	batch := &pgx.Batch{}
	for _, p := range periods {
		if (p.Until != nil && *p.Until < from) || (until != nil && p.From > *until) {
			continue
		}
		before := p.From < from
		after := until != nil && (p.Until == nil || *p.Until > *until)
		switch {
		case before && after:
			// Keep both sides of a split, including the original creation time.
			batch.Queue(`INSERT INTO athlete_status_periods (user_id, status, from_date, until_date, created_at, updated_at)
				SELECT user_id, status, $3::date + 1, until_date, created_at, $4::timestamptz
				FROM athlete_status_periods WHERE user_id=$1 AND from_date=$2::date`, user, p.From, until, writtenAt)
			fallthrough
		case before:
			batch.Queue(`UPDATE athlete_status_periods SET until_date=$3::date - 1, updated_at=$4
				WHERE user_id=$1 AND from_date=$2::date`, user, p.From, from, writtenAt)
		case after && p.Status == status:
			// The same status running on past until: until ends it (no remainder).
			batch.Queue(`DELETE FROM athlete_status_periods WHERE user_id=$1 AND from_date=$2::date`, user, p.From)
		case after:
			batch.Queue(`UPDATE athlete_status_periods SET from_date=$3::date + 1, updated_at=$4
				WHERE user_id=$1 AND from_date=$2::date`, user, p.From, until, writtenAt)
		case p.From != from || status == model.StatusNormal:
			batch.Queue(`DELETE FROM athlete_status_periods WHERE user_id=$1 AND from_date=$2::date`, user, p.From)
		}
	}
	if status != model.StatusNormal {
		batch.Queue(`INSERT INTO athlete_status_periods (user_id, status, from_date, until_date, created_at, updated_at)
			VALUES ($1,$2,$3::date,$4::date,$5,$5) ON CONFLICT (user_id, from_date) DO UPDATE
			SET status=EXCLUDED.status, until_date=EXCLUDED.until_date, updated_at=EXCLUDED.updated_at`,
			user, status, from, until, writtenAt)
	}
	if batch.Len() == 0 {
		return nil
	}
	return tx.SendBatch(ctx, batch).Close()
}

const deleteStatusPeriods = `DELETE FROM athlete_status_periods WHERE user_id=$1`

// DeleteStatus erases every period, regardless of flag or consent.
func (s *Store) DeleteStatus(ctx context.Context, user uuid.UUID) error {
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, deleteStatusPeriods, user)
		return err
	})
	if err != nil {
		return statusStoreError{err}
	}
	return nil
}

// sickStatusDays is the set of dates in [from, to] the Nutrition sick mode may
// protect (D332), read in tx's snapshot with the plans it changes: the flag on,
// a current grant whose policy namesStatus accepts, and a sick period covering
// the date. A nil namesStatus is the status-independent read (the freeze, the
// evaluation, the calibration): no date.
func sickStatusDays(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string, namesStatus func(string) bool) (map[string]bool, error) {
	if namesStatus == nil {
		return nil, nil
	}
	on, err := todayRecommendationOn(ctx, tx, user)
	if err != nil || !on {
		return nil, err
	}
	consent, err := currentConsent(ctx, tx, user)
	if err != nil || consent == nil || !namesStatus(consent.PolicyVersion) {
		return nil, err
	}
	periods, err := statusPeriods(ctx, tx, user, &from, &to, nil)
	if err != nil {
		return nil, err
	}
	days := map[string]bool{}
	for _, p := range periods {
		if p.Status != model.StatusSick {
			continue
		}
		last := to
		if p.Until != nil && *p.Until < to {
			last = *p.Until
		}
		for day := max(p.From, from); day <= last; day = shiftStatusDay(day, 1) {
			days[day] = true
		}
	}
	return days, nil
}
