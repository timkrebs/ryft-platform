package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// CleanUpResult counts recognition records reconciled, erased or reduced to tombstones.
type CleanUpResult struct {
	ExpiredDrafts, ClearedAdmissions, DeletedAdmissions, DeletedQuota int64
	SettledAttempts, ReleasedAttempts, DeletedAttempts, RepairedUsage int64
}

// CleanUpRecognition reconciles abandoned spend and erases expired content.
// Reconcile first in a separate transaction: a delay erasing personal records
// should not hold the monthly ledger or prevent recovery of a charge.
func (s *Store) CleanUpRecognition(ctx context.Context, now time.Time) (CleanUpResult, error) {
	out, spendErr := s.sweepRecognitionSpend(ctx, now)
	repaired, repairErr := s.repairRecognitionUsage(ctx)
	out.RepairedUsage = repaired
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		cutoff := now.Add(-recognitionRetention)
		// Take the admission row before its draft, as replay and store do.
		// Keep the receipt and admission together while accounting is pending,
		// including when an earlier cleanup phase fails or skips a lock.
		tag, err := tx.Exec(ctx, `WITH prunable AS MATERIALIZED (
			SELECT a.id FROM nutrition_recognition_admissions a
			WHERE a.id IN (
				SELECT id FROM nutrition_recognition_drafts WHERE created_at<=$1
				UNION ALL SELECT id FROM nutrition_recognition_admissions WHERE NOT drafted AND admitted_at<=$1
			) AND (a.admitted_at<=$1 OR a.drafted)
			AND (a.usage_recorded OR NOT EXISTS (
				SELECT 1 FROM model_spend_attempts s WHERE s.id=a.attempt_id AND s.state IN ('reserved','armed','settled')
			))
			ORDER BY a.id FOR UPDATE OF a SKIP LOCKED
		)
		DELETE FROM nutrition_recognition_admissions a USING prunable p WHERE a.id=p.id`, cutoff)
		if err != nil {
			return err
		}
		out.DeletedAdmissions = tag.RowsAffected()
		tag, err = tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET market=NULL, `+clearRecognitionEchoes+
			` WHERE admitted_at<=$1 AND num_nonnulls(input_method, consumed_at, timezone, meal_type, language, market)>0`,
			now.Add(-recognitionLifetime))
		if err != nil {
			return err
		}
		out.ClearedAdmissions = tag.RowsAffected()
		tag, err = tx.Exec(ctx, `UPDATE nutrition_recognition_drafts SET state='expired', `+clearRecognitionDraft+
			` WHERE expires_at<=$1 AND state IN `+recognitionOpenStates, now)
		if err != nil {
			return err
		}
		out.ExpiredDrafts = tag.RowsAffected()
		tag, err = tx.Exec(ctx, `DELETE FROM nutrition_recognition_quota WHERE day<$1::date`, now.UTC().AddDate(0, 0, -2).Format(time.DateOnly))
		if err != nil {
			return err
		}
		out.DeletedQuota = tag.RowsAffected()
		tag, err = tx.Exec(ctx, `WITH prunable AS MATERIALIZED (
			SELECT s.id FROM model_spend_attempts s
			WHERE s.purpose='meal_photo' AND s.state IN ('settled','released') AND s.settled_at<=$1
			AND (s.state='released' OR NOT EXISTS (
				SELECT 1 FROM nutrition_recognition_admissions a WHERE a.attempt_id=s.id AND NOT a.usage_recorded
			))
			ORDER BY s.id FOR UPDATE OF s SKIP LOCKED
		)
		DELETE FROM model_spend_attempts s USING prunable p WHERE s.id=p.id`, cutoff)
		out.DeletedAttempts = tag.RowsAffected()
		return err
	})
	// D399: each retention delete commits independently of recognition work and
	// avoids holding memory locks while waiting for shared rate rows.
	_, memoryErr := s.pool.Exec(ctx, `WITH expired AS MATERIALIZED (
		SELECT user_id,label,language FROM nutrition_recognition_memory
		WHERE last_chosen_at <= ($1::timestamptz AT TIME ZONE 'UTC' - interval '12 months') AT TIME ZONE 'UTC'
		FOR UPDATE SKIP LOCKED
	)
	DELETE FROM nutrition_recognition_memory m USING expired e
	WHERE m.user_id=e.user_id AND m.label=e.label AND m.language=e.language`, now)
	ratesErr := s.finalizeRecognitionRates(ctx, now)
	return out, errors.Join(spendErr, repairErr, err, memoryErr, ratesErr)
}

// Sweep commits before repair takes account locks. A second tick can see the
// same candidates, so read the pending admissions again under their row locks.
func (s *Store) repairRecognitionUsage(ctx context.Context) (int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT a.user_id FROM nutrition_recognition_admissions a
		JOIN model_spend_attempts s ON s.id=a.attempt_id
		WHERE s.purpose='meal_photo' AND s.state='settled' AND NOT s.account_usage_recorded AND NOT a.usage_recorded
		ORDER BY a.user_id`)
	if err != nil {
		return 0, err
	}
	users, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return 0, err
	}
	var repaired int64
	var failures error
	for _, user := range users {
		var n int64
		err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR KEY SHARE SKIP LOCKED`, user)
			if err != nil || tag.RowsAffected() == 0 {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT a.id,a.attempt_id,a.write_started_at FROM nutrition_recognition_admissions a
				WHERE a.user_id=$1 AND NOT a.usage_recorded AND EXISTS (
					SELECT 1 FROM model_spend_attempts s WHERE s.id=a.attempt_id AND s.purpose='meal_photo' AND s.state='settled'
				) ORDER BY a.id FOR NO KEY UPDATE OF a SKIP LOCKED`, user)
			if err != nil {
				return err
			}
			pending, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (RecognitionAdmission, error) {
				a := RecognitionAdmission{UserID: user}
				err := row.Scan(&a.ID, &a.AttemptID, &a.writeStartedAt)
				return a, err
			})
			if err != nil {
				return err
			}
			for _, a := range pending {
				if err := recordRecognitionAccountUsage(ctx, tx, a); err != nil {
					return err
				}
			}
			n = int64(len(pending))
			return nil
		})
		if err != nil {
			failures = errors.Join(failures, err)
		} else {
			repaired += n
		}
	}
	return repaired, failures
}

// AIConsentChoiceExport is one recorded decision for one AI purpose.
type AIConsentChoiceExport struct {
	Purpose       string    `json:"purpose"`
	Choice        string    `json:"choice"`
	PolicyVersion string    `json:"policy_version"`
	AppVersion    string    `json:"app_version"`
	DecidedAt     time.Time `json:"decided_at"`
}

// RecognitionQuotaExport reports one day of recognition counters.
type RecognitionQuotaExport struct {
	Day         string `json:"day"`
	Photos      int    `json:"photos"`
	Unsupported int    `json:"unsupported"`
}

// RecognitionUsageExport reports one month of provider usage.
type RecognitionUsageExport struct {
	Month        string `json:"month"`
	Calls        int64  `json:"calls"`
	InputTokens  int64  `json:"input_tokens"`
	OutputTokens int64  `json:"output_tokens"`
	CostMicroUSD int64  `json:"cost_micro_usd"`
}

// RecognitionRetention describes the lifetime of an exported category.
type RecognitionRetention struct {
	Category  string `json:"category"`
	Retention string `json:"retention"`
}

// RecognitionExport is the operator's access export at CapturedAt.
type RecognitionExport struct {
	CapturedAt              time.Time                                 `json:"captured_at"`
	Drafts                  []model.NutritionRecognitionDraft         `json:"drafts"`
	Admissions              []RecognitionAdmission                    `json:"admissions"`
	AIConsents              map[string]model.AIConsentPurposeState    `json:"ai_consents"`
	AIConsentHistory        []AIConsentChoiceExport                   `json:"ai_consent_history"`
	Quota                   []RecognitionQuotaExport                  `json:"quota"`
	Usage                   []RecognitionUsageExport                  `json:"usage"`
	Memory                  []model.RecognitionMemoryRow              `json:"memory"`
	CorrectionContributions []model.RecognitionCorrectionContribution `json:"correction_contributions"`
	Retention               []RecognitionRetention                    `json:"retention"`
}

func collectRecognitionExport[T any](ctx context.Context, tx pgx.Tx, user uuid.UUID, query string,
	scan func(pgx.CollectableRow) (T, error)) ([]T, error) {
	rows, err := tx.Query(ctx, query, user)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]T{}, rows, scan)
}

func exportRecognitionCorrectionContributions(ctx context.Context, tx pgx.Tx, user uuid.UUID) ([]model.RecognitionCorrectionContribution, error) {
	return collectRecognitionExport(ctx, tx, user, `SELECT c.week_start::text,c.label,c.language,c.outcome
		FROM nutrition_recognition_correction_contributors c
		JOIN nutrition_recognition_correction_weeks w USING (week_start)
		WHERE c.user_id=$1 AND w.finalized_at IS NULL
		ORDER BY c.week_start,c.label,c.language,c.outcome`, pgx.RowToStructByPos[model.RecognitionCorrectionContribution])
}

// RecognitionExport reads a single snapshot. Running the export never extends
// retention, and every draft uses the same expiry filter as the GET view.
func (s *Store) RecognitionExport(ctx context.Context, user uuid.UUID, now time.Time) (RecognitionExport, error) {
	out := RecognitionExport{
		CapturedAt: now.UTC(), AIConsents: make(map[string]model.AIConsentPurposeState),
		Retention: []RecognitionRetention{
			{Category: "draft contents", Retention: "24 hours after draft creation"},
			{Category: "draft tombstones", Retention: "7 days after draft creation"},
			{Category: "admission echoes", Retention: "up to 24 hours after admission"},
			{Category: "admission keys", Retention: "7 days after draft creation or, without a draft, after admission"},
			{Category: "daily quota", Retention: "2 days"},
			{Category: "recognition memory", Retention: "12 months after last use"},
			{Category: "correction contributions", Retention: "until the week is finalized"},
			{Category: "AI consent choices and usage counters", Retention: "until account deletion"},
		},
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var err error
		out.Drafts, err = collectRecognitionExport(ctx, tx, user, `SELECT `+recognitionDraftColumns+
			` FROM nutrition_recognition_drafts WHERE user_id=$1 ORDER BY created_at,id`, func(row pgx.CollectableRow) (model.NutritionRecognitionDraft, error) {
			d, err := scanRecognitionDraft(row)
			return recognitionDraftView(d, now), err
		})
		if err != nil {
			return err
		}
		out.Admissions, err = collectRecognitionExport(ctx, tx, user, `SELECT `+recognitionAdmissionColumns+
			` FROM nutrition_recognition_admissions WHERE user_id=$1 ORDER BY admitted_at,id`, func(row pgx.CollectableRow) (RecognitionAdmission, error) {
			a, err := scanRecognitionAdmission(row)
			if a.Drafted || !now.Before(a.AdmittedAt.Add(recognitionLifetime)) {
				a.RecognitionEchoes, a.Market = RecognitionEchoes{}, nil
			}
			return a, err
		})
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT purpose, `+aiConsentColumns+` FROM ai_consents WHERE user_id=$1`, user)
		if err != nil {
			return err
		}
		var purpose string
		var state model.AIConsentPurposeState
		if _, err := pgx.ForEachRow(rows, []any{&purpose, &state.Choice, &state.PolicyVersion, &state.DecidedAt, &state.Revision}, func() error {
			out.AIConsents[purpose] = state
			return nil
		}); err != nil {
			return err
		}
		out.AIConsentHistory, err = collectRecognitionExport(ctx, tx, user, `SELECT purpose,choice,policy_version,app_version,decided_at
			FROM ai_consent_history WHERE user_id=$1 ORDER BY decided_at,revision`, pgx.RowToStructByPos[AIConsentChoiceExport])
		if err != nil {
			return err
		}
		out.Quota, err = collectRecognitionExport(ctx, tx, user, `SELECT day::text,photos,unsupported
			FROM nutrition_recognition_quota WHERE user_id=$1 ORDER BY day`, pgx.RowToStructByPos[RecognitionQuotaExport])
		if err != nil {
			return err
		}
		out.Usage, err = collectRecognitionExport(ctx, tx, user, `SELECT month::text,calls,input_tokens,output_tokens,cost_micro_usd
			FROM nutrition_recognition_usage WHERE user_id=$1 ORDER BY month`, pgx.RowToStructByPos[RecognitionUsageExport])
		if err != nil {
			return err
		}
		out.Memory, err = exportRecognitionMemory(ctx, tx, user)
		if err != nil {
			return err
		}
		out.CorrectionContributions, err = exportRecognitionCorrectionContributions(ctx, tx, user)
		return err
	})
	return out, err
}
