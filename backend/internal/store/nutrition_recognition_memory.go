package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// A NULL setting follows the default (D400).
const defaultRecognitionMemory = true

// RecognitionMemoryEnabled resolves the nullable learning switch.
func (s *Store) RecognitionMemoryEnabled(ctx context.Context, user uuid.UUID) (bool, error) {
	return recognitionMemoryEnabled(ctx, s.pool, user)
}

func recognitionMemoryEnabled(ctx context.Context, q querier, user uuid.UUID) (bool, error) {
	var enabled bool
	err := q.QueryRow(ctx, `SELECT COALESCE(recognition_memory_enabled,$2) FROM users WHERE id=$1`,
		user, defaultRecognitionMemory).Scan(&enabled)
	return enabled, err
}

// EraseRecognitionMemory serializes erasure with confirms and draft matching.
func (s *Store) EraseRecognitionMemory(ctx context.Context, user uuid.UUID) error {
	return s.withApplyLock(ctx, user, func(tx pgx.Tx) error { return eraseRecognitionMemory(ctx, tx, user) })
}

func eraseRecognitionMemory(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT public.erase_meal_photo_memory($1)`, user)
	return err
}

// recognitionMemoryAllowed is called under the account's apply lock. Memory
// needs both grants even when ordinary meal writes bypass consent enforcement.
func recognitionMemoryAllowed(ctx context.Context, tx pgx.Tx, user uuid.UUID, policy RecognitionPolicy) (bool, error) {
	enabled, err := recognitionMemoryEnabled(ctx, tx, user)
	if err != nil || !enabled {
		return false, err
	}
	if err := RequireRecognitionHealth(ctx, tx, user, policy.HealthVersion); err != nil {
		if errors.Is(err, ErrConsentRequired) {
			return false, nil
		}
		return false, err
	}
	ai, err := currentMealPhotoConsent(ctx, tx, user)
	if err != nil {
		return false, err
	}
	// The grant counts as it does for the photo itself (D420): a 2026-12-08 grant only for listed testers.
	listed, err := recognitionAllowListed(ctx, tx, user)
	return err == nil && policy.AIGranted(ai, listed), err
}

// recognitionAllowListed reports whether nutrition.recognition explicitly lists the account; a missing row lists nobody.
func recognitionAllowListed(ctx context.Context, tx pgx.Tx, user uuid.UUID) (bool, error) {
	flag, err := scanFlag(tx.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1`,
		model.FlagNutritionRecognition))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && flags.OnAllowList(flag, user), err
}

// lockRecognitionMemoryRollout orders draft and confirm writes with flag changes (D406).
// Both callers hold the account's apply lock before taking the shared flag row lock.
func lockRecognitionMemoryRollout(ctx context.Context, tx pgx.Tx, user uuid.UUID) (bool, error) {
	flag, err := scanFlag(tx.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1 FOR SHARE`,
		model.FlagNutritionRecognitionMemory))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && flags.Enabled([]model.FeatureFlag{flag}, model.FlagNutritionRecognitionMemory, user), err
}

// recognitionConfirmMayLearn runs under the apply lock, which holds the setting
// and consents steady.
func recognitionConfirmMayLearn(ctx context.Context, tx pgx.Tx, user, draft uuid.UUID, policy RecognitionPolicy) (bool, error) {
	allowed, err := lockRecognitionMemoryRollout(ctx, tx, user)
	if err != nil || !allowed {
		return false, err
	}
	var current bool
	err = tx.QueryRow(ctx, `SELECT COALESCE(d.recognition_memory_revision = u.recognition_memory_revision, false)
		FROM nutrition_recognition_drafts d JOIN users u ON u.id=d.user_id
		WHERE d.user_id=$1 AND d.id=$2`, user, draft).Scan(&current)
	if err != nil || !current {
		return false, err
	}
	return recognitionMemoryAllowed(ctx, tx, user, policy)
}

const recognitionMemoryFields = `label,language,food_id,quantity,unit,portion_id,times_chosen,last_chosen_at,created_at`

func exportRecognitionMemory(ctx context.Context, tx pgx.Tx, user uuid.UUID) ([]model.RecognitionMemoryRow, error) {
	return collectRecognitionExport(ctx, tx, user, `SELECT `+recognitionMemoryFields+
		` FROM nutrition_recognition_memory WHERE user_id=$1 ORDER BY label,language`, func(row pgx.CollectableRow) (model.RecognitionMemoryRow, error) {
		m, err := pgx.RowToStructByPos[model.RecognitionMemoryRow](row)
		m.LastChosenAt, m.CreatedAt = m.LastChosenAt.UTC(), m.CreatedAt.UTC()
		return m, err
	})
}

// RecognitionMemoryMatch includes the saved selection and its current catalog profile.
type RecognitionMemoryMatch struct {
	Food      *model.FoodDetail
	Quantity  float64
	Unit      string
	PortionID *uuid.UUID
}

// RecognitionMemoryMatches loads all the matching rows for one draft and prunes
// selections whose food is no longer visible. Catalog portions and nutrients
// are loaded in batches for the distinct remembered foods.
func (s *Store) RecognitionMemoryMatches(ctx context.Context, user uuid.UUID, policy RecognitionPolicy,
	language string, labels []string) (map[string]RecognitionMemoryMatch, error) {
	if len(labels) == 0 {
		return nil, nil
	}
	matches := make(map[string]RecognitionMemoryMatch)
	err := s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		allowed, err := recognitionMemoryAllowed(ctx, tx, user, policy)
		if err != nil || !allowed {
			return err
		}
		if err := setNutritionScope(ctx, tx, user); err != nil {
			return err
		}
		lang := strings.ToLower(language)
		base, _, _ := strings.Cut(lang, "-")
		rows, err := tx.Query(ctx, `SELECT m.label,m.quantity,m.unit,m.portion_id,
			f.id,COALESCE(n.label,f.canonical_name),f.brand,f.food_type,f.quality,f.density_g_ml
			FROM nutrition_recognition_memory m
			LEFT JOIN nutrition.foods f ON f.id=m.food_id AND f.status='active'
				AND (f.owner_user_id IS NULL OR f.owner_user_id=$1)
			LEFT JOIN LATERAL (
				SELECT label FROM nutrition.food_names
				WHERE food_id=f.id AND NOT alias AND language IN ($4,$5)
				ORDER BY (language=$4) DESC,label LIMIT 1
			) n ON true
			WHERE m.user_id=$1 AND m.language=$2 AND m.label=ANY($3)
				AND m.last_chosen_at > (statement_timestamp() AT TIME ZONE 'UTC' - interval '12 months') AT TIME ZONE 'UTC'`,
			user, language, labels, lang, base)
		if err != nil {
			return err
		}
		var ids, unavailable []string
		foods := make(map[uuid.UUID]*model.FoodDetail)
		for rows.Next() {
			var label string
			var match RecognitionMemoryMatch
			var id *uuid.UUID
			var name, brand, kind, quality *string
			var density *float64
			if err := rows.Scan(&label, &match.Quantity, &match.Unit, &match.PortionID,
				&id, &name, &brand, &kind, &quality, &density); err != nil {
				rows.Close()
				return err
			}
			if id == nil {
				unavailable = append(unavailable, label)
				continue
			}
			if foods[*id] == nil {
				foods[*id] = &model.FoodDetail{FoodSummary: model.FoodSummary{
					ID: *id, Name: *name, Brand: *brand, Type: *kind, Quality: *quality,
				}, Density: density}
				ids = append(ids, id.String())
			}
			match.Food = foods[*id]
			matches[label] = match
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if len(unavailable) > 0 {
			if _, err := tx.Exec(ctx, `DELETE FROM nutrition_recognition_memory
				WHERE user_id=$1 AND language=$2 AND label=ANY($3)`, user, language, unavailable); err != nil {
				return err
			}
		}
		if len(ids) == 0 {
			return nil
		}
		return loadFoodSelectionData(ctx, tx, ids, []string{}, true, foods)
	})
	return matches, err
}

const (
	recognitionKept          = "kept"
	recognitionFoodChanged   = "food_changed"
	recognitionAmountChanged = "amount_changed"
	recognitionRemoved       = "removed"
	recognitionAdded         = "added"
)

// recognitionOutcome compares the chosen selection with the first candidate (D401).
func recognitionOutcome(item model.NutritionRecognitionItem, selected model.NutritionMealItem) string {
	if len(item.Candidates) == 0 || item.Candidates[0].FoodID != *selected.FoodID {
		return recognitionFoodChanged
	}
	portion := item.Candidates[0].ProposedPortion
	if portion == nil || portion.Quantity != selected.Quantity || portion.Unit != selected.Unit ||
		!samePhotoPortion(portion.PortionID, selected.Portion) {
		return recognitionAmountChanged
	}
	return recognitionKept
}

// recordRecognitionCorrections runs once with current eligibility, after the
// meal's selections have been validated by the catalog.
func recordRecognitionCorrections(ctx context.Context, tx pgx.Tx, user uuid.UUID,
	draft model.NutritionRecognitionDraft, confirmed []model.NutritionRecognitionConfirmItem, saved []model.NutritionMealItem,
	at time.Time) error {
	if draft.Language == nil {
		return nil
	}
	language := *draft.Language
	selected := make(map[uuid.UUID]model.NutritionMealItem, len(confirmed))
	foods := make([]string, 0, len(draft.Items)+len(confirmed))
	outcomes := make([]string, 0, cap(foods))
	for i, in := range confirmed {
		if in.DraftItemID == nil {
			foods, outcomes = append(foods, ""), append(outcomes, recognitionAdded)
		} else {
			selected[*in.DraftItemID] = saved[i]
		}
	}

	batch := &pgx.Batch{}
	for _, item := range draft.Items {
		var food string
		outcome := recognitionRemoved
		if choice, ok := selected[item.ID]; ok {
			outcome = recognitionOutcome(item, choice)
			if len(item.Candidates) > 0 {
				food = choice.FoodID.String()
			}
			if label := nutrition.Normalize(item.Label); label != "" {
				queueRecognitionMemory(batch, user, label, language, at, item, choice, outcome)
			}
		}
		foods, outcomes = append(foods, food), append(outcomes, outcome)
	}
	if batch.Len() > 0 {
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return err
		}
	}
	return recordRecognitionRateCells(ctx, tx, user, recognitionWeek(at), language, foods, outcomes)
}

func recognitionWeek(at time.Time) time.Time {
	day := at.UTC().Truncate(24 * time.Hour)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
}

// The shared week lock orders writes against erasure and finalization.
func recordRecognitionRateCells(ctx context.Context, tx pgx.Tx, user uuid.UUID, week time.Time,
	language string, foods, outcomes []string) error {
	start := week.Format(time.DateOnly)
	if _, err := tx.Exec(ctx, `INSERT INTO nutrition_recognition_correction_weeks (week_start) VALUES ($1::date)
		ON CONFLICT (week_start) DO NOTHING`, start); err != nil {
		return err
	}
	var open bool
	err := tx.QueryRow(ctx, `SELECT finalized_at IS NULL FROM nutrition_recognition_correction_weeks WHERE week_start=$1::date FOR SHARE`,
		start).Scan(&open)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil || !open {
		return err
	}

	// Only public catalog IDs and the fixed fallback can enter the rates (D408).
	_, err = tx.Exec(ctx, `WITH cells AS (
		SELECT DISTINCT COALESCE(f.id::text, 'other') AS label, item.outcome
		FROM unnest($3::text[],$4::text[]) AS item(id,outcome)
		LEFT JOIN nutrition.foods f ON f.id=NULLIF(item.id, '')::uuid AND f.owner_user_id IS NULL
	), new_contributors AS (
		INSERT INTO nutrition_recognition_correction_contributors (week_start,label,language,outcome,user_id)
		SELECT $1::date,label,$2::text,outcome,$5 FROM cells
		ON CONFLICT DO NOTHING
		RETURNING week_start,label,language,outcome
	)
	INSERT INTO nutrition_recognition_correction_rates (week_start,label,language,outcome,count)
	SELECT week_start,label,language,outcome,1 FROM new_contributors ORDER BY label,outcome
	ON CONFLICT (week_start,label,language,outcome) DO UPDATE
	SET count=nutrition_recognition_correction_rates.count+1`, start, language, foods, outcomes, user)
	return err
}

// queueRecognitionMemory keeps the last correction for the key and refreshes personal matches (D402).
func queueRecognitionMemory(batch *pgx.Batch, user uuid.UUID, label, language string, at time.Time,
	item model.NutritionRecognitionItem, selected model.NutritionMealItem, outcome string) {
	switch outcome {
	case recognitionFoodChanged, recognitionAmountChanged:
		batch.Queue(`INSERT INTO nutrition_recognition_memory
			(user_id,label,language,food_id,quantity,unit,portion_id,last_chosen_at,created_at)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$8)
			ON CONFLICT (user_id,label,language) DO UPDATE SET food_id=EXCLUDED.food_id,
				quantity=EXCLUDED.quantity,unit=EXCLUDED.unit,portion_id=EXCLUDED.portion_id,
				last_chosen_at=EXCLUDED.last_chosen_at,times_chosen=nutrition_recognition_memory.times_chosen+1`,
			user, label, language, selected.FoodID, selected.Quantity, selected.Unit, selected.Portion, at)
	case recognitionKept:
		if slices.Contains(item.Candidates[0].MatchBasis, model.RecognitionMatchPersonal) {
			// This refresh also covers a personal match whose old portion
			// fell back to the model's amount. Erased rows stay erased.
			batch.Queue(`UPDATE nutrition_recognition_memory SET last_chosen_at=$5,times_chosen=times_chosen+1
				WHERE user_id=$1 AND label=$2 AND language=$3 AND food_id=$4`,
				user, label, language, selected.FoodID, at)
		}
	}
}

// RecognitionCorrections returns disclosed cells from finalized UTC ISO weeks (D405).
func (s *Store) RecognitionCorrections(ctx context.Context, now time.Time) (model.NutritionRecognitionCorrections, error) {
	week := recognitionWeek(now)
	out := model.NutritionRecognitionCorrections{
		From:   week.AddDate(0, 0, -7).Format(time.DateOnly),
		To:     week.AddDate(0, 0, -1).Format(time.DateOnly),
		Labels: []model.NutritionRecognitionCorrectionLabel{},
		Weeks:  []model.NutritionRecognitionCorrectionWeek{},
	}
	rows, err := s.pool.Query(ctx, `SELECT w.week_start,label,language,
		max(count) FILTER (WHERE outcome='kept') AS kept,
		max(count) FILTER (WHERE outcome='food_changed') AS food_changed,
		max(count) FILTER (WHERE outcome='amount_changed') AS amount_changed,
		max(count) FILTER (WHERE outcome='removed') AS removed,
		max(count) FILTER (WHERE outcome='added') AS added
		FROM nutrition_recognition_correction_rates r JOIN nutrition_recognition_correction_weeks w USING (week_start)
		WHERE w.finalized_at IS NOT NULL AND w.week_start < $1::date AND w.week_start >= $2::date
		  AND w.accounts >= 20 AND count >= 5 AND w.accounts - count >= 5
		GROUP BY w.week_start,label,language ORDER BY w.week_start DESC,label,language`,
		week.Format(time.DateOnly), now.UTC().AddDate(0, 0, -400).Format(time.DateOnly))
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var start time.Time
		var cell model.NutritionRecognitionCorrectionLabel
		c := &cell.Counts
		if err := rows.Scan(&start, &cell.Label, &cell.Language, &c.Kept, &c.FoodChanged, &c.AmountChanged, &c.Removed, &c.Added); err != nil {
			return out, err
		}
		from := start.Format(time.DateOnly)
		if len(out.Weeks) == 0 || out.Weeks[len(out.Weeks)-1].From != from {
			out.Weeks = append(out.Weeks, model.NutritionRecognitionCorrectionWeek{
				From: from, To: start.AddDate(0, 0, 6).Format(time.DateOnly),
			})
		}
		last := &out.Weeks[len(out.Weeks)-1]
		last.Labels = append(last.Labels, cell)
	}
	if len(out.Weeks) > 0 {
		latest := out.Weeks[0]
		out.From, out.To, out.Labels = latest.From, latest.To, latest.Labels
	}
	return out, rows.Err()
}

// Finalization publishes the week and discards the temporary contributor set together (D409).
func (s *Store) finalizeRecognitionRates(ctx context.Context, now time.Time) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT week_start::text FROM nutrition_recognition_correction_weeks
			WHERE week_start<$1::date AND finalized_at IS NULL ORDER BY week_start FOR NO KEY UPDATE`,
			recognitionWeek(now).Format(time.DateOnly))
		if err != nil {
			return err
		}
		weeks, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		// After the lock wait, a fresh snapshot sees the last writer's contributions.
		if len(weeks) > 0 {
			if _, err := tx.Exec(ctx, `WITH closed AS (
				UPDATE nutrition_recognition_correction_weeks w SET finalized_at=statement_timestamp(),
					accounts=(SELECT count(DISTINCT user_id) FROM nutrition_recognition_correction_contributors c
						WHERE c.week_start=w.week_start)
				WHERE w.week_start=ANY($1::text[]::date[]) RETURNING w.week_start
			)
			DELETE FROM nutrition_recognition_correction_contributors c
			USING closed w WHERE c.week_start=w.week_start`, weeks); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM nutrition_recognition_correction_weeks
			WHERE week_start<$1::date AND finalized_at IS NOT NULL`,
			now.UTC().AddDate(0, 0, -400).Format(time.DateOnly))
		return err
	})
}
