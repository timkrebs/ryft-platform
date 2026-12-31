package activities

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The implementer's quick checks of design §5 (A-07), §6 (B-03) and §1; the contract tests are the fixtures.
func TestSmokeImpl(t *testing.T) {
	at := func(s string) time.Time { tm, _ := time.Parse(time.RFC3339, s); return tm }
	shares := func(d []model.ActivityDay) []any {
		var out []any
		for _, x := range d {
			if x.ActiveSec == nil {
				out = append(out, x.Day, nil)
			} else {
				out = append(out, x.Day, *x.ActiveSec)
			}
		}
		return out
	}
	start, end := at("2026-12-28T23:20:00+01:00"), at("2026-12-29T00:40:00+01:00")
	pause := []model.ActivityPause{{Start: at("2026-12-28T23:50:00+01:00"), End: at("2026-12-29T00:10:00+01:00")}}
	for name, c := range map[string]struct {
		start, end time.Time
		pauses     []model.ActivityPause
		active     int
		want       []any
	}{
		"no pause":       {start, end, []model.ActivityPause{}, 4800, []any{"2026-12-28", 2400, "2026-12-29", 2400}},
		"pause":          {start, end, pause, 3600, []any{"2026-12-28", 1800, "2026-12-29", 1800}},
		"pauses unknown": {start, end, nil, 3600, []any{"2026-12-28", nil, "2026-12-29", nil}},
		"dst":            {at("2026-03-28T23:30:00+01:00"), at("2026-03-29T03:30:00+02:00"), nil, 10800, []any{"2026-03-28", 1800, "2026-03-29", 9000}},
		"one day":        {at("2026-12-28T10:00:00Z"), at("2026-12-28T11:00:00Z"), nil, 1800, []any{"2026-12-28", 1800}},
	} {
		got, err := Days(c.start, c.end, "Europe/Berlin", c.pauses, c.active)
		if err != nil || len(shares(got)) != len(c.want) {
			t.Fatalf("%s: %v %v", name, shares(got), err)
		}
		for i, w := range c.want {
			if shares(got)[i] != w {
				t.Errorf("%s: %v, want %v", name, shares(got), c.want)
			}
		}
	}

	d, src := 5000.0, model.ActivityDistanceEntered
	if p := AvgPace(&d, &src, 1800); p == nil || *p != 360 {
		t.Errorf("B-03 pace %v", p)
	}
	partial := model.ActivityDistanceGPSPartial
	if AvgPace(&d, &partial, 1800) != nil {
		t.Error("gps_partial has no pace")
	}

	now := at("2026-12-29T09:00:00Z")
	zero, one := 0, 1
	put := model.ActivityPut{BaseRevision: &zero, Sport: "running", Input: "timer", Start: start, End: end,
		Timezone: "Europe/Berlin", ActiveSec: 4800, Pauses: []model.ActivityPause{},
		ClientCreatedAt: end, ClientUpdatedAt: end}
	if errs := ValidatePut(put, now); errs != nil {
		t.Fatalf("valid put refused: %v", errs)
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
	del := DecideDelete(updated.Activity, id, 2, now, 0)
	if del.Status != 204 || !del.Write || del.Activity.Revision != 3 {
		t.Fatalf("delete: %+v", del)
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
