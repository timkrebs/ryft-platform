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
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"

	"github.com/timkrebs/ryft/internal/energy"
	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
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

func seedEvaluationCohort(t *testing.T, pool *pgxpool.Pool, accounts int, policy string) []uuid.UUID {
	t.Helper()
	ctx := t.Context()
	st := store.New(pool)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	var users []uuid.UUID
	for i := range accounts {
		user := uuid.New()
		users = append(users, user)
		exec(`INSERT INTO public.users (id) VALUES ($1)`, user)
		if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
			t.Fatal(err)
		}
		exec(`INSERT INTO nutrition.user_goal_profiles (user_id,settings,goal,active_from)
			VALUES ($1,'{}','MARATHON',current_date-2)`, user)
		// The eleventh account has a distinct bias and inverse within-account correlation.
		bias, slope := 1, 1
		if i == 10 {
			bias, slope = 12, -1
		}
		exec(`INSERT INTO nutrition.model_evaluation_logs
			(user_id,day,goal,model_version,workout_source,sport,energy_bias,n2r_score,hrv_delta,
			 intake_confidence,cycling_power_kcal,confounder_attributed,adherence)
			SELECT $1,current_date-n,'MARATHON','fixture','MANUAL','running',$2,n,n*$3::integer,
				1,0,false,'{}' FROM generate_series(0,2) AS days(n)`, user, bias, slope)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: true, AllowUserIDs: users}); err != nil {
		t.Fatal(err)
	}
	return users
}

func TestEvaluationMetricsRechecksPilotBeforeAggregation(t *testing.T) {
	d := newAdminDB(t)
	ctx := t.Context()
	d.st.PrivacyPolicyVersion = nutritionPilotPolicy
	users := seedEvaluationCohort(t, d.pool, 11, nutritionPilotPolicy)
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := d.pool.Exec(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Ten accounts have a weight observation. Removing the outlier hides this metric
	// even though the ten remaining accounts still form a reportable cohort.
	exec(`UPDATE nutrition.model_evaluation_logs SET weight_ape=2 WHERE user_id<>$1`, users[0])
	setFlag := func(enabled bool, pct int, allow []uuid.UUID) {
		t.Helper()
		if _, _, err := d.st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutrition, Enabled: enabled,
			RolloutPct: pct, AllowUserIDs: allow}); err != nil {
			t.Fatal(err)
		}
	}
	check := func(stage string, accounts int, bias, correlation float64) {
		t.Helper()
		a := do(d.srv, http.MethodGet, "/v1/admin/evaluation/metrics", testAdminKey, "")
		var cohorts []model.EvaluationCohort
		if a.status != http.StatusOK || json.Unmarshal([]byte(a.body), &cohorts) != nil || cohorts == nil {
			t.Fatalf("%s: want 200 with a JSON array, got status %d", stage, a.status)
		}
		if accounts == 0 {
			if len(cohorts) != 0 {
				t.Fatalf("%s: want an empty array, got %d cohorts", stage, len(cohorts))
			}
			return
		}
		if len(cohorts) != 5 {
			t.Fatalf("%s: want one cohort per dimension, got %d", stage, len(cohorts))
		}
		for _, c := range cohorts {
			if (c.WeightMAPE != nil) != (accounts == 11) {
				t.Fatalf("%s: incorrect weight metric suppression for %s", stage, c.Dimension)
			}
			if c.Accounts != accounts || c.Predictions != 3*accounts ||
				c.EnergyBias == nil || *c.EnergyBias != bias || c.RecoveryCorrelation == nil ||
				math.Abs(*c.RecoveryCorrelation-correlation) > 1e-10 {
				t.Fatalf("%s: incorrect %s cohort counts, energy bias or HRV correlation (%d accounts, %d predictions)", stage, c.Dimension, c.Accounts, c.Predictions)
			}
		}
	}
	outlier := users[10]
	check("before withdrawal", 11, 2, 9.0/11)
	d.st.PrivacyPolicyVersion = publishedPrivacyPolicy
	check("serving policy no longer names the pilot", 0, 0, 0)
	d.st.PrivacyPolicyVersion = nutritionPilotPolicy
	// During rollout an older API revision calls the one-argument form.
	var legacyCount int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM nutrition.evaluation_cohorts(current_date-30)`).Scan(&legacyCount); err != nil || legacyCount != 0 {
		t.Fatalf("caller without a serving policy: want zero cohorts, got %d (%v)", legacyCount, err)
	}
	if err := d.st.RevokeConsent(ctx, outlier); err != nil {
		t.Fatal(err)
	}
	check("after withdrawal", 10, 1, 1)
	setFlag(false, 100, users)
	check("disabled flag", 0, 0, 0)
	if err := d.st.DeleteFlag(ctx, model.FlagNutrition); err != nil {
		t.Fatal(err)
	}
	check("absent flag", 0, 0, 0)
	setFlag(true, 0, users)
	check("restored flag after withdrawal", 10, 1, 1)
	if err := d.st.GrantConsent(ctx, outlier, nutritionPilotPolicy, nil); err != nil {
		t.Fatal(err)
	}
	check("regranted", 11, 2, 9.0/11)
	// Two unrevoked grants with the same timestamp: currentConsentSQL picks the higher id.
	exec(`INSERT INTO public.consents (user_id,kind,policy_version,granted_at)
		SELECT user_id,kind,$2,granted_at FROM public.consents
		WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`, outlier, publishedPrivacyPolicy)
	check("current grant to a non-naming version", 10, 1, 1)
	if err := d.st.GrantConsent(ctx, outlier, nutritionPilotPolicy, nil); err != nil {
		t.Fatal(err)
	}
	check("current grant to naming version again", 11, 2, 9.0/11)
	setFlag(true, 0, users[:10])
	check("removed from allow-list", 10, 1, 1)
	bucket := flags.Bucket(outlier, model.FlagNutrition)
	setFlag(true, bucket, users[:10])
	check("rollout ends at bucket", 10, 1, 1)
	setFlag(true, bucket+1, users[:10])
	check("rollout includes bucket", 11, 2, 9.0/11)
	setFlag(true, 0, users[:9])
	check("below threshold", 0, 0, 0)
}

func TestEvaluationCohortsRequiresPilotPolicyAsAPIRole(t *testing.T) {
	pool := testPool(t)
	st := store.New(pool)
	ctx := t.Context()
	users := seedEvaluationCohort(t, pool, 10, publishedPrivacyPolicy)
	check := func(policy string, want int) {
		t.Helper()
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE ryft_api"); err != nil {
				return err
			}
			var n int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM nutrition.evaluation_cohorts(current_date-30,$1)`, policy).Scan(&n); err != nil {
				return err
			}
			if n != want {
				return fmt.Errorf("direct API role call with %s returned %d cohorts, want %d", policy, n, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	check(publishedPrivacyPolicy, 0)
	for _, id := range users {
		if err := st.GrantConsent(ctx, id, nutritionPilotPolicy, nil); err != nil {
			t.Fatal(err)
		}
	}
	check(nutritionPilotPolicy, 5)
}

func TestNutritionPilotPolicyVersionsMatchSQL(t *testing.T) {
	var versions []string
	if err := testPool(t).QueryRow(t.Context(), "SELECT nutrition.nutrition_pilot_policy_versions()").Scan(&versions); err != nil {
		t.Fatal(err)
	}
	if want := model.NutritionPilotPolicyVersions(); !slices.Equal(versions, want) {
		t.Fatalf("SQL pilot policy versions %v, want %v", versions, want)
	}
}

func TestEvaluationWindowInputExcludesWithdrawal(t *testing.T) {
	pool := testPool(t)
	st := store.New(pool)
	ctx := t.Context()
	users := seedEvaluationCohort(t, pool, 11, nutritionPilotPolicy)
	const rowsPerAccount = 3 * 5 // three in-range evaluation days across five dimensions
	before := evaluationWindowInput(t, pool)
	if want := len(users) * rowsPerAccount; before != want {
		t.Fatalf("WindowAgg input before withdrawal = %d, want %d", before, want)
	}
	if err := st.RevokeConsent(ctx, users[10]); err != nil {
		t.Fatal(err)
	}
	if after := evaluationWindowInput(t, pool); after != before-rowsPerAccount {
		t.Fatalf("WindowAgg input after withdrawal = %d, want %d", after, before-rowsPerAccount)
	}
}

func evaluationWindowInput(t *testing.T, pool *pgxpool.Pool) int {
	t.Helper()
	ctx := t.Context()
	// Explain the definer's body as its owner so the window's input is visible.
	conn, err := pool.Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	var body string
	if err := conn.QueryRow(ctx, `SELECT prosrc FROM pg_proc WHERE oid='nutrition.evaluation_cohorts(date,text)'::regprocedure`).Scan(&body); err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"since", "serving_policy"} {
		param := regexp.MustCompile(`\b` + name + `\b`)
		if !param.MatchString(body) {
			t.Fatalf("function body did not reference %s", name)
		}
		body = param.ReplaceAllLiteralString(body, fmt.Sprintf("$%d", i+1))
	}
	if _, err := conn.Exec(ctx, "PREPARE cohort_window(date,text) AS "+body); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := conn.Exec(ctx, "DEALLOCATE cohort_window"); err != nil {
			t.Error(err)
		}
	}()
	type node struct {
		Type  string `json:"Node Type"`
		Rows  int    `json:"Actual Rows"`
		Loops int    `json:"Actual Loops"`
		Plans []node
	}
	var plan []struct{ Plan node }
	if err := conn.QueryRow(ctx, `EXPLAIN (ANALYZE, FORMAT JSON) EXECUTE cohort_window(current_date-30,'2026-12-17')`).Scan(&plan); err != nil {
		t.Fatal(err)
	}
	var inputs, windows int
	var visit func(node)
	visit = func(n node) {
		if n.Type == "WindowAgg" {
			windows++
			for _, child := range n.Plans {
				inputs += child.Rows * child.Loops
			}
		}
		for _, child := range n.Plans {
			visit(child)
		}
	}
	for _, root := range plan {
		visit(root.Plan)
	}
	if windows != 1 {
		t.Fatalf("expected one WindowAgg, found %d", windows)
	}
	return inputs
}
