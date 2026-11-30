package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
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

func TestValidateBetaFields(t *testing.T) {
	long := func(n int) *string { s := strings.Repeat("x", n); return &s }
	now := time.Now()
	base := func() model.SyncRequest {
		return model.SyncRequest{DeviceID: uuid.New(), AppVersion: long(64), OSVersion: long(64),
			Samples:  []model.Sample{{Type: model.SampleSteps, Start: now, End: now, SourceBundleID: long(255)}},
			Sleep:    []model.SleepSegment{{Start: now, End: now.Add(time.Hour), Stage: "core", SourceBundleID: long(255)}},
			Workouts: []model.Workout{{ID: uuid.New(), Start: now, End: now.Add(time.Hour), SourceBundleID: long(255)}}}
	}
	ok := base()
	if err := validate(&ok); err != nil {
		t.Fatalf("at the limits: %v", err)
	}
	for name, breakIt := range map[string]func(*model.SyncRequest){
		"app_version": func(r *model.SyncRequest) { r.AppVersion = long(65) },
		"os_version":  func(r *model.SyncRequest) { r.OSVersion = long(65) },
		"sample":      func(r *model.SyncRequest) { r.Samples[0].SourceBundleID = long(256) },
		"sleep":       func(r *model.SyncRequest) { r.Sleep[0].SourceBundleID = long(256) },
		"workout":     func(r *model.SyncRequest) { r.Workouts[0].SourceBundleID = long(256) },
	} {
		r := base()
		breakIt(&r)
		if err := validate(&r); err == nil {
			t.Errorf("%s too long must be refused", name)
		}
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
	ig := screen(&req, now)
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
			{Type: model.SampleBodyMass, Start: now, End: now, WasUserEntered: true}},
		Sleep: []model.SleepSegment{{Start: at(-8 * time.Hour), End: at(-time.Hour), Stage: "core"},
			{Start: at(-8 * time.Hour), End: at(-time.Hour), Stage: "nap"}},
		Workouts: []model.Workout{{ID: uuid.New(), Start: at(-2 * time.Hour), End: at(-time.Hour)},
			{ID: uuid.New(), Start: at(48 * time.Hour), End: at(49 * time.Hour)}},
	}
	ig := screen(&req, now)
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
	if ig := screen(&bounded, now); ig.Samples != (model.IgnoredCounts{UnknownType: 4}) || len(bounded.Samples) != 4 {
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
