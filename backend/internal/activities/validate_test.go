package activities_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/timkrebs/ryft/internal/activities"
	"github.com/timkrebs/ryft/internal/model"
)

var validateNow = at("2026-12-29T09:00:00Z")

func sp(s string) *string   { return &s }
func fp(v float64) *float64 { return &v }

// basePut is A-03's padel: valid against validateNow.
func basePut() model.ActivityPut {
	return model.ActivityPut{
		BaseRevision: ip(0), Sport: "padel", Input: "manual",
		Start: at("2026-12-28T17:00:00Z"), End: at("2026-12-28T17:45:00Z"), Timezone: "Europe/Berlin",
		ActiveSec: 2700, Pauses: []model.ActivityPause{},
		ClientCreatedAt: at("2026-12-28T17:50:00Z"), ClientUpdatedAt: at("2026-12-28T17:50:00Z"),
	}
}

func fields(errs []activities.FieldError) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Field)
	}
	return out
}

func TestValidatePutBaseIsValid(t *testing.T) {
	t.Parallel()
	if errs := activities.ValidatePut(basePut(), validateNow); errs != nil {
		t.Fatalf("A-03's padel is valid, got %v", errs)
	}
}

// TestValidatePutValid holds the edges of every §4 rule on the valid side.
func TestValidatePutValid(t *testing.T) {
	t.Parallel()
	S := at("2026-12-28T17:00:00Z")
	for _, tc := range []struct {
		name string
		mut  func(p *model.ActivityPut)
	}{
		{"rpe 1", func(p *model.ActivityPut) { p.RPE = fp(1) }},
		{"rpe 10", func(p *model.ActivityPut) { p.RPE = fp(10) }},
		{"rpe 6.5 (a half step)", func(p *model.ActivityPut) { p.RPE = fp(6.5) }},
		{"note of 500 runes", func(p *model.ActivityPut) { p.Note = sp(strings.Repeat("ä", 500)) }},
		{"variant and format intervals", func(p *model.ActivityPut) {
			p.Sport, p.Variant, p.Format = "running", sp("trail_2"), sp(model.ActivityFormatIntervals)
		}},
		{"an unknown but valid sport is stored", func(p *model.ActivityPut) { p.Sport = "kayaking" }},
		{"sport of 32 characters", func(p *model.ActivityPut) { p.Sport = strings.Repeat("a", 32) }},
		{"pauses unknown with active < elapsed", func(p *model.ActivityPut) { p.Pauses, p.ActiveSec = nil, 2400 }},
		{"pauses sum within 1 s", func(p *model.ActivityPut) {
			p.Pauses, p.ActiveSec = ps("2026-12-28T17:10:00Z", "2026-12-28T17:15:00Z"), 2401
		}},
		{"[] pauses and active = elapsed - 1", func(p *model.ActivityPut) { p.ActiveSec = 2699 }},
		{"a pause touching start and end of the window", func(p *model.ActivityPut) {
			p.Pauses = ps("2026-12-28T17:00:00Z", "2026-12-28T17:05:00Z", "2026-12-28T17:40:00Z", "2026-12-28T17:45:00Z")
			p.ActiveSec = 2100
		}},
		{"200 pauses", func(p *model.ActivityPut) {
			p.Pauses = nil
			for i := 0; i < 200; i++ {
				s := S.Add(time.Duration(i*10+1) * time.Second)
				p.Pauses = append(p.Pauses, model.ActivityPause{Start: s, End: s.Add(5 * time.Second)})
			}
			p.ActiveSec = 2700 - 1000
		}},
		{"entered distance with timer", func(p *model.ActivityPut) {
			p.Input, p.DistanceM, p.DistanceSource = "timer", fp(5000), sp("entered")
		}},
		{"gps_partial with gps", func(p *model.ActivityPut) {
			p.Sport, p.Input, p.DistanceM, p.DistanceSource = "running", "gps", fp(4900), sp("gps_partial")
		}},
		{"gps input without a distance (no fix)", func(p *model.ActivityPut) { p.Sport, p.Input = "running", "gps" }},
		{"distance of 1 000 000 m", func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = fp(1_000_000), sp("entered") }},
		{"exactly 24 h", func(p *model.ActivityPut) {
			p.Start, p.End, p.ActiveSec = at("2026-12-27T17:00:00Z"), at("2026-12-28T17:00:00Z"), 86400
		}},
		{"end exactly now + 5 min", func(p *model.ActivityPut) {
			p.Start, p.End, p.ActiveSec = at("2026-12-29T08:30:00Z"), at("2026-12-29T09:05:00Z"), 2100
			p.ClientCreatedAt, p.ClientUpdatedAt = at("2026-12-29T08:59:00Z"), at("2026-12-29T08:59:00Z")
		}},
		{"start exactly now - 400 days", func(p *model.ActivityPut) {
			p.Start = validateNow.Add(-400 * 24 * time.Hour)
			p.End = p.Start.Add(45 * time.Minute)
		}},
		{"client_created_at = client_updated_at", func(p *model.ActivityPut) {}},
		{"client_updated_at exactly now + 5 min", func(p *model.ActivityPut) { p.ClientUpdatedAt = validateNow.Add(5 * time.Minute) }},
		{"base_revision > 0", func(p *model.ActivityPut) { p.BaseRevision = ip(7) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := basePut()
			tc.mut(&p)
			if errs := activities.ValidatePut(p, validateNow); errs != nil {
				t.Fatalf("valid, got %v", errs)
			}
		})
	}
}

// TestValidatePutRules is one failing mutation per §4 rule; the named field must be among the errors.
func TestValidatePutRules(t *testing.T) {
	t.Parallel()
	S := at("2026-12-28T17:00:00Z")
	for _, tc := range []struct {
		name, field string
		mut         func(p *model.ActivityPut)
	}{
		{"base_revision missing", "base_revision", func(p *model.ActivityPut) { p.BaseRevision = nil }},
		{"base_revision negative", "base_revision", func(p *model.ActivityPut) { p.BaseRevision = ip(-1) }},
		{"sport empty", "sport", func(p *model.ActivityPut) { p.Sport = "" }},
		{"sport with capitals", "sport", func(p *model.ActivityPut) { p.Sport = "Padel" }},
		{"sport starting with a digit", "sport", func(p *model.ActivityPut) { p.Sport = "3x3" }},
		{"sport with a dash", "sport", func(p *model.ActivityPut) { p.Sport = "e-bike" }},
		{"sport of 33 characters", "sport", func(p *model.ActivityPut) { p.Sport = strings.Repeat("a", 33) }},
		{"variant empty", "variant", func(p *model.ActivityPut) { p.Variant = sp("") }},
		{"variant with a space", "variant", func(p *model.ActivityPut) { p.Variant = sp("open water") }},
		{"input unknown", "input", func(p *model.ActivityPut) { p.Input = "auto" }},
		{"input empty", "input", func(p *model.ActivityPut) { p.Input = "" }},
		{"format unknown on write", "format", func(p *model.ActivityPut) { p.Format = sp("tabata") }},
		{"end before start", "end", func(p *model.ActivityPut) { p.End, p.Pauses, p.ActiveSec = at("2026-12-28T16:00:00Z"), nil, 1 }},
		{"end = start", "end", func(p *model.ActivityPut) { p.End, p.Pauses, p.ActiveSec = p.Start, nil, 1 }},
		{"more than 24 h", "end", func(p *model.ActivityPut) {
			p.Start, p.End, p.ActiveSec = at("2026-12-27T17:00:00Z"), at("2026-12-28T17:00:01Z"), 86401
		}},
		{"end beyond now + 5 min", "end", func(p *model.ActivityPut) {
			p.Start, p.End, p.ActiveSec = at("2026-12-29T08:30:00Z"), at("2026-12-29T09:05:01Z"), 2101
			p.ClientCreatedAt, p.ClientUpdatedAt = at("2026-12-29T08:59:00Z"), at("2026-12-29T08:59:00Z")
		}},
		{"start before now - 400 days", "start", func(p *model.ActivityPut) {
			p.Start = validateNow.Add(-400*24*time.Hour - time.Second)
			p.End = p.Start.Add(45 * time.Minute)
		}},
		{"timezone unknown", "timezone", func(p *model.ActivityPut) { p.Timezone = "Europe/Berlinn" }},
		{"timezone empty", "timezone", func(p *model.ActivityPut) { p.Timezone = "" }},
		{"active_sec 0", "active_sec", func(p *model.ActivityPut) { p.ActiveSec, p.Pauses = 0, nil }},
		{"active_sec negative", "active_sec", func(p *model.ActivityPut) { p.ActiveSec, p.Pauses = -5, nil }},
		{"active_sec > elapsed", "active_sec", func(p *model.ActivityPut) { p.ActiveSec, p.Pauses = 2701, nil }},
		{"[] pauses with active < elapsed - 1", "active_sec", func(p *model.ActivityPut) { p.ActiveSec = 2698 }},
		{"pauses sum off by 2 s", "pauses", func(p *model.ActivityPut) {
			p.Pauses, p.ActiveSec = ps("2026-12-28T17:10:00Z", "2026-12-28T17:15:00Z"), 2402
		}},
		{"a pause before the window", "pauses", func(p *model.ActivityPut) {
			p.Pauses, p.ActiveSec = ps("2026-12-28T16:50:00Z", "2026-12-28T16:55:00Z"), 2400
		}},
		{"a pause past the window", "pauses", func(p *model.ActivityPut) {
			p.Pauses, p.ActiveSec = ps("2026-12-28T17:40:00Z", "2026-12-28T17:50:00Z"), 2100
		}},
		{"a pause with end = start", "pauses", func(p *model.ActivityPut) {
			p.Pauses = ps("2026-12-28T17:10:00Z", "2026-12-28T17:10:00Z")
		}},
		{"a pause with end before start", "pauses", func(p *model.ActivityPut) {
			p.Pauses, p.ActiveSec = ps("2026-12-28T17:15:00Z", "2026-12-28T17:10:00Z"), 2400
		}},
		{"overlapping pauses", "pauses", func(p *model.ActivityPut) {
			p.Pauses = ps("2026-12-28T17:10:00Z", "2026-12-28T17:15:00Z", "2026-12-28T17:13:00Z", "2026-12-28T17:20:00Z")
			p.ActiveSec = 2700 - 720
		}},
		{"unsorted pauses", "pauses", func(p *model.ActivityPut) {
			p.Pauses = ps("2026-12-28T17:20:00Z", "2026-12-28T17:25:00Z", "2026-12-28T17:10:00Z", "2026-12-28T17:15:00Z")
			p.ActiveSec = 2100
		}},
		{"201 pauses", "pauses", func(p *model.ActivityPut) {
			p.Pauses = nil
			for i := 0; i < 201; i++ {
				s := S.Add(time.Duration(i*10+1) * time.Second)
				p.Pauses = append(p.Pauses, model.ActivityPause{Start: s, End: s.Add(5 * time.Second)})
			}
			p.ActiveSec = 2700 - 1005
		}},
		{"distance without source", "distance_m", func(p *model.ActivityPut) { p.DistanceM = fp(5000) }},
		{"source without distance", "distance_m", func(p *model.ActivityPut) { p.DistanceSource = sp("entered") }},
		{"distance 0", "distance_m", func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = fp(0), sp("entered") }},
		{"distance negative", "distance_m", func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = fp(-1), sp("entered") }},
		{"distance above 1 000 000 m", "distance_m", func(p *model.ActivityPut) {
			p.DistanceM, p.DistanceSource = fp(1_000_000.5), sp("entered")
		}},
		{"entered with gps input", "distance_source", func(p *model.ActivityPut) {
			p.Sport, p.Input, p.DistanceM, p.DistanceSource = "running", "gps", fp(5000), sp("entered")
		}},
		{"gps with manual input", "distance_source", func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = fp(5000), sp("gps") }},
		{"gps_partial with timer input", "distance_source", func(p *model.ActivityPut) {
			p.Input, p.DistanceM, p.DistanceSource = "timer", fp(5000), sp("gps_partial")
		}},
		{"unknown distance source", "distance_source", func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = fp(5000), sp("wheel") }},
		{"rpe 6.3", "rpe", func(p *model.ActivityPut) { p.RPE = fp(6.3) }},
		{"rpe 0", "rpe", func(p *model.ActivityPut) { p.RPE = fp(0) }},
		{"rpe 0.5", "rpe", func(p *model.ActivityPut) { p.RPE = fp(0.5) }},
		{"rpe 10.5", "rpe", func(p *model.ActivityPut) { p.RPE = fp(10.5) }},
		{"note empty", "note", func(p *model.ActivityPut) { p.Note = sp("") }},
		{"note of 501 runes", "note", func(p *model.ActivityPut) { p.Note = sp(strings.Repeat("ä", 501)) }},
		{"note with NUL", "note", func(p *model.ActivityPut) { p.Note = sp("a\x00b") }},
		{"client_created_at missing (zero)", "client_created_at", func(p *model.ActivityPut) { p.ClientCreatedAt = time.Time{} }},
		{"client_updated_at missing (zero)", "client_updated_at", func(p *model.ActivityPut) { p.ClientUpdatedAt = time.Time{} }},
		{"client_updated_at after now + 5 min", "client_updated_at", func(p *model.ActivityPut) {
			p.ClientUpdatedAt = validateNow.Add(5*time.Minute + time.Second)
		}},
		{"sub-second start", "start", func(p *model.ActivityPut) { p.Start = p.Start.Add(500 * time.Millisecond) }},
		{"sub-second end", "end", func(p *model.ActivityPut) { p.End = p.End.Add(500 * time.Millisecond) }},
		{"sub-second pause bound", "pauses", func(p *model.ActivityPut) {
			p.Pauses = []model.ActivityPause{{Start: at("2026-12-28T17:10:00Z").Add(500 * time.Millisecond), End: at("2026-12-28T17:15:00Z")}}
			p.ActiveSec = 2400
		}},
		{"client_created_at after client_updated_at", "client_updated_at", func(p *model.ActivityPut) {
			p.ClientCreatedAt = p.ClientUpdatedAt.Add(time.Second)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := basePut()
			tc.mut(&p)
			errs := activities.ValidatePut(p, validateNow)
			if !slices.Contains(fields(errs), tc.field) {
				t.Fatalf("errors %v, want %q among them", errs, tc.field)
			}
			for _, e := range errs {
				if e.Message == "" {
					t.Errorf("%q without a message", e.Field)
				}
			}
		})
	}
}

// TestValidatePutGPSSportIsAccess: GPS for a sport without a GPS key is an access answer, not a field error.
func TestValidatePutGPSSportIsAccess(t *testing.T) {
	t.Parallel()
	p := basePut()
	p.Sport, p.Input, p.DistanceM, p.DistanceSource = "cycling", "gps", fp(9000), sp("gps")
	if errs := activities.ValidatePut(p, validateNow); errs != nil {
		t.Fatalf("GPS cycling is 403 activities_not_enabled (Allowed), not a 422: %v", errs)
	}
	if activities.Allowed("gps", "cycling", map[string]bool{model.FlagActivitiesRecording: true, "activities.gps.cycling": true}) {
		t.Fatal("Allowed must refuse GPS cycling")
	}
}

func TestAvgPace(t *testing.T) {
	t.Parallel()
	// B-03 (6:00 min/km), its correction (346.15… → 346.2), C-03 complete, never from gps_partial, below
	// 100 m, 100 m exactly, no distance, 333.33… → 333.3, 333.5 exactly.
	for _, tc := range []struct {
		dist   *float64
		src    *string
		active int
		want   *float64
	}{
		{fp(5000), sp("entered"), 1800, fp(360)},
		{fp(5200), sp("entered"), 1800, fp(346.2)},
		{fp(5000), sp("gps"), 1800, fp(360)},
		{fp(4900), sp("gps_partial"), 1800, nil},
		{fp(99.9), sp("entered"), 60, nil},
		{fp(100), sp("entered"), 60, fp(600)},
		{nil, nil, 1800, nil},
		{fp(3000), sp("entered"), 1000, fp(333.3)},
		{fp(6000), sp("entered"), 2001, fp(333.5)},
	} {
		got := activities.AvgPace(tc.dist, tc.src, tc.active)
		g, w := fmt.Sprint(deref64(got)), fmt.Sprint(deref64(tc.want))
		if (got == nil) != (tc.want == nil) || g != w {
			t.Errorf("AvgPace(%v, %v, %d) = %s, want %s", deref64(tc.dist), deref(tc.src), tc.active, g, w)
		}
	}
}

func deref64(p *float64) any {
	if p == nil {
		return nil
	}
	return *p
}
