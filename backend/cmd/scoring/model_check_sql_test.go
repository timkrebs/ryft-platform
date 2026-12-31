package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const modelCheckSQL = "../../../scripts/sql/model_2026_12_5_check.sql"

// The every-account check after the 2026.12.5 recompute (D479) reads the job's own window: per account the 455 local
// dates rescoreChunks gives for the execution's start, cutoff - 454 to cutoff, in the account's zone. Accounts in
// zones on both sides of the date line, a start inside both of Berlin's clock changes and an evening start in New
// York put the cutoff on another date than UTC's; each case's rows one day before, on the first and last date of the
// window and one day after land in before_window, window and after_cutoff. An account without consent is counted
// apart. The query runs in a READ ONLY transaction and prints no account (skips without RYFT_TEST_POSTGRES_URL).
func TestModelCheckSQLIsTheJobsWindowOnPostgres(t *testing.T) {
	st, _, _, pool := scoringStoreAndPool(t)
	ctx := t.Context()
	raw, err := os.ReadFile(modelCheckSQL)
	if err != nil {
		t.Fatal(err)
	}
	query := string(raw)
	if n := strings.Count(sqlCode(query), "JOB_START"); n != 2 {
		t.Fatalf("JOB_START appears %d times in the statement, want 2", n)
	}
	newUser := func(zone string, consent bool) uuid.UUID {
		id := uuid.New()
		if _, err := st.EnsureUser(ctx, store.Identity{ID: id}); err != nil {
			t.Fatal(err)
		}
		if _, err := st.UpdateUser(ctx, id, model.UserPatch{TZ: &zone}, nil); err != nil {
			t.Fatal(err)
		}
		if consent {
			if err := st.GrantConsent(ctx, id, "2026-12-08", nil); err != nil {
				t.Fatal(err)
			}
		}
		return id
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run := func(job time.Time) []string {
		t.Helper()
		tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(ctx) }()
		rows, err := tx.Query(ctx, strings.ReplaceAll(query, "JOB_START", job.UTC().Format("2006-01-02 15:04:05+00")))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for rows.Next() {
			var consent, part, mv, label string
			var hrv bool
			var days, accounts int64
			if err := rows.Scan(&consent, &part, &mv, &label, &hrv, &days, &accounts); err != nil {
				t.Fatal(err)
			}
			out = append(out, fmt.Sprintf("%s %s %s %s %v %d %d", consent, part, mv, label, hrv, days, accounts))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Left as is, the query fails rather than read a window.
	if tx, err := pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly}); err == nil {
		if _, err := tx.Exec(ctx, query); err == nil {
			t.Fatal("the query ran without a JOB_START")
		}
		_ = tx.Rollback(ctx)
	}

	for _, tc := range []struct {
		name, zone string
		job        time.Time
	}{
		{"Berlin, the end of year", "Europe/Berlin", time.Date(2026, 12, 31, 10, 30, 0, 0, time.UTC)},
		{"ahead of UTC, already tomorrow", "Pacific/Kiritimati", time.Date(2026, 12, 31, 10, 30, 0, 0, time.UTC)},
		{"behind UTC, still yesterday", "Pacific/Pago_Pago", time.Date(2026, 12, 31, 10, 30, 0, 0, time.UTC)},
		{"Berlin, the night clocks go forward", "Europe/Berlin", time.Date(2026, 3, 29, 0, 30, 0, 0, time.UTC)},
		{"Berlin, the night clocks go back", "Europe/Berlin", time.Date(2026, 10, 25, 22, 30, 0, 0, time.UTC)},
		{"New York, the evening before", "America/New_York", time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)},
	} {
		loc, err := time.LoadLocation(tc.zone)
		if err != nil {
			t.Skip("no zone data")
		}
		chunks := rescoreChunks(tc.job.In(loc), 455)
		from, _ := time.Parse(time.DateOnly, chunks[0].from)
		to, _ := time.Parse(time.DateOnly, chunks[len(chunks)-1].to)
		if to.Format(time.DateOnly) != tc.job.In(loc).Format(time.DateOnly) || int(to.Sub(from).Hours()/24) != 454 {
			t.Fatalf("%s: the job's window %s..%s", tc.name, chunks[0].from, chunks[len(chunks)-1].to)
		}
		day := func(d time.Time) string { return d.Format(time.DateOnly) }
		user := newUser(tc.zone, true)
		exec(`INSERT INTO daily_scores (user_id, day, model_version, hrv_ms, hrv_metric) VALUES
			($1, $2::date, '2026.12.4', NULL, NULL),
			($1, $3::date, '2026.12.5', 40.5, 'rmssd'),
			($1, $4::date, '2026.12.5', NULL, NULL),
			($1, $5::date, '2026.12.5', 47.5, 'sdnn')`,
			user, day(from.AddDate(0, 0, -1)), day(from), day(to), day(to.AddDate(0, 0, 1)))
		// An account without consent in force, a 2026.12.4 day on the job's UTC date.
		skipped := newUser("UTC", false)
		exec(`INSERT INTO daily_scores (user_id, day, model_version) VALUES ($1, $2::date, '2026.12.4')`, skipped, day(tc.job.UTC()))

		got := run(tc.job)
		want := []string{
			"in_force after_cutoff 2026.12.5 sdnn true 1 1",
			"in_force before_window 2026.12.4 none false 1 1",
			"in_force window 2026.12.5 none false 1 1",
			"in_force window 2026.12.5 rmssd true 1 1",
			"none window 2026.12.4 none false 1 1",
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s (window %s..%s):\n got %q\nwant %q", tc.name, day(from), day(to), got, want)
		}
		printed := strings.Join(got, "\n")
		for _, bad := range []string{user.String(), skipped.String(), "40.5", "47.5"} {
			if strings.Contains(printed, bad) {
				t.Fatalf("%s: printed %q", tc.name, bad)
			}
		}
		exec(`DELETE FROM daily_scores WHERE user_id = $1 OR user_id = $2`, user, skipped)
	}
}

// sqlCode is the file without its comment lines, joined by spaces.
func sqlCode(s string) string {
	var code []string
	for _, line := range strings.Split(s, "\n") {
		if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "--") {
			code = append(code, l)
		}
	}
	return strings.Join(code, " ")
}

// The check is one SELECT: nothing in it writes.
func TestModelCheckSQLReadsOnly(t *testing.T) {
	raw, err := os.ReadFile(modelCheckSQL)
	if err != nil {
		t.Fatal(err)
	}
	body := " " + strings.ToUpper(sqlCode(string(raw))) + " "
	for _, w := range []string{"INSERT", "UPDATE", "DELETE", "MERGE", "TRUNCATE", "DROP", "ALTER", "CREATE", "GRANT",
		"REVOKE", "COPY", "CALL", "DO", "SET", "COMMIT"} {
		if regexp.MustCompile(`\b` + w + `\b`).MatchString(body) {
			t.Errorf("the check contains %q", w)
		}
	}
	// No account leaves it: user_id only inside count(DISTINCT …) and the join.
	if regexp.MustCompile(`SELECT[^;]*\bS\.USER_ID\s*(,|AS|FROM)`).MatchString(body) {
		t.Error("the check selects an account")
	}
	if !strings.HasPrefix(strings.TrimSpace(body), "WITH") || strings.Count(body, ";") != 1 {
		t.Error("the check is not one statement")
	}
}
