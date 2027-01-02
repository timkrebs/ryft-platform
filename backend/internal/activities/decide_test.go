package activities_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/activities"
	"github.com/timkrebs/ryft/internal/model"
)

var (
	decideID      = uuid.MustParse("00000000-0000-4000-8000-000000000301")
	decideCreated = at("2026-12-29T09:00:00Z")
	decideNow     = at("2026-12-29T10:00:00Z")
)

// storedAt materializes p as the stored row at revision rev.
func storedAt(t *testing.T, p model.ActivityPut, rev int) *model.Activity {
	t.Helper()
	a, err := activities.Materialize(decideID, p, rev, decideCreated, decideCreated)
	if err != nil {
		t.Fatal(err)
	}
	return &a
}

func tombstoneAt(rev int, deleted time.Time) *model.Activity {
	return &model.Activity{ID: decideID, Revision: rev, DeletedAt: &deleted}
}

func withBase(p model.ActivityPut, base int) model.ActivityPut {
	p.BaseRevision = ip(base)
	return p
}

func edited(p model.ActivityPut) model.ActivityPut {
	p.Note = sp("geändert")
	p.ClientUpdatedAt = p.ClientUpdatedAt.Add(time.Hour)
	return p
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestDecidePutTable is every row of design §1's PUT table.
func TestDecidePutTable(t *testing.T) {
	t.Parallel()
	p := basePut()
	live3 := func() *model.Activity { return storedAt(t, p, 3) }
	for _, tc := range []struct {
		name    string
		stored  func() *model.Activity
		put     model.ActivityPut
		status  int
		code    string
		write   bool
		wantRev int  // revision of the answer's activity, 0 = no activity
		current bool // the answer's activity is the stored row unchanged
	}{
		{"nothing, base 0: 201 revision 1, create", func() *model.Activity { return nil }, withBase(p, 0), 201, "", true, 1, false},
		{"nothing, base > 0: 409 current null", func() *model.Activity { return nil }, withBase(p, 2), 409, "activity_conflict", false, 0, false},
		{"live r, base 0, equal: 200 unchanged (lost create)", live3, withBase(p, 0), 200, "", false, 3, true},
		{"live r, base 0, different: 409 current", live3, withBase(edited(p), 0), 409, "activity_conflict", false, 3, true},
		{"live r, base r, equal: 200 unchanged (no-op edit)", live3, withBase(p, 3), 200, "", false, 3, true},
		{"live r, base r, different: 200 r+1, update", live3, withBase(edited(p), 3), 200, "", true, 4, false},
		{"live r, base r-1, equal: 200 unchanged (lost update)", live3, withBase(p, 2), 200, "", false, 3, true},
		{"live r, base r-1, different: 409 current", live3, withBase(edited(p), 2), 409, "activity_conflict", false, 3, true},
		{"live r, base r-2: 409 current", live3, withBase(p, 1), 409, "activity_conflict", false, 3, true},
		{"live r, base r+1: 409 current", live3, withBase(p, 4), 409, "activity_conflict", false, 3, true},
		{"tombstone, base 0: 410, no resurrection", func() *model.Activity { return tombstoneAt(4, decideCreated) }, withBase(p, 0), 410, "activity_deleted", false, 0, false},
		{"tombstone, base = its revision: 410", func() *model.Activity { return tombstoneAt(4, decideCreated) }, withBase(p, 4), 410, "activity_deleted", false, 0, false},
		{"tombstone, base before the delete: 410", func() *model.Activity { return tombstoneAt(4, decideCreated) }, withBase(edited(p), 3), 410, "activity_deleted", false, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stored := tc.stored()
			before := asJSON(t, stored)
			out := activities.DecidePut(stored, decideID, tc.put, decideNow)
			if out.Status != tc.status || out.Code != tc.code || out.Write != tc.write || out.Field != "" {
				t.Fatalf("Outcome{%d %q field %q write %v}, want {%d %q write %v}", out.Status, out.Code, out.Field, out.Write, tc.status, tc.code, tc.write)
			}
			if asJSON(t, stored) != before {
				t.Fatal("DecidePut changed the stored row it was given")
			}
			if tc.wantRev == 0 {
				if out.Activity != nil {
					t.Fatalf("an activity on %d: %s", out.Status, asJSON(t, out.Activity))
				}
				return
			}
			if out.Activity == nil || out.Activity.Revision != tc.wantRev {
				t.Fatalf("activity %s, want revision %d", asJSON(t, out.Activity), tc.wantRev)
			}
			if tc.current && asJSON(t, out.Activity) != before {
				t.Fatalf("answer %s, want the stored row %s", asJSON(t, out.Activity), before)
			}
		})
	}
}

func TestDecidePutCreateAndUpdateTimes(t *testing.T) {
	t.Parallel()
	p := basePut()
	out := activities.DecidePut(nil, decideID, p, decideNow)
	if out.Activity == nil || !out.Activity.CreatedAt.Equal(decideNow) || !out.Activity.UpdatedAt.Equal(decideNow) || out.Activity.ID != decideID {
		t.Fatalf("create: %s", asJSON(t, out.Activity))
	}
	want, err := activities.Materialize(decideID, p, 1, decideNow, decideNow)
	if err != nil || asJSON(t, out.Activity) != asJSON(t, want) {
		t.Fatalf("create = %s, Materialize = %s (%v)", asJSON(t, out.Activity), asJSON(t, want), err)
	}
	up := withBase(edited(p), 3)
	out = activities.DecidePut(storedAt(t, p, 3), decideID, up, decideNow)
	if out.Activity == nil || !out.Activity.CreatedAt.Equal(decideCreated) || !out.Activity.UpdatedAt.Equal(decideNow) ||
		*out.Activity.Note != "geändert" {
		t.Fatalf("update keeps created_at, sets updated_at and the new content: %s", asJSON(t, out.Activity))
	}
}

// TestDecidePutImmutable: the update-only rules of §4 (input never changes; a measured distance never changes).
func TestDecidePutImmutable(t *testing.T) {
	t.Parallel()
	gps := basePut()
	gps.Sport, gps.Input, gps.DistanceM, gps.DistanceSource = "running", "gps", fp(5000), sp("gps")
	partial := gps
	partial.DistanceM, partial.DistanceSource = fp(4900), sp("gps_partial")
	noFix := gps
	noFix.DistanceM, noFix.DistanceSource = nil, nil
	timer := basePut()
	timer.Input = "timer"
	entered := timer
	entered.DistanceM, entered.DistanceSource = fp(5000), sp("entered")
	for _, tc := range []struct {
		name   string
		stored model.ActivityPut
		mut    func(p *model.ActivityPut)
		status int
		field  string
	}{
		{"input manual to timer", basePut(), func(p *model.ActivityPut) { p.Input = "timer" }, 422, "input"},
		{"input timer to manual", timer, func(p *model.ActivityPut) { p.Input = "manual" }, 422, "input"},
		{"gps distance changed", gps, func(p *model.ActivityPut) { p.DistanceM = fp(5100) }, 422, "distance_m"},
		{"gps distance removed", gps, func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = nil, nil }, 422, "distance_m"},
		{"gps to gps_partial", gps, func(p *model.ActivityPut) { p.DistanceSource = sp("gps_partial") }, 422, "distance_m"},
		{"gps_partial distance changed", partial, func(p *model.ActivityPut) { p.DistanceM = fp(5000) }, 422, "distance_m"},
		{"gps_partial to gps", partial, func(p *model.ActivityPut) { p.DistanceSource = sp("gps") }, 422, "distance_m"},
		{"gps without a fix: adding a gps distance (review S1)", noFix, func(p *model.ActivityPut) {
			p.DistanceM, p.DistanceSource = fp(5000), sp("gps")
		}, 422, "distance_m"},
		{"gps without a fix: adding a gps_partial distance", noFix, func(p *model.ActivityPut) {
			p.DistanceM, p.DistanceSource = fp(4000), sp("gps_partial")
		}, 422, "distance_m"},
		{"gps without a fix: the note may change", noFix, func(p *model.ActivityPut) { p.Note = sp("kein Signal") }, 200, ""},
		{"gps: the note may change", gps, func(p *model.ActivityPut) { p.Note = sp("Park") }, 200, ""},
		{"gps: the rpe may change", gps, func(p *model.ActivityPut) { p.RPE = fp(7.5) }, 200, ""},
		{"entered distance corrected", entered, func(p *model.ActivityPut) { p.DistanceM = fp(5200) }, 200, ""},
		{"entered distance cleared", entered, func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = nil, nil }, 200, ""},
		{"a distance entered later on a timer", timer, func(p *model.ActivityPut) { p.DistanceM, p.DistanceSource = fp(5000), sp("entered") }, 200, ""},
		{"moved to another day", basePut(), func(p *model.ActivityPut) {
			p.Start, p.End = at("2026-12-27T17:00:00Z"), at("2026-12-27T17:45:00Z")
		}, 200, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			up := withBase(tc.stored, 2)
			tc.mut(&up)
			up.ClientUpdatedAt = up.ClientUpdatedAt.Add(time.Hour)
			out := activities.DecidePut(storedAt(t, tc.stored, 2), decideID, up, decideNow)
			if out.Status != tc.status || out.Field != tc.field || out.Code != "" {
				t.Fatalf("Outcome{%d %q field %q}, want {%d field %q}", out.Status, out.Code, out.Field, tc.status, tc.field)
			}
			if tc.status == 422 && (out.Write || out.Activity != nil) {
				t.Fatal("a 422 writes nothing and answers no activity")
			}
			if tc.status == 200 && (!out.Write || out.Activity.Revision != 3) {
				t.Fatalf("an accepted edit writes revision 3: write %v %s", out.Write, asJSON(t, out.Activity))
			}
		})
	}
}

// TestDecidePutMoveChangesDays: A-07's move gives the new days (the store rescores old ∪ new).
func TestDecidePutMoveChangesDays(t *testing.T) {
	t.Parallel()
	p := basePut()
	up := withBase(p, 1)
	up.Start, up.End = at("2026-12-27T17:00:00Z"), at("2026-12-27T17:45:00Z")
	up.ClientUpdatedAt = up.ClientUpdatedAt.Add(time.Hour)
	stored := storedAt(t, p, 1)
	out := activities.DecidePut(stored, decideID, up, decideNow)
	if out.Activity == nil || len(out.Activity.Days) != 1 || out.Activity.Days[0].Day != "2026-12-27" || stored.Days[0].Day != "2026-12-28" {
		t.Fatalf("old %s, new %s", asJSON(t, stored.Days), asJSON(t, out.Activity))
	}
}

// TestDecideDeleteTable is every row of design §1's DELETE table. An unknown id always writes its tombstone: the
// 1 000 bound is the store's (it evicts the oldest unknown-id tombstone, review S6), not the decision's.
func TestDecideDeleteTable(t *testing.T) {
	t.Parallel()
	p := basePut()
	for _, tc := range []struct {
		name     string
		stored   func() *model.Activity
		revision int
		status   int
		code     string
		write    bool
		tombRev  int // revision of the tombstone written, 0 = none
	}{
		{"live r, revision r: 204, tombstone r+1", func() *model.Activity { return storedAt(t, p, 2) }, 2, 204, "", true, 3},
		{"live r, revision r-1: 409 current, stays live", func() *model.Activity { return storedAt(t, p, 2) }, 1, 409, "activity_conflict", false, 0},
		{"live r, revision r+1: 409 current", func() *model.Activity { return storedAt(t, p, 2) }, 3, 409, "activity_conflict", false, 0},
		{"tombstone, its revision: 204 repeat", func() *model.Activity { return tombstoneAt(3, decideCreated) }, 3, 204, "", false, 0},
		{"tombstone, another revision: 204 repeat", func() *model.Activity { return tombstoneAt(3, decideCreated) }, 1, 204, "", false, 0},
		{"nothing: 204 and a tombstone at revision 1", func() *model.Activity { return nil }, 5, 204, "", true, 1},
		{"nothing, revision 1: the same tombstone", func() *model.Activity { return nil }, 1, 204, "", true, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			stored := tc.stored()
			before := asJSON(t, stored)
			out := activities.DecideDelete(stored, decideID, tc.revision, decideNow)
			if out.Status != tc.status || out.Code != tc.code || out.Write != tc.write {
				t.Fatalf("Outcome{%d %q write %v}, want {%d %q write %v}", out.Status, out.Code, out.Write, tc.status, tc.code, tc.write)
			}
			if asJSON(t, stored) != before {
				t.Fatal("DecideDelete changed the stored row it was given")
			}
			switch {
			case tc.status == 409:
				if out.Activity == nil || asJSON(t, out.Activity) != before {
					t.Fatalf("current %s, want the stored row", asJSON(t, out.Activity))
				}
			case tc.write && out.Activity != nil:
				// The tombstone to store (design §12 allows nil; when given it must be exact).
				want := tombstoneAt(tc.tombRev, decideNow)
				if asJSON(t, out.Activity) != asJSON(t, want) {
					t.Fatalf("tombstone %s, want %s", asJSON(t, out.Activity), asJSON(t, want))
				}
			case !tc.write && tc.status == 204 && out.Activity != nil:
				t.Fatalf("a 204 that writes nothing answers %s", asJSON(t, out.Activity))
			}
		})
	}
}

func TestDecideGet(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		stored *model.Activity
		status int
		code   string
	}{
		{"nothing (or another account's id)", nil, 404, ""},
		{"a tombstone", tombstoneAt(3, decideCreated), 410, "activity_deleted"},
		{"a live row", storedAt(t, basePut(), 2), 200, ""},
	} {
		if s, c := activities.DecideGet(tc.stored); s != tc.status || c != tc.code {
			t.Errorf("%s: DecideGet = %d %q, want %d %q", tc.name, s, c, tc.status, tc.code)
		}
	}
}

// TestPredatesConsent is design §2.3: a create before the grant by client_created_at, any PUT by client_updated_at.
func TestPredatesConsent(t *testing.T) {
	t.Parallel()
	granted := at("2026-12-20T00:00:00Z")
	mk := func(base int, created, updated string) model.ActivityPut {
		p := basePut()
		p.BaseRevision, p.ClientCreatedAt, p.ClientUpdatedAt = ip(base), at(created), at(updated)
		return p
	}
	for _, tc := range []struct {
		name string
		p    model.ActivityPut
		want bool
	}{
		{"create after the grant", mk(0, "2026-12-21T00:00:00Z", "2026-12-21T00:00:00Z"), false},
		{"create at the grant instant", mk(0, "2026-12-20T00:00:00Z", "2026-12-20T00:00:00Z"), false},
		{"create of an old row", mk(0, "2026-12-10T00:00:00Z", "2026-12-10T00:00:00Z"), true},
		{"create of an old row touched after the grant", mk(0, "2026-12-10T00:00:00Z", "2026-12-29T00:00:00Z"), true},
		{"update of a row created before, edited after the grant", mk(2, "2026-12-10T00:00:00Z", "2026-12-29T00:00:00Z"), false},
		{"update edited before a re-grant", mk(1, "2026-12-21T00:00:00Z", "2026-12-19T23:59:59Z"), true},
	} {
		if got := activities.PredatesConsent(tc.p, granted); got != tc.want {
			t.Errorf("%s: PredatesConsent = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestSameContent is §1's content equality: every client field except base_revision, timestamps to the second.
func TestSameContent(t *testing.T) {
	t.Parallel()
	p := basePut()
	p.RPE, p.Note = fp(6), sp("Doppel")
	p.Pauses, p.ActiveSec = ps("2026-12-28T17:10:00Z", "2026-12-28T17:15:00Z"), 2400
	stored := *storedAt(t, p, 2)
	if !activities.SameContent(stored, withBase(p, 0)) || !activities.SameContent(stored, withBase(p, 7)) {
		t.Fatal("base_revision is not content")
	}
	sub := p
	sub.Start = sub.Start.Add(400 * time.Millisecond)
	sub.ClientUpdatedAt = sub.ClientUpdatedAt.Add(300 * time.Millisecond)
	if !activities.SameContent(stored, sub) {
		t.Fatal("timestamps compare to the second")
	}
	for name, mut := range map[string]func(q *model.ActivityPut){
		"sport":             func(q *model.ActivityPut) { q.Sport = "tennis" },
		"variant":           func(q *model.ActivityPut) { q.Variant = sp("doubles") },
		"input":             func(q *model.ActivityPut) { q.Input = "timer" },
		"format":            func(q *model.ActivityPut) { q.Format = sp("intervals") },
		"start":             func(q *model.ActivityPut) { q.Start = q.Start.Add(time.Second) },
		"end":               func(q *model.ActivityPut) { q.End = q.End.Add(-time.Second) },
		"timezone":          func(q *model.ActivityPut) { q.Timezone = "Europe/Vienna" },
		"active_sec":        func(q *model.ActivityPut) { q.ActiveSec++ },
		"pauses null":       func(q *model.ActivityPut) { q.Pauses = nil },
		"pauses []":         func(q *model.ActivityPut) { q.Pauses = []model.ActivityPause{} },
		"a pause moved":     func(q *model.ActivityPut) { q.Pauses = ps("2026-12-28T17:11:00Z", "2026-12-28T17:16:00Z") },
		"distance":          func(q *model.ActivityPut) { q.DistanceM, q.DistanceSource = fp(1000), sp("entered") },
		"rpe":               func(q *model.ActivityPut) { q.RPE = fp(6.5) },
		"rpe null":          func(q *model.ActivityPut) { q.RPE = nil },
		"note":              func(q *model.ActivityPut) { q.Note = sp("Einzel") },
		"note null":         func(q *model.ActivityPut) { q.Note = nil },
		"client_created_at": func(q *model.ActivityPut) { q.ClientCreatedAt = q.ClientCreatedAt.Add(-time.Second) },
		"client_updated_at": func(q *model.ActivityPut) { q.ClientUpdatedAt = q.ClientUpdatedAt.Add(time.Second) },
	} {
		q := p
		mut(&q)
		if activities.SameContent(stored, q) {
			t.Errorf("%s differs but SameContent says equal", name)
		}
	}
}

// TestMaterialize: the server-derived fields of a live row (design §3, §12).
func TestMaterialize(t *testing.T) {
	t.Parallel()
	p := basePut()
	p.Input, p.Sport = "timer", "indoor_running"
	p.End = p.Start.Add(1980 * time.Second)
	p.Pauses, p.ActiveSec = ps("2026-12-28T17:15:00Z", "2026-12-28T17:18:00Z"), 1800
	p.DistanceM, p.DistanceSource = fp(5000), sp("entered")
	a, err := activities.Materialize(decideID, p, 1, decideCreated, decideCreated)
	if err != nil {
		t.Fatal(err)
	}
	if *a.ElapsedSec != 1980 || *a.AvgPaceSecPerKm != 360 || len(a.Days) != 1 || *a.Days[0].ActiveSec != 1800 ||
		a.Scoring == nil || a.Scoring.State != "stored" || a.Scoring.RPELoad != nil ||
		a.Link == nil || a.Link.State != "none" || a.Link.WorkoutID != nil || a.DeletedAt != nil || a.Revision != 1 {
		t.Fatalf("Materialize: %s", asJSON(t, a))
	}
	p.Timezone = "Europe/Berlinn"
	if _, err := activities.Materialize(decideID, p, 1, decideCreated, decideCreated); err == nil {
		t.Fatal("an unknown zone cannot be materialized")
	}
}
