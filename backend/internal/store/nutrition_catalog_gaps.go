package store

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// CatalogGap is one unknown barcode toward the catalog's gap list (D474, migration 0131): the GTIN (14-digit normal
// form) and the account's sketch slot under the gap key. User is read for the switch and consent checks only; no
// row stores it.
type CatalogGap struct {
	User             uuid.UUID
	GTIN             string
	KeyID            []byte
	Register, Rank   int
	MinPolicyVersion string
}

// The outcomes nutrition.api_count_catalog_gap answers, a closed set (the metric's labels).
const (
	CatalogGapCounted   = "counted"
	CatalogGapOff       = "off"
	CatalogGapNoConsent = "no_consent"
)

// CountCatalogGap counts g when, in the same statement, the switch is on and the account's consent in force is of
// g.MinPolicyVersion or later; otherwise it writes nothing. It answers one of the CatalogGap outcomes.
func (s *Store) CountCatalogGap(ctx context.Context, g CatalogGap) (string, error) {
	var out string
	err := s.pool.QueryRow(ctx, `SELECT nutrition.api_count_catalog_gap($1, $2, $3, $4, $5, $6)`,
		g.User, g.GTIN, g.KeyID, g.Register, g.Rank, g.MinPolicyVersion).Scan(&out)
	return out, err
}

// PurgeCatalogGaps deletes the months outside the three-month window (migration 0131) and says how many rows went.
func (s *Store) PurgeCatalogGaps(ctx context.Context) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT nutrition.api_purge_catalog_gaps()`).Scan(&n)
	return n, err
}

// CatalogGapRow is one line of the gap list: a GTIN whose estimated distinct accounts in the window reached k, as a
// bucket, and the months (of three) it was seen in.
type CatalogGapRow struct {
	GTIN       string `json:"gtin"`
	Accounts   string `json:"accounts"`
	MonthsSeen int    `json:"months_seen"`
}

// CatalogGaps is the prioritized gap list for k (at least 5; the database refuses less). Only the ETL role may run
// it (the operator's `nutrition-import -gaps`).
func (s *Store) CatalogGaps(ctx context.Context, k int) ([]CatalogGapRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT gtin, accounts, months_seen FROM nutrition.etl_catalog_gaps($1)`, k)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[CatalogGapRow])
}
