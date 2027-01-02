package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/appattest/appattesttest"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
)

func TestAdmitted(t *testing.T) {
	current := &model.Consent{PolicyVersion: "2026-10-20", GrantedAt: time.Now()}
	old := &model.Consent{PolicyVersion: "2026-01-01", GrantedAt: time.Now()}
	off, warn, on := config.ModeOff, config.ModeWarn, config.ModeOn
	for _, c := range []struct {
		name          string
		gate, consent config.Mode
		user          model.User
		code          string // "" = admitted
		header        string // X-RYFT-Gate when admitted in warn mode
	}{
		{"consented, gate off", off, on, model.User{Consent: current}, "", ""},
		{"no consent", off, on, model.User{BetaAccess: true}, model.CodeConsentRequired, ""},
		{"an older policy", off, on, model.User{BetaAccess: true, Consent: old}, model.CodeConsentRequired, ""},
		{"gate on, no access", on, on, model.User{Consent: current}, model.CodeInviteRequired, ""},
		{"gate on, access and consent", on, on, model.User{BetaAccess: true, Consent: current}, "", ""},
		{"gate on, neither: the invite first", on, on, model.User{}, model.CodeInviteRequired, ""},
		{"consent warn: served, flagged", off, warn, model.User{BetaAccess: true}, "", "consent_required"},
		{"both warn: both flagged", warn, warn, model.User{}, "", "invite_required,consent_required"},
		{"gate warn, consent on: still refused", warn, on, model.User{}, model.CodeConsentRequired, ""},
		{"consent off", off, off, model.User{}, "", ""},
	} {
		h := &handler{log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			beta: config.Beta{Gate: c.gate, Consent: c.consent, PrivacyPolicyVersion: "2026-10-20"}}
		rec := httptest.NewRecorder()
		ok := h.admitted(rec, httptest.NewRequest(http.MethodPost, "/v1/sync", nil), c.user)
		var body struct{ Code string }
		_ = json.Unmarshal(rec.Body.Bytes(), &body)
		header := strings.Join(rec.Header().Values("X-RYFT-Gate"), ",")
		if ok != (c.code == "") || body.Code != c.code || (!ok && rec.Code != 403) || (ok && header != c.header) {
			t.Errorf("%s: admitted=%v status=%d code=%q header=%q", c.name, ok, rec.Code, body.Code, header)
		}
	}
}

func TestScreenBetaFields(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name, version, bundle string
		clear                 bool
	}{
		{"at limits", strings.Repeat("é", 32), strings.Repeat("é", 127) + "x", false},
		{"one byte over", strings.Repeat("é", 32) + "x", strings.Repeat("é", 128), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := model.SyncRequest{DeviceID: uuid.New(), AppVersion: &tc.version, OSVersion: &tc.version,
				Samples:  []model.Sample{{Type: model.SampleSteps, Start: now, End: now, SourceBundleID: &tc.bundle}},
				Sleep:    []model.SleepSegment{{Start: now, End: now.Add(time.Hour), Stage: "core", SourceBundleID: &tc.bundle}},
				Workouts: []model.Workout{{ID: uuid.New(), Start: now, End: now.Add(time.Hour), SourceBundleID: &tc.bundle}}}
			if err := validate(&req); err != nil {
				t.Fatal(err)
			}
			ig, reasons := screen(&req, now)
			if ig != (model.SyncIgnored{}) || len(req.Samples) != 1 || len(req.Sleep) != 1 || len(req.Workouts) != 1 {
				t.Fatalf("kept %d/%d/%d, ignored %+v", len(req.Samples), len(req.Sleep), len(req.Workouts), ig)
			}
			wantVersion, wantBundle := &tc.version, &tc.bundle
			var wantReasons map[string]int
			if tc.clear {
				wantVersion, wantBundle = nil, nil
				wantReasons = map[string]int{"version_too_long": 2, "source_bundle_id_too_long": 3}
			}
			if req.AppVersion != wantVersion || req.OSVersion != wantVersion || req.Samples[0].SourceBundleID != wantBundle ||
				req.Sleep[0].SourceBundleID != wantBundle || req.Workouts[0].SourceBundleID != wantBundle {
				t.Error("version or bundle ID did not match the byte-limit rule")
			}
			if !maps.Equal(reasons, wantReasons) || req.Workouts[0].Activity != "other" {
				t.Errorf("reasons %v, want %v, workout activity %q, want other", reasons, wantReasons, req.Workouts[0].Activity)
			}
		})
	}
}

// The units of the Fitness tiles' types are capped (Codex round 3 on #271), so the day routes never meet an oversized
// one stored from now on. Such a sample is dropped and counted unknown_type, never a 422 (RFT-126: the app does not
// retry a 422, one bad record would refuse the whole sync). Other types keep their unit unchecked.
func TestScreenDropsOversizedFitnessUnit(t *testing.T) {
	now := time.Now()
	sample := func(typ, unit string) model.Sample {
		return model.Sample{Type: typ, Start: now, End: now, Value: 40, Unit: unit}
	}
	limit, over := strings.Repeat("u", maxFitnessUnitLen), strings.Repeat("u", maxFitnessUnitLen+1)
	req := model.SyncRequest{DeviceID: uuid.New(), Samples: []model.Sample{
		sample(model.SampleVO2Max, limit), sample(model.SampleVO2Max, over),
		sample(model.SampleHeartRateRecovery, limit), sample(model.SampleHeartRateRecovery, over),
		sample(model.SampleSteps, over)}}
	if err := validate(&req); err != nil {
		t.Fatalf("an oversized unit must not be refused: %v", err)
	}
	ig, _ := screen(&req, now)
	if ig.Samples != (model.IgnoredCounts{UnknownType: 2}) || len(req.Samples) != 3 {
		t.Fatalf("ignored %+v, kept %d samples, want 2 unknown_type and 3 kept", ig.Samples, len(req.Samples))
	}
	for _, s := range req.Samples {
		if s.Type != model.SampleSteps && len(s.Unit) > maxFitnessUnitLen {
			t.Fatalf("a %s sample with a %d-byte unit was kept", s.Type, len(s.Unit))
		}
	}
}

func TestScreen(t *testing.T) {
	now := time.Date(2026, 10, 21, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	req := model.SyncRequest{
		Samples: []model.Sample{{Type: model.SampleSteps, Start: at(-time.Hour), End: at(-time.Hour)},
			{Type: "blood_glucose", Start: at(-time.Hour), End: at(-time.Hour)},
			{Type: model.SampleSteps, Start: at(30 * time.Hour), End: at(30 * time.Hour)},
			{Type: model.SampleSteps, Start: at(-401 * 24 * time.Hour), End: at(-401 * 24 * time.Hour)},
			{Type: model.SampleSteps, Start: at(23 * time.Hour), End: at(23 * time.Hour)},
			{Type: model.SampleBasalEnergy, Start: now, End: now, Unit: "kcal"},
			{Type: model.SampleHeartRateRecovery, Start: now, End: now},
			{Type: model.SampleHeartRateRecovery, Start: now, End: now, WasUserEntered: true},
			{Type: model.SampleBasalEnergy, Start: now, End: now, Source: "ryft-direct-garmin"},
			{Type: model.SampleBodyMass, Start: now, End: now, Value: 70, Unit: "kg", WasUserEntered: true}},
		Sleep: []model.SleepSegment{{Start: at(-8 * time.Hour), End: at(-time.Hour), Stage: "core"},
			{Start: at(-8 * time.Hour), End: at(-time.Hour), Stage: "nap"}},
		Workouts: []model.Workout{{ID: uuid.New(), Start: at(-2 * time.Hour), End: at(-time.Hour)},
			{ID: uuid.New(), Start: at(48 * time.Hour), End: at(49 * time.Hour)}},
	}
	ig, _ := screen(&req, now)
	want := model.SyncIgnored{Samples: model.IgnoredCounts{OutsideWindow: 2, UnknownType: 3},
		Sleep: model.IgnoredCounts{UnknownType: 1}, Workouts: model.IgnoredCounts{OutsideWindow: 1}}
	if ig != want || len(req.Samples) != 5 || len(req.Sleep) != 1 || len(req.Workouts) != 1 {
		t.Fatalf("ignored %+v, kept %d/%d/%d", ig, len(req.Samples), len(req.Sleep), len(req.Workouts))
	}
	if req.Samples[2].Type != model.SampleBasalEnergy || req.Samples[3].Type != model.SampleHeartRateRecovery ||
		req.Samples[4].Type != model.SampleBodyMass || !req.Samples[4].WasUserEntered {
		t.Fatal("valid fitness samples and user-entered body mass should pass screening")
	}
	// D312: the Fitness types' per-sample bounds drop and count, both ends inclusive; validate refuses none of them.
	bounded := model.SyncRequest{DeviceID: uuid.New(), Samples: []model.Sample{
		{Type: model.SampleBasalEnergy, Start: now, End: now, Unit: "kcal", Value: 0},
		{Type: model.SampleBasalEnergy, Start: now, End: now, Unit: "kcal", Value: 5000},
		{Type: model.SampleBasalEnergy, Start: now, End: now, Unit: "kcal", Value: 5000.1},
		{Type: model.SampleBasalEnergy, Start: now, End: now, Unit: "kcal", Value: -0.1},
		{Type: model.SampleHeartRateRecovery, Start: now, End: now, Value: 120},
		{Type: model.SampleHeartRateRecovery, Start: now, End: now, Value: 120.5},
		{Type: model.SampleHeartRateRecovery, Start: now, End: now, Value: -1},
		{Type: model.SampleActiveEnergy, Start: now, End: now, Value: 9000}}}
	if err := validate(&bounded); err != nil {
		t.Fatalf("an implausible Fitness sample must not be refused: %v", err)
	}
	if ig, _ := screen(&bounded, now); ig.Samples != (model.IgnoredCounts{UnknownType: 4}) || len(bounded.Samples) != 4 {
		t.Fatalf("bounds: ignored %+v, kept %d", ig.Samples, len(bounded.Samples))
	}
	for i, want := range []float64{0, 5000, 120, 9000} {
		if bounded.Samples[i].Value != want {
			t.Errorf("kept[%d] = %v, want %v", i, bounded.Samples[i].Value, want)
		}
	}
	// An unknown type no longer fails the sync (it is ignored instead).
	if err := validate(&model.SyncRequest{DeviceID: uuid.New(), Samples: []model.Sample{{Type: "x", Start: now, End: now}}}); err != nil {
		t.Fatalf("validate: %v", err)
	}
}

func TestScreenInvalidRecords(t *testing.T) {
	now := time.Date(2026, 11, 30, 9, 0, 0, 0, time.UTC)
	end := now.Add(time.Hour)
	old := now.Add(-pastWindow - time.Hour)
	reserved := "ryft-direct-garmin"
	longBundle := strings.Repeat("x", 256)
	offset := func(n int) *int { return &n }
	invalid := model.IgnoredCounts{Invalid: 1}
	unknown := model.IgnoredCounts{UnknownType: 1}
	outside := model.IgnoredCounts{OutsideWindow: 1}
	kept := model.IgnoredCounts{}
	check := func(t *testing.T, got, want model.SyncIgnored, reasons map[string]int, reason string, size int) {
		t.Helper()
		wantSize := 0
		if want == (model.SyncIgnored{}) {
			wantSize = 1
		}
		var wantReasons map[string]int
		if reason != "" {
			wantReasons = map[string]int{reason: 1}
		}
		if got != want || !maps.Equal(reasons, wantReasons) || size != wantSize {
			t.Errorf("ignored %+v, reasons %v, kept %d; want %+v, %v, %d", got, reasons, size, want, wantReasons, wantSize)
		}
	}
	for _, tc := range []struct {
		name   string
		sample model.Sample
		want   model.IgnoredCounts
		reason string
	}{
		{"missing start before window and user entered checks", model.Sample{Type: model.SampleSteps, WasUserEntered: true, SourceBundleID: &longBundle}, invalid, "invalid_samples"},
		{"end before start", model.Sample{Type: model.SampleSteps, Start: end, End: now}, invalid, "invalid_samples"},
		{"unknown before missing start", model.Sample{Type: "future_type"}, unknown, ""},
		{"reserved before missing start", model.Sample{Type: model.SampleSteps, Source: reserved}, unknown, ""},
		{"window before plausibility and user entered checks", model.Sample{Type: model.SampleBasalEnergy, Start: old, End: old, Value: -1, WasUserEntered: true}, outside, ""},
		{"point sample", model.Sample{Type: model.SampleSteps, Start: now, End: now}, kept, ""},
		{"body mass lower bound", model.Sample{Type: model.SampleBodyMass, Start: now, End: now, Value: 25, Unit: "kg"}, kept, ""},
		{"body mass upper bound", model.Sample{Type: model.SampleBodyMass, Start: now, End: now, Value: 350, Unit: "kg"}, kept, ""},
		{"body mass below bound", model.Sample{Type: model.SampleBodyMass, Start: now, End: now, Value: 24.9, Unit: "kg"}, invalid, "invalid_samples"},
		{"body mass above bound", model.Sample{Type: model.SampleBodyMass, Start: now, End: now, Value: 350.1, Unit: "kg"}, invalid, "invalid_samples"},
		{"body mass wrong unit", model.Sample{Type: model.SampleBodyMass, Start: now, End: now, Value: 70, Unit: "lb"}, invalid, "invalid_samples"},
	} {
		t.Run("sample/"+tc.name, func(t *testing.T) {
			req := model.SyncRequest{Samples: []model.Sample{tc.sample}}
			ig, reasons := screen(&req, now)
			check(t, ig, model.SyncIgnored{Samples: tc.want}, reasons, tc.reason, len(req.Samples))
		})
	}
	for _, tc := range []struct {
		name   string
		sleep  model.SleepSegment
		want   model.IgnoredCounts
		reason string
	}{
		{"equal times outside window", model.SleepSegment{Stage: "core", Start: old, End: old}, invalid, "invalid_sleep"},
		{"reversed times", model.SleepSegment{Stage: "core", Start: end, End: now}, invalid, "invalid_sleep"},
		{"unknown stage before invalid", model.SleepSegment{Stage: "future_stage"}, unknown, ""},
		{"reserved before invalid", model.SleepSegment{Stage: "core", Source: reserved}, unknown, ""},
	} {
		t.Run("sleep/"+tc.name, func(t *testing.T) {
			req := model.SyncRequest{Sleep: []model.SleepSegment{tc.sleep}}
			ig, reasons := screen(&req, now)
			check(t, ig, model.SyncIgnored{Sleep: tc.want}, reasons, tc.reason, len(req.Sleep))
		})
	}
	id := uuid.New()
	for _, tc := range []struct {
		name    string
		workout model.Workout
		want    model.IgnoredCounts
		reason  string
	}{
		{"missing id", model.Workout{Start: now, End: end}, invalid, "invalid_workouts"},
		{"equal times", model.Workout{ID: id, Start: now, End: now}, invalid, "invalid_workouts"},
		{"reversed times", model.Workout{ID: id, Start: end, End: now}, invalid, "invalid_workouts"},
		// RFT-74 (#284): a reserved source is unknown_type for workouts too, screened before invalid (D326).
		{"reserved source", model.Workout{ID: id, Start: now, End: end, Source: reserved}, unknown, ""},
		{"session source", model.Workout{ID: id, Start: now, End: end, Source: model.SessionSource}, unknown, ""},
		{"reserved source before invalid", model.Workout{ID: id, Start: now, End: now, Source: reserved}, unknown, ""},
		{"offset lower bound", model.Workout{ID: id, Start: now, End: end, TZOffsetSec: offset(-64800)}, kept, ""},
		{"offset upper bound", model.Workout{ID: id, Start: now, End: end, TZOffsetSec: offset(64800)}, kept, ""},
		// An out-of-range offset is optional data: cleared (stored null, as when the app sends none), never a drop (D326).
		{"offset below bound outside the window: dropped, no clear counted", model.Workout{ID: id, Start: old.Add(-time.Hour), End: old, TZOffsetSec: offset(-64801)}, outside, ""},
		{"offset above bound cleared and kept", model.Workout{ID: id, Start: now, End: end, TZOffsetSec: offset(64801)}, kept, "tz_offset_out_of_range"},
		{"invalid record dropped, its offset not counted", model.Workout{ID: id, Start: now, End: now, TZOffsetSec: offset(64801)}, invalid, "invalid_workouts"},
	} {
		t.Run("workout/"+tc.name, func(t *testing.T) {
			req := model.SyncRequest{Workouts: []model.Workout{tc.workout}}
			ig, reasons := screen(&req, now)
			check(t, ig, model.SyncIgnored{Workouts: tc.want}, reasons, tc.reason, len(req.Workouts))
			if len(req.Workouts) == 1 {
				got, sent := req.Workouts[0].TZOffsetSec, tc.workout.TZOffsetSec
				if inRange := sent != nil && *sent >= -64800 && *sent <= 64800; inRange != (got != nil) {
					t.Errorf("offset sent %v, kept %v: want it kept only when in range", sent, got)
				}
			}
		})
	}
}

func TestCountOutcomesInvalid(t *testing.T) {
	labels := map[string]string{"reason": "invalid", "kind": ""}
	want := map[string]float64{"sample": 1, "sleep": 2, "workout": 3}
	before := make(map[string]float64)
	for kind := range want {
		labels["kind"] = kind
		before[kind] = counter(t, "ryft_sync_ignored_total", labels)
	}
	countOutcomes(model.SyncIgnored{Samples: model.IgnoredCounts{Invalid: 1},
		Sleep: model.IgnoredCounts{Invalid: 2}, Workouts: model.IgnoredCounts{Invalid: 3}}, model.SyncDeleted{})
	for kind, n := range want {
		labels["kind"] = kind
		if got := counter(t, "ryft_sync_ignored_total", labels) - before[kind]; got != n {
			t.Errorf("%s counter increased by %v, want %v", kind, got, n)
		}
	}
}

func syncJSON(t *testing.T, req model.SyncRequest) string {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestSyncKeepsGoodRecordsOnMixedPage(t *testing.T) {
	e := newDelEnv(t)
	at := base()
	end := at.Add(time.Hour)
	sample, badSample, sleep, badSleep := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	first, badWorkout, last := uuid.New(), uuid.New(), uuid.New()
	steps := recSample("steps", at, 5, "Watch", &sample)
	brokenSteps := recSample("steps", at, 5, "Watch", &badSample)
	delete(brokenSteps, "start")
	lastWorkout := recWorkout(last, at.Add(3*time.Hour), "Watch")
	delete(lastWorkout, "activity")
	brokenWorkout := recWorkout(badWorkout, at, "Watch")
	brokenWorkout["end"] = at
	out := e.ok(part{
		samples:  []map[string]any{steps, brokenSteps},
		sleep:    []map[string]any{recSleep(at, end, "core", "Watch", &sleep), recSleep(at, at, "core", "Watch", &badSleep)},
		workouts: []map[string]any{recWorkout(first, at, "Watch"), brokenWorkout, lastWorkout},
	})
	wantCounts(t, "accepted", out.Accepted, delCounts{Samples: 1, Sleep: 1, Workouts: 2})
	for kind, counts := range map[string]delIgnored{"sample": out.Ignored.Samples, "sleep": out.Ignored.Sleep, "workout": out.Ignored.Workouts} {
		if counts != (delIgnored{Invalid: 1}) {
			t.Errorf("%s ignored = %+v, want only one invalid", kind, counts)
		}
	}
	if e.hasSample(e.user, sample) != 1 || e.hasSleep(e.user, sleep) != 1 || e.hasWorkout(e.user, first) != 1 || e.hasWorkout(e.user, last) != 1 {
		t.Error("the valid records were not all stored")
	}
	if e.hasSample(e.user, badSample) != 0 || e.hasSleep(e.user, badSleep) != 0 || e.hasWorkout(e.user, badWorkout) != 0 {
		t.Error("an invalid record was stored")
	}
	if e.count(`SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2 AND activity='other'`, e.user.ID, last) != 1 {
		t.Error("the stored workout did not get the default activity")
	}
}

func TestSyncAllInvalidStillAdvancesCursor(t *testing.T) {
	e := newDelEnv(t)
	req := model.SyncRequest{DeviceID: uuid.New(), Cursor: &model.HealthKitCursor{Stream: "steps", Sequence: 7, Value: "old-anchor"}}
	post(t, e.srv, syncJSON(t, req), http.StatusOK)
	at := base()
	req.Cursor.Sequence, req.Cursor.Value = 8, "next-anchor"
	req.Samples = []model.Sample{{Type: model.SampleSteps, End: at}}
	req.Sleep = []model.SleepSegment{{Stage: "core", Start: at, End: at}}
	req.Workouts = []model.Workout{{ID: uuid.New(), Start: at, End: at}}
	var out model.SyncResponse
	if err := json.Unmarshal(post(t, e.srv, syncJSON(t, req), http.StatusOK), &out); err != nil {
		t.Fatal(err)
	}
	invalid := model.IgnoredCounts{Invalid: 1}
	if out.Ignored != (model.SyncIgnored{Samples: invalid, Sleep: invalid, Workouts: invalid}) || out.Accepted != (model.SyncCounts{}) ||
		len(out.Days) != 0 || len(out.Scoring.QueuedDays) != 0 {
		t.Errorf("all-invalid response = %+v", out)
	}
	assertNoSyncRows(t, e)
	var sequence int64
	var cursor string
	if err := e.pool.QueryRow(context.Background(), `SELECT sequence, cursor FROM nutrition.wearable_sync_cursors
		WHERE user_id=$1 AND device_id=$2 AND stream='steps'`, e.user.ID, req.DeviceID).Scan(&sequence, &cursor); err != nil {
		t.Fatal(err)
	}
	if sequence != req.Cursor.Sequence || cursor != req.Cursor.Value {
		t.Errorf("cursor = (%d, %q), want (%d, %q)", sequence, cursor, req.Cursor.Sequence, req.Cursor.Value)
	}
}

// A workout HealthKit replaced (a new UUID, the old one in deleted) whose new copy carries an
// out-of-range tz_offset_sec: the offset is optional, so the copy is stored with it null, the old
// one deleted and the anchor advanced. Dropping it would lose both copies for good (Codex #286).
func TestSyncReplacementWithBadOffsetSurvivesItsDeletion(t *testing.T) {
	e := newDelEnv(t)
	at := base()
	old, replacement := uuid.New(), uuid.New()
	e.ok(part{workouts: []map[string]any{recWorkout(old, at, "Watch")}})
	bad := 64801
	req := model.SyncRequest{DeviceID: uuid.New(), Cursor: &model.HealthKitCursor{Stream: "workouts", Sequence: 2, Value: "after-edit"},
		Workouts: []model.Workout{{ID: replacement, Activity: "running", Start: at, End: at.Add(time.Hour), Source: "Watch", TZOffsetSec: &bad}},
		Deleted:  []model.DeletedRecord{{Kind: "workout", ID: old}}}
	var out model.SyncResponse
	if err := json.Unmarshal(post(t, e.srv, syncJSON(t, req), http.StatusOK), &out); err != nil {
		t.Fatal(err)
	}
	if out.Accepted != (model.SyncCounts{Workouts: 1}) || out.Ignored != (model.SyncIgnored{}) || out.Deleted.Workouts != 1 {
		t.Errorf("response = accepted %+v, ignored %+v, deleted %+v; want the copy stored and the old one deleted", out.Accepted, out.Ignored, out.Deleted)
	}
	if e.hasWorkout(e.user, old) != 0 {
		t.Error("the replaced workout is still stored")
	}
	if n := e.count(`SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2 AND coaching_tz_offset_sec IS NULL`, e.user.ID, replacement); n != 1 {
		t.Errorf("replacement rows with a null offset = %d, want 1", n)
	}
	if n := e.count(`SELECT count(*) FROM nutrition.wearable_sync_cursors WHERE user_id=$1 AND device_id=$2 AND stream='workouts'
		AND sequence=2 AND cursor='after-edit'`, e.user.ID, req.DeviceID); n != 1 {
		t.Errorf("cursors advanced = %d, want 1", n)
	}
	lines := checkSyncLog(t, e.buf.String(), syncTexts, append(append([]float64(nil), syncNumbers...), float64(bad)))
	if w := lines["sync records invalid"]; len(w) != 1 || w[0]["tz_offset_out_of_range"] != 1.0 {
		t.Errorf("want one warning counting the cleared offset, got %v", w)
	}
}

// A body-mass reading the account may not sync (no pilot, no Fitness consent) is dropped by the gate
// before screening: counted unknown_type like any gated sample, and the per-account log says nothing
// about it, not even that it was out of range. An admitted account's out-of-range reading is counted
// invalid under the generic per-kind key only (Codex #286).
func TestSyncOutOfRangeBodyMassLogsNothingWeightSpecific(t *testing.T) {
	e := newDelEnv(t)
	pilot := grantNutritionPilot(t, e, e.newUser())
	if _, _, err := e.st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagNutrition, Enabled: true,
		AllowUserIDs: []uuid.UUID{pilot.ID}}); err != nil {
		t.Fatal(err)
	}
	at := base()
	body := func() string {
		return syncJSON(t, model.SyncRequest{DeviceID: uuid.New(), Samples: []model.Sample{
			{Type: model.SampleBodyMass, Start: at, End: at, Value: 612.4, Unit: "kg", Source: "Scale"}}})
	}
	for _, tc := range []struct {
		name    string
		user    model.User
		ignored model.IgnoredCounts
		warn    map[string]any
	}{
		{"not admitted", e.user, model.IgnoredCounts{UnknownType: 1}, nil},
		{"pilot", pilot, model.IgnoredCounts{Invalid: 1}, map[string]any{"invalid_samples": 1.0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv, buf := syncServer(t, e.st, e.pool, tc.user)
			var out model.SyncResponse
			if err := json.Unmarshal(post(t, srv, body(), http.StatusOK), &out); err != nil {
				t.Fatal(err)
			}
			if out.Ignored.Samples != tc.ignored || out.Accepted.Samples != 0 {
				t.Errorf("ignored %+v, accepted %d; want %+v, 0", out.Ignored.Samples, out.Accepted.Samples, tc.ignored)
			}
			if strings.Contains(buf.String(), "body_mass") || strings.Contains(buf.String(), "weight") {
				t.Errorf("the log names body mass:\n%s", buf)
			}
			lines := checkSyncLog(t, buf.String(), append(append([]string(nil), syncTexts...), "Scale"), syncNumbers)
			warnings := lines["sync records invalid"]
			if tc.warn == nil {
				if len(warnings) != 0 {
					t.Errorf("a gated sample was logged: %v", warnings)
				}
				return
			}
			if len(warnings) != 1 {
				t.Fatalf("want one warning, got %v", warnings)
			}
			for k, v := range tc.warn {
				if warnings[0][k] != v {
					t.Errorf("%s = %v, want %v", k, warnings[0][k], v)
				}
			}
		})
	}
}

func TestSyncStoresRecordsWithOverlongVersions(t *testing.T) {
	e := newDelEnv(t)
	at := base()
	long := strings.Repeat("é", 32) + "x"
	id := uuid.New()
	req := model.SyncRequest{DeviceID: uuid.New(), AppVersion: &long, OSVersion: &long,
		Samples: []model.Sample{{ID: &id, Type: model.SampleSteps, Start: at, End: at, Value: 5, Unit: "count", Source: "Watch"}}}
	var out model.SyncResponse
	if err := json.Unmarshal(post(t, e.srv, syncJSON(t, req), http.StatusOK), &out); err != nil {
		t.Fatal(err)
	}
	if out.Accepted != (model.SyncCounts{Samples: 1}) || out.Ignored != (model.SyncIgnored{}) || e.hasSample(e.user, id) != 1 {
		t.Errorf("the sample should be stored and nothing ignored: %+v", out)
	}
	if n := e.count(`SELECT count(*) FROM devices WHERE user_id=$1 AND id=$2 AND app_version IS NULL AND os_version IS NULL`,
		e.user.ID, req.DeviceID); n != 1 {
		t.Errorf("device rows with null versions = %d, want 1", n)
	}
}

func TestSyncEnvelopeRefusalsStoreNothing(t *testing.T) {
	e := newDelEnv(t)
	at := base()
	for _, tc := range []struct {
		name, message string
		breakEnvelope func(*model.SyncRequest)
	}{
		{"missing device", "device_id is required", func(r *model.SyncRequest) { r.DeviceID = uuid.Nil }},
		{"bad cursor", "invalid HealthKit cursor", func(r *model.SyncRequest) { r.Cursor.Sequence = -1 }},
		{"too many samples", fmt.Sprintf("samples: at most %d entries per request", model.MaxSamples),
			func(r *model.SyncRequest) { r.Samples = make([]model.Sample, model.MaxSamples+1) }},
		{"too many sleep segments", fmt.Sprintf("sleep: at most %d entries per request", model.MaxSleep),
			func(r *model.SyncRequest) { r.Sleep = make([]model.SleepSegment, model.MaxSleep+1) }},
		{"too many workouts", fmt.Sprintf("workouts: at most %d entries per request", model.MaxWorkouts),
			func(r *model.SyncRequest) { r.Workouts = make([]model.Workout, model.MaxWorkouts+1) }},
		{"too many deletions", fmt.Sprintf("deleted: at most %d entries per request", model.MaxDeleted),
			func(r *model.SyncRequest) { r.Deleted = make([]model.DeletedRecord, model.MaxDeleted+1) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := model.SyncRequest{DeviceID: uuid.New(), Cursor: &model.HealthKitCursor{Stream: "steps", Value: "anchor"},
				Samples: []model.Sample{{Type: model.SampleSteps, Start: at, End: at, Value: 5, Unit: "count", Source: "Watch"}}}
			tc.breakEnvelope(&req)
			if err := validate(&req); err == nil || err.Error() != tc.message {
				t.Errorf("validate returned %v, want %q", err, tc.message)
			}
			var out struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(post(t, e.srv, syncJSON(t, req), http.StatusUnprocessableEntity), &out); err != nil {
				t.Fatal(err)
			}
			if out.Error != tc.message {
				t.Errorf("error = %q, want %q", out.Error, tc.message)
			}
			assertNoSyncRows(t, e)
			for _, table := range []string{"devices", "nutrition.wearable_sync_cursors"} {
				if n := e.count(`SELECT count(*) FROM `+table+` WHERE user_id=$1`, e.user.ID); n != 0 {
					t.Errorf("%s has %d rows, want 0", table, n)
				}
			}
		})
	}
}

func assertNoSyncRows(t *testing.T, e *delEnv) {
	t.Helper()
	for _, table := range []string{"samples", "sleep_segments", "workouts", "score_queue"} {
		if n := e.count(`SELECT count(*) FROM `+table+` WHERE user_id=$1`, e.user.ID); n != 0 {
			t.Errorf("%s has %d rows, want 0", table, n)
		}
	}
}

// F1: without PRIVACY_POLICY_VERSION ingest exits 1 before it connects to
// anything. The database is a closed port: were the check behind db.Open, the
// start-up retries would outlast the timeout. The child gets only this
// environment, so nothing from the developer's shell reaches config.Load or
// LoadAuth; the version is unset, as in a pod without it.
func TestMainRefusesMissingPolicyBeforeConnecting(t *testing.T) {
	if os.Getenv("RYFT_TEST_MAIN") == "1" {
		main()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainRefusesMissingPolicyBeforeConnecting$")
	cmd.Env = []string{"RYFT_TEST_MAIN=1", "DATABASE_URL=postgres://ingest@127.0.0.1:1/ryft",
		"AUTH_MODE=apikey", "API_KEY=0123456789abcdef", "ALLOW_INSECURE_APIKEY_AUTH=true",
		"PUBSUB_EMULATOR_HOST=127.0.0.1:1", "ALLOW_INSECURE_PUSH=true"} // compose's local Pub/Sub, never reached
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(out), `"msg":"beta config"`) ||
		!strings.Contains(string(out), "PRIVACY_POLICY_VERSION is required: ") {
		t.Fatalf("want exit 1 with the beta config error, got %v:\n%s", err, out)
	}
}

// App Attest's start refusals (D247): warn or on without the ring, and a malformed ring, stop ingest
// before it connects, and the error holds no key material; a good ring starts with one "app attest"
// line of the mode, whether a ring is set and the exempt count, never a key or an account.
func TestMainAppAttestConfig(t *testing.T) {
	if os.Getenv("RYFT_TEST_MAIN") == "1" {
		main()
		return
	}
	good := appattesttest.RingLine(11, 0x1d)
	key := good[strings.IndexByte(good, ':')+1:]
	exempt := uuid.NewString()
	run := func(wait time.Duration, env ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestMainAppAttestConfig$")
		cmd.Env = append([]string{"RYFT_TEST_MAIN=1", "DATABASE_URL=postgres://ingest@127.0.0.1:1/ryft", "PORT=1", "METRICS_PORT=1",
			"AUTH_MODE=apikey", "API_KEY=0123456789abcdef", "ALLOW_INSECURE_APIKEY_AUTH=true", "PRIVACY_POLICY_VERSION=2026-10-26",
			"PUBSUB_EMULATOR_HOST=127.0.0.1:1", "ALLOW_INSECURE_PUSH=true"}, env...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	for _, env := range [][]string{
		{"APP_ATTEST=warn"},
		{"APP_ATTEST=on"},
		{"APP_ATTEST=off", "APP_ATTEST_TOKEN_KEYS=" + good[:30]},
	} {
		out, err := run(10*time.Second, env...)
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(out, `"msg":"app attest config"`) {
			t.Fatalf("%v: want exit 1 with the app attest config error, got %v:\n%s", env, err, out)
		}
		if strings.Contains(out, `"msg":"listening"`) || strings.Contains(out, key[:12]) {
			t.Errorf("%v: listened or printed key material:\n%s", env, out)
		}
	}
	out, _ := run(3*time.Second, "APP_ATTEST=warn", "APP_ATTEST_TOKEN_KEYS="+good, "APP_ATTEST_EXEMPT_USERS="+exempt)
	said := false
	for _, line := range strings.Split(out, "\n") {
		said = said || (strings.Contains(line, `"msg":"app attest"`) && strings.Contains(line, `"mode":"warn"`) &&
			strings.Contains(line, `"ring":true`) && strings.Contains(line, `"exempt":1`))
	}
	if !said || strings.Contains(out, key[:12]) || strings.Contains(out, exempt) {
		t.Fatalf("want one app attest line without the key or the account:\n%s", out)
	}
}

// A workout's end date is touched too (Codex round 1 on #271, finding 8): active time counts the workout clipped to
// each local date it overlaps. A 25-hour ride from 23:00 ends two dates later, past start + 24 h. In Berlin, so the
// dates are local ones.
func TestTouchedDaysIncludeAWorkoutsEndDate(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 11, 26, 23, 0, 0, 0, loc)
	req := model.SyncRequest{Workouts: []model.Workout{{ID: uuid.New(), Activity: "cycling", Start: start,
		End: start.Add(25*time.Hour + 30*time.Minute), Source: "W"}}}
	got := touchedDays(&req, loc)
	want := []string{"2026-11-26", "2026-11-27", "2026-11-28"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("touchedDays = %v, want %v (start, the day after for the sleep need, and the end date)", got, want)
	}
}

// A workout that covers a whole local day touches that day even when start, start + 24 h and the end all miss it
// (Codex round 2 on #271, finding 3): Europe/Berlin springs forward on 2026-03-29, a 23-hour day, so a workout from
// 23:30 on the 28th to 01:00 on the 30th has start + 24 h on the 30th and no touched date on the 29th. The dates it
// overlaps come from model.LocalDatesOverlapping.
func TestTouchedDaysIncludeEveryDateAWorkoutOverlaps(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		start, end time.Time
		want       []string
	}{
		{"covering the 23-hour day", time.Date(2026, 3, 28, 23, 30, 0, 0, loc), time.Date(2026, 3, 30, 1, 0, 0, 0, loc),
			[]string{"2026-03-28", "2026-03-29", "2026-03-30"}},
		{"covering the 25-hour day", time.Date(2026, 10, 24, 23, 30, 0, 0, loc), time.Date(2026, 10, 26, 0, 30, 0, 0, loc),
			[]string{"2026-10-24", "2026-10-25", "2026-10-26"}},
		{"ending at midnight adds no date of its own; the day after for the sleep need stays",
			time.Date(2026, 3, 28, 22, 0, 0, 0, loc), time.Date(2026, 3, 29, 0, 0, 0, 0, loc), []string{"2026-03-28", "2026-03-29"}},
	}
	for _, c := range cases {
		req := model.SyncRequest{Workouts: []model.Workout{{ID: uuid.New(), Activity: "hiking", Start: c.start, End: c.end, Source: "W"}}}
		if got := touchedDays(&req, loc); strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: touchedDays = %v, want %v", c.name, got, c.want)
		}
	}
}

// The upload side of touchedDays: a night HRV sample queues its own day and the next (model.SampleSpillsToNextDay),
// a heart-rate sample only its own day, a sleep segment only the day it ends on. Europe/Berlin on 2026-11-12, no
// clock change. Contract: docs/API.md, POST /v1/sync (the days a page rescores).
func TestTouchedDaysOfSamplesAndSleep(t *testing.T) {
	loc, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 12, 3, 0, 0, 0, loc)
	hrv := model.Sample{Type: model.SampleHRVSDNN, Start: at, End: at, Value: 48, Unit: "ms", Source: "W"}
	hr := model.Sample{Type: model.SampleHeartRate, Start: at, End: at, Value: 52, Unit: "count/min", Source: "W"}
	sleep := model.SleepSegment{Start: time.Date(2026, 11, 11, 23, 0, 0, 0, loc), End: at.Add(4 * time.Hour),
		Stage: "core", Source: "W"}
	if !model.SampleSpillsToNextDay(hrv.Type) || model.SampleSpillsToNextDay(hr.Type) {
		t.Fatal("the test's sample types no longer match model.SampleSpillsToNextDay")
	}
	cases := []struct {
		name string
		req  model.SyncRequest
		want []string
	}{
		{"hrv_sdnn at 03:00 spills to the next day", model.SyncRequest{Samples: []model.Sample{hrv}},
			[]string{"2026-11-12", "2026-11-13"}},
		{"heart_rate stays on its own day", model.SyncRequest{Samples: []model.Sample{hr}}, []string{"2026-11-12"}},
		{"a sleep segment 23:00-07:00 touches only its end day", model.SyncRequest{Sleep: []model.SleepSegment{sleep}},
			[]string{"2026-11-12"}},
	}
	for _, c := range cases {
		if got := touchedDays(&c.req, loc); strings.Join(got, ",") != strings.Join(c.want, ",") {
			t.Errorf("%s: touchedDays = %v, want %v", c.name, got, c.want)
		}
	}
}
