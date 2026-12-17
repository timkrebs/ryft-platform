package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/ryftage"
)

const deleteRyftAgeWeeks = `DELETE FROM ryft_age_weeks WHERE user_id=$1`

// Reasons the RYFT Age writer can skip a save while serving the response.
var (
	ErrAgeConsentChanged   = errors.New("RYFT Age consent changed")
	ErrAgeBirthYearChanged = errors.New("RYFT Age birth year changed")
	ErrAgeProfileChanged   = errors.New("RYFT Age profile changed") // profile values or the age revision changed after the snapshot
	ErrAgeBusy             = errors.New("RYFT Age writer busy")

	// ErrAgeNotAdult: under the lock, the account's current birth year fails the adult rule for the window's end.
	ErrAgeNotAdult = errors.New("RYFT Age not available for the birth year")
)

// RyftAgeEnabled evaluates the account’s age.enabled flag.
func (s *Store) RyftAgeEnabled(ctx context.Context, user uuid.UUID) (bool, error) {
	f, err := scanFlag(s.pool.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1`, model.FlagRyftAge))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, ageStoreError{err}
	}
	return flags.On(f, user), nil
}

// AgeWeekRow is the unrounded history value and its input digest.
type AgeWeekRow struct {
	model.RyftAgeWeek
	Digest []byte
}

// AgeWeight is a candidate weight and its measurement time.
type AgeWeight struct {
	KG *float64
	At time.Time
}

// AgeSnapshot contains the gated inputs and current history from one transaction.
type AgeSnapshot struct {
	ryftage.Inputs
	Weeks []AgeWeekRow
	// Unrescored holds the dates (YYYY-MM-DD) of day rows scored before ryftage.FirstZoneModel: their zone, resting
	// HR and sleep inputs are not admitted (D339), so a window holding one is not yet the window a rescore leaves.
	Unrescored map[string]bool
	Oldest     time.Time
	Prune      bool
	Manual     AgeWeight
	HealthKit  AgeWeight
	// Basis is the sex, weight and birth year the snapshot was read with. The save hands it back and compares it
	// under lockApply, so a PATCH between the two is not undone by a write of weeks computed before it (D336).
	Basis AgeProfile
	// Rebuild reports that users.age_rebuild_from was set when the snapshot was read: Oldest then reaches back to it
	// (at most to the 52-week keep range), and the save that writes the rebuilt weeks clears it (AgeWrite.ClearRebuild).
	Rebuild bool
}

// WindowRescored reports whether no day of the 91-day window ending on week is an unrescored row.
func (s AgeSnapshot) WindowRescored(week time.Time) bool {
	for i := range ryftage.WindowDays {
		if s.Unrescored[week.AddDate(0, 0, -i).Format(time.DateOnly)] {
			return false
		}
	}
	return true
}

// AgeRead describes the account and consent admitted by the route.
type AgeRead struct {
	User                       uuid.UUID
	BirthYear                  int
	End                        time.Time
	Location                   *time.Location
	NamesAge, NamesProfileBody func(string) bool
	// HasZoneModel identifies the model floor for heart-zone keys and input provenance (D339).
	HasZoneModel func(string) bool
}

// ReadRyftAge reads the gated inputs from a single snapshot (D336).
func (s *Store) ReadRyftAge(ctx context.Context, in AgeRead) (AgeSnapshot, error) {
	out := AgeSnapshot{Inputs: ryftage.Inputs{Days: make(map[string]ryftage.Day)}}
	last := ryftage.ClosedWeek(in.End)
	keepFrom := last.AddDate(0, 0, -7*(ryftage.HistoryWeeks-1))
	out.Oldest = last.AddDate(0, 0, -7*(ryftage.BackfillWeeks-1))
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		grant, err := currentConsent(ctx, tx, in.User)
		if err != nil {
			return err
		}
		if grant == nil || !in.NamesAge(grant.PolicyVersion) {
			return ErrAgeConsentChanged
		}
		basis, err := ageProfileOf(ctx, tx, in.User)
		if err != nil {
			return err
		}
		// The route admitted this birth year for the window's end (D336); the snapshot holds the same rule.
		if !basis.has[2] || basis.birth != in.BirthYear || !model.RyftAgeAdult(in.End.Year(), basis.birth) {
			return ErrAgeBirthYearChanged
		}
		out.Basis = basis
		out.Profile.BirthYear = basis.birth
		if err := readAgeWeeks(ctx, tx, in.User, keepFrom, last, &out); err != nil {
			return err
		}
		if err := readAgeRebuildFrom(ctx, tx, in.User, keepFrom, &out); err != nil {
			return err
		}
		from := out.Oldest.AddDate(0, 0, 1-ryftage.WindowDays)
		if err := readAgeDays(ctx, tx, in, from, &out); err != nil {
			return err
		}
		checkIn, err := recoveryOn(ctx, tx, in.User)
		if err != nil {
			return err
		}
		if checkIn {
			if err := readAgeCheckins(ctx, tx, in, from, out.Days); err != nil {
				return err
			}
		}
		if in.NamesProfileBody(grant.PolicyVersion) {
			out.Profile.BodyConsent = true
			if err := readAgeFitness(ctx, tx, in, from, &out); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return AgeSnapshot{}, ageStoreError{err}
	}
	return out, nil
}

func readAgeWeeks(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to time.Time, out *AgeSnapshot) error {
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM ryft_age_weeks WHERE user_id=$1 AND week_end<$2::date)`,
		user, from.Format(time.DateOnly)).Scan(&out.Prune); err != nil {
		return err
	}
	weeks, err := queryAgeWeeks(ctx, tx, user, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return err
	}
	for _, w := range weeks {
		end, err := time.Parse(time.DateOnly, w.WeekEnd)
		if err != nil {
			return err
		}
		if end.Before(out.Oldest) {
			out.Oldest = end
		}
	}
	out.Weeks = weeks
	return nil
}

// readAgeRebuildFrom extends the snapshot's range back to the oldest week a check-in delete erased and no save has
// rebuilt yet (users.age_rebuild_from): without it a run of stored weeks ends the range at its oldest row and the
// erased ones are never evaluated again. The range stays inside the keep range, which is all the save keeps.
func readAgeRebuildFrom(ctx context.Context, tx pgx.Tx, user uuid.UUID, keepFrom time.Time, out *AgeSnapshot) error {
	var from *string
	if err := tx.QueryRow(ctx, `SELECT age_rebuild_from::text FROM users WHERE id=$1`, user).Scan(&from); err != nil {
		return err
	}
	if from == nil {
		return nil
	}
	out.Rebuild = true
	day, err := time.Parse(time.DateOnly, *from)
	if err != nil {
		return err
	}
	if day.Before(keepFrom) {
		day = keepFrom
	}
	if day.Before(out.Oldest) {
		out.Oldest = day
	}
	return nil
}

// queryAgeWeeks reads the stored weeks in [from, to] (dates), newest first, at most 52.
func queryAgeWeeks(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string) ([]AgeWeekRow, error) {
	rows, err := tx.Query(ctx, `SELECT week_end::text, window_from::text, status, chronological_age, age, delta,
		interval_low, interval_high, confidence, valid_weeks, components, model_version, inputs_digest, computed_at
		FROM ryft_age_weeks WHERE user_id=$1 AND week_end BETWEEN $2::date AND $3::date
		ORDER BY week_end DESC LIMIT 52`, user, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	weeks := []AgeWeekRow{}
	for rows.Next() {
		var w AgeWeekRow
		var low, high *float64
		var parts []byte
		if err := rows.Scan(&w.WeekEnd, &w.WindowFrom, &w.Status, &w.ChronologicalAge, &w.Age, &w.Delta,
			&low, &high, &w.Confidence, &w.ValidWeeks, &parts, &w.ModelVersion, &w.Digest, &w.ComputedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(parts, &w.Components); err != nil {
			return nil, err
		}
		if len(w.Components) != 6 {
			return nil, errors.New("invalid RYFT Age components")
		}
		if low != nil && high != nil {
			w.Interval = &model.RyftAgeInterval{Low: *low, High: *high, Level: 90}
		}
		w.FloorApplied = float64(w.ChronologicalAge)+w.Delta < 18
		w.ComputedAt = w.ComputedAt.UTC()
		weeks = append(weeks, w)
	}
	return weeks, rows.Err()
}

func readAgeDays(ctx context.Context, tx pgx.Tx, in AgeRead, from time.Time, out *AgeSnapshot) error {
	rows, err := tx.Query(ctx, `SELECT day::text, COALESCE(steps,0), rhr, sleep_actual_min, (details->>'sleep_in_bed_union_min')::int, sleep_start, sleep_end,
		model_version, details @> '{"rhr_carried":true}'::jsonb, details @> '{"sleep_in_bed_only":true}'::jsonb,
		(details->>'heart_zone_minutes')::int, COALESCE((details->>'hr_minutes_awake')::int,0),
		COALESCE((details->>'hr_minutes')::int,0)
		FROM daily_scores WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date`,
		in.User, from.Format(time.DateOnly), in.End.Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var row ageDayRow
		if err := rows.Scan(&row.key, &row.day.Steps, &row.day.RestingHR, &row.minutes, &row.inBedUnion, &row.start, &row.end,
			&row.version, &row.rhrCarried, &row.sleepInBedOnly, &row.day.ZoneMinutes, &row.day.AwakeHR, &row.day.AllHR); err != nil {
			return err
		}
		if row.version == nil || !in.HasZoneModel(*row.version) {
			if out.Unrescored == nil {
				out.Unrescored = map[string]bool{}
			}
			out.Unrescored[row.key] = true
		}
		out.Days[row.key] = admitAgeDay(row, in)
	}
	return rows.Err()
}

type ageDayRow struct {
	key                        string
	version                    *string
	day                        ryftage.Day
	minutes, inBedUnion        *int
	start, end                 *time.Time
	rhrCarried, sleepInBedOnly bool
}

// admitAgeDay reads the inputs whose provenance model 2026.12.1 established (D339).
func admitAgeDay(row ageDayRow, in AgeRead) ryftage.Day {
	d := row.day
	if row.version == nil || !in.HasZoneModel(*row.version) {
		d.RestingHR, d.ZoneMinutes, d.AwakeHR = nil, nil, 0
		return d
	}
	// The writer and sweep enforce the same adult rule for each day's heart-zone keys (D336).
	if day, err := time.Parse(time.DateOnly, row.key); err != nil || !model.RyftAgeAdult(day.Year(), in.BirthYear) {
		d.ZoneMinutes, d.AwakeHR = nil, 0
	}
	if row.rhrCarried || (d.RestingHR != nil && *d.RestingHR <= 0) {
		d.RestingHR = nil
	}
	minutes := row.minutes
	if row.sleepInBedOnly {
		// in_bed_min sums overlapping same-source segments (720 for a 420-minute night); the writer stores the union
		// of the night's in-bed intervals next to the marker. Without it the night is not a device night (a check-in
		// may still fill it).
		minutes = row.inBedUnion
	}
	if minutes != nil && *minutes > 0 && row.start != nil && row.end != nil && row.end.After(*row.start) {
		_, offset := row.start.Add(row.end.Sub(*row.start) / 2).In(in.Location).Zone()
		d.Night = &ryftage.Night{
			Minutes: *minutes, Start: row.start.UTC(), End: row.end.UTC(), OffsetSec: offset, InBedOnly: row.sleepInBedOnly,
		}
	}
	return d
}

func readAgeCheckins(ctx context.Context, tx pgx.Tx, in AgeRead, from time.Time, days map[string]ryftage.Day) error {
	rows, err := tx.Query(ctx, `SELECT wake_date::text, sleep_duration_min, bedtime, wake_time, tz_offset_sec
		FROM recovery_checkins WHERE user_id=$1 AND wake_date BETWEEN $2::date AND $3::date`,
		in.User, from.Format(time.DateOnly), in.End.Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		n := ryftage.Night{CheckIn: true}
		if err := rows.Scan(&key, &n.Minutes, &n.Start, &n.End, &n.OffsetSec); err != nil {
			return err
		}
		if d, ok := days[key]; ok && d.Night == nil {
			n.Start, n.End = n.Start.UTC(), n.End.UTC()
			d.Night = &n
			days[key] = d
		}
	}
	return rows.Err()
}

func readAgeFitness(ctx context.Context, tx pgx.Tx, in AgeRead, from time.Time, out *AgeSnapshot) error {
	var at *time.Time
	err := tx.QueryRow(ctx, `SELECT COALESCE(sex,''), weight_manual_kg::double precision, weight_manual_at FROM users WHERE id=$1`,
		in.User).Scan(&out.Profile.Sex, &out.Manual.KG, &at)
	if err != nil {
		return err
	}
	if at != nil {
		out.Manual.At = at.UTC()
	}
	on, err := fitnessTypesOn(ctx, tx, in.User)
	if err != nil {
		return err
	}
	if on {
		out.HealthKit.KG, out.HealthKit.At, err = healthKitWeighIn(ctx, tx, in.User)
		if err != nil {
			return err
		}
	}
	rows, err := tx.Query(ctx, `SELECT DISTINCT ON (date_trunc('week', start_at AT TIME ZONE $4::text))
		(start_at AT TIME ZONE $4::text)::date::text, start_at, value
		FROM samples WHERE user_id=$1 AND type='vo2max' AND value BETWEEN 10 AND 100
		  AND start_at >= ($2::date::timestamp AT TIME ZONE $4::text)
		  AND start_at < ($3::date::timestamp AT TIME ZONE $4::text)
		ORDER BY date_trunc('week', start_at AT TIME ZONE $4::text), start_at DESC, value DESC`,
		in.User, from.Format(time.DateOnly), in.End.AddDate(0, 0, 1).Format(time.DateOnly), in.Location.String())
	if err != nil {
		return err
	}
	out.VO2, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (ryftage.Reading, error) {
		var v ryftage.Reading
		err := r.Scan(&v.Day, &v.At, &v.Value)
		v.At = v.At.UTC()
		return v, err
	})
	return err
}

// AgeWrite contains the due weeks, deletions and the grant admitting the save. Basis is AgeSnapshot.Basis of the
// read the weeks were computed from; the zero value matches no account that has a birth year. End is the window's
// end (the year of the adult rule), Through the newest closed week (the history's end), Prune AgeSnapshot.Prune.
type AgeWrite struct {
	User      uuid.UUID
	Grant     *model.Consent
	BirthYear int
	Basis     AgeProfile
	NamesAge  func(string) bool
	Weeks     []AgeWeekRow
	Delete    []string
	KeepFrom  string
	Through   string
	End       time.Time
	Prune     bool
	// ClearRebuild is AgeSnapshot.Rebuild: the save clears users.age_rebuild_from in its transaction, after the
	// revision check. Every writer of the date advances age_rev, so a save that passes the check clears the date its
	// read saw. A save of a read that saw none writes nothing here.
	ClearRebuild bool
	// ReadAt is when the read computed its weeks (each row's computed_at). A second try deletes a week in Delete only
	// when the stored row is not newer; zero leaves the delete unguarded.
	ReadAt time.Time
}

// ageLockWait is how long one save transaction waits for lockApply (its lock_timeout) before it gives up as busy.
const ageLockWait = 500 * time.Millisecond

// errAgeLockWait marks a save that lost its wait for lockApply. Only that wait is busy: a lock timeout later in the
// transaction (a table lock on the week writes) is a store error that reaches ryft_errors and Sentry.
var errAgeLockWait = fmt.Errorf("%w: apply lock wait", ErrAgeBusy)

// SaveRyftAgeWeeks is the write-on-read transaction (D336, D100). The route runs it before every answer that holds
// a health value, also when no week is due. Under lockApply it rechecks the grant, the adult rule with the current
// birth year and the profile the weeks were computed from; then it sends every upsert and the delete in one round
// trip (only when there is something to write), so the lock is not held across one trip per week, and reads the
// history back in the same transaction: the route answers with committed weeks only. On any error the route sends
// no health value: a withdrawal or a birth-year correction may have committed during its read (Codex round 1, #293).
//
// A save that loses its lock wait (a sync's apply holds the lock for one page, 2026-12-17) tries once more after a
// pause drawn from [0, ageLockWait), when ctx leaves room for the pause and a second full lock wait; else it is
// ErrAgeBusy at once, never a timeout. The second try is a new transaction that runs every recheck again under the
// lock, so a withdrawal, a birth-year correction or a PATCH that commits during the pause refuses it as it would the
// first; the upserts are idempotent (D100). It also never overwrites a newer read: during the pause another read can
// save the same weeks from inputs a sync committed meanwhile, so the second try rewrites or deletes a stored week only
// when that row's computed_at is not after this read's (Codex round 1, #427).
func (s *Store) SaveRyftAgeWeeks(ctx context.Context, in AgeWrite) ([]AgeWeekRow, error) {
	history, err := s.saveRyftAgeWeeks(ctx, in, false)
	if !errors.Is(err, errAgeLockWait) {
		return history, err
	}
	pause := s.ageRetryPause()
	if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < pause+ageLockWait {
		return nil, ErrAgeBusy
	}
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return nil, ageStoreError{ctx.Err()} // the server stopped: "canceled", not busy
	case <-timer.C:
	}
	return s.saveRyftAgeWeeks(ctx, in, true)
}

func (s *Store) ageRetryPause() time.Duration {
	if s.agePause != nil {
		return s.agePause()
	}
	return rand.N(ageLockWait) //nolint:gosec // spread, not secrecy
}

// saveRyftAgeWeeks is one try of SaveRyftAgeWeeks; retry guards every rewrite and delete of a week by its computed_at.
func (s *Store) saveRyftAgeWeeks(ctx context.Context, in AgeWrite, retry bool) ([]AgeWeekRow, error) {
	batch := &pgx.Batch{}
	for _, row := range in.Weeks {
		// The rule holds for every stored week (the CHECK at 18 is only the legal floor under it).
		if end, err := time.Parse(time.DateOnly, row.WeekEnd); err != nil || !model.RyftAgeAdult(end.Year(), in.BirthYear) {
			continue
		}
		if err := queueAgeWeek(batch, in.User, row, retry); err != nil {
			return nil, ageStoreError{err}
		}
	}
	if in.Prune || len(in.Weeks) > 0 || len(in.Delete) > 0 {
		if retry && !in.ReadAt.IsZero() {
			batch.Queue(deleteRyftAgeWeeks+` AND (week_end < $2::date
				OR (week_end = ANY($3::text[]::date[]) AND computed_at <= $4::timestamptz))`,
				in.User, in.KeepFrom, in.Delete, in.ReadAt)
		} else {
			batch.Queue(deleteRyftAgeWeeks+` AND (week_end < $2::date OR week_end = ANY($3::text[]::date[]))`,
				in.User, in.KeepFrom, in.Delete)
		}
	}
	if in.ClearRebuild {
		batch.Queue(`UPDATE users SET age_rebuild_from = NULL WHERE id=$1`, in.User)
	}
	var history []AgeWeekRow
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, fmt.Sprintf(`SET LOCAL lock_timeout = '%dms'`, ageLockWait.Milliseconds())); err != nil {
			return err
		}
		// consentUnderLock's two steps, so that only the wait for lockApply is busy (Codex round 2, #427).
		_, err := tx.Exec(ctx, lockApply, in.User)
		if pgErr := (*pgconn.PgError)(nil); errors.As(err, &pgErr) && pgErr.Code == "55P03" {
			return errAgeLockWait
		}
		if err != nil {
			return err
		}
		current, err := currentConsent(ctx, tx, in.User)
		if err != nil {
			return err
		}
		if current == nil || !in.NamesAge(current.PolicyVersion) || !sameGrant(current, in.Grant) {
			return ErrAgeConsentChanged
		}
		// Sex and weight are read under the lock with the birth year: a PATCH that changed one of them after the
		// snapshot erased the weeks, and these must not be written back over it (S-S1). The profile carries
		// users.age_rev, which every erasing PATCH advances: PATCHes that restore the profile the snapshot saw still
		// refuse it (D348).
		now, err := ageProfileOf(ctx, tx, in.User)
		if err != nil {
			return err
		}
		if !now.has[2] || !model.RyftAgeAdult(in.End.Year(), now.birth) {
			return ErrAgeNotAdult
		}
		if now.birth != in.BirthYear {
			return ErrAgeBirthYearChanged
		}
		if now != in.Basis {
			return ErrAgeProfileChanged
		}
		if batch.Len() > 0 {
			if err := tx.SendBatch(ctx, batch).Close(); err != nil {
				return err
			}
		}
		weeks, err := queryAgeWeeks(ctx, tx, in.User, in.KeepFrom, in.Through)
		if err != nil {
			return err
		}
		// The writer and the sweep keep the rule for every stored week; a row that fails it is never shown.
		history = slices.DeleteFunc(weeks, func(w AgeWeekRow) bool {
			end, err := time.Parse(time.DateOnly, w.WeekEnd)
			return err != nil || !model.RyftAgeAdult(end.Year(), now.birth)
		})
		return nil
	})
	switch {
	case err == nil:
		return history, nil
	case errors.Is(err, ErrAgeConsentChanged), errors.Is(err, ErrAgeNotAdult), errors.Is(err, ErrAgeBirthYearChanged),
		errors.Is(err, ErrAgeProfileChanged), errors.Is(err, errAgeLockWait):
		return nil, err
	default:
		return nil, ageStoreError{err}
	}
}

// queueAgeWeek queues the idempotent upsert of one week. A conflicting row is rewritten only when the model, the
// day inputs (the digest) or the components differ: the components hold the fitness part, which derives from the
// profile and which the digest does not cover (D336). newerWins (a second try) also leaves a row computed after this
// one alone.
func queueAgeWeek(b *pgx.Batch, user uuid.UUID, row AgeWeekRow, newerWins bool) error {
	if len(row.Components) != 6 {
		return errors.New("invalid RYFT Age components")
	}
	parts, err := json.Marshal(row.Components)
	if err != nil {
		return err
	}
	var low, high *float64
	if row.Interval != nil {
		low, high = &row.Interval.Low, &row.Interval.High
	}
	changed := `(w.inputs_digest IS DISTINCT FROM EXCLUDED.inputs_digest OR w.model_version IS DISTINCT FROM EXCLUDED.model_version
		   OR w.components IS DISTINCT FROM EXCLUDED.components)`
	if newerWins {
		changed += ` AND w.computed_at <= EXCLUDED.computed_at`
	}
	b.Queue(`INSERT INTO ryft_age_weeks AS w
		(user_id, week_end, window_from, status, chronological_age, age, delta, interval_low, interval_high,
		confidence, valid_weeks, components, model_version, inputs_digest, computed_at)
		VALUES ($1,$2::date,$3::date,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13,$14,$15)
		ON CONFLICT (user_id, week_end) DO UPDATE SET
		window_from=EXCLUDED.window_from, status=EXCLUDED.status, chronological_age=EXCLUDED.chronological_age,
		age=EXCLUDED.age, delta=EXCLUDED.delta, interval_low=EXCLUDED.interval_low, interval_high=EXCLUDED.interval_high,
		confidence=EXCLUDED.confidence, valid_weeks=EXCLUDED.valid_weeks, components=EXCLUDED.components,
		model_version=EXCLUDED.model_version, inputs_digest=EXCLUDED.inputs_digest, computed_at=EXCLUDED.computed_at
		WHERE `+changed,
		user, row.WeekEnd, row.WindowFrom, row.Status, row.ChronologicalAge, row.Age, row.Delta, low, high,
		row.Confidence, row.ValidWeeks, string(parts), row.ModelVersion, row.Digest, row.ComputedAt)
	return nil
}

// The two per-day keys of D334, which D336 keeps only for a consenting adult. stripHeartZoneKeys is the update's
// assignment, hasHeartZoneKeysSQL its filter (so a strip that finds nothing writes nothing, and a repeat is a no-op).
const (
	stripHeartZoneKeys    = `details = details - 'heart_zone_minutes' - 'hr_minutes_awake'`
	hasHeartZoneKeysSQL   = `details ?| array['heart_zone_minutes','hr_minutes_awake']`
	stripHeartZoneAllDays = `UPDATE daily_scores SET ` + stripHeartZoneKeys + ` WHERE user_id=$1 AND ` + hasHeartZoneKeysSQL
	// The day's year fails the adult rule (model.RyftAgeAdult, passed as $3: no second copy of the number in SQL).
	failsAdultRuleSQL = `extract(year FROM day)::int - $2::int < $3::int`
)

// eraseRyftAge deletes the account's weekly rows and strips both day keys from every one of its days: a withdrawal
// (D336). The caller holds lockApply. Idempotent. The error carries no value.
func eraseRyftAge(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	if _, err := tx.Exec(ctx, deleteRyftAgeWeeks, user); err != nil {
		return ageStoreError{err}
	}
	if _, err := tx.Exec(ctx, stripHeartZoneAllDays, user); err != nil {
		return ageStoreError{err}
	}
	return nil
}

// ageProfile is what the RYFT Age weeks and day keys derive from beyond the days themselves: the three profile
// fields D336 treats as "a change erases", and the manual weight's measured_at (weightAt, Unix µs, 0 without one): it
// decides whether the manual or the HealthKit weight is current, so a same-value manual entry that overtakes a
// different HealthKit weight changes the weight the weeks use (Codex round 1, #293). rev is users.age_rev, which every
// erasing PATCH advances (D348): a series of PATCHes can end on the tuple a read saw, never on its revision.
// Comparable by value.
type ageProfile struct {
	sex      string
	weight   float64
	weightAt int64
	birth    int
	has      [3]bool // sex, weight, birth year set
	rev      int64
}

// AgeProfile is ageProfile for the route, which only carries it from a read to the save (opaque outside the package).
type AgeProfile = ageProfile

func ageProfileOf(ctx context.Context, q querier, user uuid.UUID) (ageProfile, error) {
	var sex *string
	var weight *float64
	var weightAt *time.Time
	var birth *int
	var p ageProfile
	if err := q.QueryRow(ctx, `SELECT sex, weight_manual_kg::double precision, weight_manual_at, birth_year, age_rev
		FROM users WHERE id=$1`, user).Scan(&sex, &weight, &weightAt, &birth, &p.rev); err != nil {
		return ageProfile{}, err
	}
	if sex != nil {
		p.sex, p.has[0] = *sex, true
	}
	if weight != nil {
		p.weight, p.has[1] = *weight, true
	}
	if weightAt != nil {
		p.weightAt = weightAt.UnixMicro()
	}
	if birth != nil {
		p.birth, p.has[2] = *birth, true
	}
	return p, nil
}

// eraseAgeWeeksForCheckin deletes the stored weeks whose window holds the wake date (the window endpoints stored by
// ryftage.Week), advances age_rev and records the oldest erased week in users.age_rebuild_from, in one statement
// under lockApply, shared with the weekly writer (D351). The next read rebuilds from that week even when a long run
// of newer weeks is stored: its range would otherwise end at the oldest surviving row. LEAST ignores a NULL, so an
// earlier date stays, and a delete that erased nothing leaves the date as it is.
func eraseAgeWeeksForCheckin(ctx context.Context, tx pgx.Tx, user uuid.UUID, wakeDate string) error {
	if _, err := tx.Exec(ctx, `WITH gone AS (
			DELETE FROM ryft_age_weeks WHERE user_id=$1 AND $2::date BETWEEN window_from AND week_end RETURNING week_end)
		UPDATE users SET age_rev = age_rev + 1, age_rebuild_from = LEAST(age_rebuild_from, (SELECT min(week_end) FROM gone))
		WHERE id=$1`, user, wakeDate); err != nil {
		return ageStoreError{err}
	}
	return nil
}

// A snapshot from before an erasure must not save even if the profile fields match.
func advanceAgeRevision(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	if _, err := tx.Exec(ctx, `UPDATE users SET age_rev = age_rev + 1 WHERE id=$1`, user); err != nil {
		return ageStoreError{err}
	}
	return nil
}

// eraseAgeAfterProfileChange is UpdateUserAt's part of D336, inside its transaction under lockApply: a change of
// sex, weight or birth year deletes all of the account's weekly rows (they are rebuilt on the next read, and a
// cleared sex or weight must not survive in them), and a birth year change also strips the day keys of every day the
// new year fails. A birth year cannot be cleared (PATCH /v1/me has no null for it: model.UserPatch.BirthYear is a
// plain pointer), so it is set in both profiles whenever it differs.
func eraseAgeAfterProfileChange(ctx context.Context, tx pgx.Tx, user uuid.UUID, before, after ageProfile) error {
	changed, err := ageInputsChanged(ctx, tx, user, before, after)
	if err != nil {
		return ageStoreError{err}
	}
	if !changed {
		return nil
	}
	if _, err := tx.Exec(ctx, deleteRyftAgeWeeks, user); err != nil {
		return ageStoreError{err}
	}
	// A read from before this erase must not save (D348): its profile may come back, its revision does not.
	if err := advanceAgeRevision(ctx, tx, user); err != nil {
		return err
	}
	if before.has[2] == after.has[2] && before.birth == after.birth {
		return nil
	}
	if !after.has[2] {
		// Unreachable today. Were a clear ever added, nothing may be kept without a birth year.
		return eraseRyftAge(ctx, tx, user)
	}
	if _, err := tx.Exec(ctx, `UPDATE daily_scores SET `+stripHeartZoneKeys+` WHERE user_id=$1 AND `+hasHeartZoneKeysSQL+
		` AND `+failsAdultRuleSQL, user, after.birth, model.RyftAgeAdultYears); err != nil {
		return ageStoreError{err}
	}
	return nil
}

// ageInputsChanged is the one rule for "a change" in D336 (D348): the sex, the birth year or the weight the weeks use
// differs after the PATCH. For the weight that is the reading GET /v1/age picks (cmd/api ageWeight with
// scoring.CurrentWeighIn: the newest of the manual entry and, with sync.fitness_types on as in readAgeFitness, the
// newest HealthKit weigh-in, manual on a tie), to the tenth, before and after, against the same HealthKit reading. A
// set, a new value or a new time of the manual entry erases only when that weight changes, so a re-entry keeps the
// weeks (comparing the profiles alone erased them, 52 kept and 12 rebuilt, on every re-entry). A clear of a manual
// entry always erases, whatever weight remains: a week saved before the PATCH may hold values derived from the
// cleared entry (the VO₂max components' expected value, which the operator export reads) though the fallback weight
// now matches, and deleting the input deletes what was derived from it (the architect's narrow review of #303).
// A HealthKit or flag change without a PATCH is the digest's case, not an erase.
func ageInputsChanged(ctx context.Context, tx pgx.Tx, user uuid.UUID, before, after ageProfile) (bool, error) {
	if before.has[0] != after.has[0] || before.sex != after.sex || before.has[2] != after.has[2] || before.birth != after.birth {
		return true, nil
	}
	if before.has[1] && !after.has[1] {
		return true, nil
	}
	if before.has[1] == after.has[1] && before.weight == after.weight && before.weightAt == after.weightAt {
		return false, nil
	}
	var healthKit *ageWeighIn
	on, err := fitnessTypesOn(ctx, tx, user)
	if err != nil {
		return false, err
	}
	if on {
		kg, at, err := healthKitWeighIn(ctx, tx, user)
		if err != nil {
			return false, err
		}
		if kg != nil {
			healthKit = &ageWeighIn{kg: *kg, at: at.UnixMicro()}
		}
	}
	return usedWeightTenths(before, healthKit) != usedWeightTenths(after, healthKit), nil
}

// ageWeighIn is one reading for usedWeightTenths: kg and its measured_at in Unix µs.
type ageWeighIn struct {
	kg float64
	at int64
}

// usedWeightTenths is the weight RYFT Age uses in tenths of a kilogram, or -1 without one. It mirrors cmd/api
// ageWeight (a manual entry counts only with its time) and scoring.CurrentWeighIn with scoring.RoundWeightKG, which
// store cannot import (scoring's tests import store).
func usedWeightTenths(p ageProfile, healthKit *ageWeighIn) float64 {
	var manual *ageWeighIn
	if p.has[1] && p.weightAt != 0 {
		manual = &ageWeighIn{kg: p.weight, at: p.weightAt}
	}
	current := manual
	if current == nil || healthKit != nil && healthKit.at > current.at {
		current = healthKit
	}
	if current == nil {
		return -1
	}
	return math.Round(current.kg * 10)
}

// SweepRyftAgeWeeks is the api tick's step (D336): it deletes the weekly rows and strips the day keys that the
// account's current consent or birth year no longer admits, and those computed before its last withdrawal.
func (s *Store) SweepRyftAgeWeeks(ctx context.Context) error {
	return s.sweepRyftAgeWeeks(ctx, model.RyftAgePolicyVersions(), ageSweepBatch)
}

// ageSweepBatch bounds the accounts one tick sweeps; a swept account no longer matches, so the next tick takes the
// next ones.
const ageSweepBatch = 100

// ageCutoffSQL is the first date the account u (a row of users in the enclosing query) may no longer keep RYFT Age
// data for: 'infinity' when it may keep none (no birth year, or a current consent that does not name RYFT Age: names
// is the text[] parameter), else the first day of the year in which the account is certainly 18, which is the rule
// model.RyftAgeAdult (year − birth year ≥ years, the int parameter) written as a date. Weeks and days before it go.
func ageCutoffSQL(names, years string) string {
	return `CASE WHEN u.birth_year IS NULL OR NOT EXISTS (SELECT 1 FROM (` + strings.Replace(currentConsentSQL, "$1", "u.id", 1) + `) c
		WHERE c.policy_version = ANY(` + names + `::text[]))
		THEN 'infinity'::date ELSE make_date(u.birth_year + ` + years + `::int, 1, 1) END`
}

// ageWithdrawnSQL is the time of the most recent withdrawal of the account u (a row of users in the enclosing query),
// NULL without one. A withdrawal recorded by a revision before #293 (a rollback) revoked the grant and erased nothing;
// after a re-grant the cutoff alone admits those weeks and day keys again. So every week and every day key computed
// before the last withdrawal goes, whatever the current grant (Codex round 2, #293): a withdrawal on this revision
// leaves none behind, and every write after it stores a later computed_at (daily_scores: the upsert's now(), under
// lockApply, after the grant it admits the keys under; ryft_age_weeks: the api's clock when it computed the week, so
// a skew can only drop a row early, and the next read rebuilds it).
const ageWithdrawnSQL = `(SELECT max(c.revoked_at) FROM public.consents c WHERE c.user_id=u.id AND c.kind='health_processing')`

// ageLimitsSQL selects, for the account u, its cutoff (ageCutoffSQL) and its last withdrawal (ageWithdrawnSQL).
func ageLimitsSQL(names, years string) string {
	return `SELECT ` + ageCutoffSQL(names, years) + ` AS cutoff, ` + ageWithdrawnSQL + ` AS withdrawn`
}

var (
	// The accounts that still hold something their cutoff or their last withdrawal refuses ($1 the naming versions,
	// $2 the years, $3 the limit). The accounts come from users first; each probe is a range of that one account's
	// primary key (week_end, day), so a tick reads the accounts' own rows only.
	ageSweepSelect = `SELECT u.id FROM public.users u
		CROSS JOIN LATERAL (` + ageLimitsSQL("$1", "$2") + `) k
		WHERE EXISTS (SELECT 1 FROM ryft_age_weeks w WHERE w.user_id=u.id AND (w.week_end < k.cutoff OR w.computed_at < k.withdrawn))
		   OR EXISTS (SELECT 1 FROM daily_scores d WHERE d.user_id=u.id AND d.` + hasHeartZoneKeysSQL + `
		              AND (d.day < k.cutoff OR d.computed_at < k.withdrawn))
		ORDER BY u.id LIMIT $3`
	// The per-account statements ($1 the account, $2 the naming versions, $3 the years) read the account's limits
	// again in their own snapshot, so a grant, a withdrawal or a PATCH since the select is honoured.
	ageSweepWeeks = `DELETE FROM ryft_age_weeks w USING (` + ageLimitsSQL("$2", "$3") + ` FROM public.users u WHERE u.id=$1) k
		WHERE w.user_id=$1 AND (w.week_end < k.cutoff OR w.computed_at < k.withdrawn)`
	ageSweepDays = `UPDATE daily_scores d SET ` + stripHeartZoneKeys + `
		FROM (` + ageLimitsSQL("$2", "$3") + ` FROM public.users u WHERE u.id=$1) k
		WHERE d.user_id=$1 AND d.` + hasHeartZoneKeysSQL + ` AND (d.day < k.cutoff OR d.computed_at < k.withdrawn)`
)

// sweepRyftAgeWeeks takes the versions that name RYFT Age from the caller (no second list in SQL). It selects up to
// limit accounts that hold weeks or day keys their cutoff refuses, then deletes and strips per account (one round
// trip, one transaction each). Idempotent: a swept account no longer matches. An account that fails does not stop the
// others (the first error is returned after all of them); ctx's deadline does, and says so: the accounts left are
// the next tick's.
func (s *Store) sweepRyftAgeWeeks(ctx context.Context, namingVersions []string, limit int) error {
	if namingVersions == nil {
		namingVersions = []string{} // nil would go as NULL
	}
	rows, err := s.pool.Query(ctx, ageSweepSelect, namingVersions, model.RyftAgeAdultYears, limit)
	if err != nil {
		return ageSweepError(ctx, err)
	}
	accounts, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return ageSweepError(ctx, err)
	}
	// One account that fails (a lock, a row a statement refuses) must not keep the others' data past its cutoff:
	// every selected account is tried, the first failure is returned at the end and the tick step still fails. A
	// deadline ends the loop, since every later account would fail with it.
	var first error
	for _, id := range accounts {
		batch := &pgx.Batch{}
		batch.Queue(ageSweepWeeks, id, namingVersions, model.RyftAgeAdultYears)
		batch.Queue(ageSweepDays, id, namingVersions, model.RyftAgeAdultYears)
		if err := s.pool.SendBatch(ctx, batch).Close(); err != nil {
			err = ageSweepError(ctx, err)
			if ctx.Err() != nil {
				return err
			}
			if first == nil {
				first = err
			}
		}
	}
	return first
}

// ageSweepError is a sweep failure without its cause's text (it can hold values): the fixed store error, or, when
// the step's deadline ended it, a line that says so.
func ageSweepError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return fmt.Errorf("the RYFT Age sweep ran out of time, the next tick goes on: %w", ctx.Err())
	}
	return ageStoreError{err}
}
