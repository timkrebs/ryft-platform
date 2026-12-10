package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition/score"
)

// D354 admits only versions that captured complete bedtime exposures by construction.
// Review this list when bumping N2RVersion so unverified versions never tune.
var verifiedN2RExposureVersions = []string{"1.2.0"}

// morningN2R reads the wake date's biometrics against the seven days before it. Only wake's year, month and day
// count, and every date inside is a civil date (UTC midnight), never an instant in the account's zone: a skipped
// local midnight (America/Santiago, 2026-09-06) puts that date's midnight on the day before (D375, F5).
func morningN2R(ctx context.Context, tx pgx.Tx, user uuid.UUID, wake time.Time, loc *time.Location, asOf time.Time) (*model.N2RBiometrics, error) {
	key := wake.Format(time.DateOnly)
	rows, err := tx.Query(ctx, `SELECT calendar.day::date::text,
		coalesce(native.rmssd,CASE WHEN d.hrv_metric='rmssd' THEN d.hrv_ms END),
		coalesce(native.rhr,d.rhr)
		FROM generate_series($2::date-7,$2::date,interval '1 day') calendar(day)
		LEFT JOIN daily_scores d ON d.user_id=$1 AND d.day=calendar.day::date AND (d.sleep_end IS NULL OR d.sleep_end<=$3)
		LEFT JOIN LATERAL (SELECT
			(array_agg(n.rmssd_ms ORDER BY n.wake_at DESC,n.provider) FILTER(WHERE n.rmssd_ms IS NOT NULL))[1] AS rmssd,
			(array_agg(n.rhr ORDER BY n.wake_at DESC,n.provider) FILTER(WHERE n.rhr IS NOT NULL))[1] AS rhr
			FROM nutrition.wearable_nights n WHERE n.user_id=$1 AND n.wake_at >= (calendar.day::date::timestamp AT TIME ZONE $4)
			AND n.wake_at < ((calendar.day::date+1)::timestamp AT TIME ZONE $4) AND n.wake_at<=$3) native ON true
		WHERE d.day IS NOT NULL OR native.rmssd IS NOT NULL OR native.rhr IS NOT NULL ORDER BY calendar.day`, user, key, asOf, loc.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var today *score.Overnight
	var prior []score.Overnight
	for rows.Next() {
		var date string
		var row score.Overnight
		if err := rows.Scan(&date, &row.RMSSDms, &row.RHR); err != nil {
			return nil, err
		}
		row.Date = civilDay(date)
		if date == key {
			today = &row
		} else {
			prior = append(prior, row)
		}
	}
	if err := rows.Err(); err != nil || today == nil {
		return nil, err
	}
	v := score.MorningBaseline(*today, prior)
	return &v, nil
}

type dueNight struct {
	UserID uuid.UUID
	Date   string
}

// RefreshN2RNights persists a bounded pass through eligible wake days on the API tick.
func (s *Store) RefreshN2RNights(ctx context.Context, now time.Time, policy string, enabled func(uuid.UUID) bool) error {
	const pageSize, maxProcessed = 50, 25
	after := dueNight{Date: "1900-01-01"}
	var result error
	for count := 0; count < maxProcessed; {
		rows, err := s.pool.Query(ctx, `SELECT account_id,wake_date::text FROM nutrition.n2r_due($1,$2,$3,$4::date,$5)`, now, policy, after.UserID, after.Date, pageSize)
		if err != nil {
			return errors.Join(result, err)
		}
		due, err := pgx.CollectRows(rows, pgx.RowToStructByPos[dueNight])
		if err != nil {
			return errors.Join(result, err)
		}
		for _, night := range due {
			if !enabled(night.UserID) {
				continue
			}
			if _, err := s.refreshN2RNight(ctx, night, now, policy); err != nil {
				result = errors.Join(result, err)
			}
			count++
			if ctx.Err() != nil || count >= maxProcessed {
				return errors.Join(result, ctx.Err())
			}
		}
		if len(due) < pageSize {
			return result
		}
		after = due[len(due)-1]
	}
	return result
}

// RecomputeN2RNights rebuilds the account's last days of local time, oldest first, in ONE transaction. It locks the
// Nutrition rollout row through commit and skips excluded accounts. It resets the calibrated half-life, its
// watermark, and pairs in the rebuild window or with unverified provenance, then refreshes each daily-score
// wake date with tuning. Verified pairs outside the window can still tune within the lookback (D354).
// The account's apply lock (lockApply, the one GrantConsent and RevokeConsent take) is the first statement and is
// held to the commit, so no grant or withdrawal commits between the consent gate and the last night: a grant of a
// newer policy inserts a consents row that the FOR SHARE on the selected one does not conflict with (D375). The
// profile row stays locked until the commit (readN2RProfile locks it): the live tick, which locks the same row,
// waits and then sees the finished account, and a failure rolls the whole account back for a rerun, which gives
// the same result (D347). A night that finds the consent or the profile gone anyway is an error, not a skip: the
// rebuild commits all of its nights or none.
// Within the rollout, enrolled indicates an existing profile and eligible indicates current consent to policy.
func (s *Store) RecomputeN2RNights(ctx context.Context, user uuid.UUID, days int, now time.Time, policy string) (nights int, enrolled, eligible bool, err error) {
	err = s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		nights = 0
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		enabled, err := lockNutritionRollout(ctx, tx, user)
		if err != nil || !enabled {
			return err
		}
		var zone string
		err = tx.QueryRow(ctx, `SELECT u.tz FROM users u
			JOIN nutrition.n2r_profiles p ON p.user_id=u.id WHERE u.id=$1`, user).Scan(&zone)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		enrolled = true
		eligible, err = coachingConsent(ctx, tx, user, policy)
		if err != nil || !eligible {
			return err
		}
		loc, err := time.LoadLocation(zone)
		if err != nil {
			return err
		}
		today := now.In(loc)
		firstDate, lastDate := today.AddDate(0, 0, 1-days).Format(time.DateOnly), today.Format(time.DateOnly)
		if err := resetN2RCalibration(ctx, tx, user, firstDate, lastDate); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT day::text FROM daily_scores
			WHERE user_id=$1 AND day BETWEEN $2::date AND $3::date ORDER BY day`, user, firstDate, lastDate)
		if err != nil {
			return err
		}
		dates, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, date := range dates {
			written, err := refreshN2RNightTx(ctx, tx, dueNight{UserID: user, Date: date}, now, policy, true)
			if err != nil {
				return err
			}
			if written {
				nights++
			}
		}
		return nil
	})
	if err != nil {
		nights = 0 // rolled back
	}
	return nights, enrolled, eligible, err
}

// resetN2RCalibration returns the half-life, the watermark and their version stamp to the prior while
// preserving verified evidence outside the rebuild window (D354).
func resetN2RCalibration(ctx context.Context, tx pgx.Tx, user uuid.UUID, firstDate, lastDate string) error {
	if _, err := tx.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=NULL,last_calibrated_day=NULL,
		calibration_version=NULL,calibration_verified_through=NULL WHERE user_id=$1`, user); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE nutrition.daily_biometric_baselines SET caffeine_calibration_mg=NULL
		WHERE user_id=$1 AND caffeine_calibration_mg IS NOT NULL
		AND (wake_date BETWEEN $2::date AND $3::date OR
			(n2r_score_breakdown->>'version' = ANY($4::text[])) IS NOT TRUE)`,
		user, firstDate, lastDate, verifiedN2RExposureVersions)
	return err
}

// keptN2RHalfLife is the half-life a saved night contributes to its refresh (0: take the account's current N2R
// calibration, which is the verified one or the prior). Only a night of a verified version keeps its snapshot on
// live refresh (D346, D375): a 1.1.0 snapshot may come from pairs that were partial subtotals, and unversioned and
// 1.0.0 nights may hold the retired coaching half-life. A rebuild relearns every night (D347).
func keptN2RHalfLife(saved float64, version *string, rebuild bool) float64 {
	if rebuild || version == nil || !slices.Contains(verifiedN2RExposureVersions, *version) {
		return 0
	}
	return saved
}

func (s *Store) refreshN2RNight(ctx context.Context, night dueNight, now time.Time, policy string) (bool, error) {
	var written bool
	err := s.nutritionTx(ctx, night.UserID, pgx.TxOptions{}, func(tx pgx.Tx) (err error) {
		written, err = refreshN2RNightTx(ctx, tx, night, now, policy, false)
		return err
	})
	return written && err == nil, err
}

// errN2RRebuildLost is a rebuild night that finds the account's consent or profile gone after the rebuild's own
// gate passed. The live tick skips such a night; a rebuild must not commit half an account and report success.
var errN2RRebuildLost = errors.New("n2r rebuild: consent or profile gone mid-run, rolled back")

// refreshN2RNightTx writes one night inside the caller's transaction. rebuild says the caller relearns the
// calibration from scratch (the recompute): saved half-lives are not kept, and a lost consent or profile is an error
// (RecomputeN2RNights holds the account's apply lock, so it cannot happen there without a bug or a delete).
func refreshN2RNightTx(ctx context.Context, tx pgx.Tx, night dueNight, now time.Time, policy string, rebuild bool) (bool, error) {
	user := night.UserID
	consented, err := coachingConsent(ctx, tx, user, policy)
	if err != nil || !consented && !rebuild {
		return false, err
	}
	if !consented {
		return false, errN2RRebuildLost
	}
	p, err := readN2RProfile(ctx, tx, user, true)
	if err != nil {
		return false, err
	}
	if p == nil {
		if rebuild {
			return false, errN2RRebuildLost
		}
		return false, nil
	}
	// Wake and intake are civil dates, not instants in the account's zone (D375): where the zone skips midnight
	// (America/Santiago, 2026-09-06) the date's midnight is an hour into the day before.
	wake := civilDay(night.Date)
	b, err := morningN2R(ctx, tx, user, wake, p.Location, now)
	if err != nil || b == nil {
		return false, err
	}
	intake := addCivilDays(night.Date, -1)
	// The stored night (its score, breakdown and the caffeine tuning from it) is computed without a check-in's
	// bedtime or a rating, whatever the flag says: it must not outlive the kill switch (D293). Wearable nights
	// have a measured bedtime anyway.
	h, err := readN2RHistoryWith(ctx, tx, user, *p, intake, intake, now, false, policy)
	if err != nil {
		return false, err
	}
	input := h.input(intake, true)
	var savedHalf float64
	var savedVersion *string
	err = tx.QueryRow(ctx, `SELECT effective_caffeine_half_life_h,n2r_score_breakdown->>'version'
		FROM nutrition.daily_biometric_baselines
		WHERE user_id=$1 AND wake_date=$2::date`, user, night.Date).Scan(&savedHalf, &savedVersion)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	if savedHalf = keptN2RHalfLife(savedHalf, savedVersion, rebuild); savedHalf > 0 {
		input.CalibratedHalfH = savedHalf
	}
	n2r := score.N2R(input)
	// The breakdown also records where the caffeine window opened (caffeine_window_from: the previous night's bedtime,
	// or null when it opened at the start of the intake date). Readers unmarshal into model.N2RScore and drop it; it
	// is the night's lower boundary for the neighbour check below.
	var floor *time.Time
	if input.Bedtime != nil {
		_, floor = h.caffeineFloor(n2rCalendar{loc: h.Profile.Location, served: h.served}, intake, *input.Bedtime)
	}
	breakdown, err := json.Marshal(struct {
		model.N2RScore
		CaffeineFrom *time.Time `json:"caffeine_window_from"`
	}{n2r, floor})
	if err != nil {
		return false, err
	}
	// Use a fixed five-hour exposure scale across nights and settings changes for every account (D346). The value
	// saved for calibration is that residual only when every logged item has a known caffeine amount (H2).
	input.CalibratedHalfH = 0
	input.Profile.CaffeineHalfH = nil
	// The exposure and its completeness check use the same bedtime meals (D354).
	exposure := score.CaffeineCalibrationMg(score.N2R(input), input.BedtimeMeals())
	// A rebuild stamps its nights with the job's time, not the transaction's start: coaching reads a night only when
	// processed_at <= asOf (readCoachNights), so the rebuild's later nights must see the ones it rewrote before them.
	var processed *time.Time
	if rebuild {
		processed = &now
	}
	_, err = tx.Exec(ctx, `INSERT INTO nutrition.daily_biometric_baselines AS baseline
		(user_id,wake_date,ln_rmssd_7d_mean,ln_rmssd_7d_sd,ln_rmssd_7d_cv,swc,ln_rmssd_delta,rhr_delta,change,
		alcohol_g_kg,caffeine_bed_mg,caffeine_calibration_mg,late_meal_penalty,n2r_score,effective_caffeine_half_life_h,n2r_score_breakdown,
		processed_at)
		VALUES ($1,$2::date,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16::jsonb,coalesce($17::timestamptz,now()))
		ON CONFLICT (user_id,wake_date) DO UPDATE SET ln_rmssd_7d_mean=excluded.ln_rmssd_7d_mean,
		ln_rmssd_7d_sd=excluded.ln_rmssd_7d_sd,ln_rmssd_7d_cv=excluded.ln_rmssd_7d_cv,
		swc=excluded.swc,ln_rmssd_delta=excluded.ln_rmssd_delta,rhr_delta=excluded.rhr_delta,change=excluded.change,
		alcohol_g_kg=excluded.alcohol_g_kg,caffeine_bed_mg=excluded.caffeine_bed_mg,caffeine_calibration_mg=excluded.caffeine_calibration_mg,
		late_meal_penalty=excluded.late_meal_penalty,n2r_score=excluded.n2r_score,
		effective_caffeine_half_life_h=excluded.effective_caffeine_half_life_h,n2r_score_breakdown=excluded.n2r_score_breakdown,processed_at=excluded.processed_at`,
		user, night.Date, b.RMSSDMean, b.RMSSDSD, b.RMSSDCV, b.SWC, b.RMSSDDelta, b.RHRDelta, b.Change,
		n2r.AlcoholGKG, n2r.CaffeineBedMg, exposure, n2r.LateMealPenalty, n2r.Score, n2r.CaffeineHalfH, string(breakdown), processed)
	if err != nil {
		return false, err
	}
	// Adjacent nights share a boundary: this night's window opens at the previous night's bedtime and closes at its
	// own. A bedtime measured after one side was saved moves that boundary, and only the rewritten side follows it, so
	// one coffee could sit in two verified nights (a late backfill, with the earlier night out of the tick's two
	// dates). Before any tuning, a neighbour whose saved boundary disagrees with this night's loses its verified
	// exposure (its score stays): the earlier one when its saved bedtime is not this window's floor, the later one
	// when its saved floor is not this night's bedtime. Every write that has a window checks both sides, so verified
	// neighbours always agree; a rebuild re-derives both (D375). A night without any bedtime has no window: it claims
	// no meal and has no exposure, so it leaves its neighbours alone (and is checked again once it has a bedtime).
	if input.Bedtime != nil {
		if _, err := tx.Exec(ctx, `UPDATE nutrition.daily_biometric_baselines SET caffeine_calibration_mg=NULL
			WHERE user_id=$1 AND caffeine_calibration_mg IS NOT NULL AND (
				wake_date=$2::date-1 AND (n2r_score_breakdown->>'bedtime')::timestamptz IS DISTINCT FROM $3::timestamptz OR
				wake_date=$2::date+1 AND (n2r_score_breakdown->>'caffeine_window_from')::timestamptz IS DISTINCT FROM $4::timestamptz)`,
			user, night.Date, floor, input.Bedtime); err != nil {
			return false, err
		}
	}
	if p.LastCalibratedDay != nil && p.LastCalibratedDay.Format(time.DateOnly) >= night.Date {
		return true, nil
	}
	if exposure == nil || b.RMSSDDelta == nil && b.RHRDelta == nil {
		return true, nil
	}
	return true, tuneN2R(ctx, tx, user, *p, wake)
}

// tuneN2R learns from the verified pairs of the 30 days through the wake date and stamps what it writes with the
// current N2R version (D375). Only wake's year, month and day count: callers pass a civil date (civilDay).
func tuneN2R(ctx context.Context, tx pgx.Tx, user uuid.UUID, p n2rProfile, wake time.Time) error {
	date := wake.Format(time.DateOnly)
	wake = civilDay(date)
	// Only verified exposures enter the tuning window (D354).
	rows, err := tx.Query(ctx, `SELECT wake_date::text,caffeine_calibration_mg,ln_rmssd_delta,swc,rhr_delta
		FROM nutrition.daily_biometric_baselines WHERE user_id=$1 AND wake_date BETWEEN $2::date-29 AND $2::date
		AND caffeine_calibration_mg IS NOT NULL AND n2r_score_breakdown->>'version' = ANY($3::text[])
		ORDER BY wake_date`, user, date, verifiedN2RExposureVersions)
	if err != nil {
		return err
	}
	pairs, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (score.CaffeinePair, error) {
		var pair score.CaffeinePair
		var day string
		err := r.Scan(&day, &pair.CaffeineMg, &pair.RMSSDDelta, &pair.SWC, &pair.RHRDelta)
		pair.WakeDate = civilDay(day)
		return pair, err
	})
	if err != nil {
		return err
	}
	base := score.DefaultCaffeineHalfH
	if p.CaffeineHalfH != nil {
		base = *p.CaffeineHalfH
	}
	current := max(base, p.Calibrated)
	calibrated := score.CalibrateCaffeine(wake, current, pairs)
	var raised *float64
	if calibrated > base && calibrated <= 7.5 {
		raised = &calibrated
	}
	_, err = tx.Exec(ctx, `UPDATE nutrition.n2r_profiles SET calibrated_half_life_h=$2,last_calibrated_day=$3::date,calibration_version=$4,
		calibration_verified_through=$3::date WHERE user_id=$1`, user, raised, date, score.N2RVersion)
	if err != nil {
		return fmt.Errorf("persist N2R calibration: %w", err)
	}
	return nil
}

func n2rSleepLatency(ctx context.Context, tx pgx.Tx, user uuid.UUID, wakeDate string, asOf time.Time) (*float64, error) {
	var delta *float64
	err := tx.QueryRow(ctx, `SELECT (
		SELECT extract(epoch FROM (d.sleep_start-min(x.start_at)))/60
		FROM sleep_segments x WHERE x.user_id=$1 AND x.stage='inbed'
		AND x.start_at BETWEEN d.sleep_start-interval '2 hours' AND d.sleep_start AND x.end_at >= d.sleep_start)
		FROM daily_scores d WHERE d.user_id=$1 AND d.day=$2::date AND d.sleep_actual_min>0 AND d.sleep_end<=$3`, user, wakeDate, asOf).Scan(&delta)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return delta, err
}
