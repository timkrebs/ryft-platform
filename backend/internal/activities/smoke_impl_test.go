package activities

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The implementer's quick checks of design §5 (A-07, B1), §6 (B-03) and §1; the contract tests are the fixtures.

func smokeAt(s string) time.Time {
	tm, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return tm
}

func flatDays(d []model.ActivityDay) string {
	out := ""
	for _, x := range d {
		if x.ActiveSec == nil {
			out += x.Day + "=null "
		} else {
			out += fmt.Sprintf("%s=%d ", x.Day, *x.ActiveSec)
		}
	}
	return out
}

func TestSmokeImplDays(t *testing.T) {
	start, end := smokeAt("2026-12-28T23:20:00+01:00"), smokeAt("2026-12-29T00:40:00+01:00")
	pause := []model.ActivityPause{{Start: smokeAt("2026-12-28T23:50:00+01:00"), End: smokeAt("2026-12-29T00:10:00+01:00")}}
	for _, c := range []struct {
		name, zone string
		start, end time.Time
		pauses     []model.ActivityPause
		active     int
		want       string
	}{
		{"no pause", "Europe/Berlin", start, end, []model.ActivityPause{}, 4800, "2026-12-28=2400 2026-12-29=2400 "},
		{"pause", "Europe/Berlin", start, end, pause, 3600, "2026-12-28=1800 2026-12-29=1800 "},
		{"pauses unknown", "Europe/Berlin", start, end, nil, 3600, "2026-12-28=null 2026-12-29=null "},
		{"dst", "Europe/Berlin", smokeAt("2026-03-28T23:30:00+01:00"), smokeAt("2026-03-29T03:30:00+02:00"), nil, 10800, "2026-03-28=1800 2026-03-29=9000 "},
		{"one day", "Europe/Berlin", smokeAt("2026-12-28T10:00:00Z"), smokeAt("2026-12-28T11:00:00Z"), nil, 1800, "2026-12-28=1800 "},
		// Midnight does not exist (DST at 00:00): the day starts at 01:00 (review B1).
		{"havana across", "America/Havana", smokeAt("2026-03-07T23:30:00-05:00"), smokeAt("2026-03-08T01:30:00-04:00"), nil, 3600, "2026-03-07=1800 2026-03-08=1800 "},
		{"havana inside", "America/Havana", smokeAt("2026-03-08T10:00:00-04:00"), smokeAt("2026-03-08T11:00:00-04:00"), nil, 3600, "2026-03-08=3600 "},
		{"beirut across", "Asia/Beirut", smokeAt("2026-03-28T23:30:00+02:00"), smokeAt("2026-03-29T01:30:00+03:00"), nil, 3600, "2026-03-28=1800 2026-03-29=1800 "},
		{"beirut inside", "Asia/Beirut", smokeAt("2026-03-29T10:00:00+03:00"), smokeAt("2026-03-29T11:00:00+03:00"), nil, 3600, "2026-03-29=3600 "},
		{"santiago across", "America/Santiago", smokeAt("2026-09-05T23:30:00-04:00"), smokeAt("2026-09-06T01:30:00-03:00"), nil, 3600, "2026-09-05=1800 2026-09-06=1800 "},
		{"santiago inside", "America/Santiago", smokeAt("2026-09-06T10:00:00-03:00"), smokeAt("2026-09-06T11:00:00-03:00"), nil, 3600, "2026-09-06=3600 "},
	} {
		got, err := Days(c.start, c.end, c.zone, c.pauses, c.active)
		if err != nil || flatDays(got) != c.want {
			t.Errorf("%s: %q %v, want %q", c.name, flatDays(got), err, c.want)
		}
	}
}

func TestSmokeImplDecisions(t *testing.T) {
	d, src := 5000.0, model.ActivityDistanceEntered
	if p := AvgPace(&d, &src, 1800); p == nil || *p != 360 {
		t.Errorf("B-03 pace %v", p)
	}
	partial := model.ActivityDistanceGPSPartial
	if AvgPace(&d, &partial, 1800) != nil {
		t.Error("gps_partial has no pace")
	}

	start, end := smokeAt("2026-12-28T23:20:00+01:00"), smokeAt("2026-12-29T00:40:00+01:00")
	pause := []model.ActivityPause{{Start: smokeAt("2026-12-28T23:50:00+01:00"), End: smokeAt("2026-12-29T00:10:00+01:00")}}
	now := smokeAt("2026-12-29T09:00:00Z")
	zero, one := 0, 1
	put := model.ActivityPut{BaseRevision: &zero, Sport: "running", Input: "timer", Start: start, End: end,
		Timezone: "Europe/Berlin", ActiveSec: 4800, Pauses: []model.ActivityPause{},
		ClientCreatedAt: end, ClientUpdatedAt: end}
	if errs := ValidatePut(put, now); errs != nil {
		t.Fatalf("valid put refused: %v", errs)
	}
	bad := put
	bad.ActiveSec = 4799
	bad.Start, bad.ClientCreatedAt, bad.ClientUpdatedAt = start.Add(time.Millisecond), time.Time{}, now.Add(time.Hour)
	if got := fmt.Sprint(ValidatePut(bad, now)); got != "[{start start is in whole seconds} {client_created_at client_created_at is required} {client_updated_at client_updated_at must not be in the future}]" {
		t.Errorf("sub-second, zero and future: %s", got)
	}
	id := uuid.New()
	created := DecidePut(nil, id, put, now)
	if created.Status != 201 || !created.Write || created.Activity.Revision != 1 {
		t.Fatalf("create: %+v", created)
	}
	if o := DecidePut(created.Activity, id, put, now); o.Status != 200 || o.Write {
		t.Errorf("retry of a lost create: %+v", o)
	}
	edit := put
	edit.BaseRevision, edit.ActiveSec, edit.Pauses = &one, 3600, pause
	updated := DecidePut(created.Activity, id, edit, now)
	if updated.Status != 200 || !updated.Write || updated.Activity.Revision != 2 {
		t.Fatalf("update: %+v", updated)
	}
	if o := DecidePut(updated.Activity, id, edit, now); o.Status != 200 || o.Write {
		t.Errorf("retry of a lost update: %+v", o)
	}
	if o := DecidePut(updated.Activity, id, put, now); o.Status != 409 || o.Activity.Revision != 2 {
		t.Errorf("stale base: %+v", o)
	}

	// S1: a gps row without a distance cannot gain one.
	gps := put
	gps.Sport, gps.Input = "walking", "gps"
	g := DecidePut(nil, id, gps, now)
	gain := gps
	m, s := 5000.0, model.ActivityDistanceGPS
	gain.BaseRevision, gain.DistanceM, gain.DistanceSource = &one, &m, &s
	if o := DecidePut(g.Activity, id, gain, now); o.Status != 422 || o.Field != "distance_m" {
		t.Errorf("gps distance added on update: %+v", o)
	}

	del := DecideDelete(updated.Activity, id, 2, now)
	if del.Status != 204 || !del.Write || del.Activity.Revision != 3 {
		t.Fatalf("delete: %+v", del)
	}
	if o := DecideDelete(nil, uuid.New(), 7, now); o.Status != 204 || !o.Write || o.Activity.Revision != 1 {
		t.Errorf("unknown id always gets a tombstone: %+v", o)
	}
	if o := DecidePut(del.Activity, id, put, now); o.Status != 410 || o.Code != CodeDeleted {
		t.Errorf("no resurrection: %+v", o)
	}
	if s, c := DecideGet(del.Activity); s != 410 || c != CodeDeleted {
		t.Errorf("get tombstone: %d %s", s, c)
	}
	if s, _ := DecideGet(nil); s != 404 {
		t.Errorf("get unknown: %d", s)
	}
	if !PredatesConsent(put, end.Add(time.Second)) || PredatesConsent(put, end) || PredatesConsent(edit, start) {
		t.Error("predates consent")
	}
	if !Allowed("gps", "walking", map[string]bool{model.FlagActivitiesRecording: true, model.FlagActivitiesGPSWalking: true}) ||
		Allowed("gps", "cycling", map[string]bool{model.FlagActivitiesRecording: true, model.FlagActivitiesGPSWalking: true}) ||
		Allowed("gps", "walking", map[string]bool{model.FlagActivitiesGPSWalking: true}) {
		t.Error("gps access")
	}
}
