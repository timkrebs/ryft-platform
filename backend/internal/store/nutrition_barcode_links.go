package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// Private barcode links (D477): an account links a GTIN, for one market, to one of its own active foods. A link is
// diary data of the account, read only by its owner; it never touches nutrition.barcodes or the public catalog.

const (
	// maxBarcodeLinksPerGTIN keeps own_matches complete: the lookup never truncates it.
	maxBarcodeLinksPerGTIN = 20
	maxBarcodeLinksPerUser = 1000
)

// ownBarcodeLinksSQL lists the caller's links of a GTIN whose food is still the caller's active food. Order: the
// query's market first (none when it is empty), then the newest link, then the food ID, then the link ID.
const ownBarcodeLinksSQL = `SELECT f.id, f.canonical_name, f.brand, f.food_type, f.quality, l.id, l.market, l.created_at
FROM nutrition.barcode_links l
JOIN nutrition.foods f ON f.id=l.food_id AND f.owner_user_id=l.user_id
WHERE l.user_id=$1 AND l.gtin=$2 AND f.status='active'
ORDER BY (l.market=$3 AND $3<>'') DESC, l.created_at DESC, f.id, l.id`

func ownBarcodeLinks(ctx context.Context, tx pgx.Tx, user uuid.UUID, gtin, market string) ([]model.FoodBarcodeOwnMatch, error) {
	rows, err := tx.Query(ctx, ownBarcodeLinksSQL, user, gtin, market)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.FoodBarcodeOwnMatch, error) {
		var m model.FoodBarcodeOwnMatch
		err := r.Scan(&m.ID, &m.Name, &m.Brand, &m.Type, &m.Quality, &m.LinkID, &m.Market, &m.LinkedAt)
		m.LinkedAt = m.LinkedAt.UTC()
		return m, err
	})
	if out == nil {
		out = []model.FoodBarcodeOwnMatch{}
	}
	return out, err
}

// LinkFoodBarcode stores the link (account, gtin, market, food) once. created is false for a repeat, which answers
// the stored link before any limit is checked. The food must be the caller's own active food: a public food,
// another account's, an unknown and an inactive one are all ErrNotFound. Over 20 links on the GTIN or 1000 in the
// account is ErrNutritionConflict. RequireDiaryGrant takes the account's apply lock first, so concurrent writes of
// one account (identical links, the limits) run one after the other.
func (s *Store) LinkFoodBarcode(ctx context.Context, user uuid.UUID, grant *model.Consent, in model.FoodBarcodeLinkInput) (model.FoodBarcodeLink, bool, error) {
	var out model.FoodBarcodeLink
	gtin, err := nutrition.GTIN(in.Barcode)
	if err != nil || in.Market == "" || !nutrition.Market(in.Market) || in.FoodID == uuid.Nil {
		return out, false, nutrition.ErrInvalid
	}
	created := false
	err = s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		created = false
		if err := RequireDiaryGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		stored, err := storedBarcodeLink(ctx, tx, user, gtin, in.Market, in.FoodID)
		if err == nil {
			out = stored
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// Checked before the insert, so neither the foreign key nor the insert policy can answer for it.
		var own bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT FROM nutrition.foods
			WHERE id=$1 AND owner_user_id=$2 AND status='active')`, in.FoodID, user).Scan(&own); err != nil {
			return err
		}
		if !own {
			return ErrNotFound
		}
		var onGTIN, total int
		// Only links the lookup can list count: a link whose food is no longer active takes no slot.
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE l.gtin=$2), count(*)
			FROM nutrition.barcode_links l
			JOIN nutrition.foods f ON f.id=l.food_id AND f.owner_user_id=l.user_id
			WHERE l.user_id=$1 AND f.status='active'`, user, gtin).Scan(&onGTIN, &total); err != nil {
			return err
		}
		if onGTIN >= maxBarcodeLinksPerGTIN || total >= maxBarcodeLinksPerUser {
			return ErrNutritionConflict
		}
		tag, err := tx.Exec(ctx, `INSERT INTO nutrition.barcode_links (id, user_id, food_id, gtin, market)
			VALUES ($1,$2,$3,$4,$5) ON CONFLICT (user_id, gtin, market, food_id) DO NOTHING`,
			uuid.New(), user, in.FoodID, gtin, in.Market)
		if err != nil {
			return err
		}
		created = tag.RowsAffected() == 1
		out, err = storedBarcodeLink(ctx, tx, user, gtin, in.Market, in.FoodID)
		return err
	})
	if err != nil {
		return model.FoodBarcodeLink{}, false, err
	}
	return out, created, nil
}

func storedBarcodeLink(ctx context.Context, tx pgx.Tx, user uuid.UUID, gtin, market string, food uuid.UUID) (model.FoodBarcodeLink, error) {
	var l model.FoodBarcodeLink
	err := tx.QueryRow(ctx, `SELECT id, food_id, gtin, market, created_at FROM nutrition.barcode_links
		WHERE user_id=$1 AND gtin=$2 AND market=$3 AND food_id=$4`, user, gtin, market, food).
		Scan(&l.ID, &l.FoodID, &l.GTIN, &l.Market, &l.LinkedAt)
	l.LinkedAt = l.LinkedAt.UTC()
	return l, err
}

// UnlinkFoodBarcode deletes the caller's link. An unknown ID, a repeat and another account's link ID delete nothing
// and are not an error. The food stays.
func (s *Store) UnlinkFoodBarcode(ctx context.Context, user, id uuid.UUID) error {
	return s.nutritionTx(ctx, user, pgx.TxOptions{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM nutrition.barcode_links WHERE user_id=$1 AND id=$2`, user, id)
		return err
	})
}

// exportBarcodeLinks lists the caller's links oldest first. The food is LEFT JOINed so a link whose food can't be
// read still exports its food ID.
func exportBarcodeLinks(ctx context.Context, tx pgx.Tx, user uuid.UUID) ([]model.NutritionBarcodeLinkExport, error) {
	rows, err := tx.Query(ctx, `SELECT l.id, l.food_id, COALESCE(f.canonical_name,''), l.gtin, l.market, l.created_at
		FROM nutrition.barcode_links l
		LEFT JOIN nutrition.foods f ON f.id=l.food_id
		WHERE l.user_id=$1
		ORDER BY l.created_at, l.id`, user)
	if err != nil {
		return nil, err
	}
	links, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (model.NutritionBarcodeLinkExport, error) {
		var l model.NutritionBarcodeLinkExport
		err := r.Scan(&l.ID, &l.FoodID, &l.FoodName, &l.GTIN, &l.Market, &l.LinkedAt)
		l.LinkedAt = l.LinkedAt.UTC()
		return l, err
	})
	if links == nil {
		links = []model.NutritionBarcodeLinkExport{}
	}
	return links, err
}
