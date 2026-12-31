package activities_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/activities"
	"github.com/timkrebs/ryft/internal/model"
)

func at(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func ip(v int) *int { return &v }

func ps(pairs ...string) []model.ActivityPause {
	out := []model.ActivityPause{}
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, model.ActivityPause{Start: at(pairs[i]), End: at(pairs[i+1])})
	}
	return out
}

func day(d string, sec *int) model.ActivityDay { return model.ActivityDay{Day: d, ActiveSec: sec} }

// TestDays pins design §5: local days in the recording zone, DST from the zone rules, the A-07 numbers.
func TestDays(t *testing.T) {
	t.Parallel()
	const berlin = "Europe/Berlin"
	for _, tc := range []struct {
		name       string
		start, end string
		tz         string
		pauses     []model.ActivityPause
		active     int
		want       []model.ActivityDay
	}{
		{"one local day", "2026-12-28T17:00:00Z", "2026-12-28T17:45:00Z", berlin, ps(), 2700,
			[]model.ActivityDay{day("2026-12-28", ip(2700))}},
		{"one local day, pauses unknown and active < elapsed: the day still has the whole active time",
			"2026-12-28T17:00:00Z", "2026-12-28T17:45:00Z", berlin, nil, 2400,
			[]model.ActivityDay{day("2026-12-28", ip(2400))}},
		{"A-07 23:20-00:40 without a pause: 2400 + 2400", "2026-12-28T22:20:00Z", "2026-12-28T23:40:00Z", berlin, ps(), 4800,
			[]model.ActivityDay{day("2026-12-28", ip(2400)), day("2026-12-29", ip(2400))}},
		{"A-07 pause 23:50-00:10: 1800 + 1800", "2026-12-28T22:20:00Z", "2026-12-28T23:40:00Z", berlin,
			ps("2026-12-28T22:50:00Z", "2026-12-28T23:10:00Z"), 3600,
			[]model.ActivityDay{day("2026-12-28", ip(1800)), day("2026-12-29", ip(1800))}},
		{"A-07 pause inside the first day only", "2026-12-28T22:20:00Z", "2026-12-28T23:40:00Z", berlin,
			ps("2026-12-28T22:30:00Z", "2026-12-28T22:40:00Z"), 4200,
			[]model.ActivityDay{day("2026-12-28", ip(1800)), day("2026-12-29", ip(2400))}},
		{"A-07 3600 active, pauses unknown: both shares unknown, both days listed", "2026-12-28T22:20:00Z", "2026-12-28T23:40:00Z",
			berlin, nil, 3600, []model.ActivityDay{day("2026-12-28", nil), day("2026-12-29", nil)}},
		{"pauses unknown but active = elapsed: as with []", "2026-12-28T22:20:00Z", "2026-12-28T23:40:00Z", berlin, nil, 4800,
			[]model.ActivityDay{day("2026-12-28", ip(2400)), day("2026-12-29", ip(2400))}},
		{"A-07 DST 2026-03-28 23:30 CET to 03:30 CEST: 1800 + 9000", "2026-03-28T22:30:00Z", "2026-03-29T01:30:00Z", berlin, ps(), 10800,
			[]model.ActivityDay{day("2026-03-28", ip(1800)), day("2026-03-29", ip(9000))}},
		{"DST end 2026-10-24 23:30 CEST to 2026-10-25 01:30 CET: 1800 + 9000", "2026-10-24T21:30:00Z", "2026-10-25T00:30:00Z", berlin, ps(), 10800,
			[]model.ActivityDay{day("2026-10-24", ip(1800)), day("2026-10-25", ip(9000))}},
		{"the zone decides: the same instants are one day in Berlin", "2026-12-28T04:30:00Z", "2026-12-28T05:30:00Z", berlin, ps(), 3600,
			[]model.ActivityDay{day("2026-12-28", ip(3600))}},
		{"... and two days in New York", "2026-12-28T04:30:00Z", "2026-12-28T05:30:00Z", "America/New_York", ps(), 3600,
			[]model.ActivityDay{day("2026-12-27", ip(1800)), day("2026-12-28", ip(1800))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			g, _ := json.Marshal(daysWithin(t, at(tc.start), at(tc.end), tc.tz, tc.pauses, tc.active))
			w, _ := json.Marshal(tc.want)
			if string(g) != string(w) {
				t.Fatalf("Days = %s, want %s", g, w)
			}
		})
	}
}

// daysWithin runs Days with a deadline: a loop that never ends (review B1) fails instead of hanging the package.
func daysWithin(t *testing.T, start, end time.Time, tz string, pauses []model.ActivityPause, active int) []model.ActivityDay {
	t.Helper()
	type res struct {
		d   []model.ActivityDay
		err error
	}
	ch := make(chan res, 1)
	go func() {
		d, err := activities.Days(start, end, tz, pauses, active)
		ch <- res{d, err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			t.Fatal(r.err)
		}
		return r.d
	case <-time.After(2 * time.Second):
		t.Fatalf("Days(%s, %s, %s) did not return within 2 s", start, end, tz)
		return nil
	}
}

// TestDaysMidnightDST: zones whose DST change is at 00:00, so a local midnight is skipped or repeated (review
// B1). The expected numbers are pinned and cross-checked against the brute-force oracle of the generator.
func TestDaysMidnightDST(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, start, end, tz string
		want                 []model.ActivityDay
	}{
		{"Havana 2026-03-08 10:00-11:00 CDT, the day has no midnight", "2026-03-08T14:00:00Z", "2026-03-08T15:00:00Z", "America/Havana",
			[]model.ActivityDay{day("2026-03-08", ip(3600))}},
		{"Havana 2026-03-07 23:30 CST to 03-08 01:30 CDT, across the missing midnight", "2026-03-08T04:30:00Z", "2026-03-08T05:30:00Z", "America/Havana",
			[]model.ActivityDay{day("2026-03-07", ip(1800)), day("2026-03-08", ip(1800))}},
		{"Beirut 2026-03-28 23:30 EET to 03-29 01:30 EEST", "2026-03-28T21:30:00Z", "2026-03-28T22:30:00Z", "Asia/Beirut",
			[]model.ActivityDay{day("2026-03-28", ip(1800)), day("2026-03-29", ip(1800))}},
		{"Beirut 2026-10-24 23:30 EEST through the repeated 23:00 hour to 10-25 00:30 EET", "2026-10-24T20:30:00Z", "2026-10-24T22:30:00Z", "Asia/Beirut",
			[]model.ActivityDay{day("2026-10-24", ip(5400)), day("2026-10-25", ip(1800))}},
		{"Beirut 2026-03-29 10:00-11:00, the day without a midnight", "2026-03-29T07:00:00Z", "2026-03-29T08:00:00Z", "Asia/Beirut",
			[]model.ActivityDay{day("2026-03-29", ip(3600))}},
		{"Santiago 2026-09-05 23:30 -04 to 09-06 02:00 -03", "2026-09-06T03:30:00Z", "2026-09-06T05:00:00Z", "America/Santiago",
			[]model.ActivityDay{day("2026-09-05", ip(1800)), day("2026-09-06", ip(3600))}},
		{"Santiago 2026-09-06 10:00-11:00, the day without a midnight", "2026-09-06T13:00:00Z", "2026-09-06T14:00:00Z", "America/Santiago",
			[]model.ActivityDay{day("2026-09-06", ip(3600))}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s, e := at(tc.start), at(tc.end)
			active := int(e.Sub(s) / time.Second)
			want, _ := json.Marshal(tc.want)
			oracle, _ := json.Marshal(gDays(tc.start, tc.end, tc.tz, []any{}, active))
			if string(oracle) != string(want) {
				t.Fatalf("the oracle says %s, the test pins %s", oracle, want)
			}
			got, _ := json.Marshal(daysWithin(t, s, e, tc.tz, []model.ActivityPause{}, active))
			if string(got) != string(want) {
				t.Fatalf("Days = %s, want %s", got, want)
			}
		})
	}
}

func TestDaysUnknownZone(t *testing.T) {
	t.Parallel()
	if _, err := activities.Days(at("2026-12-28T17:00:00Z"), at("2026-12-28T17:45:00Z"), "Europe/Berlinn", nil, 2700); err == nil {
		t.Fatal("an unknown zone must be an error")
	}
}
