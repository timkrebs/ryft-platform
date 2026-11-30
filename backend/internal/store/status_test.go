package store

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

const statusTestVersion = "status-fixture-version"

var oldStatusWrite = time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)

func namingStatusPolicy(v string) bool { return v == statusTestVersion }

type periodFixture struct {
	status, from, until string // empty until is open
}

func insertStatusFixtures(t *testing.T, st *Store, user uuid.UUID, periods []periodFixture) {
	t.Helper()
	for _, p := range periods {
		if _, err := st.pool.Exec(context.Background(), `INSERT INTO athlete_status_periods
			(user_id,status,from_date,until_date,created_at,updated_at) VALUES ($1,$2,$3::date,NULLIF($4,'')::date,$5,$5)`,
			user, p.status, p.from, p.until, oldStatusWrite); err != nil {
			t.Fatal(err)
		}
	}
}

func statusDatePtr(date string) *string {
	if date == "" {
		return nil
	}
	return &date
}

func statusShape(periods []model.StatusPeriod) []periodFixture {
	out := make([]periodFixture, 0, len(periods))
	for _, p := range periods {
		fixture := periodFixture{status: p.Status, from: p.From}
		if p.Until != nil {
			fixture.until = *p.Until
		}
		out = append(out, fixture)
	}
	return out
}

func TestStatusPaint(t *testing.T) {
	st, root := testStore(t)
	api := recoveryAPIStore(t, root)
	ctx := context.Background()
	const today = "2026-11-30"
	const sick, injury, travel, normal = model.StatusSick, model.StatusInjured, model.StatusTravelling, model.StatusNormal
	for _, test := range []struct {
		name      string
		before    []periodFixture
		put       periodFixture
		want      []periodFixture
		untouched []string // starts of rows whose timestamps must stay the same
		current   string
	}{
		{"inside splits both sides",
			[]periodFixture{{travel, "2026-11-20", "2026-12-05"}, {sick, "2025-10-01", "2025-10-02"}},
			periodFixture{sick, "2026-11-29", "2026-12-01"},
			[]periodFixture{{travel, "2026-12-02", "2026-12-05"}, {sick, "2026-11-29", "2026-12-01"}, {travel, "2026-11-20", "2026-11-28"}, {sick, "2025-10-01", "2025-10-02"}},
			[]string{"2025-10-01"}, sick},
		{"across the start moves later period", []periodFixture{{travel, "2026-11-28", "2026-12-05"}},
			periodFixture{injury, "2026-11-26", today},
			[]periodFixture{{travel, "2026-12-01", "2026-12-05"}, {injury, "2026-11-26", today}}, nil, injury},
		{"across the end shortens earlier period", []periodFixture{{travel, "2026-11-20", today}},
			periodFixture{sick, "2026-11-28", "2026-12-04"},
			[]periodFixture{{sick, "2026-11-28", "2026-12-04"}, {travel, "2026-11-20", "2026-11-27"}}, nil, sick},
		{"contains multiple periods", []periodFixture{{travel, "2026-11-25", "2026-11-26"}, {injury, "2026-11-29", today}},
			periodFixture{sick, "2026-11-25", "2026-12-03"}, []periodFixture{{sick, "2026-11-25", "2026-12-03"}}, nil, sick},
		{"open ended from default today", []periodFixture{{travel, "2026-11-20", "2026-12-01"}, {injury, "2026-12-03", ""}},
			periodFixture{sick, "", ""}, []periodFixture{{sick, today, ""}, {travel, "2026-11-20", "2026-11-29"}}, nil, sick},
		{"normal today shortens and removes future", []periodFixture{{travel, "2026-11-20", "2026-12-01"}, {injury, "2026-12-03", ""}},
			periodFixture{normal, "", ""}, []periodFixture{{travel, "2026-11-20", "2026-11-29"}}, nil, normal},
		{"normal deletes a period that started today", []periodFixture{{sick, today, ""}},
			periodFixture{normal, "", ""}, []periodFixture{}, nil, normal},
		{"normal over a past range", []periodFixture{{travel, "2026-11-08", "2026-11-18"}, {injury, "2026-11-26", ""}},
			periodFixture{normal, "2026-11-10", "2026-11-14"},
			[]periodFixture{{injury, "2026-11-26", ""}, {travel, "2026-11-15", "2026-11-18"}, {travel, "2026-11-08", "2026-11-09"}},
			[]string{"2026-11-26"}, injury},
		// Same status joins backwards only; until ends a same-status run (D332).
		{"an earlier touching period joins, a later one stays", []periodFixture{{sick, "2026-11-15", "2026-11-20"}, {sick, "2026-12-02", ""}},
			periodFixture{sick, "2026-11-21", "2026-12-01"},
			[]periodFixture{{sick, "2026-12-02", ""}, {sick, "2026-11-15", "2026-12-01"}}, []string{"2026-12-02"}, sick},
		{"until ends an open period of the same status", []periodFixture{{travel, "2026-11-26", ""}},
			periodFixture{travel, "2026-11-28", today}, []periodFixture{{travel, "2026-11-26", today}}, nil, travel},
		{"an end date for a running sick period", []periodFixture{{sick, "2026-11-28", ""}},
			periodFixture{sick, "", "2026-12-03"}, []periodFixture{{sick, "2026-11-28", "2026-12-03"}}, nil, sick},
		{"the same status inside and past until is cut at until", []periodFixture{{injury, "2026-12-01", "2026-12-10"}},
			periodFixture{injury, "", "2026-12-04"}, []periodFixture{{injury, today, "2026-12-04"}}, nil, injury},
	} {
		t.Run(test.name, func(t *testing.T) {
			user := newAccount(t, st)
			if test.put.status != normal {
				if err := st.GrantConsent(ctx, user, statusTestVersion, nil); err != nil {
					t.Fatal(err)
				}
			}
			insertStatusFixtures(t, st, user, test.before)
			put := model.StatusPut{Status: test.put.status, From: statusDatePtr(test.put.from), Until: statusDatePtr(test.put.until)}
			got, err := api.PutStatus(ctx, user, put, today, namingStatusPolicy)
			if err != nil || !reflect.DeepEqual(statusShape(got.Periods), test.want) {
				t.Fatalf("paint: %#v, %v; want %#v", statusShape(got.Periods), err, test.want)
			}
			if got.Status != test.current || (got.Current == nil) != (test.current == normal) {
				t.Errorf("today: %+v, want %s", got, test.current)
			}
			untouched := map[string]bool{}
			for _, start := range test.untouched {
				untouched[start] = true
			}
			for _, p := range got.Periods {
				if untouched[p.From] {
					if !p.UpdatedAt.Equal(oldStatusWrite) {
						t.Errorf("untouched period changed: %+v", p)
					}
				} else if !p.UpdatedAt.After(oldStatusWrite) {
					t.Errorf("changed period did not get updated_at: %+v", p)
				}
			}
			again, err := api.PutStatus(ctx, user, put, today, namingStatusPolicy)
			if err != nil || !reflect.DeepEqual(statusShape(again.Periods), test.want) {
				t.Fatalf("repeated paint: %#v, %v; want %#v", statusShape(again.Periods), err, test.want)
			}
			for i, p := range again.Periods {
				if p.UpdatedAt.Before(got.Periods[i].UpdatedAt) {
					t.Errorf("period timestamp went backwards: %+v", p)
				}
			}
		})
	}
}

func TestStatusWriteRechecksConsentAndDeletion(t *testing.T) {
	st, root := testStore(t)
	api := recoveryAPIStore(t, root)
	ctx := context.Background()
	id := newAccount(t, st)
	put := model.StatusPut{Status: model.StatusSick}
	const today = "2026-11-30"
	if err := st.GrantConsent(ctx, id, statusTestVersion, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PutStatus(ctx, id, put, today); !errors.Is(err, ErrAthleteStatusConsentRequired) {
		t.Fatalf("published policy gate: %v", err)
	}
	if _, err := api.PutStatus(ctx, id, put, today, namingStatusPolicy); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PutStatus(ctx, id, model.StatusPut{Status: model.StatusInjured}, today, namingStatusPolicy); !errors.Is(err, ErrAthleteStatusConsentRequired) {
		t.Fatalf("write under withdrawn consent: %v", err)
	}
	periods, err := api.AllStatusPeriods(ctx, id)
	if err != nil || len(periods) != 1 || periods[0].Status != model.StatusSick {
		t.Fatalf("stored history after refused write: %+v, %v", periods, err)
	}
	rangePeriods, err := api.StatusPeriods(ctx, id, today, today)
	if err != nil || len(rangePeriods) != 1 {
		t.Fatalf("unrestricted range: %+v, %v", rangePeriods, err)
	}
	consented, err := api.ConsentedStatusPeriods(ctx, id, today, today, statusTestVersion)
	if err != nil || consented == nil || len(consented) != 0 {
		t.Fatalf("consented range after withdrawal: %+v, %v", consented, err)
	}
	for range 2 {
		if err := api.DeleteStatus(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	periods, err = api.AllStatusPeriods(ctx, id)
	if err != nil || periods == nil || len(periods) != 0 {
		t.Fatalf("after DELETE: %+v, %v", periods, err)
	}
	insertStatusFixtures(t, st, id, []periodFixture{{model.StatusInjured, today, ""}})
	if err := api.DeleteUser(ctx, id); err != nil {
		t.Fatal(err)
	}
	if n := owned(t, root, id); n != 0 {
		t.Fatalf("account deletion left %d owned rows", n)
	}
}

func TestStatusMergeHonorsDestinationConsentAndOverlap(t *testing.T) {
	st, root := testStore(t)
	api := recoveryAPIStore(t, root)
	ctx := context.Background()
	for _, withConsent := range []bool{false, true} {
		name := "destination without consent"
		if withConsent {
			name = "destination with consent"
		}
		t.Run(name, func(t *testing.T) {
			from, to := newAccount(t, st), newAccount(t, st)
			if err := st.GrantConsent(ctx, from, statusTestVersion, nil); err != nil {
				t.Fatal(err)
			}
			if withConsent {
				if err := st.GrantConsent(ctx, to, statusTestVersion, nil); err != nil {
					t.Fatal(err)
				}
			}
			destination := periodFixture{model.StatusOnBreak, "2026-11-10", "2026-11-14"}
			transfer := periodFixture{model.StatusSick, "2026-11-16", ""}
			insertStatusFixtures(t, st, to, []periodFixture{destination})
			insertStatusFixtures(t, st, from, []periodFixture{{model.StatusTravelling, "2026-11-07", destination.from}, transfer})
			want, moved := []periodFixture{destination}, int64(0)
			if withConsent {
				want, moved = []periodFixture{transfer, destination}, 1
			}
			for _, dryRun := range []bool{true, false} {
				res, err := api.mergeUsers(ctx, from, to, dryRun, namingStatusPolicy)
				if err != nil {
					t.Fatal(err)
				}
				found := false
				for _, table := range res.Tables {
					if table.Table == "athlete_status_periods" {
						found = true
						if table.Moved != moved || table.Dropped != 2-moved {
							t.Errorf("dry run %v: %+v, want %d moved, %d dropped", dryRun, table, moved, 2-moved)
						}
					}
				}
				if !found {
					t.Fatal("missing status merge counts")
				}
			}
			got, err := api.AllStatusPeriods(ctx, to)
			if err != nil || !reflect.DeepEqual(statusShape(got), want) {
				t.Errorf("destination: %+v, %v; want %+v", statusShape(got), err, want)
			}
			source, err := api.AllStatusPeriods(ctx, from)
			if err != nil || len(source) != 0 {
				t.Errorf("source: %+v, %v; want no periods", source, err)
			}
		})
	}
}
