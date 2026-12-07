package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

func recognitionMonth(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), 1, 0, 0, 0, 0, time.UTC)
}

func recognitionCeilingLimit(now time.Time) error {
	return recognitionLimit(ErrCeiling, now, recognitionMonth(now).AddDate(0, 1, 0))
}

func checkRecognitionCeiling(ctx context.Context, tx pgx.Tx, now time.Time, month string, ceiling, amount int64) error {
	if ceiling <= 0 || amount > ceiling {
		return recognitionCeilingLimit(now)
	}
	var fits bool
	err := tx.QueryRow(ctx, `SELECT cost_micro_usd::numeric + reserved_micro_usd + $3::bigint <= $4::bigint
		FROM model_spend_monthly WHERE purpose=$1 AND month=$2::date`,
		model.AIPurposeMealPhoto, month, amount, ceiling).Scan(&fits)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if !fits {
		return recognitionCeilingLimit(now)
	}
	return nil
}

// The caller holds the account advisory lock. The conditional update serializes
// reservations across all accounts without holding the month lock during egress.
func reserveRecognitionSpend(ctx context.Context, tx pgx.Tx, now time.Time, id uuid.UUID, ceiling, amount int64) error {
	if ceiling <= 0 {
		return recognitionCeilingLimit(now)
	}
	month := recognitionMonth(now).Format(time.DateOnly)
	if _, err := tx.Exec(ctx, `INSERT INTO model_spend_monthly (purpose,month,calls,cost_micro_usd)
		VALUES ($1,$2::date,0,0) ON CONFLICT (purpose,month) DO NOTHING`, model.AIPurposeMealPhoto, month); err != nil {
		return err
	}
	// The numeric comparison also handles a balance near the bigint limit.
	var reserved int64
	err := tx.QueryRow(ctx, `UPDATE model_spend_monthly SET reserved_micro_usd=reserved_micro_usd+$3::bigint
		WHERE purpose=$1 AND month=$2::date AND cost_micro_usd::numeric + reserved_micro_usd + $3::bigint <= $4::bigint
		RETURNING reserved_micro_usd`, model.AIPurposeMealPhoto, month, amount, ceiling).Scan(&reserved)
	if errors.Is(err, pgx.ErrNoRows) {
		return recognitionCeilingLimit(now)
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO model_spend_attempts (id,purpose,month,reserved_micro_usd,state,created_at)
		VALUES ($1,$2,$3::date,$4,'reserved',$5)`, id, model.AIPurposeMealPhoto, month, amount, now)
	return err
}

// Transitions lock the existing attempts first, then the month rows. Bulk
// transitions take month locks in the same order across all UTC months.
const reconcileRecognitionSpend = `,
	totals AS (
		SELECT purpose, month, sum(reserved_micro_usd)::bigint AS reserved,
			coalesce(sum(cost_micro_usd),0)::bigint AS cost, count(cost_micro_usd) AS calls
		FROM changed GROUP BY purpose, month
	), locked_months AS MATERIALIZED (
		SELECT m.purpose, m.month FROM model_spend_monthly m JOIN totals t USING (purpose, month)
		ORDER BY m.purpose, m.month FOR NO KEY UPDATE OF m
	), ledger AS (
		UPDATE model_spend_monthly m SET reserved_micro_usd=m.reserved_micro_usd-t.reserved,
			cost_micro_usd=m.cost_micro_usd+t.cost, calls=m.calls+t.calls
		FROM locked_months l JOIN totals t USING (purpose, month)
		WHERE m.purpose=l.purpose AND m.month=l.month
	)`

func releaseRecognitionSpend(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := tx.Exec(ctx, `WITH changed AS (
		UPDATE model_spend_attempts SET state='released', settled_at=clock_timestamp()
		WHERE id=ANY($1::uuid[]) AND state IN ('reserved','armed')
		RETURNING purpose, month, reserved_micro_usd, cost_micro_usd
	)`+reconcileRecognitionSpend+` SELECT count(*) FROM changed`, ids)
	return err
}

// A larger actual charge is recorded in full and can take spend over the
// ceiling by the difference between the actual charge and the estimate.
func settleRecognitionSpend(ctx context.Context, tx pgx.Tx, id uuid.UUID, cost int64) (bool, error) {
	tag, err := tx.Exec(ctx, `WITH changed AS (
		UPDATE model_spend_attempts SET state='settled', cost_micro_usd=$2, settled_at=clock_timestamp()
		WHERE id=$1 AND state IN ('reserved','armed') RETURNING purpose, month, reserved_micro_usd, cost_micro_usd
	)
	UPDATE model_spend_monthly m SET reserved_micro_usd=m.reserved_micro_usd-c.reserved_micro_usd,
		cost_micro_usd=m.cost_micro_usd+c.cost_micro_usd, calls=m.calls+1
	FROM changed c WHERE m.purpose=c.purpose AND m.month=c.month`, id, cost)
	return tag.RowsAffected() == 1, err
}

func (s *Store) sweepRecognitionSpend(ctx context.Context, now time.Time) (CleanUpResult, error) {
	var out CleanUpResult
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		cutoff := now.Add(-RecognitionBudget - time.Minute)
		err := tx.QueryRow(ctx, `WITH stale AS (
			SELECT id FROM model_spend_attempts
			WHERE (state='armed' AND armed_at<=$1) OR (state='reserved' AND created_at<=$1)
			FOR UPDATE SKIP LOCKED
		), changed AS (
			UPDATE model_spend_attempts a
			SET state=CASE WHEN a.state='armed' THEN 'settled' ELSE 'released' END,
				cost_micro_usd=CASE WHEN a.state='armed' THEN a.reserved_micro_usd END, settled_at=$2
			FROM stale WHERE a.id=stale.id AND a.state IN ('reserved','armed')
			RETURNING a.purpose, a.month, a.reserved_micro_usd, a.cost_micro_usd, a.state
		)`+reconcileRecognitionSpend+`
		SELECT count(*) FILTER (WHERE state='settled'), count(*) FILTER (WHERE state='released') FROM changed`,
			cutoff, now).Scan(&out.SettledAttempts, &out.ReleasedAttempts)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM model_spend_attempts
			WHERE state IN ('settled','released') AND settled_at<=$1`, now.Add(-recognitionRetention))
		out.DeletedAttempts = tag.RowsAffected()
		return err
	})
	if err != nil {
		return CleanUpResult{}, err
	}
	return out, nil
}
