package garmin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/timkrebs/ryft/internal/connect"
	"github.com/timkrebs/ryft/internal/model"
)

// SplitPush reads only routing information. A zero item counts as bad_item at the hook.
// An extra array is never interpreted as the requested type, even if it carries valid ids.
// If only other arrays arrived, return their zero items with ErrBadPush for refusal counts.
func SplitPush(kind string, body []byte) ([]connect.PushItem, error) {
	key := envelopes[kind]
	if key == "" || len(body) > connect.MaxPushBytes || !utf8.Valid(body) || !json.Valid(body) {
		return nil, connect.ErrBadPush
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, _ := dec.Token(); tok != json.Delim('{') {
		return nil, connect.ErrBadPush
	}
	var items []connect.PushItem
	found := false
	for dec.More() {
		k, err := dec.Token()
		if err != nil {
			return nil, connect.ErrBadPush
		}
		var array json.RawMessage
		if dec.Decode(&array) != nil {
			return nil, connect.ErrBadPush
		}
		if k == key {
			if found || array[0] != '[' {
				return nil, connect.ErrBadPush
			}
			found = true
		}
		if array[0] != '[' {
			continue
		}
		// Stop at the first excess item, even for an array of tiny scalars.
		rows := json.NewDecoder(bytes.NewReader(array))
		if _, err := rows.Token(); err != nil || k == key && !rows.More() {
			return nil, connect.ErrBadPush
		}
		for rows.More() {
			var raw json.RawMessage
			if len(items) >= connect.MaxItems || rows.Decode(&raw) != nil || len(raw) > connect.MaxItemBytes {
				return nil, connect.ErrBadPush
			}
			var item connect.PushItem
			if k == key {
				item = splitItem(kind, raw)
			}
			items = append(items, item)
		}
	}
	if !found {
		return items, connect.ErrBadPush
	}
	return items, nil
}

func splitItem(kind string, raw json.RawMessage) connect.PushItem {
	if kind == connect.KindPermissions {
		item, _ := PermissionsItem(raw) // Invalid notices count as bad_item.
		return item
	}
	var h header
	if json.Unmarshal(raw, &h) != nil || !validID(h.UserID) || h.Changed != nil && *h.Changed < 0 || h.Kind != "" && h.Kind != kind {
		return connect.PushItem{}
	}
	hash := fmt.Sprintf("%x", connect.Hash(h.UserID))
	id := hash
	if kind != connect.KindDeregistration {
		if !h.validSummary() {
			return connect.PushItem{}
		}
		id = hash[:16] + ":" + h.Summary
		if len(id) > connect.MaxRecordIDLen {
			id = fmt.Sprintf("%s:%x", hash[:16], connect.Hash(h.Summary))
		}
	}
	item := connect.PushItem{Kind: kind, ProviderUserID: h.UserID, RecordID: id, Payload: raw, Unversioned: h.Changed == nil}
	switch {
	case kind == connect.KindSleep:
		item.Version = sleepVersion(sleepRank(raw), h.Changed)
	case h.Changed != nil:
		item.Version = *h.Changed
	}
	return item
}

// The inbox keeps a revision whose version is at least the stored one (store.StoreInbox). A sleep summary is ranked
// by its state first, then by changeTimeInSeconds (D468 step 3, review items 2 and 4): version = rank<<rankShift |
// change time (0 when absent). A provisional copy after a final one is stale whatever either change time; a final one
// after a provisional one replaces it; of two finals (or two provisionals) the later change time wins, an equal one
// (also both absent) goes to the last arrival. The encoding is connect's (the store ranks applied rows by it).
const (
	rankProvisional = connect.NightRankProvisional
	rankFinal       = connect.NightRankFinal
	rankShift       = connect.NightRankShift
)

func sleepVersion(rank int64, changed *int64) int64 {
	v := rank << rankShift
	if changed != nil && *changed < 1<<rankShift {
		v |= *changed
	}
	return v
}

// sleepRank reads only validation: final (the allowlist of A4) or provisional (any other value, absent or broken),
// as the mapping decides the night's state.
func sleepRank(raw json.RawMessage) int64 {
	var v struct {
		Validation *string `json:"validation"`
	}
	if json.Unmarshal(raw, &v) != nil || v.Validation == nil || !finalValidation[*v.Validation] {
		return rankProvisional
	}
	return rankFinal
}

// SplitPush implements PushSide for a single envelope. The receiver always supplies the route's kind.
func (*Provider) SplitPush(body []byte) ([]connect.PushItem, error) {
	var env map[string]json.RawMessage
	if len(body) <= connect.MaxPushBytes && json.Unmarshal(body, &env) == nil && len(env) == 1 {
		for kind, key := range envelopes {
			if env[key] != nil {
				return SplitPush(kind, body)
			}
		}
	}
	return nil, connect.ErrBadPush
}

// Each mapping consumes just its own fields. Count the rest, retaining only short identifier
// names for diagnostics. Never forward dynamic keys such as numeric offsets to the logger.
type fields map[string]json.RawMessage

func (f fields) take(name string, dst any) bool {
	v := f[name]
	delete(f, name)
	return v != nil && string(v) != "null" && json.Unmarshal(v, dst) == nil
}

var fieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)

func (f fields) unknown(r *connect.Records) {
	r.UnknownFields += len(f)
	for _, k := range slices.Sorted(maps.Keys(f)) {
		if len(r.UnknownNames) == 20 {
			return
		}
		if fieldName.MatchString(k) && !slices.Contains(r.UnknownNames, k) {
			r.UnknownNames = append(r.UnknownNames, k)
		}
	}
}

// ParseRecord maps one item, after the hook has resolved the header. No provider data is applied yet (D452).
// A failure is a connect.ParseError (connect.ErrBadRecord) with a bounded code (D468).
func (p *Provider) ParseRecord(kind string, raw json.RawMessage) (connect.Records, error) {
	var f fields
	var r connect.Records
	if json.Unmarshal(raw, &f) != nil || f == nil {
		return r, connect.ParseError{Code: "type"}
	}
	for _, name := range []string{"userId", "summaryId", "changeTimeInSeconds", "kind"} {
		delete(f, name)
	}
	code := "type"
	switch kind {
	case connect.KindSleep:
		code = f.sleep(&r, p.cfg)
	case connect.KindHRV:
		code = f.hrv(&r)
	case connect.KindDaily:
		code = failed(f.daily(&r), "daily")
	case connect.KindActivity:
		code = failed(f.activity(&r), "activity")
	case connect.KindDeregistration:
		code = ""
	case connect.KindPermissions:
		a, err := readPermissions(raw)
		code = failed(err == nil, "permissions")
		r.Permissions = a.Permissions
		delete(f, "permissions")
	}
	f.unknown(&r)
	if code != "" {
		return r, connect.ParseError{Code: code}
	}
	return r, nil
}

func failed(ok bool, code string) string {
	if ok {
		return ""
	}
	return code
}

// The latest instant: 9999-12-31T23:59:59Z.
const maxUnix = 253402300799

var integer = regexp.MustCompile(`^(0|-?[1-9][0-9]{0,17})$`)

// integer takes a field that must be a plain JSON integer: no fraction, no exponent, no string. present is false
// for an absent or null field.
func (f fields) integer(name string) (n int64, present, ok bool) {
	v := f[name]
	delete(f, name)
	if v == nil || string(v) == "null" {
		return 0, false, false
	}
	if !integer.Match(v) {
		return 0, true, false
	}
	n, err := strconv.ParseInt(string(v), 10, 64)
	return n, true, err == nil
}

// instant is a Unix second after the epoch, at most maxUnix.
func (f fields) instant(name string) (time.Time, bool) {
	sec, _, ok := f.integer(name)
	if !ok || sec <= 0 || sec > maxUnix {
		return time.Time{}, false
	}
	return time.Unix(sec, 0).UTC(), true
}

// night reads a summary's window, local offset and wake day (D468). The instants are UTC and stay UTC: the
// offset is carried in Records, never added. It returns a reason code, or "".
func (f fields) night(r *connect.Records) (start, end time.Time, code string) {
	start, ok := f.instant(startKey)
	if !ok {
		return start, start, "start"
	}
	d, _, ok := f.integer(durationKey)
	if !ok || d <= 0 || d > int64(connect.MaxSpan/time.Second) || start.Unix()+d > maxUnix {
		return start, start, "duration"
	}
	end = start.Add(time.Duration(d) * time.Second)
	// Assumption (D468) A5: startTimeOffsetInSeconds is the night's local offset, |offset| <= 14 h.
	off, _, ok := f.integer(offsetKey)
	if !ok || off < -maxOffset || off > maxOffset {
		return start, end, "offset"
	}
	var day string
	if !f.take(dayKey, &day) {
		return start, end, "day"
	}
	wake, err := time.Parse(time.DateOnly, day)
	if err != nil || wake.Format(time.DateOnly) != day {
		return start, end, "day"
	}
	// The wake day is the local date of the night's end, give or take a day.
	local := end.Add(time.Duration(off) * time.Second)
	y, m, dd := local.Date()
	if gap := time.Date(y, m, dd, 0, 0, 0, 0, time.UTC).Sub(wake); gap > 24*time.Hour || gap < -24*time.Hour {
		return start, end, "day"
	}
	r.Offset, r.Day = int32(off), day
	return start, end, ""
}

// Timestamps are Unix seconds.
func (f fields) start() (time.Time, bool) {
	var sec int64
	if !f.take(startKey, &sec) || sec <= 0 || sec > 253402300799 {
		return time.Time{}, false
	}
	return time.Unix(sec, 0).UTC(), true
}

func (f fields) span() (time.Time, time.Time, bool) {
	at, ok := f.start()
	var d int64
	if !ok || !f.take(durationKey, &d) || d <= 0 || d > int64(connect.MaxSpan/time.Second) {
		return at, at, false
	}
	return at, at.Add(time.Duration(d) * time.Second), true
}

// sleep maps a sleep summary (D468): the levels' intervals inside the night's window, sorted, without overlaps,
// gaps left as gaps. The duration sums are checked, never turned into stages.
func (f fields) sleep(r *connect.Records, cfg Config) string {
	start, end, code := f.night(r)
	if code != "" {
		return code
	}
	// Assumption (D468) A4: an allowlist finalises; any other validation, or none, is provisional, never refused.
	r.NightState = model.RecordProvisional
	var state string
	if f[validationKey] != nil && string(f[validationKey]) != "null" && !f.take(validationKey, &state) {
		r.Dropped++
	} else if finalValidation[state] {
		r.NightState = model.RecordFinal
	}
	delete(f, validationKey)
	for _, name := range sleepSums {
		if n, present, ok := f.integer(name); present && (!ok || n < 0) {
			r.Dropped++
		}
	}
	for _, name := range sleepIgnored {
		delete(f, name)
	}
	segments, code := f.levels(r, start, end)
	if code != "" {
		return code
	}
	if len(segments) == 0 {
		// Assumption (D468) A6: a sleepLevelsMap that is absent, empty or holds no stage level makes the night
		// time in bed only, no asleep stage. Stage intervals that all fail are refused in levels.
		segments = []model.SleepSegment{{Start: start, End: end, Stage: model.SleepInBed}}
	}
	r.Sleep = segments
	f.sleepSignals(r, cfg, start, end)
	return ""
}

// levels reads sleepLevelsMap. A broken structure refuses the night; a broken interval is dropped and counted.
func (f fields) levels(r *connect.Records, start, end time.Time) ([]model.SleepSegment, string) {
	raw := f[levelsKey]
	delete(f, levelsKey)
	if raw == nil || string(raw) == "null" {
		return nil, ""
	}
	var byLevel map[string]json.RawMessage
	if json.Unmarshal(raw, &byLevel) != nil || byLevel == nil {
		return nil, "levels"
	}
	var out []model.SleepSegment
	total := 0
	// Sorted, so a refusal does not depend on map order. Level names never reach a log.
	for _, name := range slices.Sorted(maps.Keys(byLevel)) {
		var parts []json.RawMessage
		if levels[name] == "" {
			// Not a stage: its intervals are skipped and counted.
			if json.Unmarshal(byLevel[name], &parts) == nil {
				r.Dropped += len(parts)
			} else {
				r.Dropped++
			}
			continue
		}
		// Confirmed by the owner's fixture (D468, A3): each level is an array of objects with startTimeInSeconds
		// and endTimeInSeconds, Unix seconds inside the night.
		// A level that is no array refuses the night; null is an empty level; an element that is no object is dropped.
		if json.Unmarshal(byLevel[name], &parts) != nil {
			return nil, "levels"
		}
		if total += len(parts); total > connect.MaxRows {
			return nil, "size"
		}
		for _, p := range parts {
			var part fields
			if json.Unmarshal(p, &part) != nil || part == nil {
				r.Dropped++
				continue
			}
			s, okStart := part.instant(startKey)
			e, okEnd := part.instant(endKey)
			part.unknown(r)
			if !okStart || !okEnd || !e.After(s) {
				r.Dropped++
				continue
			}
			// Clip to the night's window; nothing left is dropped.
			s, e = maxTime(s, start), minTime(e, end)
			if !e.After(s) {
				r.Dropped++
				continue
			}
			out = append(out, model.SleepSegment{Start: s, End: e, Stage: levels[name]})
		}
	}
	slices.SortFunc(out, func(a, b model.SleepSegment) int {
		if c := a.Start.Compare(b.Start); c != 0 {
			return c
		}
		if c := a.End.Compare(b.End); c != 0 {
			return c
		}
		return strings.Compare(a.Stage, b.Stage)
	})
	// A later interval starts at the previous one's end. One fully inside an earlier one (or a duplicate) is
	// dropped and counted: the earlier stage wins.
	kept := out[:0]
	for _, s := range out {
		if n := len(kept); n > 0 {
			prev := kept[n-1].End
			if !s.End.After(prev) {
				r.Dropped++
				continue
			}
			s.Start = maxTime(s.Start, prev)
		}
		kept = append(kept, s)
	}
	// Stage intervals arrived and none is usable: a wrong A3 fails loudly instead of becoming a bare in_bed night.
	if total > 0 && len(kept) == 0 {
		return nil, "levels"
	}
	return kept, ""
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func minTime(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

// hrv maps an HRV summary (D468). The night's average is one sample over the window; the values are points.
// The 5-minute high is a separate maximum, never a sample. Missing HRV is never zero.
func (f fields) hrv(r *connect.Records) string {
	start, end, code := f.night(r)
	if code != "" {
		return code
	}
	// Assumption (D468) A2: lastNightAvg is the night's RMSSD mean in ms, one sample spanning the window.
	var avg float64
	if !f.take(averageKey, &avg) || avg <= 0 || math.IsInf(avg, 0) || math.IsNaN(avg) {
		return "average"
	}
	r.Samples = []model.Sample{{Type: model.SampleHRVRMSSD, Start: start, End: end, Value: avg, Unit: "ms"}}
	delete(f, highestKey)
	raw := f[valuesKey]
	delete(f, valuesKey)
	if raw == nil || string(raw) == "null" {
		return ""
	}
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil || values == nil {
		r.Dropped++
		return ""
	}
	if len(values) >= connect.MaxRows {
		return "size"
	}
	window := int64(end.Sub(start) / time.Second)
	for k, v := range values {
		// Assumption (D468) A1: keys are canonical decimal second offsets from the start, values RMSSD in ms of
		// a 5-minute window. A point is an instant (Start == End).
		off, err := strconv.ParseInt(k, 10, 64)
		var ms float64
		if err != nil || strconv.FormatInt(off, 10) != k || off < 0 || off > window || json.Unmarshal(v, &ms) != nil || ms <= 0 {
			r.Dropped++
			continue
		}
		at := start.Add(time.Duration(off) * time.Second)
		r.Samples = append(r.Samples, model.Sample{Type: model.SampleHRVRMSSD, Start: at, End: at, Value: ms, Unit: "ms"})
	}
	slices.SortFunc(r.Samples[1:], func(a, b model.Sample) int { return a.Start.Compare(b.Start) })
	return ""
}

// Daily fields, provisional until the owner's recorded shapes (D454).
func (f fields) daily(r *connect.Records) bool {
	at, ok := f.start()
	if !ok {
		return false
	}
	for _, x := range dailyFields {
		if f[x.name] == nil {
			continue
		}
		var n int64
		if !f.take(x.name, &n) || n < 0 {
			return false
		}
		r.Samples = append(r.Samples, model.Sample{Type: x.typ, Start: at, End: at, Value: float64(n), Unit: x.unit})
	}
	return len(r.Samples) > 0
}

// Activity fields, provisional until the owner's recorded shapes (D454).
func (f fields) activity(r *connect.Records) bool {
	start, end, ok := f.span()
	var typ string
	if !ok || !f.take(activityKey, &typ) || strings.TrimSpace(typ) == "" {
		return false
	}
	r.Workouts = []model.Workout{{Start: start, End: end, Activity: strings.ToLower(typ)}}
	return true
}
