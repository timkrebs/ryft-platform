package store

import (
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func TestLowRecoveryDiagnosticCounts(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	currentDate := func() time.Time {
		t.Helper()
		var day time.Time
		if err := pool.QueryRow(ctx, "SELECT current_date").Scan(&day); err != nil {
			t.Fatal(err)
		}
		return day
	}
	today := currentDate()
	// Scores run forward from today - ago. An empty reason means calibrated.
	seed := func(user uuid.UUID, ago int, reason string, scores ...any) {
		t.Helper()
		for i, score := range scores {
			_, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, recovery, calibrating, calibrating_reason)
				VALUES ($1, $2::date, $3, $4, nullif($5, ''))`, user, today.AddDate(0, 0, i-ago), score, reason != "", reason)
			if err != nil {
				t.Fatal(err)
			}
		}
	}

	// The seven-day window includes short history. Only one gets a fifth low today.
	seed(dupUser(t, st), 6, "short_history", 1, 33, 33, 33, 34, 34, 33)
	seed(dupUser(t, st), 6, "", 33, 33, 33, 33, 34, 34, 34)

	// A high before calibration and two unscored days leave seven calibrated
	// lows by day -3. The last score still falls in today's window.
	always := dupUser(t, st)
	seed(always, 12, "short_history", 34)
	seed(always, 11, "", 33, 33, 33, 0, nil, 33, 33, 33, 33)
	seed(dupUser(t, st), 6, "no_hrv", 33, 33, 33, 33, 33, 33, 33)

	// Both windows reach back before the first output day. A 34 ends the
	// lifetime count permanently, even after another full low week.
	early := dupUser(t, st)
	seed(early, 33, "no_rhr", 33, 33, 33, 33, 33, 33, 33, 34, 33, 33, 33, 33, 33, 33, 33)

	// Last score on day -27. Still active on -21, gone on -20.
	// Neither a zero nor a NULL extends the window.
	seed(dupUser(t, st), 33, "", 33, 33, 33, 33, 33, 33, 33, 0, nil)

	deleted, smoke := dupUser(t, st), dupUser(t, st)
	for _, user := range []uuid.UUID{deleted, smoke} {
		seed(user, 6, "", 33, 33, 33, 33, 33, 33, 33)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO deleted_users (id) VALUES ($1)`, deleted); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO smoke_account (user_id) VALUES ($1)`, smoke); err != nil {
		t.Fatal(err)
	}

	sql, err := os.ReadFile("../../../scripts/sql/low_recovery_counts.sql")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	rows, err := tx.Query(ctx, string(sql))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	columns := rows.FieldDescriptions()
	wantColumns := []string{"day", "scored", "low_5_of_7", "never_left_low"}
	if len(columns) != len(wantColumns) {
		t.Fatalf("got %d columns, want only the date and three counts", len(columns))
	}
	for i, name := range wantColumns {
		if columns[i].Name != name {
			t.Fatalf("expected column %d to be %q", i+1, name)
		}
	}
	type counts struct{ scored, low5of7, neverLeftLow int }
	// Index by days ago. Omitted days must still appear with three zeros.
	want := [28]counts{
		27: {2, 2, 2},
		26: {1, 2, 1}, 25: {1, 2, 1}, 24: {1, 1, 1}, 23: {1, 1, 1},
		22: {1, 1, 1}, 21: {1, 1, 1}, 20: {1, 1, 0}, 19: {1, 1, 0},
		18: {0, 1, 0}, 17: {0, 1, 0},
		12: {1, 0, 0}, 11: {1, 0, 0}, 10: {1, 0, 0}, 9: {1, 0, 0},
		6: {4, 0, 0}, 5: {4, 1, 0}, 4: {4, 1, 0}, 3: {4, 1, 1},
		2: {3, 1, 1}, 1: {3, 1, 1}, 0: {3, 2, 2},
	}
	type result struct {
		day time.Time
		counts
	}
	results, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (result, error) {
		var r result
		err := row.Scan(&r.day, &r.scored, &r.low5of7, &r.neverLeftLow)
		return r, err
	})
	if err != nil {
		t.Fatal(err)
	}
	// Use a fresh transaction. PostgreSQL fixes current_date at transaction start.
	if !currentDate().Equal(today) {
		t.Fatal("crossed midnight, rerun")
	}
	if len(results) != len(want) {
		t.Fatalf("got %d days, want %d", len(results), len(want))
	}
	for n, r := range results {
		ago := len(want) - 1 - n
		if !r.day.Equal(today.AddDate(0, 0, -ago)) {
			t.Fatalf("unexpected date at row %d", n+1)
		}
		if got := r.counts; got != want[ago] {
			t.Errorf("%d days ago: got %+v, want %+v", ago, got, want[ago])
		}
	}
}
