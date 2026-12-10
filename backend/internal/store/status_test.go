package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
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
			grant := currentGrant(t, st, user)
			got, err := api.PutStatus(ctx, user, grant, put, today, namingStatusPolicy)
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
			again, err := api.PutStatus(ctx, user, grant, put, today, namingStatusPolicy)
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
	grant := currentGrant(t, st, id)
	if _, err := api.PutStatus(ctx, id, grant, put, today); !errors.Is(err, ErrAthleteStatusConsentRequired) {
		t.Fatalf("published policy gate: %v", err)
	}
	if _, err := api.PutStatus(ctx, id, grant, put, today, namingStatusPolicy); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := api.PutStatus(ctx, id, grant, model.StatusPut{Status: model.StatusInjured}, today, namingStatusPolicy); !errors.Is(err, ErrAthleteStatusConsentRequired) {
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

// currentGrant is the account's current health-processing grant, as a request reads it with the user row.
func currentGrant(t *testing.T, st *Store, user uuid.UUID) *model.Consent {
	t.Helper()
	var grant *model.Consent
	err := pgx.BeginFunc(context.Background(), st.pool, func(tx pgx.Tx) error {
		var err error
		grant, err = currentConsent(context.Background(), tx, user)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

// A status write is admitted under the request's grant and lands only while that
// same grant row is current under lockApply (D332): a withdrawal and a regrant of
// the same version is another grant, so a request read before them is refused.
func TestStatusWriteRequiresTheAdmittingGrant(t *testing.T) {
	st, root := testStore(t)
	api := recoveryAPIStore(t, root)
	ctx := context.Background()
	id := newAccount(t, st)
	const today = "2026-11-30"
	if err := st.GrantConsent(ctx, id, statusTestVersion, nil); err != nil {
		t.Fatal(err)
	}
	admitted := currentGrant(t, st, id)
	if err := st.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, id, statusTestVersion, nil); err != nil {
		t.Fatal(err)
	}
	regrant := currentGrant(t, st, id)
	if admitted == nil || regrant == nil || admitted.ID == regrant.ID || admitted.PolicyVersion != regrant.PolicyVersion {
		t.Fatalf("grants: %+v, %+v", admitted, regrant)
	}
	sick := model.StatusPut{Status: model.StatusSick}
	for name, grant := range map[string]*model.Consent{"the replaced grant": admitted, "no grant": nil} {
		if _, err := api.PutStatus(ctx, id, grant, sick, today, namingStatusPolicy); !errors.Is(err, ErrAthleteStatusConsentRequired) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if periods, err := api.AllStatusPeriods(ctx, id); err != nil || len(periods) != 0 {
		t.Fatalf("a refused write stored %+v, %v", periods, err)
	}
	// normal names no status and needs no grant, current or not.
	if _, err := api.PutStatus(ctx, id, admitted, model.StatusPut{Status: model.StatusNormal}, today, namingStatusPolicy); err != nil {
		t.Fatalf("normal under the replaced grant: %v", err)
	}
	got, err := api.PutStatus(ctx, id, regrant, sick, today, namingStatusPolicy)
	if err != nil || got.Status != model.StatusSick || len(got.Periods) != 1 {
		t.Fatalf("under the current grant: %+v, %v", got, err)
	}
}

// sickModeRig is a fat-loss pilot with the naming grant and a sick period on day;
// the flag starts off (as migration 0081 seeds it).
type sickModeRig struct {
	st      *Store
	root    *pgxpool.Pool
	athlete uuid.UUID
	now     time.Time
	day     string
}

func newSickModeRig(t *testing.T) sickModeRig {
	t.Helper()
	st, root, athlete, _ := nutritionTestStore(t)
	ctx := context.Background()
	st.PrivacyPolicyVersion = statusTestVersion
	restore := namesAthleteStatus
	namesAthleteStatus = namingStatusPolicy
	t.Cleanup(func() { namesAthleteStatus = restore })
	r := sickModeRig{st: st, root: root, athlete: athlete, now: time.Date(2026, 11, 24, 19, 30, 0, 0, time.UTC), day: "2026-11-24"}
	if err := st.GrantConsent(ctx, athlete, statusTestVersion, nil); err != nil {
		t.Fatal(err)
	}
	r.exec(t, "UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1", athlete)
	// The api's recovery rig's pilot: its plan keeps the deficit until the status says sick.
	if _, err := st.PutN2RProfile(ctx, athlete, nil, model.N2RProfile{Sex: "unspecified", BodyMassKG: 70, ExpectedBedtime: "23:15"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutCoachingGoal(ctx, athlete, nil, model.GoalProfile{Goal: periodization.FatLoss, HeightCM: 178}, r.now.AddDate(0, 0, -3), GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}
	insertStatusFixtures(t, st, athlete, []periodFixture{{model.StatusSick, r.day, r.day}})
	return r
}

func (r sickModeRig) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	if _, err := r.root.Exec(context.Background(), query, args...); err != nil {
		t.Fatal(err)
	}
}

func (r sickModeRig) flag(t *testing.T, on bool) {
	t.Helper()
	r.exec(t, "UPDATE feature_flags SET enabled=$2, rollout_pct=100 WHERE key=$1", model.FlagTodayRecommendation, on)
}

// capture freezes the day afresh and returns the stored plan.
func (r sickModeRig) capture(t *testing.T) map[string]any {
	t.Helper()
	r.exec(t, "DELETE FROM nutrition.daily_energy_states WHERE user_id=$1", r.athlete)
	if err := r.st.RefreshCoaching(context.Background(), r.now, statusTestVersion, func(id uuid.UUID) bool { return id == r.athlete }); err != nil {
		t.Fatal(err)
	}
	var raw []byte
	if err := r.root.QueryRow(context.Background(), `SELECT plan FROM nutrition.daily_energy_states
		WHERE user_id=$1 AND day=$2::date`, r.athlete, r.day).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	var plan map[string]any
	if err := json.Unmarshal(raw, &plan); err != nil {
		t.Fatal(err)
	}
	// plan.calibration and plan.residual record the provenance of what the capture tuned and evaluated (D432), not
	// the plan: only the first capture of the day tunes, so they differ between two captures of the same day.
	delete(plan, "calibration")
	delete(plan, "residual")
	return plan
}

// Without logged intake the availability is unknown, so the deficit is suspended
// either way; the sick mode shows in the carbohydrate floor, 4.5 g/kg (plan.go).
const sickCarbFloor = 4.5 * 70

// A frozen day holds no status (D332): the row is the same with and without a
// sick period, and the protective variant beside it, computed for every day,
// counts on a later read only while the flag, a current grant naming the status
// and the period all allow that date.
func TestFrozenSickDayFollowsTheStatusGate(t *testing.T) {
	r := newSickModeRig(t)
	ctx := context.Background()
	r.flag(t, true)
	sickRow := r.capture(t)
	r.exec(t, "DELETE FROM athlete_status_periods WHERE user_id=$1", r.athlete)
	r.flag(t, false)
	if plain := r.capture(t); !reflect.DeepEqual(plain, sickRow) {
		t.Fatalf("the frozen row depends on the status:\nsick  %v\nplain %v", sickRow, plain)
	}
	protective, _ := sickRow["protective"].(map[string]any)
	if carbs, _ := sickRow["carb_target_g"].(float64); carbs <= 0 || carbs >= sickCarbFloor || protective == nil ||
		protective["carb_target_g"].(float64) < sickCarbFloor {
		t.Fatalf("frozen plan %v, protective %v", sickRow["carb_target_g"], protective)
	}
	insertStatusFixtures(t, r.st, r.athlete, []periodFixture{{model.StatusSick, r.day, r.day}})
	r.flag(t, true)

	// The next day reads the frozen day as history (the Nutrition days' path).
	next := r.now.AddDate(0, 0, 1)
	past := func() float64 {
		t.Helper()
		var carbs float64
		err := r.st.nutritionTx(ctx, r.athlete, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
			p, err := readN2RProfile(ctx, tx, r.athlete, false)
			if err != nil || p == nil {
				return fmt.Errorf("profile %v: %w", p, err)
			}
			h, err := readN2RHistory(ctx, tx, r.athlete, *p, r.day, r.day, next, statusTestVersion, namesAthleteStatus)
			carbs = h.Coaching.plans[r.day].Plan.CarbsG
			return err
		})
		if err != nil || carbs <= 0 {
			t.Fatalf("past day: %v, %v", carbs, err)
		}
		return carbs
	}
	if got := past(); got < sickCarbFloor {
		t.Fatalf("allowed: %v, want at least %v", got, sickCarbFloor)
	}
	days, err := r.st.NutritionDailyWithN2R(ctx, r.athlete, r.day, r.day, false, next, statusTestVersion)
	if err != nil || len(days) != 1 || days[0].N2R == nil || days[0].N2R.Budget.CarbTarget < sickCarbFloor {
		t.Fatalf("Nutrition day, allowed: %+v, %v", days, err)
	}
	r.flag(t, false)
	if got := past(); got >= sickCarbFloor {
		t.Fatalf("flag off: %v", got)
	}
	r.flag(t, true)
	if err := r.st.RevokeConsent(ctx, r.athlete); err != nil {
		t.Fatal(err)
	}
	if got := past(); got >= sickCarbFloor {
		t.Fatalf("withdrawn: %v", got)
	}
	if err := r.st.GrantConsent(ctx, r.athlete, "a-version-without-status", nil); err != nil {
		t.Fatal(err)
	}
	if got := past(); got >= sickCarbFloor {
		t.Fatalf("a grant that names no status: %v", got)
	}
	if err := r.st.GrantConsent(ctx, r.athlete, statusTestVersion, nil); err != nil {
		t.Fatal(err)
	}
	if got := past(); got < sickCarbFloor {
		t.Fatalf("granted again: %v", got)
	}
	if err := r.st.DeleteStatus(ctx, r.athlete); err != nil {
		t.Fatal(err)
	}
	if got := past(); got >= sickCarbFloor {
		t.Fatalf("status deleted: %v", got)
	}
}

// The sick mode (D332) reaches every reader of the live plan: the briefing, the
// guidance cards' score and n2r.budget on the Nutrition days; the frozen plan stays
// the status-independent one.
func TestSickModeReachesGuidanceBudgetAndFreeze(t *testing.T) {
	r := newSickModeRig(t)
	st, root, athlete, now, day := r.st, r.root, r.athlete, r.now, r.day
	ctx := context.Background()
	exec := func(query string, args ...any) { t.Helper(); r.exec(t, query, args...) }
	const floor = sickCarbFloor
	restore := model.NamesAthleteStatus
	// Carbohydrate targets in grams: the plan, the briefing's N2R, the guidance's
	// N2R, n2r.budget on the Nutrition day and the frozen plan.
	type view struct {
		plan, briefing, guide, budget, frozen float64
		reasons                               []string
	}
	read := func() view {
		t.Helper()
		b, err := st.CoachingBriefing(ctx, athlete, now)
		if err != nil || b.Plan == nil || b.N2R == nil {
			t.Fatalf("briefing: %+v, %v", b, err)
		}
		g, err := st.N2RGuidance(ctx, athlete, now)
		if err != nil || g.Score == nil {
			t.Fatalf("guidance: %+v, %v", g, err)
		}
		days, err := st.NutritionDailyWithN2R(ctx, athlete, day, day, false, now, statusTestVersion)
		if err != nil || len(days) != 1 || days[0].N2R == nil {
			t.Fatalf("nutrition days: %+v, %v", days, err)
		}
		exec("DELETE FROM nutrition.daily_energy_states WHERE user_id=$1", athlete)
		if err := st.RefreshCoaching(ctx, now, statusTestVersion, func(id uuid.UUID) bool { return id == athlete }); err != nil {
			t.Fatal(err)
		}
		var frozen float64
		if err := root.QueryRow(ctx, `SELECT (plan->>'carb_target_g')::float8
			FROM nutrition.daily_energy_states WHERE user_id=$1 AND day=$2::date`, athlete, day).Scan(&frozen); err != nil {
			t.Fatal(err)
		}
		return view{b.Plan.CarbsG, b.N2R.Budget.CarbTarget, g.Score.Budget.CarbTarget, days[0].N2R.Budget.CarbTarget, frozen, b.Reasons}
	}
	normalDay := func(v view) bool {
		return v.plan < floor && v.briefing == v.plan && v.guide == v.plan && v.budget == v.plan && v.frozen == v.plan &&
			!slices.Contains(v.reasons, model.ReasonStatusSick)
	}

	off := read() // the flag is seeded off: the stored period counts nowhere
	if !normalDay(off) {
		t.Fatalf("flag off: %+v", off)
	}
	exec("UPDATE feature_flags SET enabled=true, rollout_pct=100 WHERE key=$1", model.FlagTodayRecommendation)
	sick := read()
	if sick.plan < floor || sick.briefing != sick.plan || sick.guide != sick.plan || sick.budget != sick.plan ||
		sick.frozen != off.plan || !slices.Contains(sick.reasons, model.ReasonStatusSick) {
		t.Fatalf("sick: %+v, want every carbohydrate target at least %v", sick, floor)
	}
	namesAthleteStatus = restore // the published policies name no status yet
	if published := read(); !normalDay(published) || published.plan != off.plan {
		t.Fatalf("under the published policy list: %+v, flag off: %+v", published, off)
	}
}

// Every exported status method hides the database's text, which can quote a
// period, and keeps the cause for errors.Is (D332).
func TestStatusStoreErrorsHideTheCause(t *testing.T) {
	st, _ := testStore(t)
	user := newAccount(t, st)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	const today = "2026-11-30"
	for name, call := range map[string]func() error{
		"PutStatus normal": func() error {
			_, err := st.PutStatus(ctx, user, nil, model.StatusPut{Status: model.StatusNormal}, today)
			return err
		},
		"DeleteStatus": func() error { return st.DeleteStatus(ctx, user) },
		"StatusPeriods": func() error {
			_, err := st.StatusPeriods(ctx, user, today, today)
			return err
		},
		"ConsentedStatusPeriods": func() error {
			_, err := st.ConsentedStatusPeriods(ctx, user, today, today, statusTestVersion)
			return err
		},
		"AllStatusPeriods": func() error {
			_, err := st.AllStatusPeriods(ctx, user)
			return err
		},
	} {
		err := call()
		if err == nil || err.Error() != "athlete status store operation failed" || !errors.Is(err, context.Canceled) {
			t.Errorf("%s: %v (canceled %v)", name, err, errors.Is(err, context.Canceled))
		}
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
				// The default store, as the other merge tests: the api-role store's exec mode
				// cannot encode the merge's uuid arrays without their type.
				res, err := st.mergeUsers(ctx, from, to, dryRun, namingStatusPolicy)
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
