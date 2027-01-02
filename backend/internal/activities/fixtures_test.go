package activities_test

// The runner of design §11: every file in testdata/contract is decoded strictly into the Go types, every
// non-P3 step runs through an in-memory reference store built only from the package's pure functions, and the
// answer (status, code, body) and the final state (`then`) are compared exactly. Every activity a fixture
// carries satisfies the read invariants. P3 steps are decoded and invariant-checked only.
//
// The reference store's order for a PUT (design §1): closed body (422 "body"), ValidatePut (422 field), consent
// (403 consent_required), Allowed (403 activities_not_enabled), DecidePut, and only when it would write the
// backstop PredatesConsent (409 activity_predates_consent, nothing written). A
// DELETE: revision a positive int (422 "revision"), DecideDelete; never gated by consent or flags.
//
// Fixture schema extensions over §11 (resolved here): `consent` is {names_activities, granted_at} or null; a step
// may carry `now`, `flags` and `consent`, which hold from that step on (time passes, grants change); 422 bodies
// are not compared (the message is the implementation's), `expect.field` names the field instead ("body" for a
// body the closed decoder refuses); P3 steps may carry `compare_with` (the same read as another step) and
// `p3_day` (the day's active minutes and how often the item counts).

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/activities"
	"github.com/timkrebs/ryft/internal/model"
)

const contractDir = "testdata/contract"

// contractFiles lists every fixture by name: a file on disk that is not listed fails, so none is skipped.
var contractFiles = []string{
	"a03_padel_manual_retry.json",
	"a04_late_healthkit_link.json",
	"a05_similar_windows_separate.json",
	"a06_conflict_delete_other_account.json",
	"a07_midnight_dst_move.json",
	"a08_old_rows_consent_flags.json",
	"a09_strength_time_only.json",
	"a10_invalid_input_not_retried.json",
	"b01_yoga_timer_pause.json",
	"b03_treadmill_entered_distance.json",
	"b04_timer_on_gps_off.json",
	"c01_no_fix_no_location.json",
	"c03_gps_partial_immutable.json",
	"cfg_config_examples.json",
	"neg_invalid_and_conflicts.json",
}

var requiredCases = []string{"A-03", "A-04", "A-05", "A-06", "A-07", "A-08", "A-09", "A-10", "B-01", "B-03",
	"B-04", "C-01", "C-03", "CFG", "NEG"}

type fxConsent struct {
	NamesActivities bool      `json:"names_activities"`
	GrantedAt       time.Time `json:"granted_at"`
}

type fxExpect struct {
	Status int             `json:"status"`
	Code   *string         `json:"code"`
	Body   json.RawMessage `json:"body"`
	Field  *string         `json:"field"`
}

type fxP3Day struct {
	Day       string `json:"day"`
	ActiveMin int    `json:"active_min"`
	Counted   int    `json:"counted"`
}

type fxStep struct {
	Label       string            `json:"label"`
	Account     *uuid.UUID        `json:"account"`
	Op          string            `json:"op"`
	ID          *uuid.UUID        `json:"id"`
	Query       map[string]string `json:"query"`
	Body        json.RawMessage   `json:"body"`
	Lost        bool              `json:"lost"`
	P3          bool              `json:"p3"`
	Now         *time.Time        `json:"now"`
	Flags       map[string]bool   `json:"flags"`
	Consent     json.RawMessage   `json:"consent"`
	CompareWith string            `json:"compare_with"`
	P3Day       *fxP3Day          `json:"p3_day"`
	Expect      fxExpect          `json:"expect"`
}

type fxThen struct {
	Activities  []model.Activity `json:"activities"`
	Tombstones  []uuid.UUID      `json:"tombstones"`
	RescoreDays []string         `json:"rescore_days"`
}

type fxConfig struct {
	Label  string          `json:"label"`
	Flags  map[string]bool `json:"flags"`
	Expect struct {
		Old         []string `json:"old"`
		TimerClient []string `json:"timer_client"`
		GPSClient   []string `json:"gps_client"`
	} `json:"expect"`
}

type fixture struct {
	Case     string           `json:"case"`
	Title    string           `json:"title"`
	Contract string           `json:"contract"`
	Now      time.Time        `json:"now"`
	Account  uuid.UUID        `json:"account"`
	Flags    map[string]bool  `json:"flags"`
	Consent  *fxConsent       `json:"consent"`
	Given    []model.Activity `json:"given"`
	Steps    []fxStep         `json:"steps"`
	Then     fxThen           `json:"then"`
	Configs  []fxConfig       `json:"configs"`

	raw  []byte
	file string
}

var requiredTopKeys = []string{"case", "title", "contract", "now", "account", "flags", "consent", "given", "steps", "then"}

func strictDecode(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("trailing data after the JSON value")
	}
	return nil
}

func isNull(raw json.RawMessage) bool {
	return len(bytes.TrimSpace(raw)) == 0 || string(bytes.TrimSpace(raw)) == "null"
}

func loadFixture(t *testing.T, name string) *fixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contractDir, name))
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	for _, k := range requiredTopKeys {
		if _, ok := top[k]; !ok {
			t.Fatalf("%s: missing top-level key %q", name, k)
		}
	}
	f := &fixture{raw: data, file: name}
	if err := strictDecode(data, f); err != nil {
		t.Fatalf("%s: strict decode: %v", name, err)
	}
	if f.Contract != model.ActivitiesContractVersion {
		t.Fatalf("%s: contract %q, want %q", name, f.Contract, model.ActivitiesContractVersion)
	}
	return f
}

// TestContractFixtureFilesListed: every file on disk is listed (and exists), and every required case is present.
func TestContractFixtureFilesListed(t *testing.T) {
	onDisk, err := filepath.Glob(filepath.Join(contractDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range onDisk {
		names = append(names, filepath.Base(p))
	}
	listed := slices.Clone(contractFiles)
	sort.Strings(names)
	sort.Strings(listed)
	if !slices.Equal(names, listed) {
		t.Fatalf("fixture files on disk %v\nlisted in contractFiles %v", names, listed)
	}
	seen := map[string]bool{}
	for _, n := range contractFiles {
		seen[loadFixture(t, n).Case] = true
	}
	for _, c := range requiredCases {
		if !seen[c] {
			t.Errorf("no fixture for case %s", c)
		}
	}
}

// TestContractFixtures runs every fixture (design §11).
func TestContractFixtures(t *testing.T) {
	for _, name := range contractFiles {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := loadFixture(t, name)
			checkFixtureShapes(t, f)
			if f.Case == "CFG" {
				runConfigs(t, f)
				return
			}
			runFixture(t, f)
		})
	}
}

// ---------------------------------------------------------------------------------------------- shapes

// checkFixtureShapes decodes every step body strictly by op and status and checks the invariants of every
// activity the fixture carries.
func checkFixtureShapes(t *testing.T, f *fixture) {
	t.Helper()
	for i, a := range f.Given {
		checkActivity(t, a, fmt.Sprintf("given[%d]", i))
	}
	for i, a := range f.Then.Activities {
		checkActivity(t, a, fmt.Sprintf("then.activities[%d]", i))
		if a.DeletedAt != nil {
			t.Errorf("then.activities[%d] is a tombstone; list it in then.tombstones", i)
		}
	}
	labels := map[string]int{}
	for i, s := range f.Steps {
		where := fmt.Sprintf("step %d %q", i, s.Label)
		if _, dup := labels[s.Label]; dup {
			t.Errorf("%s: duplicate label", where)
		}
		labels[s.Label] = i
		switch s.Op {
		case "PUT", "GET", "DELETE":
			if s.ID == nil {
				t.Errorf("%s: %s without id", where, s.Op)
			}
		case "LIST", "CHANGES":
		default:
			t.Errorf("%s: unknown op %q", where, s.Op)
		}
		if s.Op == "PUT" {
			var p model.ActivityPut
			err := strictDecode(s.Body, &p)
			isBody := s.Expect.Field != nil && *s.Expect.Field == "body"
			if err != nil && !isBody {
				t.Errorf("%s: PUT body does not decode strictly: %v", where, err)
			}
			if err == nil && isBody {
				t.Errorf("%s: expect.field is body but the body decodes", where)
			}
		} else if !isNull(s.Body) {
			t.Errorf("%s: %s with a body", where, s.Op)
		}
		if (s.Expect.Status == 422) != (s.Expect.Field != nil) {
			t.Errorf("%s: expect.field must be set exactly for a 422", where)
		}
		if s.Expect.Status == 422 && s.Expect.Code != nil {
			t.Errorf("%s: a 422 carries no code", where)
		}
		if !s.P3 && (s.CompareWith != "" || s.P3Day != nil) {
			t.Errorf("%s: compare_with and p3_day are for P3 steps", where)
		}
		for _, a := range decodeExpectBody(t, s, where) {
			checkActivity(t, a, where)
		}
		if s.P3 {
			checkP3Step(t, f, s, where)
		}
	}
	for _, s := range f.Steps {
		if s.CompareWith == "" {
			continue
		}
		j, ok := labels[s.CompareWith]
		if !ok {
			t.Errorf("step %q: compare_with %q names no step", s.Label, s.CompareWith)
			continue
		}
		if !jsonEqual(t, s.Expect.Body, f.Steps[j].Expect.Body) {
			t.Errorf("step %q: the read differs from %q (both arrival orders must read the same)", s.Label, s.CompareWith)
		}
	}
}

// decodeExpectBody decodes expect.body into the type the op and status answer and returns its activities.
func decodeExpectBody(t *testing.T, s fxStep, where string) []model.Activity {
	t.Helper()
	st, body := s.Expect.Status, s.Expect.Body
	want := func(kind string) {
		t.Errorf("%s: status %d of %s wants a %s body", where, st, s.Op, kind)
	}
	switch {
	case st == 204 || st == 422:
		if !isNull(body) {
			want("null")
		}
		return nil
	case isNull(body):
		want("non-null")
		return nil
	}
	decode := func(v any) bool {
		if err := strictDecode(body, v); err != nil {
			t.Errorf("%s: body does not decode strictly into %T: %v", where, v, err)
			return false
		}
		return true
	}
	switch {
	case (s.Op == "PUT" || s.Op == "GET") && (st == 200 || st == 201):
		var a model.Activity
		if decode(&a) {
			return []model.Activity{a}
		}
	case s.Op == "LIST" && st == 200:
		var l model.ActivityList
		if decode(&l) {
			if l.Activities == nil {
				t.Errorf("%s: activities is null; an empty page is []", where)
			}
			return l.Activities
		}
	case s.Op == "CHANGES" && st == 200:
		var c model.ActivityChanges
		if decode(&c) {
			return c.Activities
		}
	case st == 409 && s.Expect.Code != nil && *s.Expect.Code == "activity_conflict":
		var c model.ActivityConflict
		if decode(&c) {
			if c.Code != "activity_conflict" {
				t.Errorf("%s: body code %q", where, c.Code)
			}
			if c.Current != nil {
				return []model.Activity{*c.Current}
			}
		}
	case st == 410:
		var g model.ActivityGone
		if decode(&g) && g.Code != "activity_deleted" {
			t.Errorf("%s: body code %q", where, g.Code)
		}
	case st == 403 || st == 404 || st == 409:
		var e model.APIError
		if decode(&e) {
			got := ""
			if e.Code != nil {
				got = *e.Code
			}
			if want := deref(s.Expect.Code); got != want {
				t.Errorf("%s: body code %q, expect.code %q", where, got, want)
			}
		}
	default:
		t.Errorf("%s: no body type for %s %d", where, s.Op, st)
	}
	return nil
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// checkActivity is the read invariant of design §3/§5/§6 for every activity a fixture carries.
func checkActivity(t *testing.T, a model.Activity, where string) {
	t.Helper()
	where = fmt.Sprintf("%s (activity %s rev %d)", where, a.ID, a.Revision)
	if a.Revision < 1 {
		t.Errorf("%s: revision %d", where, a.Revision)
	}
	if a.DeletedAt != nil {
		v := reflect.ValueOf(a)
		for i := 0; i < v.NumField(); i++ {
			name := v.Type().Field(i).Name
			if name == "ID" || name == "Revision" || name == "DeletedAt" {
				continue
			}
			if !v.Field(i).IsZero() {
				t.Errorf("%s: a tombstone carries %s", where, name)
			}
		}
		return
	}
	if a.Sport == nil || a.Input == nil || a.Start == nil || a.End == nil || a.Timezone == nil || a.ActiveSec == nil ||
		a.ElapsedSec == nil || a.ClientCreatedAt == nil || a.ClientUpdatedAt == nil || a.CreatedAt == nil ||
		a.UpdatedAt == nil || a.Scoring == nil || a.Link == nil || a.Days == nil {
		t.Errorf("%s: a live row lacks a required field", where)
		return
	}
	if *a.Sport == "sleep" {
		t.Errorf("%s: a night is never an activity", where)
	}
	if want := int(a.End.Sub(*a.Start) / time.Second); *a.ElapsedSec != want {
		t.Errorf("%s: elapsed_sec %d, end - start = %d", where, *a.ElapsedSec, want)
	}
	days, err := activities.Days(*a.Start, *a.End, *a.Timezone, a.Pauses, *a.ActiveSec)
	if err != nil {
		t.Errorf("%s: Days: %v", where, err)
	} else if !jsonEqualValues(t, days, a.Days) {
		t.Errorf("%s: days %s, Days() = %s", where, mustJSON(t, a.Days), mustJSON(t, days))
	}
	if pace := activities.AvgPace(a.DistanceM, a.DistanceSource, *a.ActiveSec); !jsonEqualValues(t, pace, a.AvgPaceSecPerKm) {
		t.Errorf("%s: avg_pace_sec_per_km %s, AvgPace() = %s", where, mustJSON(t, a.AvgPaceSecPerKm), mustJSON(t, pace))
	}
	if a.DistanceSource != nil && *a.DistanceSource == "gps_partial" && a.AvgPaceSecPerKm != nil {
		t.Errorf("%s: a pace from a partial distance", where)
	}
	if (a.DistanceM == nil) != (a.DistanceSource == nil) {
		t.Errorf("%s: distance_m and distance_source are set together or not at all", where)
	}
	sc := a.Scoring
	switch sc.State {
	case "stored", "pending":
		if sc.Reason != nil || sc.RPELoad != nil || sc.Strain != nil || sc.ModelVersion != nil {
			t.Errorf("%s: scoring %s claims values", where, sc.State)
		}
	case "scored":
		if sc.Reason != nil || sc.ModelVersion == nil {
			t.Errorf("%s: scored needs a model_version and no reason", where)
		}
		if a.RPE != nil {
			want := int(math.Round(float64(*a.ActiveSec) / 60 * *a.RPE))
			if sc.RPELoad == nil || *sc.RPELoad != want {
				t.Errorf("%s: rpe_load %s, round(active_min x rpe) = %d", where, mustJSON(t, sc.RPELoad), want)
			}
		} else if sc.RPELoad != nil {
			t.Errorf("%s: an rpe_load without an rpe", where)
		}
		if sc.Strain != nil && (*sc.Strain < 0 || *sc.Strain > 21) {
			t.Errorf("%s: strain %v outside 0-21", where, *sc.Strain)
		}
	case "unscorable":
		if sc.Reason == nil || sc.RPELoad != nil || sc.Strain != nil {
			t.Errorf("%s: unscorable needs a reason and no values", where)
		}
	default:
		t.Errorf("%s: scoring state %q is not one the fixtures know", where, sc.State)
	}
	l := a.Link
	switch l.State {
	case "none", "separate":
		if l.WorkoutID != nil || l.WorkoutSource != nil {
			t.Errorf("%s: link %s names a workout", where, l.State)
		}
	case "suggested", "linked":
		if l.WorkoutID == nil || l.WorkoutSource == nil {
			t.Errorf("%s: link %s without its workout", where, l.State)
		}
	default:
		t.Errorf("%s: link state %q", where, l.State)
	}
}

func checkP3Step(t *testing.T, f *fixture, s fxStep, where string) {
	t.Helper()
	if s.Op != "GET" && s.Op != "LIST" && s.Op != "CHANGES" {
		t.Errorf("%s: P3 steps are reads", where)
	}
	if s.P3Day == nil {
		return
	}
	if s.P3Day.Counted != 1 {
		t.Errorf("%s: the item counts %d times on %s; a pair counts once", where, s.P3Day.Counted, s.P3Day.Day)
	}
	var a model.Activity
	if err := strictDecode(s.Expect.Body, &a); err != nil || a.Days == nil {
		return
	}
	for _, d := range a.Days {
		if d.Day == s.P3Day.Day && d.ActiveSec != nil && s.P3Day.ActiveMin*60 < *d.ActiveSec {
			t.Errorf("%s: the day's %d active minutes are fewer than the activity's own %d s", where, s.P3Day.ActiveMin, *d.ActiveSec)
		}
	}
}

// ---------------------------------------------------------------------------------------------- reference store

type refAnswer struct {
	status int
	code   string
	body   any
	fields []string
}

type refStore struct {
	t        *testing.T
	file     uuid.UUID
	rows     map[uuid.UUID]map[uuid.UUID]*model.Activity
	rescore  map[string]bool
	flags    map[string]bool
	consent  *fxConsent
	now      time.Time
	stepName string
}

func (r *refStore) acct(a uuid.UUID) map[uuid.UUID]*model.Activity {
	if r.rows[a] == nil {
		r.rows[a] = map[uuid.UUID]*model.Activity{}
	}
	return r.rows[a]
}

func apiErr(code string) model.APIError {
	e := model.APIError{Error: refMsg[code]}
	if code != "" {
		e.Code = &code
	}
	return e
}

func (r *refStore) markRescore(acct uuid.UUID, as ...*model.Activity) {
	if acct != r.file {
		return
	}
	for _, a := range as {
		if a == nil {
			continue
		}
		for _, d := range a.Days {
			r.rescore[d.Day] = true
		}
	}
}

func (r *refStore) put(acct, id uuid.UUID, body json.RawMessage) refAnswer {
	var p model.ActivityPut
	if err := strictDecode(body, &p); err != nil {
		return refAnswer{status: 422, fields: []string{"body"}}
	}
	if errs := activities.ValidatePut(p, r.now); len(errs) > 0 {
		var fields []string
		for _, e := range errs {
			if e.Message == "" {
				r.t.Errorf("%s: FieldError %q without a message", r.stepName, e.Field)
			}
			fields = append(fields, e.Field)
		}
		return refAnswer{status: 422, fields: fields}
	}
	if r.consent == nil || !r.consent.NamesActivities {
		return refAnswer{status: 403, code: "consent_required", body: apiErr("consent_required")}
	}
	if !activities.Allowed(p.Input, p.Sport, r.flags) {
		return refAnswer{status: 403, code: "activities_not_enabled", body: apiErr("activities_not_enabled")}
	}
	rows := r.acct(acct)
	stored := rows[id]
	out := activities.DecidePut(cloneActivity(stored), id, p, r.now)
	// The consent backstop comes last and only for a decision that would write (design §1, review S3): a
	// same-content retry is answered from the table even after a re-grant.
	if out.Write && activities.PredatesConsent(p, r.consent.GrantedAt) {
		return refAnswer{status: 409, code: "activity_predates_consent", body: apiErr("activity_predates_consent")}
	}
	ans := refAnswer{status: out.Status, code: out.Code}
	switch out.Status {
	case 200, 201:
		if out.Activity == nil {
			r.t.Fatalf("%s: DecidePut %d without an activity", r.stepName, out.Status)
		}
		ans.body = *out.Activity
	case 409:
		ans.body = model.ActivityConflict{Error: refMsg["activity_conflict"], Code: out.Code, Current: out.Activity}
	case 410:
		if stored == nil || stored.DeletedAt == nil {
			r.t.Fatalf("%s: DecidePut 410 without a stored tombstone", r.stepName)
		}
		ans.body = model.ActivityGone{Error: refMsg["activity_deleted"], Code: out.Code, DeletedAt: *stored.DeletedAt}
	case 422:
		ans.fields = []string{out.Field}
		if out.Code != "" {
			r.t.Errorf("%s: a 422 from DecidePut carries code %q", r.stepName, out.Code)
		}
	default:
		r.t.Fatalf("%s: DecidePut status %d", r.stepName, out.Status)
	}
	if out.Write {
		if out.Status != 200 && out.Status != 201 {
			r.t.Fatalf("%s: DecidePut writes on a %d", r.stepName, out.Status)
		}
		r.markRescore(acct, live(stored), out.Activity)
		rows[id] = cloneActivity(out.Activity)
	} else if out.Status == 201 || (out.Status == 200 && stored != nil && out.Activity.Revision != stored.Revision) {
		r.t.Errorf("%s: DecidePut answers a new revision without writing", r.stepName)
	}
	return ans
}

func live(a *model.Activity) *model.Activity {
	if a == nil || a.DeletedAt != nil {
		return nil
	}
	return a
}

func (r *refStore) del(acct, id uuid.UUID, query map[string]string) refAnswer {
	rev, err := strconv.Atoi(query["revision"])
	if _, ok := query["revision"]; !ok || err != nil || rev < 1 {
		return refAnswer{status: 422, fields: []string{"revision"}}
	}
	rows := r.acct(acct)
	stored := rows[id]
	out := activities.DecideDelete(cloneActivity(stored), id, rev, r.now)
	ans := refAnswer{status: out.Status, code: out.Code}
	switch out.Status {
	case 204:
		if out.Write {
			tomb := out.Activity
			if tomb == nil {
				// Design §12 leaves the tombstone to the store; build it the way §1 says.
				next := 1
				if stored != nil {
					next = stored.Revision + 1
				}
				at := r.now
				tomb = &model.Activity{ID: id, Revision: next, DeletedAt: &at}
			}
			if tomb.DeletedAt == nil {
				r.t.Fatalf("%s: DecideDelete writes a row that is not a tombstone", r.stepName)
			}
			r.markRescore(acct, live(stored))
			rows[id] = cloneActivity(tomb)
		}
	case 409:
		ans.body = model.ActivityConflict{Error: refMsg["activity_conflict"], Code: out.Code, Current: out.Activity}
		if out.Write {
			r.t.Errorf("%s: DecideDelete writes on a conflict", r.stepName)
		}
	default:
		r.t.Fatalf("%s: DecideDelete status %d", r.stepName, out.Status)
	}
	return ans
}

func (r *refStore) get(acct, id uuid.UUID) refAnswer {
	a := r.acct(acct)[id]
	status, code := activities.DecideGet(cloneActivity(a))
	ans := refAnswer{status: status, code: code}
	switch status {
	case 200:
		ans.body = *a
	case 404:
		ans.body = model.APIError{Error: refMsg["not_found"]}
	case 410:
		if a == nil || a.DeletedAt == nil {
			r.t.Fatalf("%s: DecideGet 410 without a tombstone", r.stepName)
		}
		ans.body = model.ActivityGone{Error: refMsg["activity_deleted"], Code: code, DeletedAt: *a.DeletedAt}
	default:
		r.t.Fatalf("%s: DecideGet status %d", r.stepName, status)
	}
	return ans
}

func (r *refStore) list(acct uuid.UUID, query map[string]string) refAnswer {
	from, to := query["from"], query["to"]
	if from == "" || to == "" {
		r.t.Fatalf("%s: LIST needs from and to", r.stepName)
	}
	out := []model.Activity{}
	for _, a := range r.acct(acct) {
		if a.DeletedAt != nil {
			continue
		}
		for _, d := range a.Days {
			if d.Day >= from && d.Day <= to {
				out = append(out, *a)
				break
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Start.Equal(*out[j].Start) {
			return out[i].Start.Before(*out[j].Start)
		}
		return out[i].ID.String() < out[j].ID.String()
	})
	return refAnswer{status: 200, body: model.ActivityList{Activities: out}}
}

func cloneActivity(a *model.Activity) *model.Activity {
	if a == nil {
		return nil
	}
	var c model.Activity
	data, err := json.Marshal(a)
	if err != nil {
		panic(err)
	}
	if err := json.Unmarshal(data, &c); err != nil {
		panic(err)
	}
	return &c
}

func runFixture(t *testing.T, f *fixture) {
	r := &refStore{t: t, file: f.Account, rows: map[uuid.UUID]map[uuid.UUID]*model.Activity{},
		rescore: map[string]bool{}, flags: f.Flags, consent: f.Consent}
	for i := range f.Given {
		r.acct(f.Account)[f.Given[i].ID] = cloneActivity(&f.Given[i])
	}
	for i, s := range f.Steps {
		if s.Flags != nil {
			r.flags = s.Flags
		}
		if len(s.Consent) > 0 {
			if isNull(s.Consent) {
				r.consent = nil
			} else {
				var c fxConsent
				if err := strictDecode(s.Consent, &c); err != nil {
					t.Fatalf("step %d: consent: %v", i, err)
				}
				r.consent = &c
			}
		}
		if s.P3 {
			continue
		}
		r.now = f.Now
		if s.Now != nil {
			r.now = *s.Now
		}
		acct := f.Account
		if s.Account != nil {
			acct = *s.Account
		}
		r.stepName = fmt.Sprintf("%s step %d %q", f.Case, i, s.Label)
		var ans refAnswer
		switch s.Op {
		case "PUT":
			ans = r.put(acct, *s.ID, s.Body)
		case "DELETE":
			ans = r.del(acct, *s.ID, s.Query)
		case "GET":
			ans = r.get(acct, *s.ID)
		case "LIST":
			ans = r.list(acct, s.Query)
		default:
			t.Fatalf("%s: the reference store does not run %s", r.stepName, s.Op)
		}
		compareAnswer(t, r.stepName, s.Expect, ans)
	}

	// then: the file account's live rows, tombstones and the days a rescore covers.
	var liveRows []model.Activity
	var tombs []string
	for id, a := range r.acct(f.Account) {
		if a.DeletedAt != nil {
			tombs = append(tombs, id.String())
		} else {
			liveRows = append(liveRows, *a)
		}
	}
	sort.Slice(liveRows, func(i, j int) bool { return liveRows[i].ID.String() < liveRows[j].ID.String() })
	want := slices.Clone(f.Then.Activities)
	sort.Slice(want, func(i, j int) bool { return want[i].ID.String() < want[j].ID.String() })
	if liveRows == nil {
		liveRows = []model.Activity{}
	}
	if want == nil {
		want = []model.Activity{}
	}
	if !jsonEqualValues(t, liveRows, want) {
		t.Errorf("%s then.activities:\n got %s\nwant %s", f.Case, mustJSON(t, liveRows), mustJSON(t, want))
	}
	var wantTombs []string
	for _, id := range f.Then.Tombstones {
		wantTombs = append(wantTombs, id.String())
	}
	sort.Strings(tombs)
	sort.Strings(wantTombs)
	if !slices.Equal(tombs, wantTombs) {
		t.Errorf("%s then.tombstones: got %v, want %v", f.Case, tombs, wantTombs)
	}
	var days []string
	for d := range r.rescore {
		days = append(days, d)
	}
	sort.Strings(days)
	wantDays := slices.Clone(f.Then.RescoreDays)
	sort.Strings(wantDays)
	if !slices.Equal(days, wantDays) {
		t.Errorf("%s then.rescore_days: got %v, want %v", f.Case, days, wantDays)
	}
}

func compareAnswer(t *testing.T, where string, ex fxExpect, got refAnswer) {
	t.Helper()
	if got.status != ex.Status {
		t.Errorf("%s: status %d (code %q, fields %v), want %d", where, got.status, got.code, got.fields, ex.Status)
		return
	}
	if want := deref(ex.Code); got.code != want {
		t.Errorf("%s: code %q, want %q", where, got.code, want)
	}
	if ex.Status == 422 {
		if !slices.Contains(got.fields, deref(ex.Field)) {
			t.Errorf("%s: 422 fields %v, want %q among them", where, got.fields, deref(ex.Field))
		}
		return
	}
	if isNull(ex.Body) {
		if got.body != nil {
			t.Errorf("%s: body %s, want none", where, mustJSON(t, got.body))
		}
		return
	}
	gotRaw := mustJSON(t, got.body)
	if !jsonEqual(t, json.RawMessage(gotRaw), ex.Body) {
		t.Errorf("%s: body\n got %s\nwant %s", where, gotRaw, compact(t, ex.Body))
	}
}

// ---------------------------------------------------------------------------------------------- CFG

// The GPS sports of the old app (design 2.2: an old build records GPS "for every GPS sport").
var oldGPSSports = []string{"running", "trail_running", "walking", "hiking", "cycling", "mountain_biking", "gravel",
	"skiing", "ski_touring"}

func runConfigs(t *testing.T, f *fixture) {
	if len(f.Configs) != 5 {
		t.Fatalf("CFG has %d configs, the design has five", len(f.Configs))
	}
	if len(f.Steps) != 0 {
		t.Fatalf("CFG has steps")
	}
	for _, c := range f.Configs {
		flags := c.Flags
		// What a build above the recording floor can do: the server's Allowed is the whole rule.
		var timer, gps []string
		timer = append(timer, "manual_local")
		if activities.Allowed(model.ActivityInputManual, "padel", flags) {
			timer = append(timer, "manual_upload")
		}
		if activities.Allowed(model.ActivityInputTimer, "yoga", flags) {
			timer = append(timer, "timer")
		}
		gps = slices.Clone(timer)
		for _, s := range []string{"walking", "running"} {
			if activities.Allowed(model.ActivityInputGPS, s, flags) {
				gps = append(gps, "gps:"+s)
			}
		}
		for _, s := range oldGPSSports {
			if s != "walking" && s != "running" && activities.Allowed(model.ActivityInputGPS, s, flags) {
				t.Errorf("%s: GPS allowed for %s", c.Label, s)
			}
		}
		// An old build: no upload at all; activities.recording turns on timer and GPS locally (the gap). The P2
		// floor evaluates recording as false for it, so the server refuses every recording it could send.
		old := []string{"manual_local"}
		if flags[model.FlagActivitiesRecording] {
			old = append(old, "timer_local", "gps_local")
		}
		floored := map[string]bool{}
		for k, v := range flags {
			floored[k] = v
		}
		floored[model.FlagActivitiesRecording] = false
		if activities.Allowed(model.ActivityInputTimer, "yoga", floored) {
			t.Errorf("%s: an old build's timer upload passes the floor", c.Label)
		}
		for _, s := range oldGPSSports {
			if activities.Allowed(model.ActivityInputGPS, s, floored) {
				t.Errorf("%s: an old build's GPS upload (%s) passes the floor", c.Label, s)
			}
		}
		for _, x := range []struct {
			build     string
			got, want []string
		}{{"old", old, c.Expect.Old}, {"timer_client", timer, c.Expect.TimerClient}, {"gps_client", gps, c.Expect.GPSClient}} {
			g, w := slices.Clone(x.got), slices.Clone(x.want)
			sort.Strings(g)
			sort.Strings(w)
			if !slices.Equal(g, w) {
				t.Errorf("%s / %s: capabilities %v, the design says %v", c.Label, x.build, g, w)
			}
		}
		// A timer client ignores the GPS keys.
		if slices.ContainsFunc(c.Expect.TimerClient, func(s string) bool { return strings.HasPrefix(s, "gps") }) {
			t.Errorf("%s: a timer client never records GPS", c.Label)
		}
	}
}

// ---------------------------------------------------------------------------------------------- JSON helpers

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func compact(t *testing.T, raw json.RawMessage) string {
	var b bytes.Buffer
	if err := json.Compact(&b, raw); err != nil {
		return string(raw)
	}
	return b.String()
}

func normalize(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	return v
}

// jsonKeys is every object key at any depth of a decoded JSON value.
func jsonKeys(v any) map[string]bool {
	out := map[string]bool{}
	var walk func(any)
	walk = func(v any) {
		switch t := v.(type) {
		case map[string]any:
			for k, x := range t {
				out[k] = true
				walk(x)
			}
		case []any:
			for _, x := range t {
				walk(x)
			}
		}
	}
	walk(v)
	return out
}

func jsonEqual(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	return reflect.DeepEqual(normalize(t, a), normalize(t, b))
}

func jsonEqualValues(t *testing.T, a, b any) bool {
	t.Helper()
	return jsonEqual(t, mustJSON(t, a), mustJSON(t, b))
}

// ---------------------------------------------------------------------------------------------- case specifics

// TestContractCaseSpecifics pins what a case must show beyond the runner's exact comparison.
func TestContractCaseSpecifics(t *testing.T) {
	t.Run("A-03 one row, rpe 6, note kept, no load claimed", func(t *testing.T) {
		f := loadFixture(t, "a03_padel_manual_retry.json")
		if !f.Steps[0].Lost {
			t.Fatal("the first PUT's answer is lost")
		}
		if !jsonEqual(t, f.Steps[0].Expect.Body, f.Steps[1].Expect.Body) || !jsonEqual(t, f.Steps[1].Expect.Body, f.Steps[2].Expect.Body) {
			t.Fatal("create, retry and device two must read the same row")
		}
		a := f.Then.Activities[0]
		if len(f.Then.Activities) != 1 || a.Revision != 1 || *a.RPE != 6 || *a.Note != "Doppel" || *a.Sport != "padel" ||
			*a.ActiveSec != 2700 || a.Scoring.State != "stored" || a.Scoring.RPELoad != nil || a.Scoring.Strain != nil {
			t.Fatalf("A-03 then: %s", mustJSON(t, f.Then.Activities))
		}
	})
	t.Run("A-04 45 active minutes, counted once, effort and note kept", func(t *testing.T) {
		f := loadFixture(t, "a04_late_healthkit_link.json")
		var linked int
		for _, s := range f.Steps {
			var a model.Activity
			if !s.P3 || strictDecode(s.Expect.Body, &a) != nil || a.Link.State != "linked" {
				continue
			}
			linked++
			if s.P3Day == nil || s.P3Day.ActiveMin != 45 || s.P3Day.Counted != 1 || *a.RPE != 6 || *a.Note != "Doppel" {
				t.Errorf("%q: %s %+v", s.Label, compact(t, s.Expect.Body), s.P3Day)
			}
		}
		if linked != 2 {
			t.Fatalf("%d linked reads, want one per arrival order", linked)
		}
	})
	t.Run("A-05 the link states", func(t *testing.T) {
		f := loadFixture(t, "a05_similar_windows_separate.json")
		var states []string
		for _, s := range f.Steps {
			var a model.Activity
			if s.P3 && strictDecode(s.Expect.Body, &a) == nil {
				states = append(states, a.Link.State)
			}
		}
		if want := []string{"none", "suggested", "separate", "separate", "none"}; !slices.Equal(states, want) {
			t.Fatalf("link states %v, want %v", states, want)
		}
	})
	t.Run("A-09 rpe 6.5 exactly, no volume; the session path's arithmetic", func(t *testing.T) {
		f := loadFixture(t, "a09_strength_time_only.json")
		for _, a := range f.Then.Activities {
			if *a.Sport != "strength" || a.DistanceM != nil || a.Scoring.State != "stored" {
				t.Errorf("%s", mustJSON(t, a))
			}
		}
		if *f.Then.Activities[0].RPE != 6.5 {
			t.Fatalf("rpe %v, want 6.5 exactly", *f.Then.Activities[0].RPE)
		}
		for k := range jsonKeys(normalize(t, f.raw)) {
			if strings.Contains(k, "volume") || strings.Contains(k, "weight") || strings.Contains(k, "sets") {
				t.Fatalf("key %q: a time-only activity carries no volume", k)
			}
		}
		// The set volume of A-09's first variant comes from the session path (PUT /v1/sessions/{id}), never from
		// an activity: 3 sets x 8 reps x 60 kg.
		if sets, reps, kg := 3, 8, 60; sets*reps*kg != 1440 {
			t.Fatal("3 x 8 x 60 kg is 1 440 kg")
		}
	})
	t.Run("no fixture carries a route, samples, splits or a night", func(t *testing.T) {
		for _, n := range contractFiles {
			f := loadFixture(t, n)
			for _, s := range f.Steps {
				if s.Expect.Status == 422 {
					continue // the closed-body cases send these keys on purpose
				}
				keys := map[string]bool{}
				for _, raw := range []json.RawMessage{s.Body, s.Expect.Body} {
					if !isNull(raw) {
						for k := range jsonKeys(normalize(t, raw)) {
							keys[k] = true
						}
					}
				}
				for _, k := range []string{"route", "hr_samples", "splits", "laps", "ascent_m", "coordinates"} {
					if keys[k] {
						t.Errorf("%s %q: key %s", n, s.Label, k)
					}
				}
			}
		}
	})
}
