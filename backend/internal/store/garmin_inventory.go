package store

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// The owner-run Garmin inventory (cmd/garmin-replay -inventory, docs/OPERATIONS.md → Garmin: the inventory): what
// one account holds per overnight signal, source and local wake day, read in one READ ONLY transaction with what
// ryft_ingest may SELECT. It returns states, yes/no, whole hours and dates only: a value, a record id, a payload
// or the account id never leaves this file. The day's stored score (daily_scores) is not readable as ingest, so the
// day value is computed from the stored rows through scoring's own read (DayRule), the path the scoring service
// takes when it writes the value GET /v1/days/{day} returns.

// The inventory's signals and sources, in output order.
const (
	InventoryHRV         = "hrv"
	InventoryRespiration = "respiration"
	InventorySpO2        = "spo2"

	InventoryDirect = "garmin-direct" // origin direct, vendor garmin
	InventoryApple  = "apple-health"  // any other origin (the HealthKit sync)
)

// InventorySignals and InventorySources are the output's order.
var (
	InventorySignals = []string{InventoryHRV, InventoryRespiration, InventorySpO2}
	InventorySources = []string{InventoryDirect, InventoryApple}
)

// The delivery states the inventory prints: the inbox's, with a pending row that a consumer already took at least
// once (attempts > 0) as processing.
const (
	DeliveryPending    = "pending"
	DeliveryProcessing = "processing"
	DeliveryHeld       = "held"
	DeliveryFailed     = "failed"
	DeliveryProcessed  = "processed"
	DeliveryDropped    = "dropped"
)

// The reasons a cell has no day value: a closed list (docs/OPERATIONS.md → Garmin: the inventory).
const (
	ReasonNoDelivery     = "no_delivery"      // direct: no Garmin delivery of the day (sleep for respiration, SpO2)
	ReasonPending        = "pending"          // the delivery waits for the consumer (pending or processing)
	ReasonHeld           = "held"             // the delivery is held (CONNECT_GARMIN_APPLY off)
	ReasonFailedParse    = "failed_parse"     // the delivery failed with error parse
	ReasonExpired        = "expired"          // the delivery failed with error expired
	ReasonFailedOther    = "failed_other"     // the delivery failed with another error
	ReasonDropped        = "dropped"          // the delivery was dropped (consent, permission, link, stale)
	ReasonSwitchOff      = "switch_off"       // respiration, SpO2: the sleep was applied, no series sample stored
	ReasonNoSamples      = "no_samples"       // no sample of the signal from this source
	ReasonOutsideWindow  = "outside_window"   // samples stored, none inside the window scoring reads
	ReasonNotScored      = "not_scored"       // in the window, but not of the type scoring reads (RMSSD before step 4)
	ReasonQueued         = "queued"           // this source gives the value, but the day waits for scoring
	ReasonClosed         = "closed"           // this source would give it, but scoring closed the day unscored
	ReasonOtherSourceWon = "other_source_won" // scoring's pick keeps another source (another vendor's too)
	ReasonNoReading      = "no_reading"       // no positive reading inside the window
)

// InventoryReasons is the closed list, in the order the checks run.
var InventoryReasons = []string{ReasonNoDelivery, ReasonPending, ReasonHeld, ReasonFailedParse, ReasonExpired,
	ReasonFailedOther, ReasonDropped, ReasonSwitchOff, ReasonNoSamples, ReasonOutsideWindow, ReasonNotScored,
	ReasonQueued, ReasonClosed, ReasonOtherSourceWon, ReasonNoReading}

// InventoryConsentFrom is the first privacy version under which the Garmin link may carry data (D468 step 3's
// publication): a consent in force names Garmin when its version is at least this one and on the direct
// connection list (model.DirectConnectionPolicyVersions).
const InventoryConsentFrom = "2026-12-23"

// NamesGarmin says whether a consent version names Garmin (InventoryConsentFrom).
func NamesGarmin(version string) bool {
	return version >= InventoryConsentFrom && slices.Contains(model.DirectConnectionPolicyVersions(), version)
}

// DayRule is scoring's read of a day's overnight signals, passed in as NightRule is (internal/scoring imports
// store): Span is the sleep it reads for the day starting at day (scoring.OvernightSpan), Overnight the window the
// signals are averaged over and the night's source (scoring.OvernightOf), Source the source it averages
// (scoring.OvernightSource) and HRVType the one HRV type it reads (scoring.InventoryHRVType).
type DayRule struct {
	Start     func(day string, loc *time.Location) (time.Time, error) // the engine's start of a day (scoring.DayBoundsIn)
	Span      func(day time.Time) (from, to time.Time)
	Overnight func(segs []model.SleepSegment, day time.Time) (from, to time.Time, sleepSource *string)
	Source    func(xs []model.Sample, sleepSource *string) string
	HRVType   string
}

// InventoryKey names one signal from one source.
type InventoryKey struct{ Signal, Source string }

// InventoryCell is one signal from one source on one day.
type InventoryCell struct {
	Delivery  bool   // direct only: a Garmin delivery placed on the day (the sleep delivery for respiration, SpO2)
	State     string // its state (Delivery*), "" without one
	HoursLeft int    // held: whole hours to the purge (receipt + 14 d), failed: to the purge (processed + 7 d); else -1
	Stored    bool   // samples of the signal from the source with this wake day, or inside its window
	InWindow  bool   // samples inside the window scoring reads for the day (DayRule.Overnight)
	Value     bool   // the day's value comes from this source
	Reason    string // one of InventoryReasons when there is no value, else ""
}

// InventoryDay is one local wake day.
type InventoryDay struct {
	Day   string
	Cells map[InventoryKey]InventoryCell
}

// Inventory is what GarminInventory read: states, yes/no, hours, dates and counts only.
type Inventory struct {
	Link        string   // the Garmin link's status, or "none"
	Permissions []string // the link's permission names, sorted (the caller labels unknown ones)
	Consent     string   // the version of the consent in force, "" for none
	NamesGarmin bool     // that version names Garmin (InventoryConsentFrom)
	Zone        string   // the account's IANA zone as stored
	ZoneValid   bool     // false: the zone does not load and the days are taken in UTC
	Blocked     bool
	Window      []InventoryDay          // every day from from to to
	History     []InventoryDay          // every day with any delivery or sample of the three signals
	Earliest    map[InventoryKey]string // the first history day with a value, "" for none
	Undated     map[string]int          // deliveries no day could be placed for, by "kind state"
	Replay      ReplayState
}

// MaxInventoryDays bounds the -from/-to window.
const MaxInventoryDays = 92

// GarminInventory reads one account's Garmin inventory for the local wake days from to to (YYYY-MM-DD, from ≤ to)
// and its whole history, in one READ ONLY transaction (readOnlyTx). parse is the Garmin adapter's ParseRecord with
// the series off: it only places a delivery with a payload on its day. ErrNotFound when the account does not exist.
func (s *Store) GarminInventory(ctx context.Context, user uuid.UUID, from, to string, rule NightRule, day DayRule,
	parse func(kind string, raw []byte) (connect.Records, error)) (Inventory, error) {
	var inv Inventory
	err := s.readOnlyTx(ctx, func(tx pgx.Tx) error {
		var err error
		inv, err = garminInventory(ctx, tx, user, from, to, rule, day, parse)
		return err
	})
	return inv, err
}

// ErrInventoryRange is a window that is not two dates in order, at most MaxInventoryDays long.
var ErrInventoryRange = errors.New("store: the inventory window is not two dates in order")

// InventoryRange lists the dates from to to, or ErrInventoryRange.
func InventoryRange(from, to string) ([]string, error) {
	a, errA := time.Parse(time.DateOnly, from)
	b, errB := time.Parse(time.DateOnly, to)
	if errA != nil || errB != nil || b.Before(a) || a.Format(time.DateOnly) != from || b.Format(time.DateOnly) != to {
		return nil, ErrInventoryRange
	}
	var days []string
	for d := a; !d.After(b); d = d.AddDate(0, 0, 1) {
		if len(days) == MaxInventoryDays {
			return nil, ErrInventoryRange
		}
		days = append(days, d.Format(time.DateOnly))
	}
	return days, nil
}

// delivery is one inbox row's state as a cell shows it.
type delivery struct {
	state, code string
	hours       int
}

// deliveryRank orders the states when several deliveries fall on one day: the furthest along wins.
var deliveryRank = map[string]int{DeliveryProcessed: 6, DeliveryProcessing: 5, DeliveryPending: 4, DeliveryHeld: 3,
	DeliveryFailed: 2, DeliveryDropped: 1}

// better says whether a replaces b on a day: a higher state, or the same with more time left.
func (a delivery) better(b delivery) bool {
	if deliveryRank[a.state] != deliveryRank[b.state] {
		return deliveryRank[a.state] > deliveryRank[b.state]
	}
	return a.hours > b.hours
}

// invSample is a stored sample without its value: whether it is a reading (value > 0) is all scoring's pick needs.
type invSample struct {
	typ, source, class, key string // class: InventoryDirect, InventoryApple or "" (another direct vendor)
	start, end              time.Time
	positive                bool
}

type invSegment struct {
	seg model.SleepSegment
	key string // the direct record key, "" for other rows
}

func signalOf(typ string) string {
	switch typ {
	case model.SampleHRVSDNN, model.SampleHRVRMSSD:
		return InventoryHRV
	case model.SampleRespiratoryRate:
		return InventoryRespiration
	case model.SampleSpO2:
		return InventorySpO2
	}
	return ""
}

// checkReadOnly refuses a transaction that could write (D468).
func checkReadOnly(ctx context.Context, tx pgx.Tx) error {
	var readOnly string
	if err := tx.QueryRow(ctx, `SELECT current_setting('transaction_read_only')`).Scan(&readOnly); err != nil {
		return err
	}
	if readOnly != "on" {
		return ErrNotReadOnly
	}
	return nil
}

// garminInventory is GarminInventory in tx, which must be read only (ErrNotReadOnly before any read otherwise).
func garminInventory(ctx context.Context, tx pgx.Tx, user uuid.UUID, from, to string, rule NightRule, day DayRule,
	parse func(kind string, raw []byte) (connect.Records, error)) (Inventory, error) {
	inv := Inventory{Link: "none", Earliest: map[InventoryKey]string{}, Undated: map[string]int{}}
	if err := checkReadOnly(ctx, tx); err != nil {
		return inv, err
	}
	window, err := InventoryRange(from, to)
	if err != nil {
		return inv, err
	}
	// The account.
	err = tx.QueryRow(ctx, `SELECT tz, blocked_at IS NOT NULL FROM users WHERE id=$1`, user).Scan(&inv.Zone, &inv.Blocked)
	if errors.Is(err, pgx.ErrNoRows) {
		return inv, ErrNotFound
	}
	if err != nil {
		return inv, err
	}
	loc, err := time.LoadLocation(inv.Zone)
	inv.ZoneValid = err == nil && inv.Zone != ""
	if !inv.ZoneValid {
		loc = time.UTC // as userLoc reads a bad stored zone
	}
	err = tx.QueryRow(ctx, `SELECT status, permissions FROM connections WHERE user_id=$1 AND provider='garmin'`, user).
		Scan(&inv.Link, &inv.Permissions)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return inv, err
	}
	slices.Sort(inv.Permissions)
	var grant int64
	var granted time.Time
	err = tx.QueryRow(ctx, currentConsentSQL, user).Scan(&grant, &inv.Consent, &granted)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return inv, err
	}
	inv.NamesGarmin = NamesGarmin(inv.Consent)
	if inv.Replay, _, err = replayCounts(ctx, tx, replayRows, user); err != nil {
		return inv, err
	}
	// The scoring queue: a day queued and not yet scored, or closed without scoring (CloseQueue sets scored_at with
	// closed_reason, e.g. no consent). Either way the day's stored value is not this read's.
	rows, err := tx.Query(ctx, `SELECT to_char(day,'YYYY-MM-DD'), CASE WHEN scored_at IS NULL THEN $2::text ELSE $3::text END
		FROM score_queue WHERE user_id=$1 AND (scored_at IS NULL OR closed_reason IS NOT NULL)`, user, ReasonQueued, ReasonClosed)
	if err != nil {
		return inv, err
	}
	unscored := map[string]string{} // day → ReasonQueued or ReasonClosed
	var qd, qr string
	if _, err := pgx.ForEachRow(rows, []any{&qd, &qr}, func() error { unscored[qd] = qr; return nil }); err != nil {
		return inv, err
	}

	// The stored rows: sleep (for scoring's night and the direct records' days) and the three signals' samples,
	// never a value (value > 0 only).
	if rows, err = tx.Query(ctx, `SELECT start_at, end_at, stage, source, CASE WHEN origin='direct' AND vendor='garmin' THEN record_id END
		FROM sleep_segments WHERE user_id=$1 ORDER BY start_at`, user); err != nil {
		return inv, err
	}
	var segs []invSegment
	var g invSegment
	var key *string
	if _, err := pgx.ForEachRow(rows, []any{&g.seg.Start, &g.seg.End, &g.seg.Stage, &g.seg.Source, &key}, func() error {
		g.key = ""
		if key != nil {
			g.key = *key
		}
		segs = append(segs, g)
		return nil
	}); err != nil {
		return inv, err
	}
	types := []string{model.SampleHRVSDNN, model.SampleHRVRMSSD, model.SampleRespiratoryRate, model.SampleSpO2}
	if rows, err = tx.Query(ctx, `SELECT type, start_at, end_at, source,
		  CASE WHEN origin IS DISTINCT FROM 'direct' THEN $3::text WHEN vendor='garmin' THEN $2::text ELSE '' END,
		  CASE WHEN origin='direct' AND vendor='garmin' THEN record_id END, value > 0
		FROM samples WHERE user_id=$1 AND type = ANY($4::text[]) ORDER BY start_at`,
		user, InventoryDirect, InventoryApple, types); err != nil {
		return inv, err
	}
	var samples []invSample
	var x invSample
	if _, err := pgx.ForEachRow(rows, []any{&x.typ, &x.start, &x.end, &x.source, &x.class, &key, &x.positive}, func() error {
		x.key = ""
		if key != nil {
			x.key = *key
		}
		samples = append(samples, x)
		return nil
	}); err != nil {
		return inv, err
	}

	b := inventoryBuild{loc: loc, rule: rule, cells: map[string]map[InventoryKey]*InventoryCell{},
		deliveries: map[string]map[string]delivery{}}
	b.samples(samples)
	if err := b.inbox(ctx, tx, user, segs, samples, parse, inv.Undated); err != nil {
		return inv, err
	}
	history := slices.Sorted(maps.Keys(b.cells))
	for _, d := range window {
		b.cell(d) // an empty day of the window still prints
	}
	reads, err := b.reads(slices.Sorted(maps.Keys(b.cells)), day, segs, samples)
	if err != nil {
		return inv, err
	}
	out := func(d string) InventoryDay {
		return InventoryDay{Day: d, Cells: b.finish(d, reads[d], unscored[d])}
	}
	for _, d := range window {
		inv.Window = append(inv.Window, out(d))
	}
	for _, d := range history {
		od := out(d)
		inv.History = append(inv.History, od)
		for k, c := range od.Cells {
			if c.Value && inv.Earliest[k] == "" {
				inv.Earliest[k] = d
			}
		}
	}
	return inv, nil
}

// inventoryBuild gathers the cells: per day, signal and source what is stored, and per day and signal the direct
// delivery.
type inventoryBuild struct {
	loc        *time.Location
	rule       NightRule
	cells      map[string]map[InventoryKey]*InventoryCell
	deliveries map[string]map[string]delivery // day → signal → the best delivery
}

func (b *inventoryBuild) cell(d string) map[InventoryKey]*InventoryCell {
	if b.cells[d] == nil {
		b.cells[d] = map[InventoryKey]*InventoryCell{}
		for _, sig := range InventorySignals {
			for _, src := range InventorySources {
				b.cells[d][InventoryKey{sig, src}] = &InventoryCell{HoursLeft: -1}
			}
		}
	}
	return b.cells[d]
}

// place is the wake day of an instant: the day whose night window holds it, else its local date (outside).
func (b *inventoryBuild) place(at time.Time) (string, bool) {
	if d, _, ok := b.rule.nightDay(at, b.loc); ok {
		return d, true
	}
	return at.In(b.loc).Format(time.DateOnly), false
}

// samples marks each sample stored on its wake day (by its start, as scoring reads samples); whether it is inside
// the window scoring reads is decided per day in reads.
func (b *inventoryBuild) samples(xs []invSample) {
	for _, x := range xs {
		sig := signalOf(x.typ)
		if sig == "" || x.class == "" {
			continue
		}
		d, _ := b.place(x.start)
		b.cell(d)[InventoryKey{sig, x.class}].Stored = true
	}
}

// inbox places each Garmin sleep and hrv delivery on its wake days: from its payload when it has one (parsed in
// memory, series off), else from the direct rows its record wrote. One no day can be found for is counted undated.
func (b *inventoryBuild) inbox(ctx context.Context, tx pgx.Tx, user uuid.UUID, segs []invSegment, samples []invSample,
	parse func(kind string, raw []byte) (connect.Records, error), undated map[string]int) error {
	rows, err := tx.Query(ctx, `SELECT kind, record_id, state, COALESCE(error, ''), attempts, payload::text,
		  (CASE WHEN state='held' THEN extract(epoch FROM received_at + $2::interval - now())
		        WHEN state='failed' THEN extract(epoch FROM processed_at + $3::interval - now()) END)::float8
		FROM provider_inbox WHERE provider='garmin' AND user_id=$1 AND kind IN ('sleep','hrv') ORDER BY id`,
		user, fmt.Sprintf("%d seconds", int(InboxKeepHeld.Seconds())), fmt.Sprintf("%d seconds", int(InboxKeepFailed.Seconds())))
	if err != nil {
		return err
	}
	var kind, record, state, code string
	var attempts int
	var payload *string
	var left *float64
	_, err = pgx.ForEachRow(rows, []any{&kind, &record, &state, &code, &attempts, &payload, &left}, func() error {
		dl := delivery{state: state, code: code, hours: -1}
		if state == DeliveryPending && attempts > 0 {
			dl.state = DeliveryProcessing
		}
		if left != nil {
			dl.hours = int(max(math.Floor(*left/3600), 0))
		}
		if _, ok := deliveryRank[dl.state]; !ok {
			dl.state = "other"
		}
		days := b.deliveryDays(kind, record, payload, segs, samples, parse)
		if len(days) == 0 {
			undated[kind+" "+dl.state]++
			return nil
		}
		signals := []string{InventoryHRV}
		if kind == connect.KindSleep {
			signals = []string{InventoryRespiration, InventorySpO2} // they ride inside the sleep delivery
		}
		for d := range days {
			b.cell(d)
			if b.deliveries[d] == nil {
				b.deliveries[d] = map[string]delivery{}
			}
			for _, sig := range signals {
				if cur, ok := b.deliveries[d][sig]; !ok || dl.better(cur) {
					b.deliveries[d][sig] = dl
				}
			}
		}
		return nil
	})
	return err
}

// deliveryDays is the wake day of one delivery: its night's end, the last end of its rows (the segments of a
// sleep record, the samples of an HRV record), placed as a night's end; none when there is no row.
func (b *inventoryBuild) deliveryDays(kind, record string, payload *string, segs []invSegment, samples []invSample,
	parse func(kind string, raw []byte) (connect.Records, error)) map[string]bool {
	days := map[string]bool{}
	var end time.Time
	later := func(t time.Time) {
		if t.After(end) {
			end = t
		}
	}
	if payload != nil {
		rec, err := parse(kind, []byte(*payload))
		if err != nil {
			return days // refused: undated
		}
		for _, s := range rec.Sleep {
			later(s.End)
		}
		for _, x := range rec.Samples {
			later(x.End)
		}
	} else {
		key := connect.RecordKey(kind, record)
		for _, g := range segs {
			if g.key == key {
				later(g.seg.End)
			}
		}
		for _, x := range samples {
			if x.key == key && x.class == InventoryDirect {
				later(x.end)
			}
		}
	}
	if !end.IsZero() {
		d, _ := b.place(end)
		days[d] = true
	}
	return days
}

// classOther is the winner's class when another direct vendor's source wins.
const classOther = "other"

// dayRead is scoring's read of one day: the window its overnight signals are averaged over, and per signal the
// class of the source it averages.
type dayRead struct {
	won    map[string]string     // signal → InventoryDirect, InventoryApple, classOther, or "" for no reading
	in     map[InventoryKey]bool // a sample of the signal from the source inside the window
	scored map[InventoryKey]bool // of them, one of the type scoring reads
}

// reads is scoring's read per day: the sleep of DayRule.Span, its night's window and source (DayRule.Overnight),
// the samples starting in that window, and DayRule.Source over those of the type it reads.
func (b *inventoryBuild) reads(days []string, rule DayRule, segs []invSegment, samples []invSample) (map[string]dayRead, error) {
	classOf := map[string]string{}
	for _, x := range samples {
		if x.class != "" {
			classOf[x.source] = x.class
		}
	}
	scoredType := map[string]string{InventoryHRV: rule.HRVType, InventoryRespiration: model.SampleRespiratoryRate,
		InventorySpO2: model.SampleSpO2}
	out := map[string]dayRead{}
	for _, d := range days {
		start, err := rule.Start(d, b.loc)
		if err != nil {
			return nil, err
		}
		lo, hi := rule.Span(start)
		var night []model.SleepSegment
		for _, g := range segs { // in start order, as SleepEndingBetween
			if !g.seg.End.Before(lo) && g.seg.End.Before(hi) {
				night = append(night, g.seg)
			}
		}
		from, to, src := rule.Overnight(night, start)
		r := dayRead{won: map[string]string{}, in: map[InventoryKey]bool{}, scored: map[InventoryKey]bool{}}
		bySignal := map[string][]model.Sample{}
		// samples is in start order: the ones starting in [from, to).
		for i := sort.Search(len(samples), func(i int) bool { return !samples[i].start.Before(from) }); i < len(samples) && samples[i].start.Before(to); i++ {
			x := samples[i]
			sig := signalOf(x.typ)
			if sig == "" {
				continue
			}
			k := InventoryKey{sig, x.class}
			r.in[k] = true
			if x.typ != scoredType[sig] {
				continue
			}
			r.scored[k] = true
			v := 0.0
			if x.positive {
				v = 1 // a reading; its value is never read
			}
			bySignal[sig] = append(bySignal[sig], model.Sample{Type: x.typ, Start: x.start, End: x.end, Source: x.source, Value: v})
		}
		for _, sig := range InventorySignals {
			if won := rule.Source(bySignal[sig], src); won != "" {
				r.won[sig] = cmp.Or(classOf[won], classOther)
			}
		}
		out[d] = r
	}
	return out, nil
}

// finish fills a day's cells' delivery, window, value and reason (InventoryReasons, in order). unscored is
// ReasonQueued or ReasonClosed for a day the scoring queue has not scored, else "".
func (b *inventoryBuild) finish(d string, r dayRead, unscored string) map[InventoryKey]InventoryCell {
	out := map[InventoryKey]InventoryCell{}
	for k, c := range b.cell(d) {
		cell := *c
		dl, has := b.deliveries[d][k.Signal]
		if k.Source == InventoryDirect && has {
			cell.Delivery, cell.State = true, dl.state
			if dl.state == DeliveryHeld || dl.state == DeliveryFailed {
				cell.HoursLeft = dl.hours
			}
		}
		cell.InWindow = r.in[k]
		cell.Stored = cell.Stored || cell.InWindow
		winner := r.won[k.Signal]
		switch {
		case !cell.Stored && k.Source == InventoryDirect:
			cell.Reason = deliveryReason(k.Signal, dl, has)
		case !cell.Stored:
			cell.Reason = ReasonNoSamples
		case !cell.InWindow:
			cell.Reason = ReasonOutsideWindow
		case !r.scored[k]:
			cell.Reason = ReasonNotScored
		case winner == k.Source && unscored != "":
			cell.Reason = unscored
		case winner == k.Source:
			cell.Value = true
		case winner == "":
			cell.Reason = ReasonNoReading
		default:
			cell.Reason = ReasonOtherSourceWon
		}
		out[k] = cell
	}
	return out
}

// deliveryReason is why a direct cell has no sample, from its delivery.
func deliveryReason(signal string, dl delivery, has bool) string {
	switch {
	case !has:
		return ReasonNoDelivery
	case dl.state == DeliveryPending || dl.state == DeliveryProcessing:
		return ReasonPending
	case dl.state == DeliveryHeld:
		return ReasonHeld
	case dl.state == DeliveryFailed && dl.code == "parse":
		return ReasonFailedParse
	case dl.state == DeliveryFailed && dl.code == "expired":
		return ReasonExpired
	case dl.state == DeliveryFailed:
		return ReasonFailedOther
	case dl.state == DeliveryDropped:
		return ReasonDropped
	case dl.state == DeliveryProcessed && signal != InventoryHRV:
		return ReasonSwitchOff
	case dl.state == DeliveryProcessed:
		return ReasonNoSamples
	}
	return ReasonFailedOther
}
