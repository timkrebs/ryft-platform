package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
)

const profilePath = "/v1/me"

func newProfileRig(t *testing.T, now time.Time, names func(string) bool) *nutritionRig {
	t.Helper()
	return newNutritionRig(t, func(h *handler) {
		h.cache = newInsightCache()
		h.beta.Consent = config.ModeOff
		h.profileClock = func() time.Time { return now }
		h.profilePolicyNames = names
	})
}

func profileResponse(t *testing.T, rig *nutritionRig, user uuid.UUID, method, body string, want int) map[string]any {
	t.Helper()
	resp := rig.do(user, method, profilePath, body)
	if resp.Code != want {
		t.Fatalf("%s %s: got %d, want %d: %s", method, profilePath, resp.Code, want, resp.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func assertProfileFields(t *testing.T, got, want map[string]any) {
	t.Helper()
	for key, value := range want {
		if actual, ok := got[key]; !ok || actual != value {
			t.Errorf("%s: got %v (present=%v), want %v", key, actual, ok, value)
		}
	}
}

func assertProfileWeight(t *testing.T, got map[string]any, kg float64, source string, at time.Time) {
	t.Helper()
	want := map[string]any{"weight_kg": nil, "weight_source": nil, "weight_measured_at": nil}
	if source != "" {
		want["weight_kg"], want["weight_source"], want["weight_measured_at"] = kg, source, at.UTC().Format(time.RFC3339Nano)
	}
	assertProfileFields(t, got, want)
}

func TestProfilePatchValidation(t *testing.T) {
	h := &handler{beta: config.Beta{Consent: config.ModeOff, PrivacyPolicyVersion: nutritionPolicy}}
	user := model.User{Consent: &model.Consent{PolicyVersion: nutritionPolicy}}
	for _, tt := range []struct {
		name, body string
		status     int
	}{
		{"unknown goal", `{"goal":"x"}`, 422},
		{"unknown sex", `{"sex":"other"}`, 422},
		{"low weight", `{"weight_kg":24.9}`, 422},
		{"high weight", `{"weight_kg":350.1}`, 422},
		{"weight string", `{"weight_kg":"64"}`, 400},
		{"weight overflow", `{"weight_kg":1e400}`, 400},
		{"sex number", `{"sex":1}`, 400},
		{"goal object", `{"goal":{}}`, 400},
		{"goal number", `{"goal":5}`, 400},
		{"read-only source", `{"weight_source":"manual"}`, 400},
		{"read-only time", `{"weight_measured_at":null}`, 400},
		{"sex requires consent", `{"sex":"female"}`, 403},
		{"weight requires consent", `{"weight_kg":64.5}`, 403},
		{"set sex, clear weight", `{"sex":"female","weight_kg":null}`, 403},
		{"clear sex, set weight", `{"sex":null,"weight_kg":64.5}`, 403},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPatch, profilePath, strings.NewReader(tt.body))
			resp := httptest.NewRecorder()
			h.patchMe(resp, r.WithContext(auth.WithUser(r.Context(), user)))
			if resp.Code != tt.status {
				t.Fatalf("got %d, want %d: %s", resp.Code, tt.status, resp.Body)
			}
			if tt.status == 403 && errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
				t.Errorf("expected consent_required: %s", resp.Body)
			}
		})
	}
}

func TestProfileErrKeepsNoValue(t *testing.T) {
	pg := &pgconn.PgError{Code: "23514", ConstraintName: "users_weight_manual_kg_check",
		Message: "new row violates check constraint", Detail: "Failing row contains (test-account-id, 64.5, female, sleep_recovery)."}
	got := profileErr(fmt.Errorf("update: %w", pg)).Error()
	if !strings.Contains(got, "23514") || !strings.Contains(got, "users_weight_manual_kg_check") {
		t.Errorf("lost the diagnosis: %s", got)
	}
	for _, leak := range []string{"test-account-id", "64.5", "female", "sleep_recovery", "Failing row"} {
		if strings.Contains(got, leak) {
			t.Errorf("logs %q: %s", leak, got)
		}
	}
}

func TestProfileGoalAndDefaultConsent(t *testing.T) {
	rig := newProfileRig(t, time.Now(), nil)
	newUser, consented := rig.account(true), rig.account()
	got := profileResponse(t, rig, newUser, http.MethodGet, "", 200)
	assertProfileFields(t, got, map[string]any{"goal": nil, "sex": nil})
	assertProfileWeight(t, got, 0, "", time.Time{})
	for _, tt := range []struct {
		body string
		goal any
	}{
		{`{"goal":"strength"}`, "strength"},
		{`{"tz":"UTC"}`, "strength"},
		{`{"goal":null}`, nil},
	} {
		got = profileResponse(t, rig, newUser, http.MethodPatch, tt.body, 200)
		assertProfileFields(t, got, map[string]any{"goal": tt.goal})
	}
	for _, body := range []string{
		`{"sex":"female"}`, `{"weight_kg":64.5}`, `{"sex":"female","weight_kg":null}`,
		`{"goal":"strength","sex":"female","tz":"UTC"}`,
	} {
		got = profileResponse(t, rig, consented, http.MethodPatch, body, 403)
		assertProfileFields(t, got, map[string]any{"code": model.CodeConsentRequired})
	}
	// A clear removes data, so it needs no consent (D316).
	for _, body := range []string{`{"sex":null}`, `{"weight_kg":null}`, `{"sex":null,"weight_kg":null}`} {
		got = profileResponse(t, rig, consented, http.MethodPatch, body, 200)
		assertProfileFields(t, got, map[string]any{"sex": nil})
		assertProfileWeight(t, got, 0, "", time.Time{})
	}
	got = profileResponse(t, rig, consented, http.MethodGet, "", 200)
	assertProfileFields(t, got, map[string]any{"goal": nil, "tz": "Europe/Berlin"})
}

func TestProfileBodyPatch(t *testing.T) {
	now := time.Date(2026, 11, 27, 9, 15, 3, 567000000, time.FixedZone("CET", 3600))
	rig := newProfileRig(t, now, func(version string) bool { return version == nutritionPolicy })
	user := rig.account()
	got := profileResponse(t, rig, user, http.MethodPatch, `{"sex":"female","weight_kg":64.5}`, 200)
	assertProfileFields(t, got, map[string]any{"sex": "female"})
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now.Truncate(time.Second))
	got = profileResponse(t, rig, user, http.MethodPatch, `{"sex":null}`, 200)
	assertProfileFields(t, got, map[string]any{"sex": nil})
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now.Truncate(time.Second))
	got = profileResponse(t, rig, user, http.MethodPatch, `{"weight_kg":64.45}`, 200)
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now.Truncate(time.Second))
}

// After the consent is withdrawn, a clear of sex or weight_kg still passes and erases the
// stored value; a set, alone or with a clear, is refused and changes nothing (D316).
func TestProfileClearWithoutConsent(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	rig := newProfileRig(t, now, func(version string) bool { return version == nutritionPolicy })
	user := rig.account()
	stored := func() (sex *string, kg *float64, at *time.Time) {
		t.Helper()
		if err := rig.pool.QueryRow(ctx, `SELECT sex, weight_manual_kg::float8, weight_manual_at FROM users WHERE id=$1`,
			user).Scan(&sex, &kg, &at); err != nil {
			t.Fatal(err)
		}
		return sex, kg, at
	}
	profileResponse(t, rig, user, http.MethodPatch, `{"sex":"female","weight_kg":64.5}`, 200)
	if err := rig.st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}

	for _, body := range []string{
		`{"sex":"male"}`, `{"weight_kg":70}`,
		`{"sex":null,"weight_kg":70}`, `{"sex":"male","weight_kg":null}`,
		`{"goal":"strength","sex":null,"weight_kg":70,"tz":"UTC"}`,
	} {
		got := profileResponse(t, rig, user, http.MethodPatch, body, 403)
		assertProfileFields(t, got, map[string]any{"code": model.CodeConsentRequired})
	}
	got := profileResponse(t, rig, user, http.MethodGet, "", 200)
	assertProfileFields(t, got, map[string]any{"goal": nil, "sex": "female", "tz": "Europe/Berlin"})
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now)

	got = profileResponse(t, rig, user, http.MethodPatch, `{"sex":null}`, 200)
	assertProfileFields(t, got, map[string]any{"sex": nil})
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now)
	if sex, kg, _ := stored(); sex != nil || kg == nil || *kg != 64.5 {
		t.Fatalf("after clearing sex: sex=%v kg=%v", sex, kg)
	}
	got = profileResponse(t, rig, user, http.MethodPatch, `{"weight_kg":null,"goal":"strength"}`, 200)
	assertProfileFields(t, got, map[string]any{"sex": nil, "goal": "strength"})
	assertProfileWeight(t, got, 0, "", time.Time{})
	if sex, kg, at := stored(); sex != nil || kg != nil || at != nil {
		t.Fatalf("after clearing weight: sex=%v kg=%v at=%v", sex, kg, at)
	}
}

// The real list (names nil is model.NamesProfileBody): a consent to 2026-11-28 may set sex
// and weight_kg, one to 2026-11-26 may not, and a clear needs neither (D315, D316).
func TestProfilePolicy20261128(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	rig := newProfileRig(t, now, nil)
	consentTo := func(policy string) uuid.UUID {
		t.Helper()
		user := rig.account(true)
		if err := rig.st.GrantConsent(ctx, user, policy, nil); err != nil {
			t.Fatal(err)
		}
		return user
	}
	named, older := consentTo("2026-11-28"), consentTo("2026-11-26")

	got := profileResponse(t, rig, named, http.MethodPatch, `{"sex":"female","weight_kg":64.5}`, 200)
	assertProfileFields(t, got, map[string]any{"sex": "female"})
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now)
	got = profileResponse(t, rig, named, http.MethodPatch, `{"sex":null,"weight_kg":null}`, 200)
	assertProfileFields(t, got, map[string]any{"sex": nil})
	assertProfileWeight(t, got, 0, "", time.Time{})

	for _, body := range []string{`{"sex":"female"}`, `{"weight_kg":64.5}`} {
		got = profileResponse(t, rig, older, http.MethodPatch, body, 403)
		assertProfileFields(t, got, map[string]any{"code": model.CodeConsentRequired})
	}
	for _, body := range []string{`{"sex":null}`, `{"weight_kg":null}`} {
		got = profileResponse(t, rig, older, http.MethodPatch, body, 200)
		assertProfileFields(t, got, map[string]any{"sex": nil})
	}
}

func TestProfileHealthKitWeight(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Add(-2 * time.Hour).UTC().Truncate(time.Second)
	rig := newProfileRig(t, now, func(version string) bool { return version == nutritionPolicy })
	user, other := rig.account(), rig.account()
	flag := func(enabled bool) {
		t.Helper()
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagSyncFitnessTypes, Enabled: enabled, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(owner uuid.UUID, at time.Time, kg float64) uuid.UUID {
		t.Helper()
		id := uuid.New()
		if _, err := rig.st.UpsertSamples(ctx, owner, []model.Sample{{ID: &id, Type: model.SampleBodyMass,
			Start: at, End: at, Value: kg, Unit: "kg", Source: "Scale"}}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	remove := func(id uuid.UUID) {
		t.Helper()
		if _, err := rig.st.ApplySync(ctx, user, store.Apply{Loc: time.UTC, Deleted: []model.DeletedRecord{{Kind: model.DeletedSample, ID: id}}}); err != nil {
			t.Fatal(err)
		}
	}
	get := func() map[string]any {
		t.Helper()
		return profileResponse(t, rig, user, http.MethodGet, "", 200)
	}
	got := profileResponse(t, rig, user, http.MethodPatch, `{"weight_kg":64.5}`, 200)
	assertProfileWeight(t, got, 64.5, model.WeightSourceManual, now)
	insert(other, now.Add(90*time.Minute), 94)
	insert(user, now.Add(3*time.Hour), 90) // future measurement
	if _, err := rig.pool.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source, origin, vendor, record_id)
		VALUES ($1, 'body_mass', $2, $2, 88, 'kg', 'ryft-direct-garmin', 'direct', 'garmin', 'sample:profile-test')`, user, now.Add(80*time.Minute)); err != nil {
		t.Fatal(err)
	}
	flag(true)
	assertProfileWeight(t, get(), 64.5, model.WeightSourceManual, now)
	older, newer := now.Add(15*time.Minute), now.Add(45*time.Minute)
	olderID, newerID := insert(user, older, 70.24), insert(user, newer, 78.25)
	assertProfileWeight(t, get(), 78.3, model.WeightSourceHealthKit, newer)
	flag(false)
	assertProfileWeight(t, get(), 64.5, model.WeightSourceManual, now)
	flag(true)
	if err := rig.st.GrantConsent(ctx, user, "unlisted-version", nil); err != nil {
		t.Fatal(err)
	}
	assertProfileWeight(t, get(), 64.5, model.WeightSourceManual, now)
	if err := rig.st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := rig.st.GrantConsent(ctx, user, nutritionPolicy, nil); err != nil {
		t.Fatal(err)
	}
	remove(newerID)
	assertProfileWeight(t, get(), 70.2, model.WeightSourceHealthKit, older)
	remove(olderID)
	assertProfileWeight(t, get(), 64.5, model.WeightSourceManual, now)
	olderID = insert(user, now.Add(-time.Hour), 70.24)
	assertProfileWeight(t, get(), 64.5, model.WeightSourceManual, now)
	got = profileResponse(t, rig, user, http.MethodPatch, `{"weight_kg":null}`, 200)
	assertProfileWeight(t, got, 70.2, model.WeightSourceHealthKit, now.Add(-time.Hour))
	remove(olderID)
	assertProfileWeight(t, get(), 0, "", time.Time{})
}

func TestProfileWriteRefusesWithdrawnConsent(t *testing.T) {
	var rig *nutritionRig
	var user uuid.UUID
	checked := false
	// Withdraw on the first policy check, just after the handler has received
	// the previously active version. Its check still admits the patch.
	rig = newProfileRig(t, time.Now(), func(version string) bool {
		if !checked {
			checked = true
			if err := rig.st.RevokeConsent(context.Background(), user); err != nil {
				t.Fatal(err)
			}
		}
		return version == nutritionPolicy
	})
	user = rig.account()
	got := profileResponse(t, rig, user, http.MethodPatch, `{"goal_detail":"strength","sex":"female","weight_kg":64.5,"tz":"UTC"}`, 403)
	assertProfileFields(t, got, map[string]any{"code": model.CodeConsentRequired})
	got = profileResponse(t, rig, user, http.MethodGet, "", 200)
	assertProfileFields(t, got, map[string]any{"goal": nil, "goal_detail": nil, "sex": nil, "tz": "Europe/Berlin"})
	assertProfileWeight(t, got, 0, "", time.Time{})
}

func goalDetailRefusals() []struct {
	name, body, message string
	status              int
} {
	return []struct {
		name, body, message string
		status              int
	}{
		{"case", `{"goal_detail":"Event","tz":"UTC"}`, "invalid goal_detail", 422},
		{"unknown", `{"goal_detail":"marathon","tz":"UTC"}`, "invalid goal_detail", 422},
		{"empty", `{"goal_detail":"","tz":"UTC"}`, "invalid goal_detail", 422},
		{"NUL", `{"goal_detail":"event\u0000","tz":"UTC"}`, "invalid goal_detail", 422},
		{"number", `{"goal_detail":5,"tz":"UTC"}`, "bad json: invalid profile field value", 400},
		{"object", `{"goal_detail":{},"tz":"UTC"}`, "bad json: invalid profile field value", 400},
		{"mismatch", `{"goal":"health","goal_detail":"event","tz":"UTC"}`, "goal does not match goal_detail", 422},
		{"null goal", `{"goal":null,"goal_detail":"event","tz":"UTC"}`, "goal does not match goal_detail", 422},
		{"null detail", `{"goal":"health","goal_detail":null,"tz":"UTC"}`, "goal does not match goal_detail", 422},
	}
}

func TestProfileGoalDetailValidation(t *testing.T) {
	h := &handler{}
	for _, tt := range goalDetailRefusals() {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodPatch, profilePath, strings.NewReader(tt.body))
			resp := httptest.NewRecorder()
			h.patchMe(resp, r.WithContext(auth.WithUser(r.Context(), model.User{})))
			if resp.Code != tt.status {
				t.Fatalf("got %d, want %d: %s", resp.Code, tt.status, resp.Body)
			}
			var got map[string]any
			if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			assertProfileFields(t, got, map[string]any{"error": tt.message})
		})
	}
}

func TestProfileGoalDetailRoundTrip(t *testing.T) {
	rig := newProfileRig(t, time.Now(), nil)
	user, other := rig.account(true), rig.account(true)
	check := func(t *testing.T, got map[string]any, goal, detail any, focus []any) {
		t.Helper()
		assertProfileFields(t, got, map[string]any{"goal": goal, "goal_detail": detail})
		if !reflect.DeepEqual(got["focus_metrics"], focus) {
			t.Errorf("focus_metrics = %#v, want %#v", got["focus_metrics"], focus)
		}
	}
	for _, tt := range []struct {
		body         string
		goal, detail any
		focus        []any
	}{
		{`{"goal_detail":"get_fitter"}`, "endurance", "get_fitter", []any{"rhr", "hrv"}},
		{`{"goal_detail":"strength"}`, "strength", "strength", []any{"hrv", "sleep"}},
		{`{"goal":"performance","goal_detail":"event"}`, "performance", "event", []any{"hrv", "rhr", "sleep"}},
		{`{"goal_detail":"health"}`, "health", "health", []any{"rhr", "hrv", "spo2"}},
		{`{"goal_detail":"sleep_recovery"}`, "health", "sleep_recovery", []any{"sleep", "hrv"}},
		{`{"goal":null,"goal_detail":null}`, nil, nil, []any{}},
	} {
		t.Run(tt.body, func(t *testing.T) {
			check(t, profileResponse(t, rig, user, http.MethodPatch, tt.body, 200), tt.goal, tt.detail, tt.focus)
			check(t, profileResponse(t, rig, user, http.MethodGet, "", 200), tt.goal, tt.detail, tt.focus)
			check(t, profileResponse(t, rig, other, http.MethodGet, "", 200), nil, nil, []any{})
		})
	}
}

func TestProfileGoalDetailRefusalLeavesProfile(t *testing.T) {
	rig := newProfileRig(t, time.Now(), nil)
	user := rig.account(true)
	profileResponse(t, rig, user, http.MethodPatch, `{"goal_detail":"sleep_recovery"}`, 200)
	check := func(t *testing.T) {
		t.Helper()
		got := profileResponse(t, rig, user, http.MethodGet, "", 200)
		assertProfileFields(t, got, map[string]any{"goal": "health", "goal_detail": "sleep_recovery",
			"tz": "Europe/Berlin", "sex": nil, "weight_kg": nil})
	}
	for _, tt := range goalDetailRefusals() {
		t.Run(tt.name, func(t *testing.T) {
			got := profileResponse(t, rig, user, http.MethodPatch, tt.body, tt.status)
			assertProfileFields(t, got, map[string]any{"error": tt.message})
			check(t)
		})
	}
	for _, body := range []string{
		`{"goal_detail":"event","sex":"female","tz":"UTC"}`,
		`{"goal_detail":"event","weight_kg":64.5,"tz":"UTC"}`,
	} {
		got := profileResponse(t, rig, user, http.MethodPatch, body, 403)
		assertProfileFields(t, got, map[string]any{"code": model.CodeConsentRequired})
		check(t)
	}
}
