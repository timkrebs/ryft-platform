package store

import (
	"fmt"

	"github.com/jackc/pgx/v5"
)

// dynamicTables lists the tables whose names are placed into SQL text by the
// merge (merger.move, merger.copyRows, lockFromRows) and by owner. The set is
// read-only after init. A name outside it is refused before any SQL is built.
var dynamicTables = map[string]bool{
	// merger.move
	"samples":                true,
	"sleep_segments":         true,
	"workout_folds":          true,
	"workout_deletions":      true,
	"workouts":               true,
	"recovery_checkins":      true,
	"athlete_status_periods": true,
	"devices":                true,
	"push_tokens":            true,
	"feedback":               true,
	"beta_invite_uses":       true,
	"exercises":              true,
	"plans":                  true,
	"plan_days":              true,
	"plan_exercises":         true,
	"plan_enrollments":       true,
	"behaviors":              true,
	"user_behaviors":         true,
	// merger.copyRows and lockFromRows
	"sessions":          true,
	"session_exercises": true,
	"session_sets":      true,
	"journal_days":      true,
	"journal_entries":   true,
}

// quoteTable returns table as a quoted identifier, or an error when the name is
// not in dynamicTables.
func quoteTable(table string) (string, error) {
	if !dynamicTables[table] {
		return "", fmt.Errorf("store: table %q is not allowed in dynamic SQL", table)
	}
	return pgx.Identifier{table}.Sanitize(), nil
}

// quoteIdent quotes a name that comes from a code literal (a table in a fixed
// list, a column read from the catalog).
func quoteIdent(name string) string {
	return pgx.Identifier{name}.Sanitize()
}
