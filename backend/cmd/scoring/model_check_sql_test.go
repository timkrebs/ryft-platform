package main

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const modelCheckDir = "../../../scripts/model_2026_12_5_check/"

// needTool is a tool the check needs: skipped locally without it, an error in CI.
func needTool(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("%s is not installed on the CI runner", name)
		}
		t.Skipf("%s is not installed", name)
	}
	return p
}

// jobLine is one log line of the rescore job as Cloud Logging stores it: the job's logger (logx.NewCloud) writes it,
// and gcloud logging read returns it as an entry's jsonPayload.
func jobLine(t *testing.T, level slog.Level, msg string, args ...any) map[string]any {
	t.Helper()
	var buf bytes.Buffer
	logx.NewCloud(&buf, "scoring-rescore", slog.LevelInfo, "").Log(t.Context(), level, msg, args...)
	var payload map[string]any
	if err := json.Unmarshal(buf.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	return map[string]any{"jsonPayload": payload, "resource": map[string]any{"type": "cloud_run_job"}}
}

// runModelCheck runs check.sh's pipeline: the entries through run.jq, the result as psql's run variable on stdin,
// then check.sql as ryft_api.
func runModelCheck(t *testing.T, dsn string, entries []map[string]any) string {
	t.Helper()
	jq, psql := needTool(t, "jq"), needTool(t, "psql")
	raw, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	var run bytes.Buffer
	cmd := exec.Command(jq, "-c", "-f", modelCheckDir+"run.jq")
	cmd.Stdin, cmd.Stdout = bytes.NewReader(raw), &run
	if err := cmd.Run(); err != nil {
		t.Fatalf("run.jq: %v", err)
	}
	ref := strings.TrimSpace(run.String())
	if strings.ContainsAny(ref, `'\`) {
		t.Fatal("run reference with a quote or backslash")
	}
	body, err := os.ReadFile(modelCheckDir + "check.sql")
	if err != nil {
		t.Fatal(err)
	}
	var stdin, out bytes.Buffer
	stdin.WriteString(`\set run '` + ref + "'\nSET ROLE ryft_api;\n")
	stdin.Write(body)
	cmd = exec.Command(psql, "-X", "-q", "-w", "-v", "ON_ERROR_STOP=1", "-A", "-F", " | ", dsn, "-f", "-")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = &stdin, &out, &out
	if err := cmd.Run(); err != nil {
		t.Fatalf("check.sql: %v\n%s", err, out.String())
	}
	return out.String()
}

// The every-account check judges each account by the run's own decision (owner's review, 2026-12-31 11:06): the
// logged first day, not the run's start in the zone the account has at the check. The three counter-cases are an
// account the job reached after local midnight while the run started before it, a zone changed after the run, and a
// consent withdrawn after the run (and one granted after a skip). An account without a run line, or with two
// decisions, is unclear. Each rescored account's 455 days stay inside its window; no recomputed day lands after it.
// psql as ryft_api in a READ ONLY transaction; no account or value is printed (skips without RYFT_TEST_POSTGRES_URL).
func TestModelCheckIsTheRunsDecisionOnPostgres(t *testing.T) {
	st, _, _, pool := scoringStoreAndPool(t)
	ctx := t.Context()
	berlin, err1 := time.LoadLocation("Europe/Berlin")
	newYork, err2 := time.LoadLocation("America/New_York")
	if err1 != nil || err2 != nil {
		t.Skip("no zone data")
	}
	newUser := func(zone string, consent bool) uuid.UUID {
		t.Helper()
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
	// recomputed: the job's 455 days from first at 2026.12.5, and the 2026.12.4 day just before.
	recomputed := func(id uuid.UUID, first string) {
		exec(`INSERT INTO daily_scores (user_id, day, model_version) VALUES ($1, $2::date - 1, '2026.12.4')`, id, first)
		exec(`INSERT INTO daily_scores (user_id, day, model_version, hrv_ms, hrv_metric)
			SELECT $1, g::date, '2026.12.5', 40.5, 'rmssd' FROM generate_series($2::date, $2::date + 454, interval '1 day') g`, id, first)
	}
	// firstDay is what the job logs for an account it reaches at at: rescoreChunks for the local today then.
	firstDay := func(at time.Time) string { return rescoreChunks(at, 455)[0].from }

	runStart := time.Date(2026, 12, 30, 22, 59, 50, 0, time.UTC) // 23:59:50 in Berlin
	var entries []map[string]any
	rescored := func(id uuid.UUID, first string) {
		entries = append(entries, jobLine(t, slog.LevelInfo, "user rescored", "user_id", id, "from", first, "chunks", 2, "n", 1, "of", 7))
	}

	// Berlin, reached before midnight; a later day scored by the deployed service is after the window.
	before := newUser("Europe/Berlin", true)
	first := firstDay(runStart.Add(5 * time.Second).In(berlin))
	recomputed(before, first)
	exec(`INSERT INTO daily_scores (user_id, day, model_version) VALUES ($1, $2::date + 455, '2026.12.5')`, before, first)
	rescored(before, first)

	// Started 23:59:50, reached 00:00:10: the job's day is the 31st, one past the run start's.
	after := newUser("Europe/Berlin", true)
	first = firstDay(runStart.Add(20 * time.Second).In(berlin))
	if first == firstDay(runStart.In(berlin)) {
		t.Fatal("the counter-case does not cross midnight")
	}
	recomputed(after, first)
	rescored(after, first)

	// Started 23:01 UTC, reached 17 s later in Berlin, New York at the check.
	moved := newUser("Europe/Berlin", true)
	reached := time.Date(2026, 12, 30, 23, 1, 17, 0, time.UTC)
	first = firstDay(reached.In(berlin))
	if first == firstDay(time.Date(2026, 12, 30, 23, 1, 0, 0, time.UTC).In(newYork)) {
		t.Fatal("the zone change does not move the day")
	}
	recomputed(moved, first)
	rescored(moved, first)
	zone := "America/New_York"
	if _, err := st.UpdateUser(ctx, moved, model.UserPatch{TZ: &zone}, nil); err != nil {
		t.Fatal(err)
	}

	// Consent in force during the run, withdrawn before the check.
	withdrawn := newUser("Europe/Berlin", true)
	first = firstDay(runStart.Add(time.Minute).In(berlin))
	recomputed(withdrawn, first)
	rescored(withdrawn, first)
	if err := st.RevokeConsent(ctx, withdrawn); err != nil {
		t.Fatal(err)
	}

	// Skipped by the run, consent granted after it.
	skipped := newUser("Europe/Berlin", false)
	exec(`INSERT INTO daily_scores (user_id, day, model_version) VALUES ($1, '2026-12-01', '2026.12.4')`, skipped)
	entries = append(entries, jobLine(t, slog.LevelInfo, "user skipped, no consent", "user_id", skipped, "n", 5, "of", 7))
	if err := st.GrantConsent(ctx, skipped, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}

	// No line for this account; two decisions for that one.
	unlogged := newUser("Europe/Berlin", true)
	exec(`INSERT INTO daily_scores (user_id, day, model_version) VALUES ($1, '2026-12-01', '2026.12.4')`, unlogged)
	twice := newUser("Europe/Berlin", true)
	exec(`INSERT INTO daily_scores (user_id, day, model_version) VALUES ($1, '2026-12-01', '2026.12.4')`, twice)
	rescored(twice, firstDay(runStart.In(berlin)))
	entries = append(entries, jobLine(t, slog.LevelWarn, "rescore user", "user_id", twice, "err", "synthetic"))

	done := jobLine(t, slog.LevelInfo, "rescore done", "users", 7, "skipped", 1, "failed", 1, "model_version", "2026.12.5", "took", "1m0s")
	out := runModelCheck(t, pool.Config().ConnString(), append(entries, done))

	lines := strings.Split(strings.TrimSpace(out), "\n")
	for _, want := range []string{
		"on",
		"yes | 7 | 7",
		"rescored | in_force | after_window | 2026.12.5 | none | no | 1 | 1",
		"rescored | in_force | before_window | 2026.12.4 | none | no | 3 | 3",
		"rescored | in_force | window | 2026.12.5 | rmssd | yes | 1365 | 3",
		"rescored | none | before_window | 2026.12.4 | none | no | 1 | 1",
		"rescored | none | window | 2026.12.5 | rmssd | yes | 455 | 1",
		"skipped | in_force | - | 2026.12.4 | none | no | 1 | 1",
		"unclear | in_force | - | 2026.12.4 | none | no | 2 | 2",
		"rescored | in_force | 3",
		"rescored | none | 1",
		"skipped | in_force | 1",
		"unclear | in_force | 3",
	} {
		if !slices.Contains(lines, want) {
			t.Errorf("missing %q in\n%s", want, out)
		}
	}
	if n := strings.Count(out, "after_window"); n != 1 {
		t.Errorf("after_window %d times: a recomputed day left its window\n%s", n, out)
	}
	for _, id := range []uuid.UUID{before, after, moved, withdrawn, skipped, unlogged, twice} {
		if strings.Contains(out, id.String()) {
			t.Fatal("the check printed an account")
		}
	}
	for _, bad := range []string{"40.5", first, "synthetic"} {
		if strings.Contains(out, bad) {
			t.Fatalf("the check printed %q", bad)
		}
	}

	// Without the run's end line every account is still judged by its own line, and the run reads as not done.
	if out := runModelCheck(t, pool.Config().ConnString(), entries); !strings.Contains(out, "\nno | -1 | 7\n") {
		t.Errorf("an unfinished run:\n%s", out)
	}
	// No run reference at all: every account is unclear.
	out = runModelCheck(t, pool.Config().ConnString(), nil)
	if strings.Contains(out, "rescored") || !strings.Contains(out, "unclear | in_force | 7") {
		t.Errorf("no run reference:\n%s", out)
	}
}

// The check reads only: one READ ONLY transaction that ends in ROLLBACK, no write statement, and the run reference
// reaches psql on stdin only. rescore.go still logs the lines run.jq reads, with the keys it reads.
func TestModelCheckFilesReadOnly(t *testing.T) {
	sql, err := os.ReadFile(modelCheckDir + "check.sql")
	if err != nil {
		t.Fatal(err)
	}
	var code []string
	for _, line := range strings.Split(string(sql), "\n") {
		l := strings.TrimSpace(line)
		if l != "" && !strings.HasPrefix(l, "--") && !strings.HasPrefix(l, `\`) {
			code = append(code, strings.ToUpper(l))
		}
	}
	body := strings.Join(code, " ")
	for _, w := range []string{"INSERT", "UPDATE", "DELETE", "MERGE", "TRUNCATE", "DROP", "ALTER", "CREATE", "GRANT",
		"REVOKE", "COPY", "CALL", "DO", "SET", "COMMIT", "LOCK"} {
		if regexp.MustCompile(`\b` + w + `\b`).MatchString(body) {
			t.Errorf("check.sql contains %q", w)
		}
	}
	if !strings.HasPrefix(body, "BEGIN TRANSACTION READ ONLY;") || !strings.HasSuffix(body, "ROLLBACK;") {
		t.Error("check.sql is not one READ ONLY transaction ending in ROLLBACK")
	}

	sh, err := os.ReadFile(modelCheckDir + "check.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"set +x", "umask 077", `printf "\\\\set run '%s'\n" "$run"; cat "$here/check.sql"; } |`, "-f -"} {
		if !strings.Contains(string(sh), want) {
			t.Errorf("check.sh lacks %q", want)
		}
	}
	if strings.Contains(string(sh), "-v run") || strings.Contains(string(sh), "echo \"$run") {
		t.Error("check.sh puts the run reference outside psql's stdin")
	}

	job, err := os.ReadFile("rescore.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`log.Info("user rescored", "user_id", id, "from", chunks[0].from,`,
		`log.Info("user skipped, no consent", "user_id", id,`,
		`log.Warn("rescore user", "user_id", id,`,
		`log.Warn("load user", "user_id", id,`,
		`log.Info("rescore done", "users", len(users),`,
	} {
		if !strings.Contains(string(job), want) {
			t.Errorf("rescore.go no longer logs %s", want)
		}
	}
}
