package store

import (
	"context"
	"encoding/json"
	"errors"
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
	ErrAgeBusy             = errors.New("RYFT Age writer busy")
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
	Weeks     []AgeWeekRow
	Oldest    time.Time
	Prune     bool
	Manual    AgeWeight
	HealthKit AgeWeight
}

// AgeRead describes the account and consent admitted by the route.
type AgeRead struct {
	User                       uuid.UUID
	BirthYear                  int
	End                        time.Time
	Location                   *time.Location
	NamesAge, NamesProfileBody func(string) bool
	HasZoneModel               func(string) bool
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
		var birth *int
		if err := tx.QueryRow(ctx, `SELECT birth_year FROM users WHERE id=$1`, in.User).Scan(&birth); err != nil {
			return err
		}
		// The route admitted this birth year for the window's end (D336); the snapshot holds the same rule.
		if birth == nil || *birth != in.BirthYear || !model.RyftAgeAdult(in.End.Year(), *birth) {
			return ErrAgeBirthYearChanged
		}
		out.Profile.BirthYear = *birth
		if err := readAgeWeeks(ctx, tx, in.User, keepFrom, last, &out); err != nil {
			return err
		}
		from := out.Oldest.AddDate(0, 0, 1-ryftage.WindowDays)
		if err := readAgeDays(ctx, tx, in, from, out.Days); err != nil {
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
	rows, err := tx.Query(ctx, `SELECT week_end::text, window_from::text, status, chronological_age, age, delta,
		interval_low, interval_high, confidence, valid_weeks, components, model_version, inputs_digest, computed_at
		FROM ryft_age_weeks WHERE user_id=$1 AND week_end BETWEEN $2::date AND $3::date
		ORDER BY week_end DESC LIMIT 52`, user, from.Format(time.DateOnly), to.Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var w AgeWeekRow
		var low, high *float64
		var parts []byte
		if err := rows.Scan(&w.WeekEnd, &w.WindowFrom, &w.Status, &w.ChronologicalAge, &w.Age, &w.Delta,
			&low, &high, &w.Confidence, &w.ValidWeeks, &parts, &w.ModelVersion, &w.Digest, &w.ComputedAt); err != nil {
			return err
		}
		if err := json.Unmarshal(parts, &w.Components); err != nil {
			return err
		}
		if len(w.Components) != 6 {
			return errors.New("invalid RYFT Age components")
		}
		if low != nil && high != nil {
			w.Interval = &model.RyftAgeInterval{Low: *low, High: *high, Level: 90}
		}
		w.FloorApplied = float64(w.ChronologicalAge)+w.Delta < 18
		w.ComputedAt = w.ComputedAt.UTC()
		end, err := time.Parse(time.DateOnly, w.WeekEnd)
		if err != nil {
			return err
		}
		if end.Before(out.Oldest) {
			out.Oldest = end
		}
		out.Weeks = append(out.Weeks, w)
	}
	return rows.Err()
}

func readAgeDays(ctx context.Context, tx pgx.Tx, in AgeRead, from time.Time, days map[string]ryftage.Day) error {
	rows, err := tx.Query(ctx, `SELECT day::text, COALESCE(steps,0), rhr, sleep_actual_min, sleep_start, sleep_end,
		model_version, (details->>'heart_zone_minutes')::int, COALESCE((details->>'hr_minutes_awake')::int,0),
		COALESCE((details->>'hr_minutes')::int,0)
		FROM daily_scores WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date`,
		in.User, from.Format(time.DateOnly), in.End.Format(time.DateOnly))
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var version *string
		var d ryftage.Day
		var minutes *int
		var start, end *time.Time
		if err := rows.Scan(&key, &d.Steps, &d.RestingHR, &minutes, &start, &end,
			&version, &d.ZoneMinutes, &d.AwakeHR, &d.AllHR); err != nil {
			return err
		}
		// A day key is read only from a row of the heart-zone model on a day that passes the adult rule: a key that
		// the writer and the sweep should have dropped is never counted (D336).
		if day, err := time.Parse(time.DateOnly, key); err != nil || !model.RyftAgeAdult(day.Year(), in.BirthYear) ||
			version == nil || !in.HasZoneModel(*version) {
			d.ZoneMinutes, d.AwakeHR = nil, 0
		}
		if minutes != nil && *minutes > 0 && start != nil && end != nil && end.After(*start) {
			_, offset := start.Add(end.Sub(*start) / 2).In(in.Location).Zone()
			d.Night = &ryftage.Night{Minutes: *minutes, Start: start.UTC(), End: end.UTC(), OffsetSec: offset}
		}
		days[key] = d
	}
	return rows.Err()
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

// AgeWrite contains the due weeks, deletions and the grant admitting the save.
type AgeWrite struct {
	User      uuid.UUID
	Grant     *model.Consent
	BirthYear int
	NamesAge  func(string) bool
	Weeks     []AgeWeekRow
	Delete    []string
	KeepFrom  string
}

// SaveRyftAgeWeeks is the write-on-read transaction (D336, D100).
func (s *Store) SaveRyftAgeWeeks(ctx context.Context, in AgeWrite) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
			return err
		}
		current, err := consentUnderLock(ctx, tx, in.User)
		if err != nil {
			return err
		}
		if current == nil || !in.NamesAge(current.PolicyVersion) || !sameGrant(current, in.Grant) {
			return ErrAgeConsentChanged
		}
		var birth *int
		if err := tx.QueryRow(ctx, `SELECT birth_year FROM users WHERE id=$1`, in.User).Scan(&birth); err != nil {
			return err
		}
		if birth == nil || *birth != in.BirthYear {
			return ErrAgeBirthYearChanged
		}
		for _, row := range in.Weeks {
			// The rule holds for every stored week (the CHECK at 18 is only the legal floor under it).
			if end, err := time.Parse(time.DateOnly, row.WeekEnd); err != nil || !model.RyftAgeAdult(end.Year(), in.BirthYear) {
				continue
			}
			if err := upsertAgeWeek(ctx, tx, in.User, row); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, deleteRyftAgeWeeks+` AND (week_end < $2::date OR week_end = ANY($3::text[]::date[]))`,
			in.User, in.KeepFrom, in.Delete)
		return err
	})
	var pgErr *pgconn.PgError
	switch {
	case err == nil, errors.Is(err, ErrAgeConsentChanged), errors.Is(err, ErrAgeBirthYearChanged):
		return err
	case errors.As(err, &pgErr) && pgErr.Code == "55P03":
		return ErrAgeBusy
	default:
		return ageStoreError{err}
	}
}

func upsertAgeWeek(ctx context.Context, tx pgx.Tx, user uuid.UUID, row AgeWeekRow) error {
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
	_, err = tx.Exec(ctx, `INSERT INTO ryft_age_weeks AS w
		(user_id, week_end, window_from, status, chronological_age, age, delta, interval_low, interval_high,
		confidence, valid_weeks, components, model_version, inputs_digest, computed_at)
		VALUES ($1,$2::date,$3::date,$4,$5,$6,$7,$8,$9,$10,$11,$12::jsonb,$13,$14,$15)
		ON CONFLICT (user_id, week_end) DO UPDATE SET
		window_from=EXCLUDED.window_from, status=EXCLUDED.status, chronological_age=EXCLUDED.chronological_age,
		age=EXCLUDED.age, delta=EXCLUDED.delta, interval_low=EXCLUDED.interval_low, interval_high=EXCLUDED.interval_high,
		confidence=EXCLUDED.confidence, valid_weeks=EXCLUDED.valid_weeks, components=EXCLUDED.components,
		model_version=EXCLUDED.model_version, inputs_digest=EXCLUDED.inputs_digest, computed_at=EXCLUDED.computed_at
		WHERE w.inputs_digest IS DISTINCT FROM EXCLUDED.inputs_digest OR w.model_version IS DISTINCT FROM EXCLUDED.model_version`,
		user, row.WeekEnd, row.WindowFrom, row.Status, row.ChronologicalAge, row.Age, row.Delta, low, high,
		row.Confidence, row.ValidWeeks, string(parts), row.ModelVersion, row.Digest, row.ComputedAt)
	return err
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
// fields D336 treats as "a change erases". Comparable by value.
type ageProfile struct {
	sex    string
	weight float64
	birth  int
	has    [3]bool // sex, weight, birth year set
}

func ageProfileOf(ctx context.Context, q querier, user uuid.UUID) (ageProfile, error) {
	var sex *string
	var weight *float64
	var birth *int
	if err := q.QueryRow(ctx, `SELECT sex, weight_manual_kg::double precision, birth_year FROM users WHERE id=$1`, user).
		Scan(&sex, &weight, &birth); err != nil {
		return ageProfile{}, err
	}
	var p ageProfile
	if sex != nil {
		p.sex, p.has[0] = *sex, true
	}
	if weight != nil {
		p.weight, p.has[1] = *weight, true
	}
	if birth != nil {
		p.birth, p.has[2] = *birth, true
	}
	return p, nil
}

// eraseAgeAfterProfileChange is UpdateUserAt's part of D336, inside its transaction under lockApply: a change of
// sex, weight or birth year deletes all of the account's weekly rows (they are rebuilt on the next read, and a
// cleared value must not survive in them), and a birth year change also strips the day keys of every day the new
// year fails (all of them when it is cleared).
func eraseAgeAfterProfileChange(ctx context.Context, tx pgx.Tx, user uuid.UUID, before, after ageProfile) error {
	if before == after {
		return nil
	}
	if _, err := tx.Exec(ctx, deleteRyftAgeWeeks, user); err != nil {
		return ageStoreError{err}
	}
	if before.has[2] == after.has[2] && before.birth == after.birth {
		return nil
	}
	query, args := stripHeartZoneAllDays, []any{user}
	if after.has[2] {
		query = `UPDATE daily_scores SET ` + stripHeartZoneKeys + ` WHERE user_id=$1 AND ` + hasHeartZoneKeysSQL +
			` AND ` + failsAdultRuleSQL
		args = append(args, after.birth, model.RyftAgeAdultYears)
	}
	if _, err := tx.Exec(ctx, query, args...); err != nil {
		return ageStoreError{err}
	}
	return nil
}

// SweepRyftAgeWeeks is the api tick's step (D336): it deletes the weekly rows and strips the day keys that the
// account's current consent or birth year no longer admits.
func (s *Store) SweepRyftAgeWeeks(ctx context.Context) error {
	return s.sweepRyftAgeWeeks(ctx, model.RyftAgePolicyVersions())
}

// sweepRyftAgeWeeks takes the versions that name RYFT Age from the caller (no second list in SQL). Two idempotent
// statements: an account without a current grant to one of them, or without a birth year, keeps neither weeks nor
// day keys, and a week or day whose year fails model.RyftAgeAdult goes whatever the consent.
func (s *Store) sweepRyftAgeWeeks(ctx context.Context, namingVersions []string) error {
	if namingVersions == nil {
		namingVersions = []string{} // nil would go as NULL
	}
	consent := func(user string) string {
		return `NOT EXISTS (SELECT 1 FROM (` + strings.Replace(currentConsentSQL, "$1", user, 1) + `) c
			WHERE c.policy_version = ANY($1::text[]))`
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM ryft_age_weeks w USING users u
		WHERE u.id=w.user_id AND (u.birth_year IS NULL
		  OR extract(year FROM w.week_end)::int - u.birth_year < $2::int
		  OR `+consent("w.user_id")+`)`, namingVersions, model.RyftAgeAdultYears); err != nil {
		return ageStoreError{err}
	}
	if _, err := s.pool.Exec(ctx, `UPDATE daily_scores d SET `+stripHeartZoneKeys+` FROM users u
		WHERE u.id=d.user_id AND d.`+hasHeartZoneKeysSQL+`
		  AND (u.birth_year IS NULL
		  OR extract(year FROM d.day)::int - u.birth_year < $2::int
		  OR `+consent("d.user_id")+`)`, namingVersions, model.RyftAgeAdultYears); err != nil {
		return ageStoreError{err}
	}
	return nil
}
