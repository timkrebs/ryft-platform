package store

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/connect/garmin"
	"github.com/timkrebs/ryft/internal/model"
)

// The inventory's store side (cmd/garmin-replay -inventory), synthetic rows only. internal/scoring imports store,
// so these tests read through a stand-in of scoring's rule (testInvNight, testInvDay): the night window 20:00 to
// 13:00, the night's source is its first segment's, the pick is overnightMean's. cmd/garmin-replay's tests run the
// real rule.

func testInvWindow(d time.Time) (time.Time, time.Time) {
	from := d.Add(-4 * time.Hour)
	to := d.Add(13 * time.Hour)
	return from, to
}

var testInvNight = NightRule{Window: testInvWindow, Pick: slices.Clone[[]model.SleepSegment]}

func testInvStart(day string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation(time.DateOnly, day, loc)
}

var testInvDay = DayRule{Start: testInvStart, Span: testInvWindow, Overnight: testInvOvernight, Source: testInvSource,
	HRV: testInvHRV, HRVReading: testInvReading}

// testInvReading and testInvHRV are scoring.HRVReading and scoring.InventoryHRV's shape (model 2026.12.5): a
// Garmin point of zero duration is no reading; one method reading decides, both leave it open.
func testInvReading(x model.Sample) bool {
	return x.Source != connect.SourceName("garmin") || x.End.After(x.Start)
}

func testInvHRV(sdnn, rmssd []model.Sample, night *string) (string, string, bool) {
	s, hasSD := testInvSource(sdnn, night)
	r, hasRM := testInvSource(rmssd, night)
	switch {
	case hasSD && hasRM:
		return "", "", false
	case hasRM:
		return r, model.HRVRMSSD, true
	case hasSD:
		return s, model.HRVSDNN, true
	}
	return "", "", true
}

// testInvOvernight is scoring's shape: with a night, from an hour before its first start to two hours after its
// last end; without one, the night window.
func testInvOvernight(segs []model.SleepSegment, d time.Time) (time.Time, time.Time, *string) {
	if len(segs) == 0 {
		from, to := testInvWindow(d)
		return from, to, nil
	}
	lo, hi := segs[0].Start, segs[0].End
	for _, s := range segs {
		if s.Start.Before(lo) {
			lo = s.Start
		}
		if s.End.After(hi) {
			hi = s.End
		}
	}
	s := segs[0].Source
	return lo.Add(-time.Hour), hi.Add(2 * time.Hour), &s
}

func testInvSource(xs []model.Sample, night *string) (string, bool) {
	n := map[string]int{}
	for _, x := range xs {
		if x.Value > 0 {
			n[x.Source]++
		}
	}
	if night != nil && n[*night] > 0 {
		return *night, true
	}
	best := ""
	for s, c := range n {
		if c > n[best] || c == n[best] && s < best {
			best = s
		}
	}
	return best, n[best] > 0
}

func testInvParse(kind string, raw []byte) (connect.Records, error) {
	return garmin.New(garmin.Config{}).ParseRecord(kind, raw)
}

// invEvening is 21:30 UTC the evening before a wake day: a night of 29400 s ends at 05:40 on the day.
func invEvening(wake string) time.Time {
	d, err := time.Parse(time.DateOnly, wake)
	if err != nil {
		panic(err)
	}
	return d.Add(-150 * time.Minute)
}

func invHRVPayload(wake string) string {
	return fmt.Sprintf(`{"userId":"user-1","summaryId":"summary-%s","calendarDate":%q,"startTimeInSeconds":%d,
		"startTimeOffsetInSeconds":0,"durationInSeconds":29400,"lastNightAvg":41.5}`, wake, wake, invEvening(wake).Unix())
}

func invSleepPayload(wake string) string {
	s := invEvening(wake).Unix()
	at := func(a, b int64) string {
		return fmt.Sprintf(`[{"startTimeInSeconds":%d,"endTimeInSeconds":%d}]`, s+a, s+b)
	}
	return fmt.Sprintf(`{"userId":"user-1","summaryId":"summary-%s","calendarDate":%q,"startTimeInSeconds":%d,
		"startTimeOffsetInSeconds":0,"durationInSeconds":29400,"validation":"ENHANCED_FINAL",
		"sleepLevelsMap":{"light":%s,"deep":%s,"rem":%s}}`, wake, wake, s, at(0, 10000), at(10000, 20000), at(20000, 29400))
}

// The synthetic payloads parse and fall on their wake day under the stand-in window (no database).
func TestInventoryPayloadsPlaceOnTheirDay(t *testing.T) {
	b := inventoryBuild{loc: time.UTC, rule: testInvNight}
	for _, kind := range []string{connect.KindHRV, connect.KindSleep} {
		raw := invHRVPayload("2026-12-24")
		if kind == connect.KindSleep {
			raw = invSleepPayload("2026-12-24")
		}
		days := b.deliveryDays(kind, "rec-x", &raw, nil, nil, testInvParse)
		if len(days) != 1 || !days["2026-12-24"] {
			t.Fatalf("%s: days %v", kind, days)
		}
	}
	bad := `{"synthetic":true}`
	if days := b.deliveryDays(connect.KindHRV, "rec-x", &bad, nil, nil, testInvParse); len(days) != 0 {
		t.Fatal("a refused payload has no day")
	}
	if d, in := b.place(time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)); d != "2026-12-24" || in {
		t.Fatalf("an afternoon instant: %s %v", d, in)
	}
}

func TestInventoryRangeAndReasons(t *testing.T) {
	if days, err := InventoryRange("2026-12-22", "2026-12-28"); err != nil || len(days) != 7 || days[0] != "2026-12-22" || days[6] != "2026-12-28" {
		t.Fatalf("range %v %v", days, err)
	}
	for _, bad := range [][2]string{{"2026-12-28", "2026-12-22"}, {"2026-12-22", ""}, {"", "2026-12-22"}, {"2026-13-01", "2026-12-22"},
		{"2026-2-1", "2026-02-03"}, {"2026-01-01", "2026-12-31"}} {
		if _, err := InventoryRange(bad[0], bad[1]); !errors.Is(err, ErrInventoryRange) {
			t.Errorf("%v accepted", bad)
		}
	}
	if days, err := InventoryRange("2026-12-24", "2026-12-24"); err != nil || len(days) != 1 {
		t.Fatal("one day")
	}
	seen := map[string]bool{}
	for _, r := range InventoryReasons {
		if seen[r] || r == "" {
			t.Fatalf("reason %q twice or empty", r)
		}
		seen[r] = true
	}
	for _, v := range model.DirectConnectionPolicyVersions() {
		if NamesGarmin(v) != (v >= InventoryConsentFrom) {
			t.Errorf("version %s", v)
		}
	}
	if NamesGarmin("2027-01-01") || NamesGarmin("") || NamesGarmin("2026-12-01") {
		t.Fatal("a version off the list, none, or before the cutoff names Garmin")
	}
}

// --- On Postgres (skips without RYFT_TEST_POSTGRES_URL), read as ryft_ingest. ---

type invRig struct {
	st, ingest *Store
	pool       *pgxpool.Pool
	user       uuid.UUID
}

func newInvRig(t *testing.T) *invRig {
	t.Helper()
	st, pool := testStore(t)
	cfg := pool.Config()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET ROLE ryft_ingest`)
		return err
	}
	ip, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ip.Close)
	r := &invRig{st: st, ingest: New(ip), pool: pool, user: newAccount(t, st)}
	r.exec(t, `UPDATE users SET tz='UTC' WHERE id=$1`, r.user)
	return r
}

func (r *invRig) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	if _, err := r.pool.Exec(t.Context(), q, args...); err != nil {
		t.Fatal(err)
	}
}

// inbox stores one Garmin row of the account received a day ago; unless pending it left pending a day less 30
// minutes ago (a failed row: 7 d − 1 d + 30 min = 144 h to its purge).
func (r *invRig) inbox(t *testing.T, kind, record, state, code, payload string, attempts int) {
	t.Helper()
	sum := sha256.Sum256([]byte(record + payload))
	r.exec(t, `INSERT INTO provider_inbox (provider,kind,record_id,user_id,payload,payload_sha256,state,error,attempts,received_at,processed_at)
		VALUES ('garmin',$1,$2,$3,NULLIF($4,'')::jsonb,$5,$6::text,NULLIF($7,''),$8,now()-interval '1 day',
		        CASE WHEN $6::text <> 'pending' THEN now()-interval '1 day'+interval '30 minutes' END)`,
		kind, record, r.user, payload, sum[:], state, code, attempts)
}

// sample stores one sample; direct ones carry the record key of their delivery.
func (r *invRig) sample(t *testing.T, typ string, at time.Time, value float64, source, key string) {
	t.Helper()
	vendor := ""
	if key != "" {
		vendor = "garmin"
	}
	r.vendorSample(t, typ, at, value, source, vendor, key)
}

// vendorSample stores a direct sample of vendor (healthkit without one).
func (r *invRig) vendorSample(t *testing.T, typ string, at time.Time, value float64, source, vendor, key string) {
	t.Helper()
	origin := "healthkit"
	if vendor != "" {
		origin = "direct"
	}
	r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor,record_id)
		VALUES ($1,$2,$3,$3,$4,'x',$5,$6,NULLIF($7,''),NULLIF($8,''))`, r.user, typ, at, value, source, origin, vendor, key)
}

// spanSample stores one sample from start to end (a night summary when end is after start); vendor "" is a HealthKit
// sample.
func (r *invRig) spanSample(t *testing.T, typ string, start, end time.Time, value float64, source, vendor, key string) {
	t.Helper()
	origin := "healthkit"
	if vendor != "" {
		origin = "direct"
	}
	r.exec(t, `INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor,record_id)
		VALUES ($1,$2,$3,$4,$5,'x',$6,$7,NULLIF($8,''),NULLIF($9,''))`, r.user, typ, start, end, value, source, origin, vendor, key)
}

// apiStore is a store whose connections run as ryft_api, the role SCORES_DATABASE_URL names.
func (r *invRig) apiStore(t *testing.T) *Store {
	t.Helper()
	cfg := r.pool.Config()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET ROLE ryft_api`)
		return err
	}
	ap, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ap.Close)
	return New(ap)
}

func (r *invRig) segment(t *testing.T, start, end time.Time, source, key string) {
	t.Helper()
	origin, vendor := "healthkit", ""
	if key != "" {
		origin, vendor = "direct", "garmin"
	}
	r.exec(t, `INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source,origin,vendor,record_id)
		VALUES ($1,$2,$3,'asleep',$4,$5,NULLIF($6,''),NULLIF($7,''))`, r.user, start, end, source, origin, vendor, key)
}

func (r *invRig) read(t *testing.T) Inventory {
	t.Helper()
	inv, err := r.ingest.GarminInventory(t.Context(), r.user, "2026-12-22", "2026-12-28", testInvNight, testInvDay, testInvParse)
	if err != nil {
		t.Fatal(err)
	}
	return inv
}

// snapshot is every row the inventory reads, with xmin: a write of any changes it.
func (r *invRig) snapshot(t *testing.T) string {
	t.Helper()
	var s string
	if err := r.pool.QueryRow(t.Context(), `SELECT concat_ws('|',
		(SELECT string_agg(concat_ws(':', id, state, error, revision, attempts, processed_at, received_at, xmin::text), ',' ORDER BY id) FROM provider_inbox),
		(SELECT string_agg(concat_ws(':', id, xmin::text), ',' ORDER BY id) FROM samples),
		(SELECT string_agg(concat_ws(':', id, xmin::text), ',' ORDER BY id) FROM sleep_segments),
		(SELECT string_agg(concat_ws(':', user_id, day, scored_at, xmin::text), ',' ORDER BY day) FROM score_queue),
		(SELECT string_agg(concat_ws(':', id, tz, blocked_at, xmin::text), ',' ORDER BY id) FROM users),
		(SELECT string_agg(concat_ws(':', user_id, status, xmin::text), ',') FROM connections))`).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func dayOf(t *testing.T, days []InventoryDay, d string) InventoryDay {
	t.Helper()
	for _, x := range days {
		if x.Day == d {
			return x
		}
	}
	t.Fatalf("no day %s", d)
	return InventoryDay{}
}

// want is a cell as "delivery state hours stored window value reason".
func cellString(c InventoryCell) string {
	return fmt.Sprintf("%v %s %d %v %v %v %s", c.Delivery, c.State, c.HoursLeft, c.Stored, c.InWindow, c.Value, c.Reason)
}

func TestGarminInventoryEmptyAccountOnPostgres(t *testing.T) {
	r := newInvRig(t)
	inv := r.read(t)
	if inv.Link != "none" || len(inv.Permissions) != 0 || inv.Consent != "2026-12-01" || inv.NamesGarmin || inv.Zone != "UTC" ||
		!inv.ZoneValid || inv.Blocked || len(inv.History) != 0 || len(inv.Earliest) != 0 || len(inv.Undated) != 0 || inv.Replay.Ready() {
		t.Fatalf("account: %+v", inv)
	}
	if len(inv.Window) != 7 || inv.Window[0].Day != "2026-12-22" || inv.Window[6].Day != "2026-12-28" {
		t.Fatalf("window %d days", len(inv.Window))
	}
	for _, d := range inv.Window {
		for _, sig := range InventorySignals {
			if got := cellString(d.Cells[InventoryKey{sig, InventoryDirect}]); got != "false  -1 false false false no_delivery" {
				t.Fatalf("%s %s direct: %s", d.Day, sig, got)
			}
			if got := cellString(d.Cells[InventoryKey{sig, InventoryApple}]); got != "false  -1 false false false no_samples" {
				t.Fatalf("%s %s apple: %s", d.Day, sig, got)
			}
		}
	}
	// No such account: ErrNotFound, nothing read.
	if _, err := r.ingest.GarminInventory(t.Context(), uuid.New(), "2026-12-22", "2026-12-28", testInvNight, testInvDay, testInvParse); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown account: %v", err)
	}
	// Consent withdrawn: none in force.
	if err := r.st.RevokeConsent(t.Context(), r.user); err != nil {
		t.Fatal(err)
	}
	if inv := r.read(t); inv.Consent != "" || inv.NamesGarmin {
		t.Fatalf("withdrawn: %q %v", inv.Consent, inv.NamesGarmin)
	}
}

// A positive sample before the fixed night window belongs to the scoring window
// on the wake day, even when there is no Garmin delivery or other sample that day.
func TestGarminInventoryExpandedWindowHistoryOnPostgres(t *testing.T) {
	r := newInvRig(t)
	start := time.Date(2026, 12, 23, 20, 0, 0, 0, time.UTC)
	r.segment(t, start, start.Add(10*time.Hour), "watch", "")
	r.sample(t, model.SampleHRVSDNN, start.Add(-30*time.Minute), 42, "watch", "")
	// A separate night with no samples must not become a history entry.
	r.segment(t, start.AddDate(0, 0, 2), start.AddDate(0, 0, 2).Add(10*time.Hour), "watch", "")
	inv := r.read(t)
	key := InventoryKey{InventoryHRV, InventoryApple}
	got := dayOf(t, inv.History, "2026-12-24").Cells[key]
	if !got.Stored || !got.InWindow || !got.Value || inv.Earliest[key] != "2026-12-24" {
		t.Fatalf("expanded window: %+v earliest %v", got, inv.Earliest)
	}
	if slices.ContainsFunc(inv.History, func(d InventoryDay) bool { return d.Day == "2026-12-26" }) {
		t.Fatal("sleep without a signal became a history day")
	}
}

// Empty is an allowed HealthKit source name, not a missing reading.
func TestGarminInventoryEmptySourceOnPostgres(t *testing.T) {
	r := newInvRig(t)
	start := invEvening("2026-12-24")
	r.segment(t, start, start.Add(8*time.Hour), "", "")
	r.sample(t, model.SampleHRVSDNN, start.Add(time.Hour), 42, "", "")
	r.sample(t, model.SampleRespiratoryRate, start.Add(time.Hour), 0, "", "")
	r.sample(t, model.SampleSpO2, start.Add(time.Hour), 97, "", "")
	inv := r.read(t)
	row := dayOf(t, inv.History, "2026-12-24")
	key := InventoryKey{InventoryHRV, InventoryApple}
	if got := row.Cells[key]; !got.Value || got.Reason != "" || inv.Earliest[key] != row.Day {
		t.Fatalf("empty source: %+v earliest %v", got, inv.Earliest)
	}
	if got := row.Cells[InventoryKey{InventoryRespiration, InventoryApple}]; got.Value || got.Reason != ReasonNoReading {
		t.Fatalf("zero reading: %+v", got)
	}
	if got := row.Cells[InventoryKey{InventorySpO2, InventoryApple}]; !got.Value {
		t.Fatalf("empty source for single-signal picker: %+v", got)
	}
	// With both methods, the inventory has no history to decide which method wins.
	r.spanSample(t, model.SampleHRVRMSSD, start, start.Add(8*time.Hour), 51, connect.SourceName("garmin"), "garmin", "hrv:mixed")
	row = dayOf(t, r.read(t).History, "2026-12-24")
	for _, source := range InventorySources {
		if got := row.Cells[InventoryKey{InventoryHRV, source}]; got.Value || got.Reason != ReasonUndecided {
			t.Fatalf("mixed method %s: %+v", source, got)
		}
	}
}

// Every delivery state and every reason, both sources, a night outside the window, held and failed hours left.
func TestGarminInventoryStatesAndReasonsOnPostgres(t *testing.T) {
	r := newInvRig(t)
	linkGarmin(t, r.st, r.user, "synthetic-inventory")
	night := func(wake string, h int) time.Time { return invEvening(wake).Add(time.Duration(h) * time.Hour) } // h hours after 21:30
	const garminSource = "ryft-direct-garmin"

	// HRV deliveries, one per day, with a payload (placed by parsing it).
	r.inbox(t, "hrv", "rec-10", "pending", "", invHRVPayload("2026-12-10"), 0)
	r.inbox(t, "hrv", "rec-11", "pending", "", invHRVPayload("2026-12-11"), 3)
	r.inbox(t, "hrv", "rec-12", "held", "", invHRVPayload("2026-12-12"), 1)
	r.inbox(t, "hrv", "rec-13", "failed", "parse", invHRVPayload("2026-12-13"), 1)
	r.inbox(t, "hrv", "rec-14", "failed", "expired", invHRVPayload("2026-12-14"), 0)
	r.inbox(t, "hrv", "rec-15", "failed", "attempts", invHRVPayload("2026-12-15"), 20)
	// Held, received 2 days ago less 30 min: 14 d − 2 d + 30 min = 288 h to its purge.
	r.exec(t, `UPDATE provider_inbox SET received_at=now()-interval '2 days'+interval '30 minutes' WHERE record_id='rec-12'`)
	// Processed without a payload: placed by the direct rows its record wrote (RMSSD: stored, not scored).
	r.inbox(t, "hrv", "rec-16", "processed", "", "", 1)
	r.sample(t, model.SampleHRVRMSSD, night("2026-12-16", 4), 38.75, garminSource, "hrv:rec-16")
	// Processed, its rows gone: no day. A payload the adapter refuses: no day.
	r.inbox(t, "hrv", "rec-17", "processed", "", "", 1)
	r.inbox(t, "hrv", "rec-bad", "failed", "parse", `{"synthetic":true}`, 1)
	// A direct sample in the afternoon (15:00 on the 18th): stored, outside the window.
	r.sample(t, model.SampleHRVRMSSD, time.Date(2026, 12, 18, 15, 0, 0, 0, time.UTC), 39.5, garminSource, "hrv:rec-18")
	// Sleep processed on the 19th, no series sample stored: switch_off. Dropped on the 20th over its earlier rows.
	r.inbox(t, "sleep", "rec-19", "processed", "", "", 1)
	r.segment(t, night("2026-12-19", 1), night("2026-12-19", 8), garminSource, "sleep:rec-19")
	r.inbox(t, "sleep", "rec-20", "dropped", "no_consent", "", 1)
	r.segment(t, night("2026-12-20", 1), night("2026-12-20", 8), garminSource, "sleep:rec-20")

	// The window: the 24th has both sources; Apple Health's night (source Apple Watch) decides respiration.
	r.segment(t, night("2026-12-24", 1), night("2026-12-24", 8), "Apple Watch", "")
	r.sample(t, model.SampleHRVSDNN, night("2026-12-24", 4), 47.25, "Apple Watch", "")
	r.sample(t, model.SampleHRVRMSSD, night("2026-12-24", 4), 36.5, garminSource, "hrv:rec-24")
	r.inbox(t, "hrv", "rec-24", "processed", "", "", 1)
	r.sample(t, model.SampleRespiratoryRate, night("2026-12-24", 5), 14.5, "Apple Watch", "")
	r.sample(t, model.SampleRespiratoryRate, night("2026-12-24", 5), 15.5, garminSource, "sleep:rec-24")
	r.sample(t, model.SampleRespiratoryRate, night("2026-12-24", 6), 15.25, garminSource, "sleep:rec-24")
	r.sample(t, model.SampleSpO2, night("2026-12-24", 5), 96.5, garminSource, "sleep:rec-24")
	r.inbox(t, "sleep", "rec-24", "processed", "", "", 1)
	r.segment(t, night("2026-12-24", 2), night("2026-12-24", 7), garminSource, "sleep:rec-24")
	// The 25th: Apple Health respiration of zero only (no reading). The 26th: queued for scoring. The 27th: scored.
	r.sample(t, model.SampleRespiratoryRate, night("2026-12-25", 5), 0, "Apple Watch", "")
	r.sample(t, model.SampleHRVSDNN, night("2026-12-26", 4), 51.5, "Apple Watch", "")
	r.sample(t, model.SampleHRVSDNN, night("2026-12-27", 4), 52.5, "Apple Watch", "")
	r.exec(t, `INSERT INTO score_queue (user_id, day, scored_at) VALUES ($1,'2026-12-26',NULL), ($1,'2026-12-27',now())`, r.user)

	// Review round 2. The 9th: closed by scoring without a score (CloseQueue sets scored_at too): no value, and not
	// the earliest usable day.
	r.sample(t, model.SampleHRVSDNN, night("2026-12-09", 4), 50.5, "Apple Watch", "")
	r.exec(t, `INSERT INTO score_queue (user_id, day, scored_at, closed_reason) VALUES ($1,'2026-12-09',now(),'no_consent')`, r.user)
	// The 8th: an HRV record with a sample at 19:30 the evening before: the delivery is placed by the night's end
	// (the 8th), not on the 7th as well.
	r.inbox(t, "hrv", "rec-08", "processed", "", "", 1)
	r.sample(t, model.SampleHRVRMSSD, time.Date(2026, 12, 7, 19, 30, 0, 0, time.UTC), 37.5, garminSource, "hrv:rec-08")
	r.sample(t, model.SampleHRVRMSSD, night("2026-12-08", 4), 37.25, garminSource, "hrv:rec-08")
	// The 6th: a night 23:30 to 05:00 and an Apple Health SDNN at 10:00, inside 20:00 to 13:00 but outside the
	// window scoring reads (an hour before the night to two after).
	r.segment(t, time.Date(2026, 12, 5, 23, 30, 0, 0, time.UTC), time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC), "Apple Watch", "")
	r.sample(t, model.SampleHRVSDNN, time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC), 49.5, "Apple Watch", "")
	// The 5th: another direct vendor's SDNN outnumbers Apple Health's: other_source_won, not no_reading.
	r.vendorSample(t, model.SampleHRVSDNN, night("2026-12-05", 3), 44.5, "ryft-direct-fake", "fake", "hrv:rec-fake")
	r.vendorSample(t, model.SampleHRVSDNN, night("2026-12-05", 4), 44.25, "ryft-direct-fake", "fake", "hrv:rec-fake")
	r.sample(t, model.SampleHRVSDNN, night("2026-12-05", 5), 45.5, "Apple Watch", "")
	// The 4th: a failed row without processed_at has no purge countdown.
	r.inbox(t, "hrv", "rec-04", "failed", "attempts", invHRVPayload("2026-12-04"), 20)
	r.exec(t, `UPDATE provider_inbox SET processed_at=NULL WHERE record_id='rec-04'`)

	snap := r.snapshot(t)
	inv := r.read(t)
	if r.snapshot(t) != snap {
		t.Fatal("the inventory changed a row")
	}
	if inv.Link != "connected" || !slices.Equal(inv.Permissions, []string{"HEALTH_EXPORT"}) || inv.Blocked {
		t.Fatalf("account: %s %v %v", inv.Link, inv.Permissions, inv.Blocked)
	}
	hrvD, hrvA := InventoryKey{InventoryHRV, InventoryDirect}, InventoryKey{InventoryHRV, InventoryApple}
	respD, respA := InventoryKey{InventoryRespiration, InventoryDirect}, InventoryKey{InventoryRespiration, InventoryApple}
	spoD, spoA := InventoryKey{InventorySpO2, InventoryDirect}, InventoryKey{InventorySpO2, InventoryApple}
	for _, tc := range []struct {
		day  string
		key  InventoryKey
		want string
	}{
		{"2026-12-10", hrvD, "true pending -1 false false false pending"},
		{"2026-12-11", hrvD, "true processing -1 false false false pending"},
		{"2026-12-12", hrvD, "true held 288 false false false held"},
		{"2026-12-13", hrvD, "true failed 144 false false false failed_parse"},
		{"2026-12-14", hrvD, "true failed 144 false false false expired"},
		{"2026-12-15", hrvD, "true failed 144 false false false failed_other"},
		{"2026-12-16", hrvD, "true processed -1 true true false not_scored"},
		{"2026-12-18", hrvD, "false  -1 true false false outside_window"},
		{"2026-12-19", respD, "true processed -1 false false false switch_off"},
		{"2026-12-19", spoD, "true processed -1 false false false switch_off"},
		{"2026-12-19", hrvD, "false  -1 false false false no_delivery"},
		{"2026-12-20", respD, "true dropped -1 false false false dropped"},
		{"2026-12-24", hrvD, "true processed -1 true true false not_scored"},
		{"2026-12-24", hrvA, "false  -1 true true true "},
		{"2026-12-24", respA, "false  -1 true true true "},
		{"2026-12-24", respD, "true processed -1 true true false other_source_won"},
		{"2026-12-24", spoD, "true processed -1 true true true "},
		{"2026-12-24", spoA, "false  -1 false false false no_samples"},
		{"2026-12-25", respA, "false  -1 true true false no_reading"},
		{"2026-12-26", hrvA, "false  -1 true true false queued"},
		{"2026-12-27", hrvA, "false  -1 true true true "},
		{"2026-12-09", hrvA, "false  -1 true true false closed"},
		{"2026-12-08", hrvD, "true processed -1 true true false not_scored"},
		{"2026-12-07", hrvD, "false  -1 true false false outside_window"},
		{"2026-12-06", hrvA, "false  -1 true false false outside_window"},
		{"2026-12-05", hrvA, "false  -1 true true false other_source_won"},
		{"2026-12-04", hrvD, "true failed -1 false false false failed_other"},
	} {
		days := inv.History
		if tc.day >= "2026-12-22" {
			days = inv.Window
		}
		if got := cellString(dayOf(t, days, tc.day).Cells[tc.key]); got != tc.want {
			t.Errorf("%s %v: %q, want %q", tc.day, tc.key, got, tc.want)
		}
	}
	// The history: every day with a delivery or a sample, the window's own days with data among them.
	var history []string
	for _, d := range inv.History {
		history = append(history, d.Day)
	}
	want := []string{"2026-12-04", "2026-12-05", "2026-12-06", "2026-12-07", "2026-12-08", "2026-12-09", "2026-12-10", "2026-12-11", "2026-12-12", "2026-12-13", "2026-12-14", "2026-12-15", "2026-12-16", "2026-12-18",
		"2026-12-19", "2026-12-20", "2026-12-24", "2026-12-25", "2026-12-26", "2026-12-27"}
	if !slices.Equal(history, want) {
		t.Fatalf("history %v", history)
	}
	if got := dayOf(t, inv.History, "2026-12-24"); cellString(got.Cells[hrvA]) != "false  -1 true true true " {
		t.Fatal("the history's day differs from the window's")
	}
	if inv.Earliest[hrvA] != "2026-12-24" || inv.Earliest[hrvD] != "" || inv.Earliest[respA] != "2026-12-24" ||
		inv.Earliest[respD] != "" || inv.Earliest[spoD] != "2026-12-24" || inv.Earliest[spoA] != "" {
		t.Fatalf("earliest %v", inv.Earliest)
	}
	if len(inv.Undated) != 2 || inv.Undated["hrv processed"] != 1 || inv.Undated["hrv failed"] != 1 {
		t.Fatalf("undated %v", inv.Undated)
	}
	// Two failed/parse hrv rows and no sleep: not the replay's pair.
	if inv.Replay.Ready() || inv.Replay.Counts["hrv"] != 2 {
		t.Fatalf("replay %v", inv.Replay.Counts)
	}
}

// The replay line is ReplayState.Ready: the pair is ready for an account that is not blocked, never for a blocked
// one; the inventory still reads a blocked account (D469 holds its rows, it does not hide them).
func TestGarminInventoryReplayAndBlockedOnPostgres(t *testing.T) {
	r := newInvRig(t)
	r.inbox(t, "sleep", "rec-s", "failed", "parse", invSleepPayload("2026-12-24"), 1)
	r.inbox(t, "hrv", "rec-h", "failed", "parse", invHRVPayload("2026-12-24"), 1)
	r.exec(t, `UPDATE provider_inbox SET received_at=now() WHERE user_id=$1`, r.user) // 7 days before the expiry
	inv := r.read(t)
	if !inv.Replay.Ready() || inv.Blocked {
		t.Fatalf("replay %+v", inv.Replay)
	}
	d := dayOf(t, inv.Window, "2026-12-24")
	if got := cellString(d.Cells[InventoryKey{InventoryRespiration, InventoryDirect}]); got != "true failed 144 false false false failed_parse" {
		t.Fatalf("respiration: %s", got)
	}
	r.exec(t, `UPDATE users SET blocked_at=now() WHERE id=$1`, r.user)
	snap := r.snapshot(t)
	inv = r.read(t)
	if inv.Replay.Ready() || !inv.Blocked || inv.Replay.Counts["sleep"] != 1 || inv.Replay.Counts["hrv"] != 1 || len(inv.History) != 1 {
		t.Fatalf("blocked: %v %+v %d", inv.Blocked, inv.Replay, len(inv.History))
	}
	if r.snapshot(t) != snap {
		t.Fatal("the inventory changed a row")
	}
}

// The inventory runs only in a READ ONLY transaction (D468): a writable one is refused before any read.
func TestGarminInventoryReadOnlyOnPostgres(t *testing.T) {
	r := newInvRig(t)
	r.inbox(t, "hrv", "rec-h", "held", "", invHRVPayload("2026-12-24"), 1)
	ctx := t.Context()
	rw, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rw.Rollback(ctx) }()
	if _, err := garminInventory(ctx, rw, r.user, "2026-12-22", "2026-12-28", testInvNight, testInvDay, testInvParse); !errors.Is(err, ErrNotReadOnly) {
		t.Fatalf("writable transaction: %v", err)
	}
	ro, err := r.pool.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ro.Rollback(ctx) }()
	inv, err := garminInventory(ctx, ro, r.user, "2026-12-22", "2026-12-28", testInvNight, testInvDay, testInvParse)
	if err != nil || !dayOf(t, inv.Window, "2026-12-24").Cells[InventoryKey{InventoryHRV, InventoryDirect}].Delivery {
		t.Fatalf("read-only transaction: %v", err)
	}
	if _, err := garminInventory(ctx, ro, r.user, "2026-12-28", "2026-12-22", testInvNight, testInvDay, testInvParse); !errors.Is(err, ErrInventoryRange) {
		t.Fatalf("reversed window: %v", err)
	}
}

// The HRV summary columns: a Garmin RMSSD sample spanning the night with a reading, on the wake day of its end, and
// whether it starts inside the window scoring reads. 5-minute points (End == Start), a value of 0, Apple Health's
// RMSSD or SDNN and another direct vendor's RMSSD are never a summary; no cell but Garmin's HRV carries the flags.
func TestGarminInventorySummaryOnPostgres(t *testing.T) {
	r := newInvRig(t)
	const garminSource = "ryft-direct-garmin"
	night := func(wake string) (time.Time, time.Time) { // 21:30 the evening before to 05:40
		s := invEvening(wake)
		return s, s.Add(29400 * time.Second)
	}
	// The 22nd: no sleep stored, so the window is 20:00 to 13:00; the summary starts at 21:30, inside it.
	s, e := night("2026-12-22")
	r.spanSample(t, model.SampleHRVRMSSD, s, e, 41.5, garminSource, "garmin", "hrv:rec-s22")
	// The 23rd: an Apple Health night 22:30 to 05:30 makes the window 21:30 to 07:30; the summary from 20:15 to
	// 05:40 is the 23rd's (by its end) but starts outside that window.
	s, e = night("2026-12-23")
	r.segment(t, s.Add(time.Hour), s.Add(8*time.Hour), "Apple Watch", "")
	r.spanSample(t, model.SampleHRVRMSSD, s.Add(-75*time.Minute), e, 40.5, garminSource, "garmin", "hrv:rec-s23")
	// The 24th: Garmin's 5-minute points only.
	s, _ = night("2026-12-24")
	r.sample(t, model.SampleHRVRMSSD, s.Add(4*time.Hour), 38.5, garminSource, "hrv:rec-p24")
	r.sample(t, model.SampleHRVRMSSD, s.Add(4*time.Hour+5*time.Minute), 38.25, garminSource, "hrv:rec-p24")
	// The 25th: a summary without a reading.
	s, e = night("2026-12-25")
	r.spanSample(t, model.SampleHRVRMSSD, s, e, 0, garminSource, "garmin", "hrv:rec-s25")
	// The 26th: Apple Health's RMSSD and SDNN spanning the night.
	s, e = night("2026-12-26")
	r.spanSample(t, model.SampleHRVRMSSD, s, e, 42.5, "Apple Watch", "", "")
	r.spanSample(t, model.SampleHRVSDNN, s, e, 47.5, "Apple Watch", "", "")
	// The 27th: another direct vendor's RMSSD spanning the night.
	s, e = night("2026-12-27")
	r.spanSample(t, model.SampleHRVRMSSD, s, e, 43.5, "ryft-direct-fake", "fake", "hrv:rec-fake")

	snap := r.snapshot(t)
	inv := r.read(t)
	if r.snapshot(t) != snap {
		t.Fatal("the inventory changed a row")
	}
	hrvD := InventoryKey{InventoryHRV, InventoryDirect}
	for _, tc := range []struct {
		day               string
		summary, inWindow bool
	}{
		{"2026-12-22", true, true},
		{"2026-12-23", true, false},
		{"2026-12-24", false, false},
		{"2026-12-25", false, false},
		{"2026-12-26", false, false},
		{"2026-12-27", false, false},
		{"2026-12-28", false, false},
	} {
		d := dayOf(t, inv.Window, tc.day)
		if c := d.Cells[hrvD]; c.Summary != tc.summary || c.SummaryInWindow != tc.inWindow {
			t.Errorf("%s: summary %v, in window %v; want %v, %v", tc.day, c.Summary, c.SummaryInWindow, tc.summary, tc.inWindow)
		}
		for k, c := range d.Cells {
			if k != hrvD && (c.Summary || c.SummaryInWindow) {
				t.Errorf("%s %v: a summary flag outside Garmin's HRV", tc.day, k)
			}
		}
	}
	// The 23rd's summary is stored on its day and outside the window: the existing columns agree.
	if got := cellString(dayOf(t, inv.Window, "2026-12-23").Cells[hrvD]); got != "false  -1 true false false outside_window" {
		t.Fatalf("the 23rd: %s", got)
	}
	// Model 2026.12.5 (D479): the 22nd's summary is the night's only reading, so RMSSD gives the value; the 24th's
	// points are no reading; the 26th reads both methods, so the pick is open (the 30 days before decide it).
	hrvA := InventoryKey{InventoryHRV, InventoryApple}
	for _, tc := range []struct {
		day  string
		key  InventoryKey
		want string
	}{
		{"2026-12-22", hrvD, "false  -1 true true true "},
		{"2026-12-24", hrvD, "false  -1 true true false not_scored"},
		{"2026-12-26", hrvA, "false  -1 true true false method_undecided"},
	} {
		if got := cellString(dayOf(t, inv.Window, tc.day).Cells[tc.key]); got != tc.want {
			t.Errorf("the %s %v: %q, want %q", tc.day, tc.key, got, tc.want)
		}
	}
}

// invScoreString is a stored score as "day row model hrv metric", "-" for NULL.
func invScoreString(s InventoryScore) string {
	or := func(p *string) string {
		if p == nil {
			return "-"
		}
		return *p
	}
	return fmt.Sprintf("%s %v %s %v %s", s.Day, s.Row, or(s.Model), s.HRV, or(s.HRVMetric))
}

// The stored scores as ryft_api: one per wake day of the window, this account's rows only, the stored version and
// label as stored (the command keeps them to closed labels), hrv_ms as presence only; nothing written. ryft_ingest
// cannot read daily_scores at all: the reason SCORES_DATABASE_URL names ryft_api.
func TestGarminInventoryStoredScoresOnPostgres(t *testing.T) {
	r := newInvRig(t)
	api := r.apiStore(t)
	other := newAccount(t, r.st)
	r.exec(t, `INSERT INTO daily_scores (user_id, day, model_version, hrv_ms, hrv_metric) VALUES
		($1,'2026-12-23','2026.12.5',45.5,'rmssd'),
		($1,'2026-12-24','2026.12.5',61.234,'rmssd'),
		($1,'2026-12-25','2026.12.4',48.5,'sdnn'),
		($1,'2026-12-26','v-synthetic',NULL,NULL),
		($1,'2026-12-27',NULL,47.5,NULL),
		($1,'2026-12-29','2026.12.5',46.5,'rmssd')`, r.user)
	r.exec(t, `INSERT INTO daily_scores (user_id, day, model_version, hrv_ms, hrv_metric) VALUES ($1,'2026-12-28','2026.12.5',50.5,'rmssd')`, other)
	snapshot := func() string {
		var s string
		if err := r.pool.QueryRow(t.Context(), `SELECT string_agg(concat_ws(':', user_id, day, xmin::text), ',' ORDER BY user_id, day)
			FROM daily_scores`).Scan(&s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	snap := snapshot()
	got, err := api.InventoryScores(t.Context(), r.user, "2026-12-24", "2026-12-28")
	if err != nil {
		t.Fatal(err)
	}
	if snapshot() != snap {
		t.Fatal("the stored scores read changed a row")
	}
	var lines []string
	for _, s := range got {
		lines = append(lines, invScoreString(s))
	}
	want := []string{
		"2026-12-24 true 2026.12.5 true rmssd",
		"2026-12-25 true 2026.12.4 true sdnn",
		"2026-12-26 true v-synthetic false -",
		"2026-12-27 true - true -",
		"2026-12-28 false - false -",
	}
	if !slices.Equal(lines, want) {
		t.Fatalf("stored scores %q", lines)
	}
	if _, err := api.InventoryScores(t.Context(), r.user, "2026-12-28", "2026-12-24"); !errors.Is(err, ErrInventoryRange) {
		t.Fatalf("reversed window: %v", err)
	}
	if _, err := r.ingest.InventoryScores(t.Context(), r.user, "2026-12-24", "2026-12-28"); err == nil {
		t.Fatal("ryft_ingest read daily_scores")
	}
}

// The stored scores read runs only in a READ ONLY transaction: ryft_api may DELETE from daily_scores (0009), but a
// write in the transaction InventoryScores opens fails as read only and leaves the row; a writable transaction is
// refused before any read.
func TestGarminInventoryStoredScoresReadOnlyOnPostgres(t *testing.T) {
	r := newInvRig(t)
	api := r.apiStore(t)
	r.exec(t, `INSERT INTO daily_scores (user_id, day, hrv_ms) VALUES ($1,'2026-12-24',61.234)`, r.user)
	ctx := t.Context()
	err := api.readOnlyTx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM daily_scores WHERE user_id=$1`, r.user)
		return err
	})
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "25006" { // read_only_sql_transaction
		t.Fatalf("a write in the scores transaction: %v", err)
	}
	got, err := api.InventoryScores(ctx, r.user, "2026-12-24", "2026-12-24")
	if err != nil || len(got) != 1 || invScoreString(got[0]) != "2026-12-24 true - true -" {
		t.Fatalf("after the refused write: %v %v", got, err)
	}
	rw, err := r.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rw.Rollback(ctx) }()
	if _, err := inventoryScores(ctx, rw, r.user, "2026-12-24", "2026-12-24"); !errors.Is(err, ErrNotReadOnly) {
		t.Fatalf("writable transaction: %v", err)
	}
}
