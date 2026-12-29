package store

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// The account food lists (D476). Every page SQL takes the same parameters:
// $1 the account, $2 the display language, $3 its base language, $4 the offset
// of the page in the list's stable order, $5 the fetch size (page limit + 1).
// Visibility is always an active food that is public or the account's own; RLS
// scopes the same rows again.
const (
	// foodListName resolves the display name as nutrition.CatalogFoodName does:
	// the first non-alias label of the exact language, then of the base language,
	// then the canonical name.
	foodListName = `coalesce(
		(SELECT n.label FROM nutrition.food_names n WHERE n.food_id=f.id AND n.language=$2::text AND NOT n.alias ORDER BY n.label LIMIT 1),
		(SELECT n.label FROM nutrition.food_names n WHERE n.food_id=f.id AND n.language=$3::text AND NOT n.alias ORDER BY n.label LIMIT 1),
		f.canonical_name)`

	// nutritionFoodListRecentSQL: one row per food of the items saved in the last
	// 90 days (item created_at, the last_used_portion window), positioned by the
	// latest of those entries' eating time.
	nutritionFoodListRecentSQL = `SELECT f.id,` + foodListName + `,f.brand,f.food_type,f.quality
	FROM (
		SELECT i.food_id,max(m.consumed_at) AS consumed_at
		FROM nutrition.meal_items i
		JOIN nutrition.meals m ON m.id=i.meal_id AND m.user_id=i.user_id
		WHERE i.user_id=$1 AND i.food_id IS NOT NULL
			AND i.created_at>=statement_timestamp()-interval '90 days'
		GROUP BY i.food_id
	) r
	JOIN nutrition.foods f ON f.id=r.food_id
	WHERE f.status='active' AND (f.owner_user_id IS NULL OR f.owner_user_id=$1)
	ORDER BY r.consumed_at DESC,r.food_id DESC
	OFFSET $4::int LIMIT $5::int`

	nutritionFoodListFavoritesSQL = `SELECT f.id,` + foodListName + `,f.brand,f.food_type,f.quality
	FROM nutrition.food_favorites fav
	JOIN nutrition.foods f ON f.id=fav.food_id
	WHERE fav.user_id=$1 AND f.status='active' AND (f.owner_user_id IS NULL OR f.owner_user_id=$1)
	ORDER BY fav.created_at DESC,fav.food_id DESC
	OFFSET $4::int LIMIT $5::int`

	nutritionFoodListCustomSQL = `SELECT f.id,` + foodListName + `,f.brand,f.food_type,f.quality
	FROM nutrition.foods f
	WHERE f.owner_user_id=$1 AND f.food_type='custom' AND f.status='active'
	ORDER BY f.created_at DESC,f.id DESC
	OFFSET $4::int LIMIT $5::int`
)

var foodListKinds = map[string]struct {
	tag byte
	sql string
}{
	model.FoodListRecent:    {1, nutritionFoodListRecentSQL},
	model.FoodListFavorites: {2, nutritionFoodListFavoritesSQL},
	model.FoodListCustom:    {3, nutritionFoodListCustomSQL},
}

const (
	foodListCursorVersion = 2
	// version, kind, offset, tag
	foodListCursorLen = 1 + 1 + 4 + 8
	foodListLimit     = 20
	foodListMaxLimit  = 50
	// foodListMaxOffset bounds how deep a list pages (as search's 1,000): no cursor is
	// issued for a page that would start beyond it, and a cursor beyond it is refused.
	foodListMaxOffset = 5000
)

// Stable namespace of the cursor tag. The cursor carries only a position in the
// list (no time, no food ID, nothing of the diary), so it needs no secrecy. The tag
// binds it to its account and kind so a stale cursor after an account switch or of
// another list is refused instead of silently skipping rows; it is an integrity
// check, not access control (RLS and the user filter scope every page).
var foodListCursorNamespace = uuid.MustParse("a7e40c6e-bfb4-47eb-ad64-aea61136db20")

func foodListTag(user uuid.UUID, kind byte, offset uint32) []byte {
	h := sha256.New()
	h.Write(foodListCursorNamespace[:])
	h.Write(user[:])
	h.Write([]byte{foodListCursorVersion, kind})
	h.Write(binary.BigEndian.AppendUint32(nil, offset))
	return h.Sum(nil)[:8]
}

func encodeFoodListCursor(user uuid.UUID, kind byte, offset int) string {
	b := make([]byte, 0, foodListCursorLen)
	b = append(b, foodListCursorVersion, kind)
	b = binary.BigEndian.AppendUint32(b, uint32(offset))
	b = append(b, foodListTag(user, kind, uint32(offset))...)
	return base64.RawURLEncoding.EncodeToString(b)
}

// decodeFoodListCursor accepts only a cursor this server issued for this
// account and kind, in its canonical encoding, and returns its offset.
func decodeFoodListCursor(user uuid.UUID, kind byte, s string) (int, bool) {
	if len(s) != base64.RawURLEncoding.EncodedLen(foodListCursorLen) {
		return 0, false
	}
	b, err := base64.RawURLEncoding.Strict().DecodeString(s)
	if err != nil || len(b) != foodListCursorLen || b[0] != foodListCursorVersion || b[1] != kind ||
		base64.RawURLEncoding.EncodeToString(b) != s {
		return 0, false
	}
	offset := binary.BigEndian.Uint32(b[2:6])
	if offset == 0 || offset > foodListMaxOffset || subtle.ConstantTimeCompare(b[6:], foodListTag(user, kind, offset)) != 1 {
		return 0, false
	}
	return int(offset), true
}

// FoodList reads one page of one of the account's food lists (recent, favorites,
// custom) in its stable order. The rows carry the same selection fields as search,
// from the same calculator. An unknown kind is ErrNotFound; bad query values and a
// cursor of another account, kind or encoding are nutrition.ErrInvalid.
func (s *Store) FoodList(ctx context.Context, user uuid.UUID, q model.FoodListQuery) (model.FoodListPage, error) {
	page := model.FoodListPage{Kind: q.Kind, Foods: []model.FoodSummary{}}
	kind, ok := foodListKinds[q.Kind]
	if !ok {
		return model.FoodListPage{}, ErrNotFound
	}
	q.Language, q.Market = strings.ToLower(q.Language), strings.ToUpper(q.Market)
	if (q.Language != "" && !nutrition.Language(q.Language)) || !nutrition.Market(q.Market) ||
		q.Limit < 0 || q.Limit > foodListMaxLimit {
		return page, nutrition.ErrInvalid
	}
	if q.Limit == 0 {
		q.Limit = foodListLimit
	}
	offset := 0
	if q.Cursor != "" {
		if offset, ok = decodeFoodListCursor(user, kind.tag, q.Cursor); !ok {
			return page, nutrition.ErrInvalid
		}
	}
	defer observeNutritionDB("food_list", time.Now())
	base, _, _ := strings.Cut(q.Language, "-")
	err := s.nutritionTx(ctx, user, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, kind.sql, user, q.Language, base, offset, q.Limit+1)
		if err != nil {
			return err
		}
		foods, err := pgx.CollectRows(rows, scanFoodSummary)
		if err != nil {
			return err
		}
		if len(foods) > q.Limit {
			foods = foods[:q.Limit]
			if next := offset + q.Limit; next <= foodListMaxOffset {
				cursor := encodeFoodListCursor(user, kind.tag, next)
				page.NextCursor = &cursor
			}
		}
		if len(foods) > 0 {
			page.Foods = foods
		}
		return enrichFoodSearch(ctx, tx, user, page.Foods, model.FoodSearch{Language: q.Language, Market: q.Market}, nil)
	})
	if err != nil {
		return model.FoodListPage{Kind: q.Kind, Foods: []model.FoodSummary{}}, err
	}
	return page, nil
}
