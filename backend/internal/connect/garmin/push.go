package garmin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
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
	item := connect.PushItem{Kind: kind, ProviderUserID: h.UserID, RecordID: id, Payload: raw}
	if h.Changed != nil {
		item.Version = *h.Changed
	}
	return item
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
func (*Provider) ParseRecord(kind string, raw json.RawMessage) (connect.Records, error) {
	var f fields
	var r connect.Records
	if json.Unmarshal(raw, &f) != nil || f == nil {
		return r, connect.ErrBadRecord
	}
	for _, name := range []string{"userId", "summaryId", "changeTimeInSeconds", "kind"} {
		delete(f, name)
	}
	var ok bool
	switch kind {
	case connect.KindSleep:
		ok = f.sleep(&r)
	case connect.KindHRV:
		ok = f.hrv(&r)
	case connect.KindDaily:
		ok = f.daily(&r)
	case connect.KindActivity:
		ok = f.activity(&r)
	case connect.KindDeregistration:
		ok = true
	case connect.KindPermissions:
		a, err := readPermissions(raw)
		ok = err == nil
		r.Permissions = a.Permissions
		delete(f, "permissions")
	}
	f.unknown(&r)
	if !ok {
		return r, connect.ErrBadRecord
	}
	return r, nil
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

func (f fields) sleep(r *connect.Records) bool {
	var parts []fields
	if !f.take(segmentsKey, &parts) || len(parts) == 0 || len(parts) > connect.MaxRows {
		return false
	}
	if f[stateKey] != nil {
		var state string
		if !f.take(stateKey, &state) {
			return false
		}
		switch strings.ToLower(state) {
		case model.RecordFinal, model.RecordProvisional:
			r.NightState = strings.ToLower(state)
		default:
			return false
		}
	}
	for _, part := range parts {
		start, end, ok := part.span()
		var stage string
		if !ok || !part.take(stageKey, &stage) || stages[stage] == "" {
			return false
		}
		part.unknown(r)
		r.Sleep = append(r.Sleep, model.SleepSegment{Start: start, End: end, Stage: stages[stage]})
	}
	return true
}

// HRV fields, provisional until the owner's recorded shapes (D454). The average covers
// the night. Individual values are points at second offsets. The maximum isn't a sample.
func (f fields) hrv(r *connect.Records) bool {
	start, end, ok := f.span()
	var avg float64
	if !ok || !f.take(averageKey, &avg) || avg <= 0 {
		return false
	}
	r.Samples = []model.Sample{{Type: model.SampleHRVRMSSD, Start: start, End: end, Value: avg, Unit: "ms"}}
	delete(f, highestKey)
	if f[valuesKey] == nil {
		return true
	}
	var values map[string]float64
	if !f.take(valuesKey, &values) || len(values) >= connect.MaxRows {
		return false
	}
	for k, v := range values {
		off, err := strconv.ParseInt(k, 10, 32)
		if err != nil || strconv.FormatInt(off, 10) != k || off < 0 || off > int64(end.Sub(start)/time.Second) || v <= 0 {
			return false
		}
		at := start.Add(time.Duration(off) * time.Second)
		r.Samples = append(r.Samples, model.Sample{Type: model.SampleHRVRMSSD, Start: at, End: at, Value: v, Unit: "ms"})
	}
	slices.SortFunc(r.Samples[1:], func(a, b model.Sample) int { return a.Start.Compare(b.Start) })
	return true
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
