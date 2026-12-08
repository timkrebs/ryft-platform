package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/periodization"
	"github.com/timkrebs/ryft/internal/store"
)

const meStatusPath = "/v1/me/status"

func apiStatusPolicy(version string) bool { return version == nutritionPolicy }

func setTodayFlag(t *testing.T, st *store.Store, on bool, user uuid.UUID) {
	t.Helper()
	if _, _, err := st.PutFlag(context.Background(), model.FeatureFlag{Key: model.FlagTodayRecommendation,
		Enabled: on, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
}

func TestStatusDates(t *testing.T) {
	const today = "2026-11-30"
	for _, test := range []struct {
		status, from, until string
		want                int
	}{
		{"sick", "", "", 200},
		{"travelling", "2026-10-31", "2027-05-29", 200},
		{"injured", "2026-10-30", "", 422},
		{"on_break", "2026-12-01", "", 422},
		{"sick", "", "2027-05-30", 422},
		{"normal", "0001-01-01", "2020-01-01", 200},
		{"normal", "2026-12-01", "", 422},
		{"sick", today, "2026-11-29", 422},
		{"unknown", "", "", 422},
		{"unknown", "2026-02-30", "", 400},
		{"sick", "", "2026-11-3", 400},
		{"sick", "0000-01-01", "", 400},
	} {
		in := model.StatusPut{Status: test.status}
		if test.from != "" {
			in.From = &test.from
		}
		if test.until != "" {
			in.Until = &test.until
		}
		malformed, problem := statusDates(in, today)
		got := 200
		if malformed {
			got = 400
		} else if problem != "" {
			got = 422
		}
		if got != test.want {
			t.Errorf("%+v: got %d, want %d (%s)", test, got, test.want, problem)
		}
	}
}

func TestStatusRoutesFlagConsentAndRemoval(t *testing.T) {
	rr := newRecoveryRig(t, func(h *handler) {
		h.beta.Consent = config.ModeOff // status consent is independent of this setting
		h.statusPolicyNames = apiStatusPolicy
	})
	ctx := context.Background()
	u := rr.user(true)
	put := func(body string, want int, code string) {
		t.Helper()
		res := rr.do(u, http.MethodPut, meStatusPath, body)
		if res.Code != want {
			t.Fatalf("%s: %d, want %d: %s", body, res.Code, want, res.Body)
		}
		if want >= 400 && errorCode(t, res.Body.Bytes()) != code {
			t.Fatalf("error code: %s, want %q", res.Body, code)
		}
	}
	put(`{"status":"sick","from":"bad"}`, 400, "")
	put(`{"status":"unknown"}`, 422, "")
	put(`{"status":"sick"}`, 404, "")
	setTodayFlag(t, rr.st, true, u)
	put(`{"status":"sick"}`, 403, model.CodeConsentRequired)
	if err := rr.st.GrantConsent(ctx, u, nutritionPolicy, nil); err != nil {
		t.Fatal(err)
	}
	put(`{"status":"sick","from":null,"until":null}`, 200, "")
	if err := rr.st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	setTodayFlag(t, rr.st, false, u)
	var got model.StatusState
	rr.call(u, http.MethodGet, meStatusPath, nil, 200, &got)
	if got.Status != model.StatusSick || got.Current == nil || len(got.Periods) != 1 {
		t.Fatalf("status must remain readable with both gates closed: %+v", got)
	}
	put(`{"status":"normal"}`, 200, "")
	rr.call(u, http.MethodGet, meStatusPath, nil, 200, &got)
	if got.Status != model.StatusNormal || got.Current != nil || got.Periods == nil || len(got.Periods) != 0 {
		t.Fatalf("normal from today: %+v", got)
	}
	for range 2 {
		rr.call(u, http.MethodDelete, meStatusPath, nil, 204, nil)
	}
}

func TestStatusRequestDoesNotLogOrEchoPrivateValues(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://api@127.0.0.1:1/ryft")
	if err != nil {
		t.Fatal(err)
	}
	pool.Close()
	logs := &lockedBuffer{}
	log := logx.NewWriter(logs, "api", slog.LevelDebug)
	prev := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prev) })
	h := &handler{st: store.New(pool), log: log}
	mux := http.NewServeMux()
	mux.HandleFunc("PUT "+meStatusPath, h.putStatus)
	srv := httpx.Instrument(log, nil, httpx.Recover(httpx.WithRoutes(mux)))
	now := time.Now().UTC()
	from, until := now.AddDate(0, 0, -4).Format(time.DateOnly), now.AddDate(0, 0, 2).Format(time.DateOnly)
	for _, test := range []struct {
		body string
		want int
	}{
		{fmt.Sprintf(`{"status":"injured","from":%q,"until":%q}`, from, until), 500},
		{fmt.Sprintf(`{"status":"injured","from":%q,"until":%q}`, until, from), 422},
		{fmt.Sprintf(`{"status":"injured","from":%q,"until":%q,"injured %s":true}`, from, until, until), 400},
	} {
		req := httptest.NewRequest(http.MethodPut, meStatusPath, strings.NewReader(test.body))
		req = req.WithContext(auth.WithUser(req.Context(), model.User{ID: uuid.New(), TZ: "UTC"}))
		res := httptest.NewRecorder()
		srv.ServeHTTP(res, req)
		if res.Code != test.want {
			t.Fatalf("got %d, want %d: %s", res.Code, test.want, res.Body)
		}
		for _, secret := range []string{"injured", from, until} {
			if strings.Contains(logs.String(), secret) || strings.Contains(res.Body.String(), secret) {
				t.Fatal("private value present in log or error body")
			}
		}
	}
	if len(accessLines(t, logs.String())) != 3 {
		t.Fatalf("expected three logged requests: %s", logs.String())
	}
}

func TestStatusSickInLiveCoachingBriefing(t *testing.T) {
	rr := newRecoveryRig(t, useNutritionPilotPolicy, func(h *handler) {
		h.statusPolicyNames = func(version string) bool { return version == nutritionPilotPolicy }
	})
	u := rr.user()
	rr.flags([]uuid.UUID{u}, nil)
	rr.pilot(u, "unspecified", periodization.FatLoss)
	ctx := context.Background()
	if _, err := rr.st.PutN2RProfile(ctx, u, nil, model.N2RProfile{BodyMassKG: 70, ExpectedBedtime: "01:30"}); err != nil {
		t.Fatal(err)
	}
	// The briefing still describes the prior day, when this period ended.
	rr.now = time.Date(2026, 11, 28, 0, 45, 0, 0, time.UTC)
	const day = "2026-11-27"
	if _, err := rr.pool.Exec(ctx, `INSERT INTO athlete_status_periods (user_id,status,from_date,until_date)
		VALUES ($1,$2,$3::date,$3::date)`, u, model.StatusSick, day); err != nil {
		t.Fatal(err)
	}

	base := rr.briefing(u)
	if base.Date != day || base.Plan == nil || base.Plan.CarbsG >= 315 || slices.Contains(base.Reasons, model.ReasonStatusSick) {
		t.Fatalf("briefing with flag off: %+v", base)
	}
	setTodayFlag(t, rr.st, true, u)
	sick := rr.briefing(u)
	wantReasons := append(slices.Clone(base.Reasons), model.ReasonStatusSick)
	if sick.Date != day || sick.Plan == nil || !sick.Plan.DeficitSuspended || sick.Plan.CarbsG < 315 ||
		sick.Readiness != base.Readiness || sick.ReadinessDisplay != base.ReadinessDisplay || !slices.Equal(sick.Reasons, wantReasons) {
		t.Fatalf("sick briefing: %+v, want readiness %s, reasons %v and a protective plan", sick, base.Readiness, wantReasons)
	}
	if err := rr.st.RevokeConsent(ctx, u); err != nil {
		t.Fatal(err)
	}
	// The Nutrition route itself needs its own consent, so check the live plan
	// in the store to isolate the effect of withdrawing status consent.
	after, err := rr.st.CoachingBriefing(ctx, u, rr.now, apiStatusPolicy)
	if err != nil || after.Plan == nil || after.Plan.CarbsG != base.Plan.CarbsG ||
		after.Plan.DeficitSuspended != base.Plan.DeficitSuspended || !slices.Equal(after.Reasons, base.Reasons) {
		t.Fatalf("after withdrawal: %+v, %v", after, err)
	}
}
