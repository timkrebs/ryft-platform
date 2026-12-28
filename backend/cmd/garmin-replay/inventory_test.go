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

func row(day, signal, source, deliv, state, left, stored, window, value, reason string) string {
	return fmt.Sprintf(rowFormat, day, signal, source, deliv, state, left, stored, window, value, reason)
}

// The output is states, yes/no, hours and dates: lines within 100 characters, unknown permission names as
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
		Delivery: true, State: store.DeliveryHeld, HoursLeft: 288, Reason: store.ReasonHeld}
	cells[store.InventoryKey{Signal: store.InventoryHRV, Source: store.InventoryApple}] = store.InventoryCell{
		HoursLeft: -1, Stored: true, InWindow: true, Value: true}
	day := store.InventoryDay{Day: "2026-12-24", Cells: cells}
	inv := store.Inventory{Link: "needs_reauth", Permissions: []string{"SYNTHETIC_B", "HEALTH_EXPORT", "SYNTHETIC_A", "ACTIVITY_EXPORT"},
		Consent: "synthetic-version", Zone: "Synthetic/Nowhere", ZoneValid: false, Window: []store.InventoryDay{day},
		History: []store.InventoryDay{day}, Earliest: map[store.InventoryKey]string{{Signal: store.InventoryHRV, Source: store.InventoryApple}: "2026-12-24"},
		Undated: map[string]int{"sleep processed": 2, "hrv failed": 1},
		Replay:  store.ReplayState{Counts: map[string]int{"hrv": 1, "sleep": 1}, Left: 3 * time.Hour}}
	known := permissionLabel(garmin.New(garmin.Config{}))
	var out bytes.Buffer
	writeInventory(&out, inv, "2026-12-24", "2026-12-24", known)
	s := out.String()
	for _, want := range []string{
		"account: link active yes (needs_reauth); blocked no; zone invalid (days in UTC)\n",
		"consent in force names Garmin: no (version other)\n",
		"permissions: activity, health, other\n",
		row("2026-12-24", "hrv", "direct", "yes", "held", "288h", "no", "no", "no", "held"),
		row("2026-12-24", "hrv", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "-"),
		row("2026-12-24", "respiration", "direct", "yes", "processing", "-", "no", "no", "no", "other_source_won"),
		row("2026-12-24", "spo2", "direct", "no", "-", "-", "no", "no", "no", "no_samples"),
		"history: every day with a delivery or a sample: 1\n",
		"earliest usable day, hrv: direct none, apple 2026-12-24\n",
		"earliest usable day, spo2: direct none, apple none\n",
		"deliveries without a day: hrv failed 1, sleep processed 2\n",
		"replay pair (failed hrv 1 + failed sleep 1, error parse, ≥2 h left): yes\n",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in\n%s", want, s)
		}
	}
	for _, bad := range []string{"SYNTHETIC", "synthetic", "Nowhere", "EXPORT"} {
		if strings.Contains(s, bad) {
			t.Errorf("printed %q", bad)
		}
	}
	for _, line := range strings.Split(strings.TrimSpace(s), "\n") {
		if n := len([]rune(line)); n > 100 {
			t.Errorf("%d characters: %q", n, line)
		}
	}
	// The longest reason and state still fit.
	for _, r := range store.InventoryReasons {
		if n := len(row("2026-12-24", "respiration", "direct", "yes", "processing", "336h", "yes", "yes", "yes", r)); n > 101 {
			t.Errorf("reason %s: %d characters", r, n)
		}
	}
	inv.Blocked, inv.ZoneValid, inv.Zone, inv.Consent, inv.Link, inv.Permissions = true, true, "Europe/Berlin", "2026-12-23", "", nil
	out.Reset()
	writeInventory(&out, inv, "2026-12-24", "2026-12-24", known)
	if s := out.String(); !strings.Contains(s, "link active no (other); blocked yes; zone Europe/Berlin\n") ||
		!strings.Contains(s, "(version 2026-12-23)\n") || !strings.Contains(s, "permissions: none\n") {
		t.Fatalf("blocked:\n%s", s)
	}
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
			row(n.wake, "hrv", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "-"),
			row(n.wake, "hrv", "direct", "yes", "processed", "-", "yes", "yes", "no", "not_scored"),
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
		row("2026-12-24", "hrv", "direct", "yes", "processed", "-", "yes", "yes", "no", "not_scored"),
		row("2026-12-24", "hrv", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "-"),
		row("2026-12-24", "respiration", "direct", "yes", "failed", "119h", "no", "no", "no", "failed_parse"),
		row("2026-12-24", "respiration", "apple", "n/a", "n/a", "-", "yes", "yes", "yes", "-"),
		row("2026-12-24", "spo2", "apple", "n/a", "n/a", "-", "no", "no", "no", "no_samples"),
		row("2026-12-23", "hrv", "direct", "no", "-", "-", "no", "no", "no", "no_delivery"),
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
