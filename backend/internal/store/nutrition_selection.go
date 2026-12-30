package store

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

type foodPreference struct {
	subtitles map[string]string
	density   *float64
	favorite  bool
	last      model.NutritionMealItem
}

func loadFoodPreferences(ctx context.Context, tx pgx.Tx, user uuid.UUID, ids []string) (map[uuid.UUID]foodPreference, error) {
	rows, err := tx.Query(ctx, `SELECT f.id,f.subtitles,f.density_g_ml,fav.food_id IS NOT NULL,
		coalesce(last.quantity,0),coalesce(last.unit,''),last.portion_id,last.weight_g,last.volume_ml
		FROM nutrition.foods f
		LEFT JOIN nutrition.food_favorites fav ON fav.food_id=f.id AND fav.user_id=$2
		LEFT JOIN LATERAL (
			SELECT i.quantity,i.unit,i.portion_id,i.weight_g,i.volume_ml
			FROM nutrition.meal_items i WHERE i.user_id=$2 AND i.food_id=f.id
				AND i.created_at>=statement_timestamp()-interval '90 days'
			ORDER BY i.created_at DESC,i.id DESC LIMIT 1
		) last ON true
		WHERE f.id=ANY($1::text[]::uuid[]) AND f.status='active' AND (f.owner_user_id IS NULL OR f.owner_user_id=$2)`, ids, user)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	preferences := make(map[uuid.UUID]foodPreference, len(ids))
	for rows.Next() {
		var id uuid.UUID
		var p foodPreference
		if err := rows.Scan(&id, &p.subtitles, &p.density, &p.favorite,
			&p.last.Quantity, &p.last.Unit, &p.last.Portion, &p.last.WeightG, &p.last.VolumeML); err != nil {
			return nil, err
		}
		preferences[id] = p
	}
	return preferences, rows.Err()
}

func addFoodSelections(food *model.FoodDetail, p foodPreference, language string) {
	food.Subtitle = nutrition.CatalogLabel(p.subtitles, language)
	food.Favorited = &p.favorite
	food.DefaultPortion, food.LastUsedPortion, food.ReferencePortion = nutrition.CatalogSelections(*food, p.last, language)
}

// Search previews read only the returned page and load portion and nutrient
// rows in batches. The full detail query can reuse the same calculator.
func enrichFoodSearch(ctx context.Context, tx pgx.Tx, user uuid.UUID, page []model.FoodSummary, q model.FoodSearch, recognition *[]RecognitionFoodMatch) error {
	if len(page) == 0 {
		return nil
	}
	ids := make([]string, len(page))
	food := make(map[uuid.UUID]*model.FoodDetail, len(page))
	for i, summary := range page {
		ids[i] = summary.ID.String()
		food[summary.ID] = &model.FoodDetail{FoodSummary: summary}
	}
	preferences, err := loadFoodPreferences(ctx, tx, user, ids)
	if err != nil {
		return err
	}
	lastPortions := make([]string, 0, len(preferences))
	for _, p := range preferences {
		if p.last.Portion != nil {
			lastPortions = append(lastPortions, p.last.Portion.String())
		}
	}
	if err := loadFoodSelectionData(ctx, tx, ids, lastPortions, recognition != nil, food); err != nil {
		return err
	}
	for i, row := range page {
		f := food[row.ID]
		f.Density = preferences[row.ID].density
		addFoodSelections(f, preferences[row.ID], q.Language)
		page[i] = f.FoodSummary
	}
	if recognition != nil {
		return recognitionMatchEvidence(ctx, tx, q, page, food, preferences, recognition)
	}
	return nil
}

// loadFoodSelectionData fills the catalog inputs used for portion previews.
func loadFoodSelectionData(ctx context.Context, tx pgx.Tx, ids, lastPortions []string, allPortions bool,
	food map[uuid.UUID]*model.FoodDetail) error {
	batch := &pgx.Batch{}
	batch.Queue(`SELECT p.food_id,`+foodPortionFields+`
		FROM nutrition.portions p WHERE p.food_id=ANY($1::text[]::uuid[])
			AND ($3 OR p.is_default OR p.id=ANY($2::text[]::uuid[]))
		ORDER BY p.food_id,p.sort_order,p.label,p.id`, ids, lastPortions, allPortions).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			var id uuid.UUID
			var portion model.FoodPortion
			if err := scanFoodPortionWith(rows, &portion, &id); err != nil {
				return err
			}
			food[id].Portions = append(food[id].Portions, portion)
		}
		return rows.Err()
	})
	batch.Queue(`SELECT v.food_id,v.code,v.amount,n.unit,v.reference_amount,v.reference_unit,v.source_id,v.method,v.quality
		FROM nutrition.nutrient_values v JOIN nutrition.nutrients n USING(code)
		WHERE v.food_id=ANY($1::text[]::uuid[])`, ids).Query(func(rows pgx.Rows) error {
		for rows.Next() {
			var id uuid.UUID
			var n model.FoodNutrient
			if err := rows.Scan(&id, &n.Code, &n.Amount, &n.Unit, &n.ReferenceAmount, &n.ReferenceUnit, &n.SourceID, &n.Method, &n.Quality); err != nil {
				return err
			}
			food[id].Nutrients = append(food[id].Nutrients, n)
		}
		return rows.Err()
	})
	return tx.SendBatch(ctx, batch).Close()
}

// PutFoodFavorite is idempotent and only accepts an active food visible to the owner.
func (s *Store) PutFoodFavorite(ctx context.Context, user, id uuid.UUID, grant *model.Consent) error {
	return s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := RequireDiaryGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		if err := requireDiaryFlags(ctx, tx, user); err != nil {
			return err
		}
		var exists bool
		err := tx.QueryRow(ctx, `WITH eligible AS (
			SELECT id FROM nutrition.foods WHERE id=$2 AND status='active'
				AND (owner_user_id IS NULL OR owner_user_id=$1)
		), added AS (
			INSERT INTO nutrition.food_favorites(user_id,food_id)
			SELECT $1,id FROM eligible ON CONFLICT DO NOTHING
		)
		SELECT EXISTS (SELECT 1 FROM eligible)`, user, id).Scan(&exists)
		if err == nil && !exists {
			return ErrNotFound
		}
		return err
	})
}

// DeleteFoodFavorite removes only the authenticated owner's relationship.
func (s *Store) DeleteFoodFavorite(ctx context.Context, user, id uuid.UUID) error {
	return s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM nutrition.food_favorites WHERE user_id=$1 AND food_id=$2`, user, id)
		return err
	})
}

// RecognitionFoodMatch adds ranking evidence and the full portion profile to a
// catalog search result. It is internal and adds no food-search wire fields.
type RecognitionFoodMatch struct {
	Food                  model.FoodDetail
	Normalized, Alternate string
	Basis                 []string
}

// SearchRecognitionFoods uses the same ranking, account scope and transaction
// snapshot as SearchFoods and enriches only its returned candidates.
func (s *Store) SearchRecognitionFoods(ctx context.Context, user uuid.UUID, q model.FoodSearch) ([]RecognitionFoodMatch, error) {
	out := []RecognitionFoodMatch{}
	_, err := s.searchFoods(ctx, user, q, &out)
	return out, err
}

func recognitionMatchEvidence(ctx context.Context, tx pgx.Tx, q model.FoodSearch, page []model.FoodSummary,
	foods map[uuid.UUID]*model.FoodDetail, preferences map[uuid.UUID]foodPreference, out *[]RecognitionFoodMatch) error {
	ids := make([]string, len(page))
	labels := make([]string, len(page))
	for i, hit := range page {
		ids[i], labels[i] = hit.ID.String(), hit.Name
	}
	base, _, _ := strings.Cut(q.Language, "-")
	rows, err := tx.Query(ctx, `SELECT f.id,n.normalized,n.alias,n.language IN ($3,$4),$5=ANY(f.markets)
		FROM unnest($1::text[],$2::text[]) WITH ORDINALITY AS hit(id,label,rank)
		JOIN nutrition.foods f ON f.id=hit.id::uuid
		JOIN LATERAL (
			SELECT normalized,alias,language FROM nutrition.food_names
			WHERE food_id=f.id AND label=hit.label
			ORDER BY (language=$3) DESC,(language=$4) DESC,alias,language
			LIMIT 1
		) n ON true ORDER BY hit.rank`, ids, labels, q.Language, base, q.Market)
	if err != nil {
		return err
	}
	defer rows.Close()
	query := nutrition.Normalize(q.Query)
	alternate := nutrition.CatalogSearchAlias(query, q.Language, q.Market)
	for rows.Next() {
		var id uuid.UUID
		var m RecognitionFoodMatch
		var alias, language, market bool
		if err := rows.Scan(&id, &m.Normalized, &alias, &language, &market); err != nil {
			return err
		}
		m.Food, m.Alternate = *foods[id], alternate
		m.Basis = []string{"name"}
		if alias || alternate != "" && (m.Normalized == alternate || !strings.HasPrefix(m.Normalized, query) && strings.HasPrefix(m.Normalized, alternate)) {
			m.Basis[0] = "alias"
		}
		if language {
			m.Basis = append(m.Basis, "language")
		}
		if market {
			m.Basis = append(m.Basis, "market")
		}
		if preferences[id].favorite {
			m.Basis = append(m.Basis, "favorite")
		}
		if preferences[id].last.Quantity > 0 {
			m.Basis = append(m.Basis, "recent")
		}
		*out = append(*out, m)
	}
	return rows.Err()
}
