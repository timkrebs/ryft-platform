package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

func TestCoachBriefRead(t *testing.T) {
	t.Run("builder after withdrawal", func(t *testing.T) {
		st := &withdrawnBriefStore{}
		builder := coach.Coach{St: st, Policy: coach.Policy{Version: nutritionPolicy}, Now: time.Now}
		_, err := builder.Day(t.Context(), model.User{ID: uuid.New(), TZ: "UTC"}, nil, "2026-11-26", true)
		if st.read || !errors.Is(err, store.ErrConsentRequired) {
			t.Fatalf("after withdrawal: read morning inputs = %v, error = %v", st.read, err)
		}
	})
	t.Run("route", testCoachBriefReadRoute)
}

type withdrawnBriefStore struct {
	coach.Store
	read bool
}

func (s *withdrawnBriefStore) CoachBriefMorning(context.Context, uuid.UUID, string, string, bool, func(store.CheckinFacts) int) ([]model.DailyScore, map[string]int, error) {
	s.read = true
	return nil, nil, errors.New("brief inputs read after withdrawal")
}

func testCoachBriefReadRoute(t *testing.T) {
	trace := &ageQueryTrace{}
	pool := testPool(t)
	cfg := pool.Config()
	cfg.ConnConfig.Tracer = trace
	traced, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(traced.Close)
	rig := &recoveryRig{now: time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC)}
	var handlerUnderTest *handler
	rig.nutritionRig = newNutritionRigOnPool(t, pool, useNutritionPilotPolicy, func(h *handler) {
		handlerUnderTest = h
		h.st = store.New(traced)
		h.coachingClock = func() time.Time { return rig.now }
		h.beta.Consent = config.ModeOff
	})
	u := rig.user()
	ctx := t.Context()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := rig.pool.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	path := "/v1/coach/brief"
	day := rig.now.Format(time.DateOnly)
	yesterday := rig.now.AddDate(0, 0, -1).Format(time.DateOnly)
	for _, tt := range []struct {
		query  string
		status int
	}{
		{"?day=wat", 400}, {"?day=", 400}, {"?day=2026-11-12", 422}, {"?day=2026-11-27", 422}, {"?day=" + day, 404},
	} {
		resp := rig.do(u, http.MethodGet, path+tt.query, nil)
		if resp.Code != tt.status {
			t.Fatalf("%s: %d, want %d", tt.query, resp.Code, tt.status)
		}
		if tt.status == 404 {
			var body map[string]any
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if _, ok := body["code"]; ok {
				t.Fatalf("404 has a code: %v", body)
			}
		}
	}
	enable := func(key string) {
		t.Helper()
		if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{u}}); err != nil {
			t.Fatal(err)
		}
	}
	enable(model.FlagTodayRecommendation)
	enable(model.FlagNutrition)
	enable(model.FlagRecoveryCheckin)

	exec(`UPDATE users SET birth_year=1990 WHERE id=$1`, u)
	if _, err := rig.st.PutN2RProfile(ctx, u, nil, model.N2RProfile{BodyMassKG: 80}); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.st.PutCoachingGoal(ctx, u, nil, model.GoalProfile{Goal: periodization.Hypertrophy, HeightCM: 180}, rig.now.AddDate(0, 0, -7), store.GoalProfilePrecondition{}); err != nil {
		t.Fatal(err)
	}
	// calibrating defaults to true (0001): a wearable recovery without calibrating=false reads as short_history.
	exec(`INSERT INTO daily_scores(user_id,day,recovery,strain,sleep_actual_min,sleep_has_stages,details,
		calibrating,baseline_days,baseline_hrv_days,baseline_rhr_days) VALUES
		($1,$2,58,5.2,470,true,'{}',false,7,7,7), ($1,$3,NULL,4.0,430,false,'{"sleep_in_bed_only":true}',false,7,7,7)`, u, yesterday, day)

	var stale, current model.CoachBrief
	rig.call(u, http.MethodGet, path+"?ignored=1", nil, 200, &stale)
	if stale.Day != yesterday || !stale.Stale || stale.Confidence.Recovery != "measured" {
		t.Fatalf("stale: %+v", stale)
	}
	rig.call(u, http.MethodGet, path+"?day="+yesterday, nil, 200, &current)
	if current.Day != yesterday || current.Stale {
		t.Fatalf("explicit past day: %+v", current)
	}
	rig.call(u, http.MethodGet, path+"?day="+day, nil, 200, &current)
	if current.Confidence.Recovery != "missing" || current.Confidence.Overall != "low" || current.Stance == "build" || current.Train.StrainTarget != nil {
		t.Fatalf("null recovery: %+v", current)
	}
	if current.Fuel == nil || current.Confidence.Fuel != "missing" || current.Yesterday == nil || current.Yesterday.EnergyKcal != nil {
		t.Fatalf("no food log: %+v", current)
	}

	// The base brief under the earlier policy stays sex-neutral.
	const earlierPolicy = "2026-12-08"
	handlerUnderTest.beta.PrivacyPolicyVersion = earlierPolicy
	if err := rig.st.GrantConsent(ctx, u, earlierPolicy, nil); err != nil {
		t.Fatal(err)
	}
	trace.queries = nil
	plain := rig.do(u, http.MethodGet, path+"?day="+day, nil)
	exec(`UPDATE users SET sex='female' WHERE id=$1`, u)
	exec(`UPDATE nutrition.n2r_profiles SET sex='female' WHERE user_id=$1`, u)
	withSex := rig.do(u, http.MethodGet, path+"?day="+day, nil)
	if plain.Code != 200 || withSex.Code != 200 || !bytes.Equal(plain.Body.Bytes(), withSex.Body.Bytes()) {
		t.Fatalf("sex changed the brief: %d %s / %d %s", plain.Code, plain.Body, withSex.Code, withSex.Body)
	}
	// The shared account loader (every /v1 route, the user row with consent_rev) loads the
	// users row; the brief's own reads must never name sex when the grant covers neither use of sex.
	sexColumn := regexp.MustCompile(`\bsex\b`)
	for _, sql := range trace.queries {
		if strings.Contains(sql, "consent_rev") || strings.Contains(sql, "INSERT INTO users") {
			continue
		}
		if sexColumn.MatchString(sql) {
			t.Fatalf("brief read issued %s", sql)
		}
	}

	if err := rig.st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	trace.queries = nil
	refused := rig.do(u, http.MethodGet, path+"?day="+day, nil)
	if refused.Code != http.StatusForbidden || errorCode(t, refused.Body.Bytes()) != model.CodeConsentRequired {
		t.Fatalf("after withdrawal: %d %s", refused.Code, refused.Body)
	}
	for _, table := range []string{"daily_scores", "workouts", "sleep_episodes", "nutrition.meals",
		"nutrition.meal_items", "nutrition.coaching_feedback", "nutrition.daily_energy_states"} {
		if trace.touches(table) {
			t.Errorf("after withdrawal: read %s", table)
		}
	}
	if err := rig.st.GrantConsent(ctx, u, earlierPolicy, nil); err != nil {
		t.Fatal(err)
	}
	exec(`ALTER TABLE daily_scores RENAME TO unavailable_scores`)
	resp := rig.do(u, http.MethodGet, path+"?day="+day, nil)
	if resp.Code != 503 || resp.Header().Get("Retry-After") != "5" || strings.Contains(resp.Body.String(), "daily_scores") {
		t.Fatalf("failed read: %d %v %s", resp.Code, resp.Header(), resp.Body)
	}
}

func TestCoachBriefRequestChecks(t *testing.T) {
	id := uuid.New()
	now := time.Date(2027, 1, 18, 1, 0, 0, 0, time.UTC)
	user := model.User{ID: id, TZ: "America/Los_Angeles"}
	for _, tt := range []struct {
		name, query  string
		bearer       bool
		attest, beta config.Mode
		want         int
		code         string
	}{
		{"bearer before date", "?day=no", false, config.ModeOff, config.ModeOff, 401, ""},
		{"App Attest before beta", "?day=no", true, config.ModeOn, config.ModeOn, 403, model.CodeAppAttestRequired},
		{"beta before date", "?day=no", true, config.ModeOff, config.ModeOn, 403, model.CodeInviteRequired},
		{"bad date before flags", "?day=2027-01-00", true, config.ModeOff, config.ModeOff, 400, ""},
		{"future in the account zone", "?day=2027-01-18", true, config.ModeOff, config.ModeOff, 422, ""},
		{"too old in the account zone", "?day=2027-01-03", true, config.ModeOff, config.ModeOff, 422, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := &handler{coachingClock: func() time.Time { return now }}
			mux := newMux(h, muxOptions{
				log: slog.New(slog.NewTextHandler(io.Discard, nil)), verifier: nutritionVerifier{},
				ready: func(context.Context) error { return nil }, tick: http.NotFoundHandler(),
				attest: config.AppAttest{Mode: tt.attest}, gate: tt.beta,
				loadUser: func(context.Context, auth.Principal) (model.User, error) { return user, nil },
			})
			r := httptest.NewRequest(http.MethodGet, coachBriefPath+tt.query, nil)
			if tt.bearer {
				r.Header.Set("Authorization", "Bearer "+id.String())
			}
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, r)
			if w.Code != tt.want || errorCode(t, w.Body.Bytes()) != tt.code {
				t.Fatalf("got %d %s, want %d %q", w.Code, w.Body, tt.want, tt.code)
			}
		})
	}
}
