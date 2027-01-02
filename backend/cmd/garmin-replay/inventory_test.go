package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

func row(day, signal, source, deliv, state, left, stored, window, value, summary, sumWin, reason string) string {
	return fmt.Sprintf(rowFormat, day, signal, source, deliv, state, left, stored, window, value, summary, sumWin, reason)
}

func scoreRow(day, present, model, hrv, metric, coverage string) string {
	return fmt.Sprintf(scoreFormat, day, present, model, hrv, metric, coverage)
}

// maxInventoryLine is the widest line the inventory prints (the day table with the longest reason).
const maxInventoryLine = 120

// The output is states, yes/no, hours and dates: lines within maxInventoryLine characters, unknown permission names as
// "other", a zone that does not load and a version that is not a date never printed.
func TestInventoryFormat(t *testing.T) {
	cells := map[store.InventoryKey]store.InventoryCell{}
	for _, sig := range store.InventorySignals {
		for _, src := range store.InventorySources {
			cells[store.InventoryKey{Signal: sig, Source: src}] = store.InventoryCell{HoursLeft: -1, Reason: store.ReasonNoSamples}
		}
	}
	cells[store.InventoryKey{Signal: store.InventoryRespiration, Source: store.InventoryDirect}] = store.InventoryCell{
		Delivery: true, State: store.DeliveryProcessing, HoursLeft: -1, Reason: store.ReasonOtherSourceWon}
	cells[store.InventoryKey{Signal: store.InventoryHRV, Source: store.InventoryDirect}] = store.InventoryCell{
		Delivery: true, State: store.DeliveryHeld, HoursLeft: 288, Reason: store.ReasonHeld, Summary: true}
	// A summary flag on another cell never prints: the column is Garmin's HRV only.
	cells[store.InventoryKey{Signal: store.InventoryHRV, Source: store.InventoryApple}] = store.InventoryCell{
		HoursLeft: -1, Stored: true, InWindow: true, Value: true, Summary: true, SummaryInWindow: true}
	day := store.InventoryDay{Day: "2026-12-24", Cells: cells}
	inv := store.Inventory{Link: "needs_reauth", Permissions: []string{"SYNTHETIC_B", "HEALTH_EXPORT", "SYNTHETIC_A", "ACTIVITY_EXPORT"},
		Consent: "synthetic-version", Zone: "Synthetic/Nowhere", ZoneValid: false, Window: []store.InventoryDay{day},
		History: []store.InventoryDay{day}, Earliest: map[store.InventoryKey]string{{Signal: store.InventoryHRV, Source: store.InventoryApple}: "2026-12-24"},
		Undated: map[string]int{"sleep processed": 2, "hrv failed": 1},
		Replay:  store.ReplayState{Counts: map[string]int{"hrv": 1, "sleep": 1}, Left: 3 * time.Hour}}
	known := permissionLabel(garmin.New(garmin.Config{}))
	var out bytes.Buffer
	writeInventory(&out, inv, nil, "2026-12-24", "2026-12-24", known)
	s := out.String()
	for _, want := range []string{
		"account: link active yes (needs_reauth); blocked no; zone invalid (days in UTC)\n",
		"consent in force names Garmin: no (version other)\n",
		"permissions: activity, health, other\n",
		row("day", "signal", "source", "deliv", "state", "left", "stored", "window", "value", "summary", "sum_win", "reason"),
		row("2026-12-24", "hrv", "direct", "yes", "held", "288h", "no", "no", "no", "yes", "no", "held"),
		row("2026-12-24", "hrv", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "n/a", "n/a", "-"),
		row("2026-12-24", "respiration", "direct", "yes", "processing", "-", "no", "no", "no", "n/a", "n/a", "other_source_won"),
		row("2026-12-24", "spo2", "direct", "no", "-", "-", "no", "no", "no", "n/a", "n/a", "no_samples"),
		// Config: without SCORES_DATABASE_URL the stored scores are not read, one line, after the window table.
		"no_samples\nstored scores: not read (SCORES_DATABASE_URL unset)\nhistory: every day with a delivery or a sample: 1\n",
		"earliest usable day, hrv: direct none, apple 2026-12-24\n",
		"earliest usable day, spo2: direct none, apple none\n",
		"deliveries without a day: hrv failed 1, sleep processed 2\n",
		"replay pair (failed hrv 1 + failed sleep 1, error parse, ≥2 h left): yes\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	if strings.Contains(s, "stored scores (daily_scores)") {
		t.Error("a table for scores that were not read")
	}
	for _, bad := range []string{"SYNTHETIC", "synthetic", "Nowhere", "EXPORT"} {
		if strings.Contains(s, bad) {
			t.Errorf("printed %q", bad)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if n := len([]rune(line)); n > maxInventoryLine {
			t.Errorf("%d characters: %q", n, line)
		}
	}
	// The longest reason and state still fit.
	for _, r := range store.InventoryReasons {
		if n := len(row("2026-12-24", "respiration", "direct", "yes", "processing", "336h", "yes", "yes", "yes", "n/a", "n/a", r)); n > maxInventoryLine+1 {
			t.Errorf("reason %s: %d characters", r, n)
		}
	}
	inv.Blocked, inv.ZoneValid, inv.Zone, inv.Consent, inv.Link, inv.Permissions = true, true, "Europe/Berlin", "2026-12-23", "", nil
	out.Reset()
	writeInventory(&out, inv, nil, "2026-12-24", "2026-12-24", known)
	if s := out.String(); !strings.Contains(s, "link active no (other); blocked yes; zone Europe/Berlin\n") ||
		!strings.Contains(s, "(version 2026-12-23)\n") || !strings.Contains(s, "permissions: none\n") {
		t.Fatalf("blocked:\n%s", s)
	}
}

// The stored scores table: presence and closed labels only, a malformed version as "other", a label outside the
// set as "other", the counts after it; never hrv_ms's number.
func TestStoredScoresFormat(t *testing.T) {
	str := func(s string) *string { return &s }
	scores := []store.InventoryScore{
		{Day: "2026-12-24", Row: true, Model: str("2026.12.5"), HRV: true, HRVMetric: str("rmssd")},
		{Day: "2026-12-25", Row: true, Model: str("2026.12.4"), HRV: true, HRVMetric: str("sdnn")},
		{Day: "2026-12-26", Row: true, Model: str("2026.12.5-synthetic"), HRV: false},
		{Day: "2026-12-27", Row: true, HRV: true, HRVMetric: str("synthetic-metric")},
		{Day: "2026-12-28"},
	}
	var out bytes.Buffer
	writeScores(&out, scores)
	s := out.String()
	want := "stored scores (daily_scores):\n" +
		scoreRow("day", "row", "model", "hrv_ms", "hrv_metric", "coverage") +
		scoreRow("2026-12-24", "yes", "2026.12.5", "yes", "rmssd", "rmssd") +
		scoreRow("2026-12-25", "yes", "2026.12.4", "yes", "sdnn", "sdnn") +
		scoreRow("2026-12-26", "yes", "other", "no", "none", "absent") +
		scoreRow("2026-12-27", "yes", "none", "yes", "other", "other") +
		scoreRow("2026-12-28", "no", "none", "no", "none", "absent") +
		"stored scores: 4 days with a row, 3 with hrv_ms, 1 with rmssd label\n"
	if s != want {
		t.Fatalf("got\n%s\nwant\n%s", s, want)
	}
	if strings.Contains(s, "synthetic") {
		t.Fatal("printed a stored string outside the closed sets")
	}
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if n := len([]rune(line)); n > maxInventoryLine {
			t.Errorf("%d characters: %q", n, line)
		}
	}
	for _, tc := range []struct {
		in   *string
		want string
	}{
		{nil, "none"}, {str("2026.12.5"), "2026.12.5"}, {str("2026.1.1"), "2026.1.1"}, {str("2026.12.12"), "2026.12.12"},
		{str("2026.12.5\n"), "other"}, {str("2026.123.5"), "other"}, {str("26.12.5"), "other"}, {str(""), "other"},
		{str("v2026.12.5"), "other"}, {str("2026-12-05"), "other"},
	} {
		if got := modelLabel(tc.in); got != tc.want {
			t.Errorf("modelLabel(%q) = %q, want %q", shownOrNil(tc.in), got, tc.want)
		}
	}
	if coverageLabel(nil) != "absent" || coverageLabel(str("rmssd")) != "rmssd" || coverageLabel(str("sdnn")) != "sdnn" ||
		metricLabel(nil) != "none" || metricLabel(str("RMSSD")) != "other" {
		t.Fatal("labels")
	}
}

func shownOrNil(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// Nights in Europe/Berlin over both clock changes of 2026 and one starting at 23:30 each land on their wake day
// only, under scoring's own rule: no row for the day before (skips without RYFT_TEST_POSTGRES_URL).
func TestInventoryBerlinNightsOnPostgres(t *testing.T) {
	r := newRig(t)
	r.exec(t, `UPDATE users SET tz='Europe/Berlin' WHERE id=$1`, r.user)
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no zone data")
	}
	nights := []struct {
		wake       string
		start, end time.Time
	}{
		// Spring forward, fall back, a night from 23:30.
		{"2026-03-29", time.Date(2026, 3, 28, 23, 0, 0, 0, berlin), time.Date(2026, 3, 29, 7, 0, 0, 0, berlin)},
		{"2026-10-25", time.Date(2026, 10, 24, 23, 0, 0, 0, berlin), time.Date(2026, 10, 25, 7, 0, 0, 0, berlin)},
		{"2026-12-27", time.Date(2026, 12, 26, 23, 30, 0, 0, berlin), time.Date(2026, 12, 27, 6, 30, 0, 0, berlin)},
	}
	for i, n := range nights {
		r.appleSleep(t, n.start, n.end, model.SleepAsleep)
		mid := n.start.Add(n.end.Sub(n.start) / 2)
		key := fmt.Sprintf("hrv:rec-dst-%d", i)
		r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source) VALUES ($1,'hrv_sdnn',$2,$2,48.5,'ms','Apple Watch')`,
			r.user, mid)
		// The direct record: an evening sample at its start, the night's mean ending at its end.
		r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor,record_id) VALUES
			($1,'hrv_rmssd',$2,$2,36.5,'ms','ryft-direct-garmin','direct','garmin',$4),
			($1,'hrv_rmssd',$2,$3,37.5,'ms','ryft-direct-garmin','direct','garmin',$4)`, r.user, n.start, n.end, key)
		sum := sha256.Sum256([]byte(key))
		r.exec(t, `INSERT INTO provider_inbox (provider,kind,record_id,user_id,payload_sha256,state,processed_at,received_at,attempts)
			VALUES ('garmin','hrv',$2,$1,$3,'processed',now()-interval '1 day',now()-interval '1 day',1)`, r.user, key[len("hrv:"):], sum[:])
	}
	var out, errOut bytes.Buffer
	code := run([]string{"-user", r.user.String(), "-inventory", "-from", "2026-12-22", "-to", "2026-12-28"}, &out, &errOut,
		func(string) string { return r.dsn })
	r.private(t, out.String()+errOut.String())
	if code != 0 {
		t.Fatalf("exit %d: %q", code, errOut.String())
	}
	for _, n := range nights {
		for _, want := range []string{
			// Apple Health's SDNN and Garmin's RMSSD summary both read: under 2026.12.5 the 30 days before pick the
			// method, which the inventory does not read (D479).
			row(n.wake, "hrv", "apple", "n/a", "n/a", "-", "yes", "yes", "no", "n/a", "n/a", "method_undecided"),
			// The night's mean is the summary: it starts with the night, inside the window scoring reads.
			row(n.wake, "hrv", "direct", "yes", "processed", "-", "yes", "yes", "no", "yes", "yes", "method_undecided"),
		} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q in\n%s", want, out.String())
			}
		}
	}
	if !strings.Contains(out.String(), "history: every day with a delivery or a sample: 3\n") {
		t.Fatalf("spurious days:\n%s", out.String())
	}
}

// The full path on Postgres with scoring's own rule (skips without RYFT_TEST_POSTGRES_URL): both sources on one
// night, the replay pair, and nothing of a value, an account, a record id or a payload in stdout or stderr.
func TestInventoryOnPostgres(t *testing.T) {
	r := newRig(t)
	r.exec(t, `UPDATE users SET tz='Europe/Berlin' WHERE id=$1`, r.user)
	hrv := fmt.Sprintf(`{"userId":"user-1","summaryId":"summary-2","calendarDate":"2026-12-24","startTimeInSeconds":%d,
		"startTimeOffsetInSeconds":3600,"durationInSeconds":29400,"lastNightAvg":43.21}`, nightStart.Unix())
	r.rowWith(t, r.user, "garmin", connect.KindSleep, "rec-sleep-a", "failed", "parse", nightPayload("ENHANCED_FINAL"))
	r.rowWith(t, r.user, "garmin", connect.KindHRV, "rec-hrv-a", "failed", "parse", hrv)
	r.rowWith(t, r.other, "garmin", connect.KindHRV, "rec-hrv-other", "failed", "parse", hrv)
	r.appleSleep(t, nightStart, nightEnd, model.SleepAsleep)
	at := nightStart.Add(3 * time.Hour)
	r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source) VALUES
		($1,'hrv_sdnn',$2,$2,47.31,'ms','Apple Watch'), ($1,'respiratory_rate',$3,$3,14.63,'breaths/min','Apple Watch')`,
		r.user, at, at.Add(time.Hour))
	r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor,record_id)
		VALUES ($1,'hrv_rmssd',$2,$2,38.77,'ms','ryft-direct-garmin','direct','garmin','hrv:rec-hrv-z')`, r.user, at)
	sum := sha256.Sum256([]byte("synthetic processed hrv"))
	r.exec(t, `INSERT INTO provider_inbox (provider,kind,record_id,user_id,payload_sha256,state,processed_at,received_at,attempts)
		VALUES ('garmin','hrv','rec-hrv-z',$1,$2,'processed',now()-interval '1 day',now()-interval '1 day',1)`, r.user, sum[:])
	snap := r.snapshot(t)
	var out, errOut bytes.Buffer
	code := run([]string{"-user", r.user.String(), "-inventory", "-from", "2026-12-22", "-to", "2026-12-28"}, &out, &errOut,
		func(k string) string {
			if k == "DATABASE_URL" {
				return r.dsn
			}
			return ""
		})
	s := out.String() + errOut.String()
	r.private(t, s)
	for _, bad := range []string{"47.3", "14.6", "38.7", "43.2", "user-1", r.dsn} {
		if strings.Contains(s, bad) {
			t.Fatalf("output contains %q", bad)
		}
	}
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("exit %d: %q", code, errOut.String())
	}
	if r.snapshot(t) != snap {
		t.Fatal("-inventory changed a row")
	}
	for _, want := range []string{
		"account: link active no (none); blocked no; zone Europe/Berlin\n",
		"consent in force names Garmin: no (version none)\n",
		"permissions: none\n",
		// Garmin's 5-minute point (End == Start) is no summary.
		row("2026-12-24", "hrv", "direct", "yes", "processed", "-", "yes", "yes", "no", "no", "no", "not_scored"),
		row("2026-12-24", "hrv", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "n/a", "n/a", "-"),
		row("2026-12-24", "respiration", "direct", "yes", "failed", "119h", "no", "no", "no", "n/a", "n/a", "failed_parse"),
		row("2026-12-24", "respiration", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "n/a", "n/a", "-"),
		row("2026-12-24", "spo2", "apple", "n/a", "n/a", "-", "no", "no", "no", "n/a", "n/a", "no_samples"),
		row("2026-12-23", "hrv", "direct", "no", "-", "-", "no", "no", "no", "no", "no", "no_delivery"),
		"stored scores: not read (SCORES_DATABASE_URL unset)\n",
		"history: every day with a delivery or a sample: 1\n",
		"earliest usable day, hrv: direct none, apple 2026-12-24\n",
		"earliest usable day, respiration: direct none, apple 2026-12-24\n",
		"earliest usable day, spo2: direct none, apple none\n",
		"deliveries without a day: none\n",
		"replay pair (failed hrv 1 + failed sleep 1, error parse, ≥2 h left): yes\n",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in\n%s", want, out.String())
		}
	}
	// No such account: exit 1, nothing on stdout, no id on stderr.
	out.Reset()
	errOut.Reset()
	ghost := uuid.New()
	code = run([]string{"-user", ghost.String(), "-inventory", "-from", "2026-12-22", "-to", "2026-12-28"}, &out, &errOut,
		func(string) string { return r.dsn })
	if code != 1 || out.Len() != 0 || strings.Contains(errOut.String(), ghost.String()) || !strings.Contains(errOut.String(), "no such account") {
		t.Fatalf("unknown account: %d %q %q", code, out.String(), errOut.String())
	}
}

// SCORES_DATABASE_URL on Postgres (skips without RYFT_TEST_POSTGRES_URL): the stored table after the window table,
// presence and labels only (hrv_ms 61.234 never printed, nor the account), the counts; a scores database that
// cannot be reached exits 3 with nothing on stdout and no URL, account or database error on stderr.
func TestInventoryStoredScoresOnPostgres(t *testing.T) {
	r := newRig(t)
	r.exec(t, `INSERT INTO daily_scores (user_id, day, model_version, hrv_ms, hrv_metric) VALUES
		($1,'2026-12-24','2026.12.5',61.234,'rmssd'),
		($1,'2026-12-25','2026.12.5-rc1',NULL,NULL),
		($1,'2026-12-26',NULL,47.5,'sdnn')`, r.user)
	// Another account's row on a day of the window: never this account's.
	r.exec(t, `INSERT INTO daily_scores (user_id, day, model_version, hrv_ms, hrv_metric) VALUES ($1,'2026-12-27','2026.12.5',52.5,'rmssd')`,
		r.other)
	env := func(scores string) func(string) string {
		return func(k string) string {
			switch k {
			case "DATABASE_URL":
				return r.dsn
			case "SCORES_DATABASE_URL":
				return scores
			}
			return ""
		}
	}
	args := []string{"-user", r.user.String(), "-inventory", "-from", "2026-12-24", "-to", "2026-12-27"}
	var out, errOut bytes.Buffer
	code := run(args, &out, &errOut, env(r.dsn))
	s := out.String() + errOut.String()
	r.private(t, s)
	for _, bad := range []string{"61", "47.5", "52.5", "rc1", r.dsn, r.user.String()} {
		if strings.Contains(s, bad) {
			t.Fatalf("output contains %q:\n%s", bad, s)
		}
	}
	if code != 0 || errOut.Len() != 0 {
		t.Fatalf("exit %d: %q", code, errOut.String())
	}
	want := "stored scores (daily_scores):\n" +
		scoreRow("day", "row", "model", "hrv_ms", "hrv_metric", "coverage") +
		scoreRow("2026-12-24", "yes", "2026.12.5", "yes", "rmssd", "rmssd") +
		scoreRow("2026-12-25", "yes", "other", "no", "none", "absent") +
		scoreRow("2026-12-26", "yes", "none", "yes", "sdnn", "sdnn") +
		scoreRow("2026-12-27", "no", "none", "no", "none", "absent") +
		"stored scores: 3 days with a row, 2 with hrv_ms, 1 with rmssd label\nhistory: "
	if !strings.Contains(out.String(), want) {
		t.Fatalf("missing\n%s\nin\n%s", want, out.String())
	}
	// Failure path: the scores database is unreachable.
	out.Reset()
	errOut.Reset()
	bad := "postgres://synthetic@127.0.0.1:1/x?connect_timeout=2&sslmode=disable"
	code = run(args, &out, &errOut, env(bad))
	if code != exitDatabase || out.Len() != 0 || !strings.Contains(errOut.String(), "nothing changed") ||
		strings.Contains(errOut.String(), "synthetic") || strings.Contains(errOut.String(), r.user.String()) ||
		strings.Contains(errOut.String(), "127.0.0.1") {
		t.Fatalf("unreachable scores database: exit %d, %q / %q", code, out.String(), errOut.String())
	}
}
