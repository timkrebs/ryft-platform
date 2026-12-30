package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/testsupport/testdb"
)

func TestFlagsRefusedBeforeAnyConnection(t *testing.T) {
	id := uuid.New().String()
	env := func(v string) func(string) string { return func(string) string { return v } }
	for _, tc := range []struct {
		name string
		args []string
		env  string
	}{
		{"no mode", []string{"-user", id}, "postgres://x"},
		{"two modes", []string{"-user", id, "-check", "-apply"}, "postgres://x"},
		{"three modes", []string{"-user", id, "-check", "-apply", "-effect"}, "postgres://x"},
		{"no user", []string{"-check"}, "postgres://x"},
		{"bad user", []string{"-user", "not-a-uuid", "-check"}, "postgres://x"},
		{"nil user", []string{"-user", uuid.Nil.String(), "-check"}, "postgres://x"},
		{"extra arg", []string{"-user", id, "-check", "more"}, "postgres://x"},
		{"unknown flag", []string{"-user", id, "-check", "-all"}, "postgres://x"},
		{"no database", []string{"-user", id, "-check"}, ""},
		{"inventory without a window", []string{"-user", id, "-inventory"}, "postgres://x"},
		{"inventory without -to", []string{"-user", id, "-inventory", "-from", "2026-12-22"}, "postgres://x"},
		{"inventory without -from", []string{"-user", id, "-inventory", "-to", "2026-12-28"}, "postgres://x"},
		{"inventory reversed", []string{"-user", id, "-inventory", "-from", "2026-12-28", "-to", "2026-12-22"}, "postgres://x"},
		{"inventory not a date", []string{"-user", id, "-inventory", "-from", "2026-12-2", "-to", "2026-12-28"}, "postgres://x"},
		{"inventory too long", []string{"-user", id, "-inventory", "-from", "2026-01-01", "-to", "2026-12-28"}, "postgres://x"},
		{"inventory and check", []string{"-user", id, "-inventory", "-check", "-from", "2026-12-22", "-to", "2026-12-28"}, "postgres://x"},
		{"inventory and apply", []string{"-user", id, "-inventory", "-apply", "-from", "2026-12-22", "-to", "2026-12-28"}, "postgres://x"},
		{"window without inventory", []string{"-user", id, "-check", "-from", "2026-12-22", "-to", "2026-12-28"}, "postgres://x"},
		{"-from without inventory", []string{"-user", id, "-effect", "-from", "2026-12-22"}, "postgres://x"},
		{"inventory without user", []string{"-inventory", "-from", "2026-12-22", "-to", "2026-12-28"}, "postgres://x"},
		{"inventory without database", []string{"-user", id, "-inventory", "-from", "2026-12-22", "-to", "2026-12-28"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			if code := run(tc.args, &out, &errOut, env(tc.env)); code != 2 {
				t.Fatalf("exit %d, want 2", code)
			}
			if out.Len() != 0 || strings.TrimSpace(errOut.String()) != usage {
				t.Fatalf("printed %q / %q", out.String(), errOut.String())
			}
		})
	}
}

// SRE R5: a database that cannot be reached is exit 3 (the database step failed, nothing changed), never 1; the
// message names neither the URL nor the account.
func TestDatabaseFailureExitsThree(t *testing.T) {
	id := uuid.New().String()
	url := "postgres://synthetic@127.0.0.1:1/x?connect_timeout=2&sslmode=disable"
	for _, mode := range [][]string{{"-check"}, {"-apply"}, {"-effect"}, {"-inventory", "-from", "2026-12-22", "-to", "2026-12-28"}} {
		var out, errOut bytes.Buffer
		code := run(append([]string{"-user", id}, mode...), &out, &errOut, func(string) string { return url })
		if code != exitDatabase || out.Len() != 0 || !strings.Contains(errOut.String(), "nothing changed") ||
			strings.Contains(errOut.String(), "synthetic") || strings.Contains(errOut.String(), id) {
			t.Fatalf("%s: exit %d, %q / %q", mode, code, out.String(), errOut.String())
		}
	}
}

func TestFormats(t *testing.T) {
	for _, tc := range []struct {
		counts map[string]int
		want   string
	}{
		{map[string]int{}, "0 rows"},
		{nil, "0 rows"},
		{map[string]int{"sleep": 1}, "1 row: sleep 1"},
		{map[string]int{"sleep": 1, "hrv": 1}, "2 rows: hrv 1, sleep 1"},
		{map[string]int{"sleep": 2, "hrv": 1}, "3 rows: hrv 1, sleep 2"},
		{map[string]int{"hrv": 1, "x-unknown": 1}, "2 rows: hrv 1, other 1"},
	} {
		if got := rows(tc.counts); got != tc.want {
			t.Errorf("rows(%v) = %q, want %q", tc.counts, got, tc.want)
		}
	}
	got := effectLine(store.GarminEffect{HeldSleep: 2, HeldHRV: 1, FailedParse: 2, Days: 4, WithNight: 3, WithHRV: 4, Final: 2, Provisional: 1,
		Nights: 2, New: 1, Wins: 1, Replaces: 1, Stale: 1, NightChanges: 2, HRVStored: 2})
	want := "rows: held 3 (sleep 2, hrv 1), failed-parse 2; days queued for a rescore: 4; of them with an Apple Health night: 3; with an Apple Health HRV: 4; " +
		"nights 2 (new 1, would win 1); replaces a stored Garmin record: 1; stale: 1; days whose night changes: 2; " +
		"hrv stored, not scored before step 4: 2; nights final 2, provisional 1"
	if got != want {
		t.Fatalf("effect %q", got)
	}
	if got := effectLine(store.GarminEffect{Unparsed: 1}); !strings.HasSuffix(got, "; not parsed 1") {
		t.Fatalf("effect %q", got)
	}
}

// --- On Postgres (skips without RYFT_TEST_POSTGRES_URL), synthetic rows only. ---

type rig struct {
	pool        *pgxpool.Pool
	dsn         string
	user, other uuid.UUID
}

func newRig(t *testing.T) *rig {
	t.Helper()
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server")
	}
	ctx := context.Background()
	root, err := pgxpool.New(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	if err := db.EnsureServiceRoles(ctx, root); err != nil {
		t.Fatal(err)
	}
	_, dsn := testdb.Fresh(t, admin, "ryft_replaytest")
	pool, err := db.Connect(ctx, dsn, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	r := &rig{pool: pool, dsn: dsn, user: uuid.New(), other: uuid.New()}
	st := store.New(pool)
	for _, u := range []uuid.UUID{r.user, r.other} {
		if _, err := st.EnsureUser(ctx, store.Identity{ID: u, Email: "u@example.com"}); err != nil {
			t.Fatal(err)
		}
	}
	return r
}

func fixture(t *testing.T, kind string) string {
	t.Helper()
	raw, err := os.ReadFile("../../internal/connect/garmin/testdata/shapes/failed-" + kind + "-1.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// row inserts one synthetic Garmin inbox row received two days ago.
func (r *rig) row(t *testing.T, user uuid.UUID, provider, kind, record, state, code string) {
	t.Helper()
	r.rowWith(t, user, provider, kind, record, state, code, fixture(t, kind))
}

func (r *rig) rowWith(t *testing.T, user uuid.UUID, provider, kind, record, state, code, payload string) {
	t.Helper()
	var errCode *string
	if code != "" {
		errCode = &code
	}
	sum := sha256.Sum256([]byte(payload))
	if _, err := r.pool.Exec(context.Background(), `INSERT INTO provider_inbox
		(provider,kind,record_id,user_id,payload,payload_sha256,state,error,processed_at,received_at,attempts)
		VALUES ($1,$2,$3,$4,$5::jsonb,$6,$7::text,$8::text,
		        CASE WHEN $7::text='failed' THEN now()-interval '2 days' END, now()-interval '2 days', 1)`,
		provider, kind, record, user, payload, sum[:], state, errCode); err != nil {
		t.Fatal(err)
	}
}

// twoFailed is production's case: the account's one sleep and one hrv row failed with parse.
func (r *rig) twoFailed(t *testing.T) {
	r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-a", "failed", "parse")
	r.row(t, r.user, "garmin", connect.KindHRV, "rec-hrv-a", "failed", "parse")
}

// bystanders are rows the replay must never touch.
func (r *rig) bystanders(t *testing.T) {
	r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-expired", "failed", "expired")
	r.row(t, r.user, "garmin", connect.KindHRV, "rec-hrv-held", "held", "")
	r.row(t, r.other, "garmin", connect.KindSleep, "rec-sleep-other", "failed", "parse")
	r.row(t, r.user, "fake", connect.KindSleep, "rec-sleep-fake", "failed", "parse")
}

// snapshot is every inbox row's state, error, revision, attempts and xmin: a write of any row changes it.
func (r *rig) snapshot(t *testing.T) string {
	t.Helper()
	var s string
	if err := r.pool.QueryRow(context.Background(), `SELECT coalesce(string_agg(concat_ws(':', record_id, state, error, revision, attempts,
		processed_at IS NULL, received_at, hold_released_at, md5(payload::text), xmin::text), ',' ORDER BY id), '') FROM provider_inbox`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *rig) state(t *testing.T, record string) string {
	t.Helper()
	var s string
	if err := r.pool.QueryRow(context.Background(), `SELECT concat_ws(':', state, error, revision, attempts, (processed_at IS NULL)::text,
		(received_at < now()-interval '1 day')::text, (payload IS NOT NULL)::text) FROM provider_inbox WHERE record_id=$1`, record).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func (r *rig) run(t *testing.T, mode string) (int, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run([]string{"-user", r.user.String(), mode}, &out, &errOut, func(k string) string {
		if k == "DATABASE_URL" {
			return r.dsn
		}
		return ""
	})
	all := out.String() + errOut.String()
	r.private(t, all)
	return code, strings.TrimSpace(out.String())
}

// private fails when the output names an account, a record id or any fragment of a payload ("summaryId", not
// "summary": the inventory's HRV column is named summary).
func (r *rig) private(t *testing.T, s string) {
	t.Helper()
	for _, bad := range []string{r.user.String(), r.other.String(), "rec-", "summaryId", "summary-", "calendarDate", "2020-", "1600000", "qualifierKey", "{", "\""} {
		if strings.Contains(s, bad) {
			t.Fatalf("output %q contains %q", s, bad)
		}
	}
}

func TestReplayMovesExactlyTheTwoRowsOnPostgres(t *testing.T) {
	r := newRig(t)
	r.twoFailed(t)
	r.bystanders(t)
	before := map[string]string{}
	for _, rec := range []string{"rec-sleep-expired", "rec-hrv-held", "rec-sleep-other", "rec-sleep-fake"} {
		before[rec] = r.state(t, rec)
	}
	snap := r.snapshot(t)
	// Received two days ago: 7 days minus 2 left, rounded down.
	if code, out := r.run(t, "-check"); code != 0 || out != "2 rows: hrv 1, sleep 1; expires in 119 h"+held0 {
		t.Fatalf("check: %d %q", code, out)
	}
	if r.snapshot(t) != snap {
		t.Fatal("-check changed a row")
	}
	if code, out := r.run(t, "-apply"); code != 0 || out != "2 rows pending again: hrv 1, sleep 1; the next tick republishes them" {
		t.Fatalf("apply: %d %q", code, out)
	}
	// pending, error cleared, revision 2, attempts 0, processed_at cleared, received_at and payload kept.
	for _, rec := range []string{"rec-sleep-a", "rec-hrv-a"} {
		if got := r.state(t, rec); got != "pending:2:0:true:true:true" {
			t.Fatalf("%s: %s", rec, got)
		}
	}
	for rec, s := range before {
		if r.state(t, rec) != s {
			t.Fatalf("%s changed", rec)
		}
	}
	if n := r.count(t, `SELECT count(*) FROM outbox`); n != 0 {
		t.Fatalf("%d outbox rows: the replay writes no event", n)
	}
	// Once only: a second run finds nothing, changes nothing.
	snap = r.snapshot(t)
	if code, out := r.run(t, "-apply"); code != 1 || out != "0 rows; nothing changed" {
		t.Fatalf("second apply: %d %q", code, out)
	}
	if code, out := r.run(t, "-check"); code != 1 || out != "0 rows"+held0 {
		t.Fatalf("check after: %d %q", code, out)
	}
	if r.snapshot(t) != snap {
		t.Fatal("a second run changed a row")
	}
}

func TestReplayRefusesAnyOtherCountOnPostgres(t *testing.T) {
	for _, tc := range []struct {
		name string
		rows func(*rig, *testing.T)
		want string
	}{
		{"none", func(*rig, *testing.T) {}, "0 rows"},
		{"one", func(r *rig, t *testing.T) {
			r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-a", "failed", "parse")
		}, "1 row: sleep 1"},
		{"two sleep", func(r *rig, t *testing.T) {
			r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-a", "failed", "parse")
			r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-b", "failed", "parse")
		}, "2 rows: sleep 2"},
		{"three", func(r *rig, t *testing.T) {
			r.twoFailed(t)
			r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-b", "failed", "parse")
		}, "3 rows: hrv 1, sleep 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			tc.rows(r, t)
			r.bystanders(t)
			snap := r.snapshot(t)
			want := tc.want
			if want != "0 rows" {
				want += "; expires in 119 h"
			}
			if code, out := r.run(t, "-check"); code != 1 || out != want+held0 {
				t.Fatalf("check: %d %q", code, out)
			}
			if code, out := r.run(t, "-apply"); code != 1 || out != want+"; nothing changed" {
				t.Fatalf("apply: %d %q", code, out)
			}
			if r.snapshot(t) != snap {
				t.Fatal("a refused replay changed a row")
			}
		})
	}
}

// held0 is -check's last part when the account holds no sleep row from before the deploy.
const held0 = "; held from before the deploy: 0"

// SRE R4: -check counts the account's held sleep rows at version 0 (from before the hook ranked sleep): not a
// ranked one, not hrv, not another account's; the replay still runs.
func TestCheckCountsHeldRowsFromBeforeTheDeployOnPostgres(t *testing.T) {
	r := newRig(t)
	r.twoFailed(t)
	r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-old", "held", "")
	r.row(t, r.user, "garmin", connect.KindSleep, "rec-sleep-ranked", "held", "")
	r.row(t, r.user, "garmin", connect.KindHRV, "rec-hrv-old", "held", "")
	r.row(t, r.other, "garmin", connect.KindSleep, "rec-sleep-other-old", "held", "")
	r.exec(t, `UPDATE provider_inbox SET version=2199023255552 WHERE record_id='rec-sleep-ranked'`)
	if code, out := r.run(t, "-check"); code != 0 || out != "2 rows: hrv 1, sleep 1; expires in 119 h; held from before the deploy: 1" {
		t.Fatalf("check: %d %q", code, out)
	}
}

// Review 5: under 2 h before the earliest row's expiry (from hold_released_at when set) -check and -apply refuse,
// nothing changes; at 3 h they run.
func TestReplayRefusesCloseToTheExpiryOnPostgres(t *testing.T) {
	for _, tc := range []struct {
		name, set string
		code      int
		check     string
	}{
		{"one hour left", `received_at=now()-interval '7 days'+interval '1 hour 30 minutes'`, 1, "2 rows: hrv 1, sleep 1; expires in 1 h; too late, under 2 h left"},
		{"released, one hour left", `received_at=now()-interval '20 days', hold_released_at=now()-interval '7 days'+interval '1 hour 30 minutes'`, 1,
			"2 rows: hrv 1, sleep 1; expires in 1 h; too late, under 2 h left"},
		{"three hours left", `received_at=now()-interval '7 days'+interval '3 hours 30 minutes'`, 0, "2 rows: hrv 1, sleep 1; expires in 3 h"},
		{"account blocked", ``, 1, "2 rows: hrv 1, sleep 1; expires in 119 h; account blocked"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.twoFailed(t)
			if tc.set == "" {
				r.exec(t, `UPDATE users SET blocked_at=now() WHERE id=$1`, r.user)
			} else {
				r.exec(t, `UPDATE provider_inbox SET `+tc.set+` WHERE record_id='rec-sleep-a'`)
			}
			snap := r.snapshot(t)
			if code, out := r.run(t, "-check"); code != tc.code || out != tc.check+held0 {
				t.Fatalf("check: %d %q", code, out)
			}
			if tc.code == 0 {
				return
			}
			if code, out := r.run(t, "-apply"); code != 1 || out != tc.check+"; nothing changed" {
				t.Fatalf("apply: %d %q", code, out)
			}
			if r.snapshot(t) != snap {
				t.Fatal("a refused replay changed a row")
			}
		})
	}
}

func TestStateLine(t *testing.T) {
	two := map[string]int{"hrv": 1, "sleep": 1}
	for _, tc := range []struct {
		st   store.ReplayState
		want string
	}{
		{store.ReplayState{Counts: map[string]int{}}, "0 rows"},
		{store.ReplayState{Counts: two, Left: 70*time.Hour + 59*time.Minute}, "2 rows: hrv 1, sleep 1; expires in 70 h"},
		{store.ReplayState{Counts: two, Left: 2 * time.Hour}, "2 rows: hrv 1, sleep 1; expires in 2 h"},
		{store.ReplayState{Counts: two, Left: 119 * time.Minute}, "2 rows: hrv 1, sleep 1; expires in 1 h; too late, under 2 h left"},
		{store.ReplayState{Counts: two, Left: -time.Hour}, "2 rows: hrv 1, sleep 1; expires in 0 h; too late, under 2 h left"},
		{store.ReplayState{Counts: two, Left: 70 * time.Hour, Blocked: true}, "2 rows: hrv 1, sleep 1; expires in 70 h; account blocked"},
		{store.ReplayState{Counts: map[string]int{}, Blocked: true}, "0 rows; account blocked"},
	} {
		if got := stateLine(tc.st); got != tc.want {
			t.Errorf("%v: %q, want %q", tc.st.Left, got, tc.want)
		}
	}
	if !(store.ReplayState{Counts: two, Left: 2 * time.Hour}).Ready() || (store.ReplayState{Counts: two, Left: 119 * time.Minute}).Ready() {
		t.Fatal("Ready at the 2 h edge")
	}
	if (store.ReplayState{Counts: two, Left: 70 * time.Hour, Blocked: true}).Ready() {
		t.Fatal("Ready for a blocked account")
	}
}

func TestEffectCountsAndChangesNothingOnPostgres(t *testing.T) {
	r := newRig(t)
	r.twoFailed(t)
	r.bystanders(t)
	// A HealthKit HRV sample at the start of the failed HRV record's night.
	rec, err := garmin.New(garmin.Config{}).ParseRecord(connect.KindHRV, []byte(fixture(t, connect.KindHRV)))
	if err != nil || len(rec.Samples) == 0 {
		t.Fatal("hrv fixture")
	}
	if _, err := r.pool.Exec(context.Background(), `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source)
		VALUES ($1,'hrv_sdnn',$2,$2,40,'ms','Apple Watch')`, r.user, rec.Samples[0].Start); err != nil {
		t.Fatal(err)
	}
	snap := r.snapshot(t)
	code, out := r.run(t, "-effect")
	if code != 0 || !strings.HasPrefix(out, "rows: held 1 (sleep 0, hrv 1), failed-parse 2; days queued for a rescore: ") ||
		!strings.Contains(out, "of them with an Apple Health night: 0; with an Apple Health HRV: 1;") || !strings.HasSuffix(out, "nights final 1, provisional 0") {
		t.Fatalf("effect: %d %q", code, out)
	}
	if r.snapshot(t) != snap {
		t.Fatal("-effect changed a row")
	}
}

// A synthetic Garmin night: 22:30 to 06:40 in the account's default zone (Europe/Berlin), light, deep and rem
// back to back, so every second of it is asleep.
var (
	nightStart = time.Date(2026, 12, 23, 21, 30, 0, 0, time.UTC)
	nightEnd   = nightStart.Add(29400 * time.Second)
)

func nightPayload(validation string) string {
	at := func(from, to int64) string {
		return fmt.Sprintf(`[{"startTimeInSeconds":%d,"endTimeInSeconds":%d}]`, nightStart.Unix()+from, nightStart.Unix()+to)
	}
	return fmt.Sprintf(`{"userId":"user-1","summaryId":"summary-1","calendarDate":"2026-12-24","startTimeInSeconds":%d,
		"startTimeOffsetInSeconds":3600,"durationInSeconds":29400,"validation":%q,
		"sleepLevelsMap":{"light":%s,"deep":%s,"rem":%s}}`,
		nightStart.Unix(), validation, at(0, 10000), at(10000, 20000), at(20000, 29400))
}

// garminNight is the parsed night: its segments and its asleep time.
func garminNight(t *testing.T) ([]model.SleepSegment, time.Duration) {
	t.Helper()
	rec, err := garmin.New(garmin.Config{}).ParseRecord(connect.KindSleep, []byte(nightPayload("ENHANCED_FINAL")))
	if err != nil || len(rec.Sleep) == 0 || rec.NightState != model.RecordFinal {
		t.Fatalf("synthetic night: %v", err)
	}
	var asleep time.Duration
	for _, s := range rec.Sleep {
		switch s.Stage {
		case model.SleepDeep, model.SleepREM, model.SleepCore, model.SleepAsleep:
			asleep += s.End.Sub(s.Start)
		}
	}
	if asleep < time.Hour {
		t.Fatalf("synthetic night asleep %v", asleep)
	}
	return rec.Sleep, asleep
}

// The synthetic night parses final and provisional, and ends in scoring's window of 24 Dec in Berlin.
func TestSyntheticNight(t *testing.T) {
	garminNight(t)
	rec, err := garmin.New(garmin.Config{}).ParseRecord(connect.KindSleep, []byte(nightPayload("ENHANCED_TENTATIVE")))
	if err != nil || rec.NightState != model.RecordProvisional {
		t.Fatalf("provisional: %v %q", err, rec.NightState)
	}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no zone data")
	}
	from, to := nightRule.Window(time.Date(2026, 12, 24, 0, 0, 0, 0, berlin))
	if nightEnd.Before(from) || !nightEnd.Before(to) {
		t.Fatal("the night is not in its window")
	}
}

func (r *rig) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(context.Background(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// appleSleep stores a non-direct segment ending at end.
func (r *rig) appleSleep(t *testing.T, start, end time.Time, stage string) {
	t.Helper()
	r.exec(t, `INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source) VALUES ($1,$2,$3,$4,'Apple Watch')`, r.user, start, end, stage)
}

// The nights under scoring's own rule (effect.md): new, would win, never a sum, the tie to the name that sorts
// first; a stored Garmin record replaced, a provisional record over a stored final one stale.
func TestEffectNightsUnderScoringsRuleOnPostgres(t *testing.T) {
	segs, asleep := garminNight(t)
	lo, hi := nightStart, nightEnd
	final, provisional := nightPayload("ENHANCED_FINAL"), nightPayload("ENHANCED_TENTATIVE")
	stored := func(state string) func(*rig, *testing.T) {
		return func(r *rig, t *testing.T) {
			r.exec(t, `INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source,origin,vendor,record_id,record_state)
				VALUES ($1,$2,$3,'asleep','ryft-direct-garmin','direct','garmin','sleep:stored-a',$4)`, r.user, lo, hi, state)
		}
	}
	for _, tc := range []struct {
		name    string
		payload string
		setup   func(*rig, *testing.T)
		want    string
	}{
		{"garmin only", final, func(*rig, *testing.T) {},
			"nights 1 (new 1, would win 0); replaces a stored Garmin record: 0; stale: 0; days whose night changes: 1;"},
		{"shorter than apple health", final, func(r *rig, t *testing.T) {
			r.appleSleep(t, hi.Add(-asleep-time.Hour), hi.Add(-time.Minute), model.SleepAsleep)
		}, "nights 1 (new 0, would win 0); replaces a stored Garmin record: 0; stale: 0; days whose night changes: 0;"},
		{"longer than apple health", final, func(r *rig, t *testing.T) {
			r.appleSleep(t, hi.Add(-2*time.Minute), hi.Add(-time.Minute), model.SleepAsleep)
		}, "nights 1 (new 0, would win 1); replaces a stored Garmin record: 0; stale: 0; days whose night changes: 1;"},
		{"tie goes to the name that sorts first", final, func(r *rig, t *testing.T) {
			for _, s := range segs {
				r.appleSleep(t, s.Start, s.End, s.Stage)
			}
		}, "nights 1 (new 0, would win 0); replaces a stored Garmin record: 0; stale: 0; days whose night changes: 0;"},
		{"replaces a stored provisional record", final, stored(model.RecordProvisional),
			"nights 1 (new 1, would win 0); replaces a stored Garmin record: 1; stale: 0; days whose night changes: 1;"},
		{"provisional over a stored final is stale", provisional, stored(model.RecordFinal),
			"nights 0 (new 0, would win 0); replaces a stored Garmin record: 0; stale: 1; days whose night changes: 0;"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			r.exec(t, `UPDATE users SET tz='Europe/Berlin' WHERE id=$1`, r.user)
			r.rowWith(t, r.user, "garmin", connect.KindSleep, "rec-sleep-a", "held", "", tc.payload)
			tc.setup(r, t)
			snap := r.snapshot(t)
			code, out := r.run(t, "-effect")
			if code != 0 || !strings.Contains(out, tc.want) || !strings.Contains(out, "hrv stored, not scored before step 4: 0;") {
				t.Fatalf("effect: %d %q", code, out)
			}
			if r.snapshot(t) != snap {
				t.Fatal("-effect changed a row")
			}
		})
	}
}

func (r *rig) count(t *testing.T, q string) int {
	t.Helper()
	var n int
	if err := r.pool.QueryRow(context.Background(), q).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
