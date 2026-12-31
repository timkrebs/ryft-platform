package activities_test

// The source of testdata/contract/*.json. TestContractFixturesGenerated regenerates every fixture in memory and
// fails when a committed file differs; `go test ./internal/activities -run TestContractFixturesGenerated -update`
// rewrites them. Every derived value (elapsed_sec, days, avg_pace_sec_per_km) is computed here by its own
// oracle (local midnights from time.Date in the zone, the pace with exact rationals, half up), never by the
// package under test, and the design's numbers (A-07, B-01, B-03, C-03) are asserted explicitly.

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

var updateFixtures = flag.Bool("update", false, "rewrite testdata/contract/*.json from the generator")

// om is an ordered JSON object, so the files read in the order of the design's shapes.
type om struct {
	k []string
	v map[string]any
}

func o(kv ...any) *om {
	m := &om{v: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		m.set(kv[i].(string), kv[i+1])
	}
	return m
}

func (m *om) set(k string, v any) *om {
	if _, ok := m.v[k]; !ok {
		m.k = append(m.k, k)
	}
	m.v[k] = v
	return m
}

func (m *om) get(k string) any { return m.v[k] }

func gDeep(v any) any {
	switch t := v.(type) {
	case *om:
		return t.clone()
	case []any:
		if t == nil {
			return []any(nil)
		}
		c := make([]any, len(t))
		for i := range t {
			c[i] = gDeep(t[i])
		}
		return c
	default:
		return v
	}
}

func (m *om) clone() *om {
	c := &om{v: map[string]any{}}
	for _, k := range m.k {
		c.set(k, gDeep(m.v[k]))
	}
	return c
}

func (m *om) with(kv ...any) *om {
	c := m.clone()
	for i := 0; i < len(kv); i += 2 {
		c.set(kv[i].(string), kv[i+1])
	}
	return c
}

// without is a copy of m without key k.
func (m *om) without(k string) *om {
	c := &om{v: map[string]any{}}
	for _, key := range m.k {
		if key != k {
			c.set(key, gDeep(m.v[key]))
		}
	}
	return c
}

func (m *om) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, k := range m.k {
		if i > 0 {
			b.WriteByte(',')
		}
		kb, _ := json.Marshal(k)
		b.Write(kb)
		b.WriteByte(':')
		vb, err := json.Marshal(m.v[k])
		if err != nil {
			return nil, err
		}
		b.Write(vb)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}

const (
	acct1    = "a1000000-0000-4000-8000-000000000001"
	acct2    = "a2000000-0000-4000-8000-000000000002"
	gNow     = "2026-12-29T09:00:00Z"
	gTZ      = "Europe/Berlin"
	gModelV  = "2026.12.4"
	fManual  = "activities.manual"
	fRecord  = "activities.recording"
	fGPSWalk = "activities.gps.walking"
	fGPSRun  = "activities.gps.running"
)

// refMsg are the reference store's error texts (the runner answers with the same ones).
var refMsg = map[string]string{
	"consent_required":          "a consent that names activity summaries is required",
	"activity_predates_consent": "the activity predates the consent in force",
	"activities_not_enabled":    "activities are not enabled for this input",
	"activity_conflict":         "the activity has changed",
	"activity_deleted":          "the activity was deleted",
	"not_found":                 "not found",
}

func gConsent(granted string) *om { return o("names_activities", true, "granted_at", granted) }

func gFlags(keys ...string) *om {
	m := o()
	for _, k := range keys {
		m.set(k, true)
	}
	return m
}

func rid(n int) string { return fmt.Sprintf("00000000-0000-4000-8000-%012d", n) }

func gTS(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func gPlus(s string, sec int) string {
	return gTS(s).Add(time.Duration(sec) * time.Second).UTC().Format("2006-01-02T15:04:05Z")
}

func gPut(kv ...any) *om {
	p := o("base_revision", 0, "sport", "padel", "variant", nil, "input", "manual", "format", nil,
		"start", "2026-12-28T17:00:00Z", "end", "2026-12-28T17:45:00Z", "timezone", gTZ,
		"active_sec", 2700, "pauses", []any{}, "distance_m", nil, "distance_source", nil, "rpe", nil,
		"note", nil, "client_created_at", "2026-12-28T17:50:00Z", "client_updated_at", "2026-12-28T17:50:00Z")
	return gEdit(p, kv...)
}

func gEdit(p *om, kv ...any) *om {
	c := p.clone()
	for i := 0; i < len(kv); i += 2 {
		k := kv[i].(string)
		if _, ok := c.v[k]; !ok {
			panic("unknown put key " + k)
		}
		c.set(k, kv[i+1])
	}
	return c
}

func gPause(a, b string) *om { return o("start", a, "end", b) }

func gPauses(ps ...*om) []any {
	out := []any{}
	for _, p := range ps {
		out = append(out, p)
	}
	return out
}

// gDays is the days oracle of design §5, by brute force: every whole second [t, t+1) of the window is assigned
// to the local date t has in the zone (t.In(loc), nothing else), and counts as active unless a pause covers it.
// It never constructs a local midnight, so a zone whose midnight does not exist (DST at 00:00: Havana,
// Santiago, Beirut) or repeats cannot trip it. Windows are ≤ 24 h, so ≤ 86 400 steps.
func gDays(start, end, tzname string, ps any, active int) []any {
	shares, order := gDaySeconds(start, end, tzname, ps)
	elapsed := int(gTS(end).Sub(gTS(start)) / time.Second)
	if len(order) == 1 {
		return []any{o("day", order[0], "active_sec", active)}
	}
	plist, known := ps.([]any)
	unknown := (!known || plist == nil) && active < elapsed
	var out []any
	for _, d := range order {
		if unknown {
			out = append(out, o("day", d, "active_sec", nil))
		} else {
			out = append(out, o("day", d, "active_sec", shares[d]))
		}
	}
	return out
}

// gDaySeconds counts the unpaused whole seconds per local date, the dates in the order they occur.
func gDaySeconds(start, end, tzname string, ps any) (map[string]int, []string) {
	loc, err := time.LoadLocation(tzname)
	if err != nil {
		panic(err)
	}
	s, e := gTS(start), gTS(end)
	type iv struct{ a, b time.Time }
	var pauses []iv
	if plist, ok := ps.([]any); ok {
		for _, pv := range plist {
			p := pv.(*om)
			pauses = append(pauses, iv{gTS(p.get("start").(string)), gTS(p.get("end").(string))})
		}
	}
	shares := map[string]int{}
	var order []string
	for t := s; t.Before(e); t = t.Add(time.Second) {
		d := t.In(loc).Format("2006-01-02")
		if _, seen := shares[d]; !seen {
			shares[d] = 0
			order = append(order, d)
		}
		paused := false
		for _, p := range pauses {
			if !t.Before(p.a) && t.Before(p.b) {
				paused = true
				break
			}
		}
		if !paused {
			shares[d]++
		}
	}
	return shares, order
}

// gPace is the pace oracle of design §6: tenths = active × 10000 / metres, exactly, half up.
func gPace(distance, source any, active int) any {
	dm, ok := distance.(float64)
	src, _ := source.(string)
	if !ok || (src != "entered" && src != "gps") || dm < 100 {
		return nil
	}
	r := new(big.Rat).SetFloat64(dm)
	r.Quo(new(big.Rat).SetInt64(int64(active)*10000), r)
	n := new(big.Int).Mul(r.Num(), big.NewInt(2))
	n.Add(n, r.Denom())
	n.Quo(n, new(big.Int).Mul(r.Denom(), big.NewInt(2)))
	f, _ := new(big.Rat).SetFrac(n, big.NewInt(10)).Float64()
	return f
}

func gStored() *om {
	return o("state", "stored", "reason", nil, "rpe_load", nil, "strain", nil, "model_version", nil)
}

func gNoLink() *om { return o("state", "none", "workout_id", nil, "workout_source", nil) }

func gAct(id string, p *om, rev int, created string, updated ...string) *om {
	up := created
	if len(updated) > 0 {
		up = updated[0]
	}
	start, end := p.get("start").(string), p.get("end").(string)
	elapsed := int(gTS(end).Sub(gTS(start)) / time.Second)
	active := p.get("active_sec").(int)
	return o("id", id, "revision", rev, "sport", p.get("sport"), "variant", p.get("variant"),
		"input", p.get("input"), "format", p.get("format"), "start", start, "end", end,
		"timezone", p.get("timezone"), "active_sec", active, "elapsed_sec", elapsed,
		"pauses", gDeep(p.get("pauses")), "distance_m", p.get("distance_m"),
		"distance_source", p.get("distance_source"),
		"avg_pace_sec_per_km", gPace(p.get("distance_m"), p.get("distance_source"), active),
		"rpe", p.get("rpe"), "note", p.get("note"),
		"days", gDays(start, end, p.get("timezone").(string), p.get("pauses"), active),
		"client_created_at", p.get("client_created_at"), "client_updated_at", p.get("client_updated_at"),
		"created_at", created, "updated_at", up, "deleted_at", nil,
		"scoring", gStored(), "link", gNoLink())
}

func gErr(code string) *om { return o("error", refMsg[code], "code", code) }

func gConflict(current any) *om {
	return o("error", refMsg["activity_conflict"], "code", "activity_conflict", "current", current)
}

func gGone(at string) *om {
	return o("error", refMsg["activity_deleted"], "code", "activity_deleted", "deleted_at", at)
}

// gWatch is the workout's source, verbatim, like the Workout examples in API.md.
const gWatch = "Tim's Apple Watch"

func gNotFound() *om { return o("error", refMsg["not_found"]) }

type gStep struct {
	label, op, id string
	body          any
	status        int
	code          string
	resp          any
	account, now  string
	query         *om
	lost, p3      bool
	flags         *om
	consent       any
	setConsent    bool
	compareWith   string
	p3day         *om
	field         string
}

func (s gStep) json() *om {
	m := o("label", s.label, "op", s.op)
	if s.account != "" {
		m.set("account", s.account)
	}
	if s.id != "" {
		m.set("id", s.id)
	}
	if s.query != nil {
		m.set("query", s.query)
	}
	if s.body != nil {
		m.set("body", s.body)
	}
	if s.lost {
		m.set("lost", true)
	}
	if s.now != "" {
		m.set("now", s.now)
	}
	if s.flags != nil {
		m.set("flags", s.flags)
	}
	if s.setConsent {
		m.set("consent", s.consent)
	}
	if s.p3 {
		m.set("p3", true)
	}
	if s.compareWith != "" {
		m.set("compare_with", s.compareWith)
	}
	if s.p3day != nil {
		m.set("p3_day", s.p3day)
	}
	status := s.status
	if status == 0 {
		status = 200
	}
	var code any
	if s.code != "" {
		code = s.code
	}
	ex := o("status", status, "code", code, "body", s.resp)
	if s.field != "" {
		ex.set("field", s.field)
	}
	m.set("expect", ex)
	return m
}

func gQ(kv ...any) *om { return o(kv...) }

func gList(v ...any) []any { return v }

func gThen(acts []any, tombs []string, rescore ...string) *om {
	sort.Strings(rescore)
	tl := []any{}
	for _, t := range tombs {
		tl = append(tl, t)
	}
	rs := []any{}
	for _, r := range rescore {
		rs = append(rs, r)
	}
	if acts == nil {
		acts = []any{}
	}
	return o("activities", acts, "tombstones", tl, "rescore_days", rs)
}

func gFixture(cs, title string, flags *om, cons any, given []any, steps []gStep, th *om) *om {
	ss := []any{}
	for _, s := range steps {
		ss = append(ss, s.json())
	}
	if given == nil {
		given = []any{}
	}
	return o("case", cs, "title", title, "contract", "2026-12-31", "now", gNow, "account", acct1, "flags", flags,
		"consent", cons, "given", given, "steps", ss, "then", th)
}

func gCheck(cond bool, what string) {
	if !cond {
		panic("fixture oracle check failed: " + what)
	}
}

func gDaySecs(a *om) string {
	var out []any
	for _, d := range a.get("days").([]any) {
		out = append(out, d.(*om).get("active_sec"))
	}
	return fmt.Sprint(out)
}

func gFirstDay(a *om) any { return a.get("days").([]any)[0].(*om).get("day") }

// genFixtures builds every contract fixture: file name (without .json) → document.
func genFixtures() map[string]*om {
	files := map[string]*om{}
	consentDec := gConsent("2026-12-01T00:00:00Z")

	// ------------------------------------------------------------ A-03
	{
		i := rid(301)
		p := gPut("rpe", 6.0, "note", "Doppel")
		row := gAct(i, p, 1, gNow)
		files["a03_padel_manual_retry"] = gFixture("A-03",
			"Monday 18:00-18:45 padel, effort 6, note Doppel: the first answer is lost, the same body again, read on device two; stored, no load claimed",
			gFlags(fManual), consentDec, nil, []gStep{
				{label: "device one creates the queued padel; the 201 is lost", op: "PUT", id: i, body: p, status: 201, resp: row, lost: true},
				{label: "device one resends the same body after relaunch: the stored row, no second row", op: "PUT", id: i, body: p, resp: row, now: "2026-12-29T09:05:00Z"},
				{label: "device two reads it", op: "GET", id: i, resp: row, now: "2026-12-29T09:10:00Z"},
				{label: "device two lists Monday: one activity", op: "LIST", query: gQ("from", "2026-12-28", "to", "2026-12-28"),
					resp: o("activities", gList(row), "next_cursor", nil)},
			}, gThen(gList(row), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ A-04 (P3 reads decoded only)
	{
		i, w := rid(401), rid(491)
		p := gPut("rpe", 6.0, "note", "Doppel")
		row := gAct(i, p, 1, gNow)
		pending := o("state", "pending", "reason", nil, "rpe_load", nil, "strain", nil, "model_version", nil)
		suggested := row.with("link", o("state", "suggested", "workout_id", w, "workout_source", gWatch), "scoring", pending)
		linked := row.with("link", o("state", "linked", "workout_id", w, "workout_source", gWatch),
			"scoring", o("state", "scored", "reason", nil, "rpe_load", 270, "strain", 9.4, "model_version", gModelV))
		l1 := "[order 1] the HealthKit workout arrives later: one candidate, suggested"
		l2 := "[order 1] the user confirms: linked, the activity's rpe and note kept"
		day := func() *om { return o("day", "2026-12-28", "active_min", 45, "counted", 1) }
		files["a04_late_healthkit_link"] = gFixture("A-04",
			"A-03's padel delivered again by HealthKit, both arrival orders: one visible item, 45 active minutes, load counted once, effort and note kept",
			gFlags(fManual), consentDec, nil, []gStep{
				{label: "the padel activity is stored first", op: "PUT", id: i, body: p, status: 201, resp: row},
				{label: l1, op: "GET", id: i, resp: suggested, p3: true},
				{label: l2, op: "GET", id: i, resp: linked, p3: true, p3day: day()},
				{label: "[order 2] the workout was there first, the activity arrives: the same suggestion", op: "GET", id: i, resp: suggested.clone(), p3: true, compareWith: l1},
				{label: "[order 2] confirmed: the same read as order 1", op: "GET", id: i, resp: linked.clone(), p3: true, p3day: day(), compareWith: l2},
			}, gThen(gList(row), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ A-05 (P3 reads decoded only)
	{
		i, w1 := rid(501), rid(591)
		p := gPut("sport", "hiit", "start", "2026-12-28T16:00:00Z", "end", "2026-12-28T16:40:00Z", "active_sec", 2400,
			"rpe", 7.0, "note", "Zirkel")
		row := gAct(i, p, 1, gNow)
		sugg := row.with("link", o("state", "suggested", "workout_id", w1, "workout_source", gWatch))
		separate := row.with("link", o("state", "separate", "workout_id", nil, "workout_source", nil))
		ls := "the user keeps them separate"
		files["a05_similar_windows_separate"] = gFixture("A-05",
			"Two similar windows with an unclear sport: no silent merge, keep-separate stable across a resync, a deleted source disappears, the independent one stays",
			gFlags(fManual), consentDec, nil, []gStep{
				{label: "the hiit activity is stored", op: "PUT", id: i, body: p, status: 201, resp: row},
				{label: "two overlapping candidate workouts: ambiguous, link none", op: "GET", id: i, resp: row.clone(), p3: true},
				{label: "one candidate in the sport family: suggested", op: "GET", id: i, resp: sugg, p3: true},
				{label: ls, op: "GET", id: i, resp: separate, p3: true, p3day: o("day", "2026-12-28", "active_min", 40, "counted", 1)},
				{label: "a resync delivers the workout again: still separate", op: "GET", id: i, resp: separate.clone(), p3: true, compareWith: ls},
				{label: "the workout is deleted at its source: link none, rpe and note kept", op: "GET", id: i, resp: row.clone(), p3: true},
				{label: "the activity itself is deleted (the workout is visible again on the workouts side)", op: "DELETE", id: i,
					query: gQ("revision", "1"), status: 204, now: "2026-12-29T09:40:00Z"},
			}, gThen(nil, []string{i}, "2026-12-28"))
	}

	// ------------------------------------------------------------ A-06
	{
		i := rid(601)
		p1 := gPut("note", "Doppel")
		r1 := gAct(i, p1, 1, gNow)
		pa := gPut("note", "Doppel, drei Saetze", "client_updated_at", "2026-12-29T09:10:00Z", "base_revision", 1)
		ra := gAct(i, pa, 2, gNow, "2026-12-29T09:10:00Z")
		pb := gPut("note", "Doppel, verloren", "client_updated_at", "2026-12-29T09:11:00Z", "base_revision", 1)
		p2 := gPut("note", "Einzel", "sport", "tennis", "client_created_at", "2026-12-29T09:12:00Z",
			"client_updated_at", "2026-12-29T09:12:00Z")
		r2 := gAct(i, p2, 1, "2026-12-29T09:12:00Z")
		late := gPut("note", "Doppel, spaet", "client_updated_at", "2026-12-29T09:20:00Z", "base_revision", 2)
		files["a06_conflict_delete_other_account"] = gFixture("A-06",
			"Two devices edit the same note; a stale update after a delete; a second account with the same id",
			gFlags(fManual), consentDec, nil, []gStep{
				{label: "create", op: "PUT", id: i, body: p1, status: 201, resp: r1},
				{label: "device A edits the note from revision 1", op: "PUT", id: i, body: pa, resp: ra, now: "2026-12-29T09:10:00Z"},
				{label: "device B edits the note from revision 1: conflict with the current row", op: "PUT", id: i, body: pb,
					status: 409, code: "activity_conflict", resp: gConflict(ra), now: "2026-12-29T09:11:00Z"},
				{label: "account 2 reads account 1's id: like an unknown id", op: "GET", id: i, status: 404, resp: gNotFound(), account: acct2},
				{label: "account 2 creates its own activity under the same id: an independent row", op: "PUT", id: i, body: p2,
					status: 201, resp: r2, account: acct2, now: "2026-12-29T09:12:00Z"},
				{label: "account 1 still reads its own note", op: "GET", id: i, resp: ra},
				{label: "account 2 reads only its own note", op: "GET", id: i, resp: r2, account: acct2},
				{label: "a delete with a stale revision: conflict, stays live", op: "DELETE", id: i, query: gQ("revision", "1"),
					status: 409, code: "activity_conflict", resp: gConflict(ra)},
				{label: "delete at revision 2", op: "DELETE", id: i, query: gQ("revision", "2"), status: 204, now: "2026-12-29T09:15:00Z"},
				{label: "a late PUT from base 2: gone, no resurrection", op: "PUT", id: i, body: late, status: 410,
					code: "activity_deleted", resp: gGone("2026-12-29T09:15:00Z"), now: "2026-12-29T09:20:00Z"},
				{label: "the delete again: 204", op: "DELETE", id: i, query: gQ("revision", "2"), status: 204, now: "2026-12-29T09:21:00Z"},
				{label: "a read of the deleted id: gone, with deleted_at", op: "GET", id: i, status: 410,
					code: "activity_deleted", resp: gGone("2026-12-29T09:15:00Z")},
				{label: "account 2's row is untouched by account 1's delete", op: "GET", id: i, resp: r2, account: acct2},
			}, gThen(nil, []string{i}, "2026-12-28"))
	}

	// ------------------------------------------------------------ A-07
	{
		mid := []any{"start", "2026-12-28T22:20:00Z", "end", "2026-12-28T23:40:00Z",
			"client_created_at", "2026-12-28T23:45:00Z", "client_updated_at", "2026-12-28T23:45:00Z"}
		i1, i2, i3, i4, i5 := rid(701), rid(702), rid(703), rid(704), rid(705)
		p1 := gEdit(gPut(mid...), "sport", "running", "input", "timer", "active_sec", 4800)
		p2 := gEdit(gPut(mid...), "sport", "running", "input", "timer", "active_sec", 3600,
			"pauses", gPauses(gPause("2026-12-28T22:50:00Z", "2026-12-28T23:10:00Z")))
		p3 := gEdit(gPut(mid...), "sport", "running", "input", "manual", "active_sec", 3600, "pauses", nil)
		p4 := gPut("sport", "running", "input", "timer", "start", "2026-03-28T22:30:00Z", "end", "2026-03-29T01:30:00Z",
			"active_sec", 10800, "client_created_at", "2026-03-29T01:35:00Z", "client_updated_at", "2026-03-29T01:35:00Z")
		p5 := gPut()
		p5m := gPut("base_revision", 1, "start", "2026-12-27T17:00:00Z", "end", "2026-12-27T17:45:00Z",
			"client_updated_at", "2026-12-29T09:30:00Z")
		r1, r2, r3, r4 := gAct(i1, p1, 1, gNow), gAct(i2, p2, 1, gNow), gAct(i3, p3, 1, gNow), gAct(i4, p4, 1, gNow)
		gCheck(gDaySecs(r1) == "[2400 2400]", "A-07 no pause")
		gCheck(gDaySecs(r2) == "[1800 1800]", "A-07 pause")
		gCheck(gDaySecs(r3) == "[<nil> <nil>]", "A-07 unknown")
		gCheck(gDaySecs(r4) == "[1800 9000]" && gFirstDay(r4) == "2026-03-28", "A-07 DST")
		r5 := gAct(i5, p5, 1, gNow)
		r5m := gAct(i5, p5m, 2, gNow, "2026-12-29T09:30:00Z")
		gCheck(gFirstDay(r5m) == "2026-12-27", "A-07 move")
		files["a07_midnight_dst_move"] = gFixture("A-07",
			"23:20-00:40 across midnight without and with a pause, unknown pauses, the DST night, moving an activity to another day, delete",
			gFlags(fManual, fRecord), gConsent("2026-03-01T00:00:00Z"), nil, []gStep{
				{label: "23:20-00:40, no pause: 2400 + 2400", op: "PUT", id: i1, body: p1, status: 201, resp: r1},
				{label: "pause 23:50-00:10: 1800 + 1800", op: "PUT", id: i2, body: p2, status: 201, resp: r2},
				{label: "3600 active, pauses unknown: both shares unknown", op: "PUT", id: i3, body: p3, status: 201, resp: r3},
				{label: "2026-03-28 23:30 CET to 03:30 CEST: 1800 + 9000", op: "PUT", id: i4, body: p4, status: 201, resp: r4},
				{label: "a Monday padel", op: "PUT", id: i5, body: p5, status: 201, resp: r5},
				{label: "moved to Sunday: new days; Monday and Sunday are rescored", op: "PUT", id: i5, body: p5m, resp: r5m, now: "2026-12-29T09:30:00Z"},
				{label: "the moved activity is deleted", op: "DELETE", id: i5, query: gQ("revision", "2"), status: 204, now: "2026-12-29T09:40:00Z"},
			}, gThen(gList(r1, r2, r3, r4), []string{i5}, "2026-03-28", "2026-03-29", "2026-12-27", "2026-12-28", "2026-12-29"))
	}

	// ------------------------------------------------------------ A-08
	{
		iold, idel, inew := rid(801), rid(802), rid(803)
		gp := gPut("note", "vor dem Widerruf", "client_created_at", "2026-12-21T10:00:00Z", "client_updated_at", "2026-12-21T10:00:00Z")
		givenDel := gAct(idel, gp, 1, "2026-12-21T10:01:00Z")
		pold := gPut("start", "2026-12-10T17:00:00Z", "end", "2026-12-10T17:45:00Z",
			"client_created_at", "2026-12-10T17:50:00Z", "client_updated_at", "2026-12-10T17:50:00Z")
		poldTouched := gEdit(pold, "client_updated_at", "2026-12-29T08:00:00Z")
		pnew := gPut("note", "neu")
		rnew := gAct(inew, pnew, 1, gNow)
		pWithdrawn := gEdit(pnew, "base_revision", 1, "note", "neu, im Widerruf", "client_updated_at", "2026-12-29T09:20:00Z")
		ilost := rid(804)
		plost := gPut("sport", "tennis", "start", "2026-12-28T15:00:00Z", "end", "2026-12-28T15:45:00Z",
			"client_created_at", "2026-12-28T15:50:00Z", "client_updated_at", "2026-12-28T15:50:00Z")
		rlost := gAct(ilost, plost, 1, "2026-12-29T09:45:00Z")
		files["a08_old_rows_consent_flags"] = gFixture("A-08",
			"Old local rows, a queued delete, flags and consent changing: no upload of old rows, no sleep, deletes never blocked",
			o(), nil, gList(givenDel), []gStep{
				{label: "a queued delete with no flags and no consent: 204", op: "DELETE", id: idel, query: gQ("revision", "1"), status: 204},
				{label: "no consent: refused, nothing stored", op: "PUT", id: inew, body: pnew, status: 403, code: "consent_required", resp: gErr("consent_required")},
				{label: "a consent that does not name activities: refused", op: "PUT", id: inew, body: pnew, status: 403,
					code: "consent_required", resp: gErr("consent_required"),
					setConsent: true, consent: o("names_activities", false, "granted_at", "2026-12-20T00:00:00Z")},
				{label: "consent naming activities, manual flag off: not enabled", op: "PUT", id: inew, body: pnew, status: 403,
					code: "activities_not_enabled", resp: gErr("activities_not_enabled"), setConsent: true, consent: gConsent("2026-12-20T00:00:00Z")},
				{label: "sleep.manual on is not an activity grant", op: "PUT", id: inew, body: pnew, status: 403,
					code: "activities_not_enabled", resp: gErr("activities_not_enabled"), flags: gFlags("sleep.manual")},
				{label: "the delete again with consent but flags off: still 204", op: "DELETE", id: idel, query: gQ("revision", "1"), status: 204},
				{label: "manual on: an old local row created before the grant is refused for good", op: "PUT", id: iold, body: pold,
					status: 409, code: "activity_predates_consent", resp: gErr("activity_predates_consent"), flags: gFlags(fManual)},
				{label: "the same old row touched after the grant: still created before it", op: "PUT", id: iold, body: poldTouched,
					status: 409, code: "activity_predates_consent", resp: gErr("activity_predates_consent")},
				{label: "a row made after the grant uploads", op: "PUT", id: inew, body: pnew, status: 201, resp: rnew},
				{label: "withdrawal: an edit made meanwhile is refused", op: "PUT", id: inew, body: pWithdrawn, status: 403,
					code: "consent_required", resp: gErr("consent_required"), setConsent: true, consent: nil, now: "2026-12-29T09:25:00Z"},
				{label: "re-grant: the edit made during the withdrawal predates it, nothing written", op: "PUT", id: inew, body: pWithdrawn,
					status: 409, code: "activity_predates_consent", resp: gErr("activity_predates_consent"),
					setConsent: true, consent: gConsent("2026-12-29T09:30:00Z"), now: "2026-12-29T09:40:00Z"},
				{label: "the stored row is unchanged", op: "GET", id: inew, resp: rnew, now: "2026-12-29T09:41:00Z"},
				{label: "S3: a create whose 201 is lost", op: "PUT", id: ilost, body: plost, status: 201, resp: rlost, lost: true,
					setConsent: true, consent: gConsent("2026-12-20T00:00:00Z"), now: "2026-12-29T09:45:00Z"},
				{label: "S3: withdrawal: the queued retry is refused", op: "PUT", id: ilost, body: plost, status: 403,
					code: "consent_required", resp: gErr("consent_required"), setConsent: true, consent: nil, now: "2026-12-29T09:46:00Z"},
				{label: "S3: after a re-grant the same body is the stored row: 200 unchanged, not refused for good", op: "PUT", id: ilost,
					body: plost, resp: rlost, setConsent: true, consent: gConsent("2026-12-29T09:50:00Z"), now: "2026-12-29T09:55:00Z"},
				{label: "after an account switch, account 2 never sees account 1's row", op: "GET", id: inew, status: 404, resp: gNotFound(), account: acct2},
				{label: "the old row was never stored", op: "GET", id: iold, status: 404, resp: gNotFound()},
			}, gThen(gList(rnew, rlost), []string{idel}, "2026-12-28"))
	}

	// ------------------------------------------------------------ A-09
	{
		i1, i2 := rid(901), rid(902)
		ps := gPut("sport", "strength", "start", "2026-12-28T06:00:00Z", "end", "2026-12-28T06:45:00Z", "rpe", 6.5,
			"client_created_at", "2026-12-28T06:50:00Z", "client_updated_at", "2026-12-28T06:50:00Z")
		rs := gAct(i1, ps, 1, gNow)
		pn := gPut("sport", "strength", "start", "2026-12-28T07:00:00Z", "end", "2026-12-28T07:30:00Z", "active_sec", 1800,
			"client_created_at", "2026-12-28T07:35:00Z", "client_updated_at", "2026-12-28T07:35:00Z")
		rn := gAct(i2, pn, 1, gNow)
		unscorable := rn.with("scoring", o("state", "unscorable", "reason", "no_effort_or_heart_rate", "rpe_load", nil, "strain", nil, "model_version", gModelV))
		scored := rs.with("scoring", o("state", "scored", "reason", nil, "rpe_load", 293, "strain", nil, "model_version", gModelV))
		files["a09_strength_time_only"] = gFixture("A-09",
			"A time-only strength entry: rpe 6.5 kept exactly, no volume and no record; missing measurements stay null; the P3 scoring states",
			gFlags(fManual), consentDec, nil, []gStep{
				{label: "time-only strength with rpe 6.5", op: "PUT", id: i1, body: ps, status: 201, resp: rs},
				{label: "read back: 6.5 exactly, scoring stored", op: "GET", id: i1, resp: rs},
				{label: "strength without effort", op: "PUT", id: i2, body: pn, status: 201, resp: rn},
				{label: "P3: no effort and no heart rate: unscorable", op: "GET", id: i2, resp: unscorable, p3: true},
				{label: "P3: scored, rpe_load = round(45 x 6.5) = 293, no strain from nothing", op: "GET", id: i1, resp: scored, p3: true},
			}, gThen(gList(rs, rn), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ A-10
	{
		i := rid(1001)
		pbad := gPut("rpe", 6.3)
		pgood := gPut("rpe", 6.0)
		rgood := gAct(i, pgood, 1, "2026-12-29T09:10:00Z")
		files["a10_invalid_input_not_retried"] = gFixture("A-10",
			"An invalid input is a 422 without a code and changes nothing; the unchanged resend answers the same",
			gFlags(fManual), consentDec, nil, []gStep{
				{label: "rpe 6.3 is refused", op: "PUT", id: i, body: pbad, status: 422, field: "rpe"},
				{label: "the unchanged resend is refused the same way", op: "PUT", id: i, body: pbad, status: 422, field: "rpe"},
				{label: "nothing was stored", op: "GET", id: i, status: 404, resp: gNotFound()},
				{label: "the corrected body creates revision 1", op: "PUT", id: i, body: pgood, status: 201, resp: rgood, now: "2026-12-29T09:10:00Z"},
			}, gThen(gList(rgood), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ B-01
	{
		i := rid(1101)
		T := "2026-12-28T06:00:00Z"
		p := gPut("sport", "yoga", "input", "timer", "start", T, "end", gPlus(T, 1080), "active_sec", 900,
			"pauses", gPauses(gPause(gPlus(T, 600), gPlus(T, 780))), "client_created_at", gPlus(T, 1090), "client_updated_at", gPlus(T, 1090))
		r := gAct(i, p, 1, gNow)
		gCheck(r.get("elapsed_sec") == 1080 && gDaySecs(r) == "[900]", "B-01")
		files["b01_yoga_timer_pause"] = gFixture("B-01",
			"Yoga on the timer: 10 min, a 3 min pause, 5 min: 15 min active, 18 min elapsed",
			gFlags(fRecord), consentDec, nil, []gStep{
				{label: "the yoga recording", op: "PUT", id: i, body: p, status: 201, resp: r},
			}, gThen(gList(r), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ B-03
	{
		i := rid(1301)
		T := "2026-12-28T15:00:00Z"
		base := gPut("sport", "indoor_running", "input", "timer", "start", T, "end", gPlus(T, 1980), "active_sec", 1800,
			"pauses", gPauses(gPause(gPlus(T, 900), gPlus(T, 1080))), "client_created_at", gPlus(T, 2000), "client_updated_at", gPlus(T, 2000))
		p1 := gEdit(base, "distance_m", 5000.0, "distance_source", "entered")
		r1 := gAct(i, p1, 1, gNow)
		gCheck(r1.get("avg_pace_sec_per_km") == 360.0, "B-03 360")
		p2 := gEdit(base, "distance_m", 5200.0, "distance_source", "entered", "base_revision", 1, "client_updated_at", "2026-12-29T09:10:00Z")
		r2 := gAct(i, p2, 2, gNow, "2026-12-29T09:10:00Z")
		gCheck(r2.get("avg_pace_sec_per_km") == 346.2, "B-03 346.2")
		p3 := gEdit(base, "base_revision", 2, "client_updated_at", "2026-12-29T09:20:00Z")
		r3 := gAct(i, p3, 3, gNow, "2026-12-29T09:20:00Z")
		files["b03_treadmill_entered_distance"] = gFixture("B-03",
			"Treadmill: 30 min active, 3 min pause, 5 km from the display: 6:00 min/km; corrected, then cleared",
			gFlags(fRecord), consentDec, nil, []gStep{
				{label: "5000 m entered: 360.0 s/km", op: "PUT", id: i, body: p1, status: 201, resp: r1},
				{label: "corrected to 5200 m: the pace follows", op: "PUT", id: i, body: p2, resp: r2, now: "2026-12-29T09:10:00Z"},
				{label: "cleared (both null): no pace, the distance is unknown again", op: "PUT", id: i, body: p3, resp: r3, now: "2026-12-29T09:20:00Z"},
			}, gThen(gList(r3), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ B-04
	{
		it, ig, ic, igw := rid(1401), rid(1402), rid(1403), rid(1404)
		T := "2026-12-28T07:00:00Z"
		run := gPut("start", T, "end", gPlus(T, 1800), "active_sec", 1800, "client_created_at", gPlus(T, 1810), "client_updated_at", gPlus(T, 1810))
		ptimer := gEdit(run, "sport", "running", "input", "timer")
		rtimer := gAct(it, ptimer, 1, gNow)
		pgps := gEdit(run, "sport", "walking", "input", "gps", "distance_m", 2400.0, "distance_source", "gps")
		pcyc := gEdit(run, "sport", "cycling", "input", "gps", "distance_m", 9000.0, "distance_source", "gps")
		rgps := gAct(igw, pgps, 1, gNow)
		files["b04_timer_on_gps_off"] = gFixture("B-04",
			"Timer allowed, GPS refused: per-sport GPS keys, both keys needed, no GPS for other sports",
			gFlags(fRecord), consentDec, nil, []gStep{
				{label: "timer allowed", op: "PUT", id: it, body: ptimer, status: 201, resp: rtimer},
				{label: "GPS key off: a gps create is refused", op: "PUT", id: ig, body: pgps, status: 403,
					code: "activities_not_enabled", resp: gErr("activities_not_enabled")},
				{label: "GPS keys on but recording off: refused", op: "PUT", id: ig, body: pgps, status: 403,
					code: "activities_not_enabled", resp: gErr("activities_not_enabled"), flags: gFlags(fGPSWalk, fGPSRun)},
				{label: "recording off: the timer is refused too", op: "PUT", id: rid(1405), body: ptimer, status: 403,
					code: "activities_not_enabled", resp: gErr("activities_not_enabled")},
				{label: "cycling has no GPS key: refused even with an operator row named like one", op: "PUT", id: ic, body: pcyc,
					status: 403, code: "activities_not_enabled", resp: gErr("activities_not_enabled"),
					flags: gFlags(fRecord, fGPSWalk, fGPSRun, "activities.gps.cycling")},
				{label: "walking with both keys: accepted", op: "PUT", id: igw, body: pgps, status: 201, resp: rgps},
			}, gThen(gList(rtimer, rgps), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ C-01
	{
		inofix, itimer := rid(1501), rid(1502)
		T := "2026-12-28T08:00:00Z"
		pn := gPut("sport", "running", "input", "gps", "start", T, "end", gPlus(T, 1500), "active_sec", 1500,
			"client_created_at", gPlus(T, 1510), "client_updated_at", gPlus(T, 1510))
		rn := gAct(inofix, pn, 1, gNow)
		gCheck(rn.get("avg_pace_sec_per_km") == nil && rn.get("distance_m") == nil, "C-01")
		pt := gPut("sport", "walking", "input", "timer", "start", gPlus(T, 3600), "end", gPlus(T, 5400), "active_sec", 1800,
			"client_created_at", gPlus(T, 5410), "client_updated_at", gPlus(T, 5410))
		rt := gAct(itimer, pt, 1, gNow)
		files["c01_no_fix_no_location"] = gFixture("C-01",
			"Location denied or without a valid fix: a gps activity with no distance (never a zero), a timer without location",
			gFlags(fRecord, fGPSWalk, fGPSRun), consentDec, nil, []gStep{
				{label: "gps run without a valid fix: distance and source null, no pace", op: "PUT", id: inofix, body: pn, status: 201, resp: rn},
				{label: "location denied: a timer walk", op: "PUT", id: itimer, body: pt, status: 201, resp: rt},
			}, gThen(gList(rn, rt), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ C-03
	{
		ifull, ipart, inofix := rid(1601), rid(1602), rid(1603)
		T := "2026-12-28T09:00:00Z"
		g := gPut("sport", "running", "input", "gps", "start", T, "end", gPlus(T, 1800), "active_sec", 1800,
			"client_created_at", gPlus(T, 1810), "client_updated_at", gPlus(T, 1810))
		pfull := gEdit(g, "distance_m", 5000.0, "distance_source", "gps")
		rfull := gAct(ifull, pfull, 1, gNow)
		gCheck(rfull.get("avg_pace_sec_per_km") == 360.0, "C-03 360")
		ppart := gEdit(g, "start", gPlus(T, 3600), "end", gPlus(T, 5400), "client_created_at", gPlus(T, 5410),
			"client_updated_at", gPlus(T, 5410), "distance_m", 4900.0, "distance_source", "gps_partial")
		rpart := gAct(ipart, ppart, 1, gNow)
		gCheck(rpart.get("avg_pace_sec_per_km") == nil, "C-03 partial")
		pnote := gEdit(pfull, "base_revision", 1, "note", "Intervalle im Park", "client_updated_at", "2026-12-29T09:10:00Z")
		rnote := gAct(ifull, pnote, 2, gNow, "2026-12-29T09:10:00Z")
		pdist := gEdit(pnote, "base_revision", 2, "distance_m", 5100.0, "client_updated_at", "2026-12-29T09:20:00Z")
		pclear := gEdit(pnote, "base_revision", 2, "distance_m", nil, "distance_source", nil, "client_updated_at", "2026-12-29T09:21:00Z")
		ppsrc := gEdit(pnote, "base_revision", 2, "distance_source", "gps_partial", "client_updated_at", "2026-12-29T09:22:00Z")
		pn := gEdit(g, "start", gPlus(T, 7200), "end", gPlus(T, 9000), "client_created_at", gPlus(T, 9010), "client_updated_at", gPlus(T, 9010))
		rn := gAct(inofix, pn, 1, gNow)
		pin := gEdit(pn, "base_revision", 1, "input", "timer", "client_updated_at", "2026-12-29T09:30:00Z")
		proute := gEdit(pnote, "base_revision", 2).with("route", gList(o("lat", 0, "lon", 0)))
		files["c03_gps_partial_immutable"] = gFixture("C-03",
			"GPS: a complete measurement has a pace, a partial one never; a measured distance and the input never change; a route is not part of the contract",
			gFlags(fRecord, fGPSWalk, fGPSRun), consentDec, nil, []gStep{
				{label: "complete gps 5000 m: 360.0 s/km", op: "PUT", id: ifull, body: pfull, status: 201, resp: rfull},
				{label: "gps_partial after a 30 s gap: no pace", op: "PUT", id: ipart, body: ppart, status: 201, resp: rpart},
				{label: "the note may change, the distance stays", op: "PUT", id: ifull, body: pnote, resp: rnote, now: "2026-12-29T09:10:00Z"},
				{label: "changing a gps distance: 422 distance_m", op: "PUT", id: ifull, body: pdist, status: 422, field: "distance_m", now: "2026-12-29T09:20:00Z"},
				{label: "removing a gps distance: 422 distance_m", op: "PUT", id: ifull, body: pclear, status: 422, field: "distance_m", now: "2026-12-29T09:21:00Z"},
				{label: "turning gps into gps_partial: 422 distance_m", op: "PUT", id: ifull, body: ppsrc, status: 422, field: "distance_m", now: "2026-12-29T09:22:00Z"},
				{label: "a gps run without a fix", op: "PUT", id: inofix, body: pn, status: 201, resp: rn},
				{label: "changing the input: 422 input", op: "PUT", id: inofix, body: pin, status: 422, field: "input", now: "2026-12-29T09:30:00Z"},
				{label: "a route key: the closed body refuses it", op: "PUT", id: ifull, body: proute, status: 422, field: "body"},
			}, gThen(gList(rnote, rpart, rn), nil, "2026-12-28"))
	}

	// ------------------------------------------------------------ CFG
	{
		strs := func(s ...string) []any {
			out := []any{}
			for _, x := range s {
				out = append(out, x)
			}
			return out
		}
		cfg := func(label string, f *om, old, timer, gps []any) *om {
			return o("label", label, "flags", f, "expect", o("old", old, "timer_client", timer, "gps_client", gps))
		}
		allLocal := strs("manual_local", "timer_local", "gps_local")
		f := gFixture("CFG", "The five config examples and what each build kind can do with them (design 2.2)",
			o(), consentDec, nil, nil, gThen(nil, nil))
		f.set("configs", gList(
			cfg("all on", gFlags(fManual, fRecord, fGPSWalk, fGPSRun), allLocal,
				strs("manual_local", "manual_upload", "timer"),
				strs("manual_local", "manual_upload", "timer", "gps:walking", "gps:running")),
			cfg("manual only", gFlags(fManual), strs("manual_local"),
				strs("manual_local", "manual_upload"), strs("manual_local", "manual_upload")),
			cfg("timer only", gFlags(fRecord), allLocal,
				strs("manual_local", "timer"), strs("manual_local", "timer")),
			cfg("GPS pilot: recording, walking, running", gFlags(fRecord, fGPSWalk, fGPSRun), allLocal,
				strs("manual_local", "timer"), strs("manual_local", "timer", "gps:walking", "gps:running")),
			cfg("nothing (an old build's config)", o(), strs("manual_local"), strs("manual_local"), strs("manual_local")),
		))
		files["cfg_config_examples"] = f
	}

	// ------------------------------------------------------------ NEG
	{
		n := 2000
		nid := func() string { n++; return rid(n) }
		S := "2026-12-28T17:00:00Z"
		var steps []gStep
		bad := func(label, field string, kv ...any) {
			steps = append(steps, gStep{label: label, op: "PUT", id: nid(), body: gPut(kv...), status: 422, field: field})
		}
		bad("active > elapsed", "active_sec", "active_sec", 2800, "pauses", nil)
		bad("active 0", "active_sec", "active_sec", 0, "pauses", nil)
		bad("pauses sum != elapsed - active", "pauses", "pauses", gPauses(gPause(gPlus(S, 600), gPlus(S, 900))))
		bad("pause outside the window", "pauses", "active_sec", 2400, "pauses", gPauses(gPause("2026-12-28T16:50:00Z", "2026-12-28T16:55:00Z")))
		bad("overlapping pauses", "pauses", "active_sec", 1980, "pauses", gPauses(gPause(gPlus(S, 600), gPlus(S, 900)), gPause(gPlus(S, 780), gPlus(S, 1200))))
		bad("unsorted pauses", "pauses", "active_sec", 2100, "pauses", gPauses(gPause(gPlus(S, 1200), gPlus(S, 1500)), gPause(gPlus(S, 600), gPlus(S, 900))))
		bad("a pause with end before start", "pauses", "active_sec", 2400, "pauses", gPauses(gPause(gPlus(S, 900), gPlus(S, 600))))
		bad("[] pauses with active < elapsed", "active_sec", "active_sec", 2400, "pauses", []any{})
		bad("entered distance with gps input", "distance_source", "sport", "running", "input", "gps", "distance_m", 5000.0, "distance_source", "entered")
		bad("gps distance with manual input", "distance_source", "distance_m", 5000.0, "distance_source", "gps")
		bad("gps_partial distance with timer input", "distance_source", "input", "timer", "distance_m", 5000.0, "distance_source", "gps_partial")
		bad("an unknown distance source", "distance_source", "distance_m", 5000.0, "distance_source", "wheel")
		bad("distance without source", "distance_m", "distance_m", 5000.0)
		bad("source without distance", "distance_m", "distance_source", "entered")
		bad("distance 0", "distance_m", "distance_m", 0.0, "distance_source", "entered")
		bad("distance above 1 000 000 m", "distance_m", "distance_m", 1000001.0, "distance_source", "entered")
		bad("rpe 6.3", "rpe", "rpe", 6.3)
		bad("rpe 0", "rpe", "rpe", 0.0)
		bad("rpe 10.5", "rpe", "rpe", 10.5)
		bad("rpe 0.5", "rpe", "rpe", 0.5)
		bad("empty note", "note", "note", "")
		bad("note of 501 characters", "note", "note", strings.Repeat("ä", 501))
		bad("note with NUL", "note", "note", "a\x00b")
		bad("end before start", "end", "end", "2026-12-28T16:00:00Z", "active_sec", 1, "pauses", nil)
		bad("more than 24 h", "end", "start", "2026-12-27T17:00:00Z", "end", "2026-12-28T17:00:01Z", "active_sec", 86401)
		bad("end in the future (beyond now + 5 min)", "end", "start", "2026-12-29T08:30:00Z", "end", "2026-12-29T09:05:01Z",
			"active_sec", 2101, "client_created_at", "2026-12-29T08:59:00Z", "client_updated_at", "2026-12-29T08:59:00Z")
		bad("start more than 400 days back", "start", "start", "2025-11-20T17:00:00Z", "end", "2025-11-20T17:45:00Z",
			"client_created_at", "2025-11-20T17:50:00Z", "client_updated_at", "2025-11-20T17:50:00Z")
		bad("bad timezone", "timezone", "timezone", "Europe/Berlinn")
		bad("empty timezone", "timezone", "timezone", "")
		bad("base_revision missing", "base_revision", "base_revision", nil)
		bad("base_revision negative", "base_revision", "base_revision", -1)
		bad("sport with capitals", "sport", "sport", "Padel")
		bad("sport empty", "sport", "sport", "")
		bad("sport longer than 32", "sport", "sport", strings.Repeat("a", 33))
		bad("variant empty", "variant", "variant", "")
		bad("input unknown", "input", "input", "auto")
		bad("format unknown on write", "format", "format", "tabata")
		bad("client_created_at after client_updated_at", "client_updated_at", "client_created_at", "2026-12-28T18:00:00Z", "client_updated_at", "2026-12-28T17:50:00Z")
		var many []*om
		for i := 0; i < 201; i++ {
			many = append(many, gPause(gPlus(S, i*10+1), gPlus(S, i*10+6)))
		}
		bad("more than 200 pauses", "pauses", "active_sec", 2700-1005, "pauses", gPauses(many...))
		bad("client_updated_at after now + 5 min", "client_updated_at", "client_updated_at", "2026-12-29T09:05:01Z")
		bad("sub-second start", "start", "start", "2026-12-28T17:00:00.5Z")
		bad("sub-second end", "end", "end", "2026-12-28T17:45:00.5Z")
		bad("sub-second pause bound", "pauses", "active_sec", 2400, "pauses", gPauses(gPause("2026-12-28T17:10:00.5Z", "2026-12-28T17:15:00.5Z")))
		steps = append(steps,
			gStep{label: "client_created_at missing", op: "PUT", id: nid(), body: gPut().without("client_created_at"), status: 422, field: "client_created_at"},
			gStep{label: "client_updated_at missing", op: "PUT", id: nid(), body: gPut().without("client_updated_at"), status: 422, field: "client_updated_at"},
			gStep{label: "an id key in the body: the closed body refuses it", op: "PUT", id: nid(), body: gPut().with("id", rid(2999)), status: 422, field: "body"},
		)
		inofix := nid()
		pnofix := gPut("sport", "running", "input", "gps", "start", "2026-12-28T08:00:00Z", "end", "2026-12-28T08:25:00Z", "active_sec", 1500,
			"client_created_at", "2026-12-28T08:25:10Z", "client_updated_at", "2026-12-28T08:25:10Z")
		rnofix := gAct(inofix, pnofix, 1, gNow)
		steps = append(steps,
			gStep{label: "S1: a gps run without a fix (as C-01)", op: "PUT", id: inofix, body: pnofix, status: 201, resp: rnofix},
			gStep{label: "S1: adding a gps distance later: 422 distance_m (a gps row's pair never changes, also not from null)", op: "PUT", id: inofix,
				body:   gEdit(pnofix, "base_revision", 1, "distance_m", 5000.0, "distance_source", "gps", "client_updated_at", "2026-12-29T08:30:00Z"),
				status: 422, field: "distance_m"},
		)
		steps = append(steps,
			gStep{label: "DELETE without revision", op: "DELETE", id: nid(), status: 422, field: "revision"},
			gStep{label: "DELETE revision 0", op: "DELETE", id: nid(), query: gQ("revision", "0"), status: 422, field: "revision"},
			gStep{label: "DELETE revision not a number", op: "DELETE", id: nid(), query: gQ("revision", "abc"), status: 422, field: "revision"})
		iv := nid()
		steps = append(steps,
			gStep{label: "base_revision > 0 on nothing: conflict, current null", op: "PUT", id: iv, body: gPut("base_revision", 1),
				status: 409, code: "activity_conflict", resp: gConflict(nil)},
			gStep{label: "... and nothing was written", op: "GET", id: iv, status: 404, resp: gNotFound()})
		ic := nid()
		c1 := gPut("note", "eins")
		c2 := gPut("note", "zwei", "base_revision", 1, "client_updated_at", "2026-12-29T08:00:00Z")
		c3 := gPut("note", "drei", "base_revision", 2, "client_updated_at", "2026-12-29T08:10:00Z")
		rc1, rc2, rc3 := gAct(ic, c1, 1, gNow), gAct(ic, c2, 2, gNow), gAct(ic, c3, 3, gNow)
		steps = append(steps,
			gStep{label: "create", op: "PUT", id: ic, body: c1, status: 201, resp: rc1},
			gStep{label: "update to revision 2", op: "PUT", id: ic, body: c2, resp: rc2},
			gStep{label: "update to revision 3", op: "PUT", id: ic, body: c3, resp: rc3},
			gStep{label: "stale base 1 against revision 3: conflict", op: "PUT", id: ic,
				body:   gPut("note", "veraltet", "base_revision", 1, "client_updated_at", "2026-12-29T08:20:00Z"),
				status: 409, code: "activity_conflict", resp: gConflict(rc3)},
			gStep{label: "base 1 = r-2 with revision 2's content: conflict (only r-1 is a lost-update retry)", op: "PUT", id: ic, body: c2,
				status: 409, code: "activity_conflict", resp: gConflict(rc3)},
			gStep{label: "base 2 = r-1 with revision 3's content: the retry of a lost update, unchanged", op: "PUT", id: ic, body: c3, resp: rc3},
			gStep{label: "base 3 with the stored content: a no-op edit, unchanged", op: "PUT", id: ic, body: gEdit(c3, "base_revision", 3), resp: rc3},
			gStep{label: "base 0 with different content on a live row: conflict", op: "PUT", id: ic, body: gPut("note", "anders"),
				status: 409, code: "activity_conflict", resp: gConflict(rc3)},
			gStep{label: "base 0 with revision 1's content after later edits: conflict", op: "PUT", id: ic, body: c1,
				status: 409, code: "activity_conflict", resp: gConflict(rc3)},
			gStep{label: "base 4 ahead of the stored revision: conflict", op: "PUT", id: ic, body: gEdit(c3, "base_revision", 4),
				status: 409, code: "activity_conflict", resp: gConflict(rc3)},
			gStep{label: "a body that is not an object: 422", op: "PUT", id: nid(), body: gList("not", "an", "object"), status: 422, field: "body"},
			gStep{label: "hr_samples is not part of the contract", op: "PUT", id: nid(), body: gPut().with("hr_samples", []any{}), status: 422, field: "body"},
			gStep{label: "splits is not part of the contract", op: "PUT", id: nid(), body: gPut().with("splits", []any{}), status: 422, field: "body"},
			gStep{label: "ascent_m is not part of the contract", op: "PUT", id: nid(), body: gPut().with("ascent_m", 12), status: 422, field: "body"},
		)
		files["neg_invalid_and_conflicts"] = gFixture("NEG",
			"Contradictory durations, illegal distance sources, rpe, note, time window, timezone, closed body, and version conflicts",
			gFlags(fManual, fRecord, fGPSWalk, fGPSRun), consentDec, nil, steps, gThen(gList(rnofix, rc3), nil, "2026-12-28"))
	}
	return files
}

func renderFixture(t *testing.T, f *om) []byte {
	t.Helper()
	raw, err := json.Marshal(f)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := json.Indent(&b, raw, "", "  "); err != nil {
		t.Fatal(err)
	}
	b.WriteByte('\n')
	return b.Bytes()
}

// TestContractFixturesGenerated keeps the committed fixtures and their generator in step (double entry).
func TestContractFixturesGenerated(t *testing.T) {
	files := genFixtures()
	if *updateFixtures {
		if err := os.MkdirAll(contractDir, 0o755); err != nil {
			t.Fatal(err)
		}
		old, _ := filepath.Glob(filepath.Join(contractDir, "*.json"))
		for _, p := range old {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}
		for name, f := range files {
			if err := os.WriteFile(filepath.Join(contractDir, name+".json"), renderFixture(t, f), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	onDisk, err := filepath.Glob(filepath.Join(contractDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(onDisk) != len(files) {
		t.Errorf("%d fixture files on disk, the generator makes %d (run with -update)", len(onDisk), len(files))
	}
	for name, f := range files {
		got, err := os.ReadFile(filepath.Join(contractDir, name+".json"))
		if err != nil {
			t.Errorf("%s: %v (run with -update)", name, err)
			continue
		}
		if want := renderFixture(t, f); !bytes.Equal(got, want) {
			t.Errorf("%s.json differs from the generator (edit fixtures_gen_test.go, then run with -update)", name)
		}
	}
}
