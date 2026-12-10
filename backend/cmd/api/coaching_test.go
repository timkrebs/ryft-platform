package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/wearables"
)

func TestGoalProfileConditionalRequests(t *testing.T) {
	const profile = `{"goal":"CYCLING_RACE","height_cm":178}`
	const versionEcho = `{"goal":"CYCLING_RACE","height_cm":178,"version":"ignored"}`
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	rig := newNutritionRig(t, useNutritionPilotPolicy, func(h *handler) {
		h.coachingClock = func() time.Time { return now }
	})
	user, noConsent := rig.account(), rig.account(true)
	if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{
		Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{user, noConsent},
	}); err != nil {
		t.Fatal(err)
	}
	setBirthYear := func(year int) {
		t.Helper()
		if _, err := rig.pool.Exec(t.Context(), `UPDATE users SET birth_year=$1,tz='UTC' WHERE id=$2`, year, user); err != nil {
			t.Fatal(err)
		}
	}
	sendAs := func(account uuid.UUID, method, body, match, none string, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "/v1/users/goal-profile", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+account.String())
		if match != "" {
			req.Header.Set("If-Match", match)
		}
		if none != "" {
			req.Header.Set("If-None-Match", none)
		}
		resp := httptest.NewRecorder()
		rig.srv.ServeHTTP(resp, req)
		if resp.Code != want {
			t.Fatalf("%s (If-Match %q, If-None-Match %q): got %d %s, want %d", method, match, none, resp.Code, resp.Body, want)
		}
		return resp
	}
	send := func(method, body, match, none string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return sendAs(user, method, body, match, none, want)
	}
	checkProfile := func(resp *httptest.ResponseRecorder) string {
		t.Helper()
		var got model.GoalProfile
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if _, err := uuid.Parse(got.Version); err != nil || resp.Header().Get("ETag") != strconv.Quote(got.Version) ||
			got.Goal != periodization.CyclingRace || got.HeightCM != 178 {
			t.Fatalf("profile response: %s, ETag %q", resp.Body, resp.Header().Get("ETag"))
		}
		return got.Version
	}
	checkConflict := func(resp *httptest.ResponseRecorder, version string) {
		t.Helper()
		var got struct {
			Error     string          `json:"error"`
			Code      string          `json:"code"`
			RequestID string          `json:"request_id"`
			Current   json.RawMessage `json:"current"`
		}
		err := json.Unmarshal(resp.Body.Bytes(), &got)
		if err != nil || got.Error != "the goal profile changed since it was read" || got.Code != "precondition_failed" ||
			got.RequestID == "" || got.RequestID != resp.Header().Get(httpx.RequestIDHeader) {
			t.Fatalf("precondition error: %s (%v)", resp.Body, err)
		}
		if version == "" {
			if string(got.Current) != "null" || resp.Header().Get("ETag") != "" {
				t.Fatalf("absent profile: %s, ETag %q", resp.Body, resp.Header().Get("ETag"))
			}
			return
		}
		var current model.GoalProfile
		if err := json.Unmarshal(got.Current, &current); err != nil || current.Version != version ||
			current.Goal != periodization.CyclingRace || current.HeightCM != 178 || resp.Header().Get("ETag") != strconv.Quote(version) {
			t.Fatalf("current profile: %s, ETag %q", got.Current, resp.Header().Get("ETag"))
		}
	}
	checkPlainError := func(resp *httptest.ResponseRecorder) {
		t.Helper()
		var got model.APIError
		if err := json.Unmarshal(resp.Body.Bytes(), &got); err != nil || got.Code != nil || got.Error == "" || resp.Header().Get("ETag") != "" {
			t.Fatalf("plain error: %s, ETag %q", resp.Body, resp.Header().Get("ETag"))
		}
	}

	sendAs(noConsent, http.MethodGet, "", "", "", http.StatusForbidden)
	if resp := sendAs(noConsent, http.MethodPut, profile, "", "*", http.StatusForbidden); errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
		t.Fatalf("consent gate: %s", resp.Body)
	}
	withoutFlag := rig.account()
	sendAs(withoutFlag, http.MethodGet, "", "", "", http.StatusNotFound)
	sendAs(withoutFlag, http.MethodPut, profile, "", "*", http.StatusNotFound)

	if resp := send(http.MethodGet, "", "", "", http.StatusOK); strings.TrimSpace(resp.Body.String()) != "null" || resp.Header().Get("ETag") != "" {
		t.Fatalf("empty GET: %s, ETag %q", resp.Body, resp.Header().Get("ETag"))
	}
	setBirthYear(2008)
	checkPlainError(send(http.MethodPut, profile, "", "*", http.StatusUnprocessableEntity))
	checkConflict(send(http.MethodPut, profile, "*", "", http.StatusPreconditionFailed), "")
	setBirthYear(2007)
	checkPlainError(send(http.MethodPut, `{"goal":`, "*", "*", http.StatusBadRequest))
	checkPlainError(send(http.MethodPut, `{}`, "*", "*", http.StatusUnprocessableEntity))
	checkPlainError(send(http.MethodPut, profile, "*", "*", http.StatusBadRequest))
	checkPlainError(send(http.MethodPut, profile, "", `"old"`, http.StatusBadRequest))
	checkPlainError(send(http.MethodDelete, "", "", "*", http.StatusBadRequest))

	v1 := checkProfile(send(http.MethodPut, versionEcho, "", "*", http.StatusOK))
	if got := checkProfile(send(http.MethodGet, "", "", "", http.StatusOK)); got != v1 {
		t.Fatalf("GET version = %q, want %q", got, v1)
	}
	checkConflict(send(http.MethodPut, profile, "", "*", http.StatusPreconditionFailed), v1)
	checkConflict(send(http.MethodPut, profile, `W/"`+v1+`"`, "", http.StatusPreconditionFailed), v1)
	checkConflict(send(http.MethodPut, profile, `"prefix,`+v1+`,suffix"`, "", http.StatusPreconditionFailed), v1)
	v2 := checkProfile(send(http.MethodPut, versionEcho, `"stale", `+v1, "", http.StatusOK))
	if v1 == v2 {
		t.Fatal("identical PUT reused the version")
	}
	checkConflict(send(http.MethodPut, profile, strconv.Quote(v1), "", http.StatusPreconditionFailed), v2)
	v3 := checkProfile(send(http.MethodPut, profile, strconv.Quote(v2), "", http.StatusOK))
	if v3 == v2 {
		t.Fatal("quoted If-Match PUT reused the version")
	}
	checkConflict(send(http.MethodDelete, "", v2, "", http.StatusPreconditionFailed), v3)
	send(http.MethodDelete, "", v3, "", http.StatusNoContent)
	checkConflict(send(http.MethodDelete, "", "*", "", http.StatusPreconditionFailed), "")
	checkConflict(send(http.MethodPut, profile, v3, "", http.StatusPreconditionFailed), "")
	send(http.MethodDelete, "", "", "", http.StatusNoContent)

	v4 := checkProfile(send(http.MethodPut, profile, "", "", http.StatusOK))
	checkConflict(send(http.MethodPut, profile, v3, "", http.StatusPreconditionFailed), v4)
	v5 := checkProfile(send(http.MethodPut, profile, "*", "", http.StatusOK))
	v6 := checkProfile(send(http.MethodPut, profile, "", "", http.StatusOK))
	if v4 == v5 || v5 == v6 {
		t.Fatal("PUT reused the version")
	}
	if _, err := rig.pool.Exec(t.Context(), `DELETE FROM consents WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	if _, _, err := rig.st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagNutrition}); err != nil {
		t.Fatal(err)
	}
	send(http.MethodDelete, "", "", "", http.StatusNoContent)
	sendAs(noConsent, http.MethodDelete, "", "", "", http.StatusNoContent)
	if got, err := rig.st.CoachingGoal(t.Context(), user); err != nil || got != nil {
		t.Fatalf("opt-out with flag off and no consent left a profile: %+v, %v", got, err)
	}
}

const (
	goalProfileTestPath = "/v1/users/goal-profile"
	goalProfileTestBody = `{"goal":"CYCLING_RACE","height_cm":178,"body_fat_pct":20,"hr_max":190}`
)

func goalProfileTestVersions(t *testing.T, rig *nutritionRig, user uuid.UUID) (stale, current string) {
	t.Helper()
	if _, err := rig.pool.Exec(t.Context(), `UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1`, user); err != nil {
		t.Fatal(err)
	}
	put := func() string {
		t.Helper()
		resp := rig.do(user, http.MethodPut, goalProfileTestPath, goalProfileTestBody)
		tag := resp.Header().Get("ETag")
		if resp.Code != http.StatusOK || tag == "" {
			t.Fatalf("PUT: status %d, ETag present %v", resp.Code, tag != "")
		}
		return tag
	}
	stale, current = put(), put()
	if stale == current {
		t.Fatal("identical PUT reused the version")
	}
	return stale, current
}

func checkGoalProfileConflictRedacted(t *testing.T, resp *httptest.ResponseRecorder) {
	t.Helper()
	var body struct {
		Error     string          `json:"error"`
		Code      string          `json:"code"`
		RequestID string          `json:"request_id"`
		Current   json.RawMessage `json:"current"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if resp.Code != http.StatusPreconditionFailed || body.Code != model.CodePreconditionFailed ||
		body.Error != "the goal profile changed since it was read" || body.RequestID == "" ||
		body.RequestID != resp.Header().Get(httpx.RequestIDHeader) {
		t.Fatalf("expected a coded precondition failure, got %d with code %q", resp.Code, body.Code)
	}
	if body.Current != nil || len(resp.Header().Values("ETag")) != 0 || resp.Header().Get(httpx.GateHeader) != "" {
		t.Error("conflict included current, an ETag, or a gate warning without read access")
	}
}

func TestGoalProfileDeleteRedactsConflictWithoutReadAccess(t *testing.T) {
	for _, tc := range []struct {
		name            string
		withdrawConsent bool
		getCode         int
	}{
		{"nutrition_flag_removed", false, http.StatusNotFound},
		{"n2r_consent_withdrawn", true, http.StatusForbidden},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newNutritionRig(t, useNutritionPilotPolicy)
			ctx := t.Context()
			user := rig.account()
			flag := model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{user}}
			if _, _, err := rig.st.PutFlag(ctx, flag); err != nil {
				t.Fatal(err)
			}
			stale, current := goalProfileTestVersions(t, rig, user)
			if tc.withdrawConsent {
				if resp := rig.do(user, http.MethodDelete, "/v1/me/consent", nil); resp.Code != http.StatusNoContent {
					t.Fatalf("withdraw consent: status %d", resp.Code)
				}
			} else {
				flag.AllowUserIDs = nil
				if _, _, err := rig.st.PutFlag(ctx, flag); err != nil {
					t.Fatal(err)
				}
			}
			if resp := rig.do(user, http.MethodGet, goalProfileTestPath, nil); resp.Code != tc.getCode {
				t.Fatalf("GET: status %d, want %d", resp.Code, tc.getCode)
			}

			deleteWith := func(tag string) *httptest.ResponseRecorder {
				req := httptest.NewRequest(http.MethodDelete, goalProfileTestPath, nil)
				req.Header.Set("Authorization", "Bearer "+user.String())
				req.Header.Set("If-Match", tag)
				resp := httptest.NewRecorder()
				rig.srv.ServeHTTP(resp, req)
				return resp
			}
			checkGoalProfileConflictRedacted(t, deleteWith(stale))
			if got, err := rig.st.CoachingGoal(ctx, user); err != nil || got == nil || strconv.Quote(got.Version) != current {
				t.Fatalf("stale DELETE did not preserve the profile: %v", err)
			}
			if resp := deleteWith(current); resp.Code != http.StatusNoContent {
				t.Fatalf("matching DELETE: status %d", resp.Code)
			}
			if got, err := rig.st.CoachingGoal(ctx, user); err != nil || got != nil {
				t.Fatalf("matching DELETE did not remove the profile: %v", err)
			}
			checkGoalProfileConflictRedacted(t, deleteWith(stale))
		})
	}
}

// The erasure (DELETE) takes no grant lock, so a withdrawal can commit while it waits for the profile row. A PUT
// holds the grant lock across its transaction (D423), so a withdrawal waits for it instead: see
// TestGoalProfileStalePutSerializesWithWithdrawal.
func TestGoalProfileStaleDeleteRedactsAfterConcurrentConsentWithdrawal(t *testing.T) {
	for _, tc := range []struct {
		method string
		body   string
	}{
		{http.MethodDelete, ""},
	} {
		t.Run(tc.method, func(t *testing.T) {
			rig := newNutritionRig(t, useNutritionPilotPolicy)
			user := rig.account()
			flag := model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{user}}
			if _, _, err := rig.st.PutFlag(t.Context(), flag); err != nil {
				t.Fatal(err)
			}
			stale, current := goalProfileTestVersions(t, rig, user)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			tx, err := rig.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			var blockerPID int32
			if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()
				FROM nutrition.user_goal_profiles WHERE user_id=$1 FOR UPDATE`, user).Scan(&blockerPID); err != nil {
				t.Fatal(err)
			}

			req := httptest.NewRequestWithContext(ctx, tc.method, goalProfileTestPath, strings.NewReader(tc.body))
			req.Header.Set("Authorization", "Bearer "+user.String())
			req.Header.Set("If-Match", stale)
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				resp := httptest.NewRecorder()
				rig.srv.ServeHTTP(resp, req)
				done <- resp
			}()

			poll := time.NewTicker(10 * time.Millisecond)
			defer poll.Stop()
			for {
				var waiting bool
				if err := rig.pool.QueryRow(ctx, `SELECT EXISTS (
					SELECT 1 FROM pg_stat_activity
					WHERE datname = current_database() AND wait_event_type = 'Lock'
						AND $1 = ANY(pg_blocking_pids(pid))
						AND query LIKE '%FROM nutrition.user_goal_profiles%FOR UPDATE%'
				)`, blockerPID).Scan(&waiting); err != nil {
					t.Fatalf("check profile row lock wait: %v", err)
				}
				if waiting {
					break
				}
				select {
				case resp := <-done:
					t.Fatalf("%s returned %d before waiting for the profile row", tc.method, resp.Code)
				case <-ctx.Done():
					t.Fatalf("%s did not wait for the profile row: %v", tc.method, ctx.Err())
				case <-poll.C:
				}
			}

			// A 204 confirms that withdrawal committed while the profile row was locked.
			withdraw := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/v1/me/consent", nil)
			withdraw.Header.Set("Authorization", "Bearer "+user.String())
			withdrawn := httptest.NewRecorder()
			rig.srv.ServeHTTP(withdrawn, withdraw)
			if withdrawn.Code != http.StatusNoContent {
				t.Fatalf("withdraw consent: status %d", withdrawn.Code)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}

			select {
			case resp := <-done:
				checkGoalProfileConflictRedacted(t, resp)
			case <-ctx.Done():
				t.Fatalf("%s response after releasing the profile row: %v", tc.method, ctx.Err())
			}
			if got, err := rig.st.CoachingGoal(ctx, user); err != nil || got == nil || strconv.Quote(got.Version) != current {
				t.Fatalf("stale %s did not preserve the profile version: %v", tc.method, err)
			}
		})
	}
}

// A stale PUT and a withdrawal are ordered by the grant lock (D423). A withdrawal that commits after admission
// refuses the PUT with no current profile and no ETag. A withdrawal that starts while the PUT is in its
// transaction waits for it. Either way the stored profile keeps its version.
func TestGoalProfileStalePutSerializesWithWithdrawal(t *testing.T) {
	setup := func(t *testing.T) (*nutritionRig, uuid.UUID, string, string) {
		rig := newNutritionRig(t, useNutritionPilotPolicy)
		user := rig.account()
		flag := model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{user}}
		if _, _, err := rig.st.PutFlag(t.Context(), flag); err != nil {
			t.Fatal(err)
		}
		stale, current := goalProfileTestVersions(t, rig, user)
		return rig, user, stale, current
	}
	preserved := func(t *testing.T, rig *nutritionRig, user uuid.UUID, current string) {
		t.Helper()
		if got, err := rig.st.CoachingGoal(t.Context(), user); err != nil || got == nil || strconv.Quote(got.Version) != current {
			t.Fatalf("stale PUT did not preserve the profile version: %v", err)
		}
	}

	t.Run("withdrawn after admission", func(t *testing.T) {
		rig, user, stale, current := setup(t)
		body := &beforePilotBody{Reader: strings.NewReader(goalProfileTestBody), before: func() {
			if err := rig.st.RevokeConsent(t.Context(), user); err != nil {
				t.Fatal(err)
			}
		}}
		req := httptest.NewRequest(http.MethodPut, goalProfileTestPath, body)
		req.Header.Set("Authorization", "Bearer "+user.String())
		req.Header.Set("If-Match", stale)
		resp := httptest.NewRecorder()
		rig.srv.ServeHTTP(resp, req)
		if body.before != nil {
			t.Fatal("request never reached body decoding after admission")
		}
		if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
			t.Fatalf("PUT after withdrawal: got %d, want 403 consent_required", resp.Code)
		}
		var out struct {
			Current json.RawMessage `json:"current"`
		}
		if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		if out.Current != nil || len(resp.Header().Values("ETag")) != 0 {
			t.Error("refusal included current or an ETag after withdrawal")
		}
		preserved(t, rig, user, current)
	})

	t.Run("withdrawal waits for the PUT", func(t *testing.T) {
		rig, user, stale, current := setup(t)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		tx, err := rig.pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback(context.Background())
		var blockerPID int32
		if err := tx.QueryRow(ctx, `SELECT pg_backend_pid()
			FROM nutrition.user_goal_profiles WHERE user_id=$1 FOR UPDATE`, user).Scan(&blockerPID); err != nil {
			t.Fatal(err)
		}
		waitFor := func(what, query string, args ...any) {
			t.Helper()
			poll := time.NewTicker(10 * time.Millisecond)
			defer poll.Stop()
			for {
				var waiting bool
				if err := rig.pool.QueryRow(ctx, query, args...).Scan(&waiting); err != nil {
					t.Fatalf("check %s: %v", what, err)
				}
				if waiting {
					return
				}
				select {
				case <-ctx.Done():
					t.Fatalf("%s: %v", what, ctx.Err())
				case <-poll.C:
				}
			}
		}

		req := httptest.NewRequestWithContext(ctx, http.MethodPut, goalProfileTestPath, strings.NewReader(goalProfileTestBody))
		req.Header.Set("Authorization", "Bearer "+user.String())
		req.Header.Set("If-Match", stale)
		put := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			resp := httptest.NewRecorder()
			rig.srv.ServeHTTP(resp, req)
			put <- resp
		}()
		waitFor("PUT waits for the profile row", `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity
			WHERE datname = current_database() AND wait_event_type = 'Lock'
				AND $1 = ANY(pg_blocking_pids(pid))
				AND query LIKE '%FROM nutrition.user_goal_profiles%FOR UPDATE%')`, blockerPID)

		withdraw := httptest.NewRequestWithContext(ctx, http.MethodDelete, "/v1/me/consent", nil)
		withdraw.Header.Set("Authorization", "Bearer "+user.String())
		withdrawn := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			resp := httptest.NewRecorder()
			rig.srv.ServeHTTP(resp, withdraw)
			withdrawn <- resp
		}()
		// The withdrawal queues on the grant lock behind the PUT's transaction, not behind the test's row lock.
		waitFor("withdrawal waits for the PUT", `SELECT EXISTS (
			SELECT 1 FROM pg_stat_activity w
			WHERE w.datname = current_database() AND w.wait_event_type = 'Lock'
				AND w.query LIKE '%pg_advisory_xact_lock(7419005%'
				AND NOT ($1 = ANY(pg_blocking_pids(w.pid)))
				AND EXISTS (SELECT 1 FROM pg_stat_activity p
					WHERE p.pid = ANY(pg_blocking_pids(w.pid))
						AND p.query LIKE '%FROM nutrition.user_goal_profiles%FOR UPDATE%'))`, blockerPID)
		select {
		case resp := <-withdrawn:
			t.Fatalf("withdrawal returned %d while the PUT was in flight", resp.Code)
		default:
		}
		if err := tx.Commit(ctx); err != nil {
			t.Fatal(err)
		}

		select {
		case resp := <-put:
			var body struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if resp.Code != http.StatusPreconditionFailed || body.Code != model.CodePreconditionFailed {
				t.Fatalf("stale PUT: got %d with code %q, want the coded precondition failure", resp.Code, body.Code)
			}
		case <-ctx.Done():
			t.Fatalf("PUT response after releasing the profile row: %v", ctx.Err())
		}
		select {
		case resp := <-withdrawn:
			if resp.Code != http.StatusNoContent {
				t.Fatalf("withdraw consent: status %d", resp.Code)
			}
		case <-ctx.Done():
			t.Fatalf("withdrawal after the PUT: %v", ctx.Err())
		}
		preserved(t, rig, user, current)
	})
}

func TestCoachingWebhookToBriefingAndEvaluation(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 24, 15, 0, 0, 0, time.UTC)
	const secret = "fixture-only-garmin-signing-key-at-least-32"
	var h *handler
	rig := newNutritionRig(t, useNutritionPilotPolicy, func(handler *handler) {
		h = handler
		h.partners.secrets = map[string]string{"garmin": secret, "suunto": secret}
		h.coachingClock = func() time.Time { return now }
	})
	a, b := rig.account(), rig.account(true)
	if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: []uuid.UUID{a, b}}); err != nil {
		t.Fatal(err)
	}
	if _, err := rig.pool.Exec(ctx, `UPDATE users SET birth_year=1990,tz='UTC' WHERE id=$1`, a); err != nil {
		t.Fatal(err)
	}
	check := func(user uuid.UUID, method, path string, body any, want int, out any) {
		t.Helper()
		r := rig.do(user, method, path, body)
		if r.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, r.Code, r.Body)
		}
		if out != nil {
			if err := json.Unmarshal(r.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	gp := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: 178}
	check(b, http.MethodPut, "/v1/users/goal-profile", gp, 403, nil)
	check(a, http.MethodPut, "/v1/nutrition/n2r/profile", model.N2RProfile{Sex: "male", BodyMassKG: 70, ExpectedBedtime: "23:15"}, 200, nil)
	check(a, http.MethodPut, "/v1/users/goal-profile", gp, 200, nil)
	if _, err := rig.pool.Exec(ctx, `INSERT INTO nutrition.wearable_links(provider,provider_user,user_id) VALUES('garmin','fixture-athlete',$1)`, a); err != nil {
		t.Fatal(err)
	}
	start := now.Add(-100 * time.Minute)
	session := mesgdef.Session{StartTime: start, Timestamp: start.Add(80 * time.Minute), Sport: typedef.SportCycling,
		TotalTimerTime: 4800000, TotalElapsedTime: 4800000, TotalWork: 725000, NormalizedPower: 225, ThresholdPower: 250}
	var fit bytes.Buffer
	if err := encoder.New(&fit).Encode(&proto.FIT{Messages: []proto.Message{session.ToMesg(nil)}}); err != nil {
		t.Fatal(err)
	}
	fetch := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fixture-fetch-token" || r.URL.Query().Get("provider_user") != "fixture-suunto" ||
			r.URL.Query().Get("workout_id") != "fit-777" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(fit.Bytes())
	}))
	defer fetch.Close()
	target, err := url.Parse(fetch.URL)
	if err != nil {
		t.Fatal(err)
	}
	h.partners.fetch = wearables.Fetchers{"suunto": target}
	h.partners.transport = fetch.Client().Transport
	h.partners.token = "fixture-fetch-token"
	if _, err := rig.pool.Exec(ctx, `INSERT INTO nutrition.wearable_links(provider,provider_user,user_id) VALUES('suunto','fixture-suunto',$1)`, a); err != nil {
		t.Fatal(err)
	}
	mirror := model.Workout{ID: uuid.New(), Activity: "cycling", Source: "Garmin Connect", Start: start.Add(time.Minute), End: start.Add(81 * time.Minute)}
	if _, err := rig.st.UpsertWorkouts(ctx, a, []model.Workout{mirror}); err != nil {
		t.Fatal(err)
	}
	body := []byte(fmt.Sprintf(`{"activities":[{"userId":"fixture-athlete","activityId":777,"startTimeInSeconds":%d,
		"durationInSeconds":4800,"activityType":"cycling","activeKilocalories":1300}]}`, start.Unix()))
	deliverAs := func(provider string, body []byte, mediaType string, sign bool, want int) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/v1/webhooks/"+provider, bytes.NewReader(body))
		req.Header.Set("Content-Type", mediaType)
		if sign {
			mac := hmac.New(sha256.New, []byte(secret))
			_, _ = mac.Write(body)
			req.Header.Set("X-HMAC-SHA256-Signature", hex.EncodeToString(mac.Sum(nil)))
		}
		resp := httptest.NewRecorder()
		rig.srv.ServeHTTP(resp, req)
		if resp.Code != want {
			t.Fatalf("webhook: %d %s", resp.Code, resp.Body)
		}
	}
	deliver := func(provider string, body []byte, sign bool, want int) {
		t.Helper()
		deliverAs(provider, body, "application/json", sign, want)
	}
	deliver("garmin", body, false, 401)
	deliver("garmin", body, true, 200)
	deliver("garmin", body, true, 200)
	suuntoBody := []byte(`{"username":"fixture-suunto","workoutid":"fit-777"}`)
	deliver("suunto", suuntoBody, true, 200)
	suuntoForm := []byte("username=fixture-suunto&workoutid=fit-777")
	deliver("suunto", suuntoForm, true, 422)
	deliverAs("suunto", suuntoBody, "application/x-www-form-urlencoded", true, 422)
	deliverAs("suunto", suuntoForm, "application/x-www-form-urlencoded", true, 200)
	var n int
	if err := rig.pool.QueryRow(ctx, `SELECT count(*) FROM nutrition.wearable_inbox`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("enqueue replay: %d %v", n, err)
	}
	if _, err := rig.pool.Exec(ctx, `UPDATE nutrition.wearable_inbox SET due_at=CASE provider
		WHEN 'suunto' THEN $1::timestamptz - interval '1 minute' ELSE $1 END`, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	h.partners.secrets["suunto"] = ""
	deliver("suunto", suuntoBody, true, 404)
	if err := h.processWearables(ctx); err != nil {
		t.Fatal(err)
	}
	if err := rig.pool.QueryRow(ctx, `SELECT count(*) FROM nutrition.wearable_inbox
		WHERE (provider='suunto' AND attempts=0 AND completed_at IS NULL)
		   OR (provider='garmin' AND attempts=1 AND completed_at IS NOT NULL)`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("disabled Suunto delivery should remain unclaimed while Garmin completes: %d %v", n, err)
	}
	h.partners.secrets["suunto"] = secret
	if err := h.processWearables(ctx); err != nil {
		t.Fatal(err)
	}
	var out model.CoachingBriefing
	check(a, http.MethodGet, "/v1/coaching/daily-briefing", nil, 200, &out)
	expected := energy.Workout(wearables.Workout{Provider: wearables.SuuntoFIT, Sport: "cycling", WorkKJ: 725, Start: start, End: start.Add(80 * time.Minute)},
		// The rig serves 2026-12-17 and the account consents to it, which names sex as a coaching input: the
		// profile's male takes effect (D357, D423). Serving 2026-12-08 closes the pilot (TestAPIPolicyRollbackClosesDraftUses).
		energy.Physiology{MassKG: 70, RMR: energy.MifflinStJeor(70, 178, 36, "male")}).NetKcal
	if out.Plan == nil || out.Plan.SessionClass != periodization.Moderate || math.Abs(out.Plan.NetExercise-expected) > .00001 ||
		out.N2R == nil || out.N2R.Budget.EnergyTarget != out.Plan.EnergyKcal || out.N2R.Budget.CarbTarget != out.Plan.CarbsG {
		t.Fatalf("briefing: %+v plan: %+v expected exercise: %v", out, out.Plan, expected)
	}
	enabled := func(id uuid.UUID) bool { return id == a }
	if err := rig.st.RefreshCoaching(ctx, now, nutritionPilotPolicy, enabled); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 1)
	if err := rig.st.RefreshCoaching(ctx, now, nutritionPilotPolicy, enabled); err != nil {
		t.Fatal(err)
	}
	if err := rig.pool.QueryRow(ctx, `SELECT count(*) FROM nutrition.model_evaluation_logs WHERE user_id=$1 AND workout_source='SUUNTO_FIT'`, a).Scan(&n); err != nil || n != 1 {
		t.Fatalf("model evaluation: %d %v", n, err)
	}
	result, err := rig.st.CoachingCohorts(ctx, "2026-11-01")
	if err != nil || len(result) != 0 {
		t.Fatalf("one account must never surface in cohorts: %+v %v", result, err)
	}
	// Disabling every callback must keep retention running without processing
	// a disabled delivery or disturbing a fresh replay marker.
	if _, err := rig.pool.Exec(ctx, `UPDATE nutrition.wearable_inbox SET completed_at=NULL,
		due_at=$1,body='{"fixture":"expired"}'::jsonb WHERE provider='suunto'`, now.AddDate(0, 0, -8)); err != nil {
		t.Fatal(err)
	}
	h.partners.secrets = nil
	deliver("garmin", body, true, 404)
	deliver("suunto", suuntoBody, true, 404)
	if err := h.processWearables(ctx); err != nil {
		t.Fatal(err)
	}
	var expired, retained int
	if err := rig.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE provider='suunto'),
		count(*) FILTER (WHERE provider='garmin' AND completed_at IS NOT NULL)
		FROM nutrition.wearable_inbox`).Scan(&expired, &retained); err != nil || expired != 0 || retained != 1 {
		t.Fatalf("disabled inbox retention: expired=%d retained=%d, error %v", expired, retained, err)
	}
	check(a, http.MethodDelete, "/v1/users/goal-profile", nil, 204, nil)
	if err := rig.pool.QueryRow(ctx, `SELECT count(*) FROM nutrition.model_evaluation_logs WHERE user_id=$1`, a).Scan(&n); err != nil || n != 0 {
		t.Fatalf("opt-out leaves evaluation data: %d %v", n, err)
	}
}

// D433: keep the profile, current grant and due work identical across cohorts.
// A different listed account keeps the jobs running for the 0% negative case. "nobody" is the state
// scripts/beta_flags.py writes (owner, 2026-12-10): the row kept, 0 % and an empty allow-list, so no account at all.
func TestBetaNutritionJobRollout(t *testing.T) {
	for _, mode := range []string{"absent", "nobody", "outside", "cleared at claim", "listed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			var h *handler
			rig := newNutritionRig(t, useNutritionPilotPolicy, func(handler *handler) { h = handler })
			user := rig.account()
			exec := func(query string, args ...any) {
				t.Helper()
				if _, err := rig.pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			exec("UPDATE users SET birth_year=1990, tz='UTC' WHERE id=$1", user)
			put := func(ids ...uuid.UUID) {
				t.Helper()
				_, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: ids})
				if err != nil {
					t.Fatal(err)
				}
			}
			put(user)
			profile := model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "23:00"}
			if r := rig.do(user, http.MethodPut, "/v1/nutrition/n2r/profile", profile); r.Code != http.StatusOK {
				t.Fatalf("prepare N2R profile: %d", r.Code)
			}
			goal := model.GoalProfile{Goal: periodization.CyclingRace, HeightCM: 178}
			if r := rig.do(user, http.MethodPut, "/v1/users/goal-profile", goal); r.Code != http.StatusOK {
				t.Fatalf("prepare coaching goal: %d", r.Code)
			}
			now := time.Now().UTC()
			h.coachingClock = func() time.Time { return now }
			exec("INSERT INTO daily_scores(user_id,day,rhr) VALUES($1,$2::date,55)", user, now.Format(time.DateOnly))
			exec("INSERT INTO nutrition.wearable_links(provider,provider_user,user_id) VALUES('garmin','fixture',$1)", user)
			delivery := wearables.Delivery{User: "fixture", RemoteID: "fixture-update"}
			var fetches atomic.Int32
			partner := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fetches.Add(1)
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(wearables.Delivery{User: delivery.User, Weights: []wearables.WeighIn{{At: now, Mass: 70}}})
			}))
			t.Cleanup(partner.Close)
			target, err := url.Parse(partner.URL)
			if err != nil {
				t.Fatal(err)
			}
			h.partners.fetch = wearables.Fetchers{"garmin": target}
			h.partners.transport = partner.Client().Transport
			h.partners.token = "fixture"
			if err := rig.st.EnqueueWearable(ctx, "garmin", rig.policy, []wearables.Delivery{delivery}); err != nil {
				t.Fatal(err)
			}
			exec("UPDATE nutrition.wearable_inbox SET due_at=$1", now.Add(-time.Minute))
			h.partners.secrets = map[string]string{"garmin": "fixture"}
			wantRows, wantStatus := 0, http.StatusNotFound
			switch mode {
			case "absent":
				if err := rig.st.DeleteFlag(ctx, model.FlagNutrition); err != nil {
					t.Fatal(err)
				}
			case "nobody":
				put()
			case "outside":
				put(rig.account())
			case "cleared at claim":
				// Commit the flag change with the lease, before ClaimWearable returns.
				exec(`CREATE FUNCTION clear_claimed_rollout() RETURNS trigger LANGUAGE plpgsql AS $$
                    BEGIN
                        UPDATE public.feature_flags SET allow_user_ids='{}' WHERE key='nutrition.enabled';
                        RETURN NEW;
                    END; $$;
                    CREATE TRIGGER clear_rollout AFTER UPDATE OF attempts ON nutrition.wearable_inbox
                    FOR EACH ROW WHEN (NEW.attempts > OLD.attempts) EXECUTE FUNCTION clear_claimed_rollout()`)
				wantStatus = http.StatusOK // the briefing runs before the worker claims the job
			case "listed":
				wantRows, wantStatus = 1, http.StatusOK
			}
			checkRows := func(query string) {
				t.Helper()
				var n int
				if err := rig.pool.QueryRow(ctx, query, user).Scan(&n); err != nil || n != wantRows {
					t.Fatalf("%s: got %d, want %d, error %v", query, n, wantRows, err)
				}
			}
			if r := rig.do(user, http.MethodGet, "/v1/coaching/daily-briefing", nil); r.Code != wantStatus {
				t.Fatalf("daily briefing: got %d want %d", r.Code, wantStatus)
			}
			checkWearables := func() {
				t.Helper()
				if err := h.processWearables(ctx); err != nil {
					t.Fatal(err)
				}
				if got := int(fetches.Load()); got != wantRows {
					t.Fatalf("partner fetches = %d, want %d", got, wantRows)
				}
				checkRows("SELECT count(*) FROM nutrition.wearable_weights WHERE user_id=$1")
			}
			checkWearables()
			if err := h.refreshCoaching(ctx); err != nil {
				t.Fatal(err)
			}
			checkRows("SELECT count(*) FROM nutrition.daily_energy_states WHERE user_id=$1")

			const nights = "SELECT count(*) FROM nutrition.daily_biometric_baselines WHERE user_id=$1"
			if err := h.refreshN2R(ctx); err != nil {
				t.Fatal(err)
			}
			checkRows(nights)
			if mode == "nobody" {
				// No account at all: the passes write nothing for any account, not only for this one.
				var n int
				err := rig.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM nutrition.wearable_weights)
					+ (SELECT count(*) FROM nutrition.daily_energy_states)
					+ (SELECT count(*) FROM nutrition.daily_biometric_baselines)`).Scan(&n)
				if err != nil || n != 0 {
					t.Fatalf("nutrition.enabled for nobody wrote %d pilot rows, error %v", n, err)
				}
			}
			if mode != "listed" {
				// D433: the worker learns the account from its lease, so an excluded account's delivery is leased once
				// and completed without a partner fetch or a health write (checkWearables above): dropped, never
				// replayed when the flag is turned on later.
				t.Run("excluded delivery is dropped, not replayed", func(t *testing.T) {
					var attempted, completed int
					err := rig.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE attempts > 0),
						count(*) FILTER (WHERE completed_at IS NOT NULL)
						FROM nutrition.wearable_inbox WHERE provider_user='fixture'`).Scan(&attempted, &completed)
					if err != nil {
						t.Fatal(err)
					}
					if attempted != 1 || completed != 1 {
						t.Fatalf("excluded inbox delivery: attempted=%d completed=%d", attempted, completed)
					}
				})
				put(user)
				checkWearables()
			}
		})
	}
}

func TestWearableInlineRollout(t *testing.T) {
	for _, mode := range []string{"off at admission", "flag read fails", "listed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			const secret = "local-webhook-fixture"
			var h *handler
			rig := newNutritionRig(t, useNutritionPilotPolicy, func(handler *handler) {
				h = handler
				h.partners.secrets = map[string]string{"garmin": secret}
			})
			user := rig.account()
			sql := func(query string, args ...any) {
				t.Helper()
				if _, err := rig.pool.Exec(ctx, query, args...); err != nil {
					t.Fatal(err)
				}
			}
			set := func(ids ...uuid.UUID) {
				t.Helper()
				if _, _, err := rig.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: ids}); err != nil {
					t.Fatal(err)
				}
			}
			sql("INSERT INTO nutrition.n2r_profiles(user_id,body_mass_kg,sex) VALUES($1,70,'unspecified')", user)
			sql("INSERT INTO nutrition.user_goal_profiles(user_id,settings,goal,active_from) VALUES($1,'{}','CYCLING_RACE',current_date)", user)
			sql("INSERT INTO nutrition.wearable_links(provider,provider_user,user_id) VALUES('garmin','fixture',$1)", user)
			set(user)
			wantStatus, wantQueued, wantImported := 200, 1, 1
			switch mode {
			case "off at admission":
				set()
				wantQueued, wantImported = 0, 0
			case "flag read fails":
				sql("ALTER TABLE feature_flags RENAME TO unavailable_flags")
				wantStatus, wantQueued, wantImported = 503, 0, 0
			}
			body := []byte(fmt.Sprintf(`{"bodyComps":[{"userId":"fixture","startTimeInSeconds":%d,"weightInGrams":70000}]}`, time.Now().Unix()))
			mac := hmac.New(sha256.New, []byte(secret))
			_, _ = mac.Write(body)
			req := httptest.NewRequest(http.MethodPost, "/v1/webhooks/garmin", bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-HMAC-SHA256-Signature", hex.EncodeToString(mac.Sum(nil)))
			resp := httptest.NewRecorder()
			rig.srv.ServeHTTP(resp, req)
			if resp.Code != wantStatus {
				t.Fatalf("admission status %d, want %d", resp.Code, wantStatus)
			}
			count := func(query string, want int) {
				t.Helper()
				var n int
				if err := rig.pool.QueryRow(ctx, query).Scan(&n); err != nil || n != want {
					t.Fatalf("%s: count %d want %d err %v", query, n, want, err)
				}
			}
			count("SELECT count(*) FROM nutrition.wearable_inbox", wantQueued)
			if mode == "flag read fails" {
				sql("ALTER TABLE unavailable_flags RENAME TO feature_flags")
			}
			set(user)
			if err := h.processWearables(ctx); err != nil {
				t.Fatal(err)
			}
			count("SELECT count(*) FROM nutrition.wearable_weights", wantImported)
			count("SELECT count(*) FROM nutrition.wearable_inbox WHERE completed_at IS NOT NULL AND body='{}'::jsonb", wantQueued)
			set(user)
			if err := h.processWearables(ctx); err != nil {
				t.Fatal(err)
			}
			count("SELECT count(*) FROM nutrition.wearable_weights", wantImported)
		})
	}
}
