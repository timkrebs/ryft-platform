package store

import (
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

// What the external tests (package store_test) reach: internal/scoring imports this package, so a test that holds the
// store's SQL to scoring's functions cannot live in package store itself.

// WearableNightSQL is wearableNightSQL.
const WearableNightSQL = wearableNightSQL

// OpenTestStore is testStore: a store on a fresh, migrated database, and its pool.
func OpenTestStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	return testStore(t)
}
