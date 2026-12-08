package store

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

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
	_, err := tx.Exec(ctx, `DELETE FROM nutrition_recognition_memory WHERE user_id=$1`, user)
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
	return err == nil && policy.AIGranted(ai), err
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

// recordRecognitionCorrections runs once, after the new meal's selections
// have been validated by the catalog, under the same lock as consent and erasure.
func recordRecognitionCorrections(ctx context.Context, tx pgx.Tx, user uuid.UUID, policy RecognitionPolicy,
	draft model.NutritionRecognitionDraft, confirmed []model.NutritionRecognitionConfirmItem, saved []model.NutritionMealItem,
	at time.Time) error {
	if draft.Language == nil {
		return nil
	}
	allowed, err := recognitionMemoryAllowed(ctx, tx, user, policy)
	if err != nil {
		return err
	}
	language := *draft.Language
	selected := make(map[uuid.UUID]model.NutritionMealItem, len(confirmed))
	var added []uuid.UUID
	for i, in := range confirmed {
		if in.DraftItemID == nil {
			added = append(added, in.FoodID)
		} else {
			selected[*in.DraftItemID] = saved[i]
		}
	}

	labels := make([]string, 0, len(draft.Items)+len(added))
	outcomes := make([]string, 0, cap(labels))
	batch := &pgx.Batch{}
	for _, item := range draft.Items {
		label := nutrition.Normalize(item.Label)
		outcome := recognitionRemoved
		if choice, ok := selected[item.ID]; ok {
			outcome = recognitionOutcome(item, choice)
			if allowed && label != "" {
				queueRecognitionMemory(batch, user, label, language, at, item, choice, outcome)
			}
		}
		labels, outcomes = append(labels, label), append(outcomes, outcome)
	}
	if len(added) > 0 {
		// A user's own food is counted without its name: the rates hold no
		// user-written text (D405).
		rows, err := tx.Query(ctx, `SELECT CASE WHEN f.owner_user_id IS NULL THEN f.canonical_name ELSE '' END
			FROM unnest($1::uuid[]) AS item(id) JOIN nutrition.foods f ON f.id=item.id`, added)
		if err != nil {
			return err
		}
		names, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, name := range names {
			labels, outcomes = append(labels, nutrition.Normalize(name)), append(outcomes, recognitionAdded)
		}
	}

	// Acquire shared rate keys in the same order across accounts. Duplicates
	// within one confirmation are folded before the upsert.
	batch.Queue(`INSERT INTO nutrition_recognition_correction_rates (day,label,language,outcome,count)
		SELECT $1::date,label,$2,outcome,count(*) FROM unnest($3::text[],$4::text[]) AS item(label,outcome)
		GROUP BY label,outcome ORDER BY label,outcome
		ON CONFLICT (day,label,language,outcome) DO UPDATE
		SET count=nutrition_recognition_correction_rates.count+EXCLUDED.count`,
		at.UTC().Format(time.DateOnly), language, labels, outcomes)
	return tx.SendBatch(ctx, batch).Close()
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

// RecognitionCorrections returns only disclosed window totals and label groups (D405).
func (s *Store) RecognitionCorrections(ctx context.Context, from, to time.Time) (model.NutritionRecognitionCorrections, error) {
	out := model.NutritionRecognitionCorrections{From: from.Format(time.DateOnly), To: to.Format(time.DateOnly),
		Labels: []model.NutritionRecognitionCorrectionLabel{}}
	rows, err := s.pool.Query(ctx, `SELECT label,language,
		(sum(count) FILTER (WHERE outcome='kept'))::bigint,
		(sum(count) FILTER (WHERE outcome='food_changed'))::bigint,
		(sum(count) FILTER (WHERE outcome='amount_changed'))::bigint,
		(sum(count) FILTER (WHERE outcome='removed'))::bigint,
		(sum(count) FILTER (WHERE outcome='added'))::bigint
		FROM nutrition_recognition_correction_rates WHERE day BETWEEN $1::date AND $2::date
		GROUP BY GROUPING SETS ((),(label,language)) ORDER BY label,language`, out.From, out.To)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var label, language *string
		var c model.NutritionRecognitionCorrectionCounts
		if err := rows.Scan(&label, &language, &c.Kept, &c.FoodChanged, &c.AmountChanged, &c.Removed, &c.Added); err != nil {
			return out, err
		}
		for _, cell := range []**int64{&c.Kept, &c.FoodChanged, &c.AmountChanged, &c.Removed, &c.Added} {
			if *cell != nil && **cell < 5 {
				*cell = nil
			}
		}
		if label == nil {
			out.Totals = c
		} else if c != (model.NutritionRecognitionCorrectionCounts{}) {
			out.Labels = append(out.Labels, model.NutritionRecognitionCorrectionLabel{Label: *label, Language: *language, Counts: c})
		}
	}
	return out, rows.Err()
}
