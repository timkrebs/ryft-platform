package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/auth"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/httpx"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
)

// The training import's changes to the routes beside it (design §9, §10, T3, T4, T8, T11, T12).

// ---- PUT /v1/sessions/{id}: assist_kg and origin (§9) -------------------------------------

func TestPutSessionAssistAndOrigin(t *testing.T) {
	b := newBench(t, defaultBeta())
	user, token := b.user("UTC", true)
	start := daysAgo(1)
	live := func(ex uuid.UUID, weight, assist *float64) map[string]any {
		at := start.Add(10 * time.Minute)
		return map[string]any{"id": uuid.NewString(), "title": "Pull", "started_at": start, "status": "in_progress",
			"origin": "import", "import_source": "alpha_progression",
			"exercises": []any{map[string]any{"id": uuid.NewString(), "exercise_id": ex, "position": 0, "notes": "",
				"sets": []any{map[string]any{"id": uuid.NewString(), "set_index": 0, "reps": 6, "weight_kg": weight,
					"assist_kg": assist, "completed_at": at, "updated_at": at}}}}}
	}
	for _, tc := range []struct {
		name   string
		body   map[string]any
		status int
		msg    string
	}{
		{"assist_kg on a weight exercise", live(squatID, ptrTo(100.0), ptrTo(10.0)), http.StatusUnprocessableEntity, "assist_kg is only for bodyweight"},
		{"assist_kg with an added load", live(pullUpID, ptrTo(10.0), ptrTo(20.0)), http.StatusUnprocessableEntity, "cannot both be above 0"},
	} {
		rec := b.call(token, http.MethodPut, "/v1/sessions/"+tc.body["id"].(string), tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), tc.msg) {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	// A live session with origin and import_source in the body: accepted, ignored (an app
	// echoing a Session back is not refused), stored as the app's; assist_kg clamped to 200.
	body := live(pullUpID, nil, ptrTo(250.0))
	b.want(b.call(token, http.MethodPut, "/v1/sessions/"+body["id"].(string), body), http.StatusCreated, nil)
	var s model.Session
	b.want(b.call(token, http.MethodGet, "/v1/sessions/"+body["id"].(string), nil), http.StatusOK, &s)
	if s.Origin != model.OriginApp || s.ImportSource != nil || *s.Exercises[0].Sets[0].AssistKG != 200 || s.Exercises[0].Sets[0].WeightKG != nil {
		t.Fatalf("stored: origin %q source %v assist %v", s.Origin, s.ImportSource, *s.Exercises[0].Sets[0].AssistKG)
	}

	// An imported session saved with PUT (an edit in the app) keeps origin import whatever
	// the body says; an import of the app's session id is id_taken.
	imp := done(daysAgo(3), pullUpID, 0)
	imp.Exercises[0].Sets[0].WeightKG, imp.Exercises[0].Sets[0].AssistKG = nil, ptrTo(15.0)
	b.imports(token, request(nil, imp))
	var stored map[string]any
	b.want(b.call(token, http.MethodGet, "/v1/sessions/"+imp.ID.String(), nil), http.StatusOK, &stored)
	stored["origin"], stored["import_source"], stored["title"] = "app", nil, "Pull (edited)"
	b.want(b.call(token, http.MethodPut, "/v1/sessions/"+imp.ID.String(), stored), http.StatusOK, &s)
	if s.Origin != model.OriginImport || s.ImportSource == nil || *s.ImportSource != "alpha_progression" || s.Title != "Pull (edited)" ||
		*s.Exercises[0].Sets[0].AssistKG != 15 {
		t.Fatalf("an edited imported session: origin %q source %v title %q", s.Origin, s.ImportSource, s.Title)
	}
	appSession := done(daysAgo(1), pullUpID, 0)
	appSession.ID = uuid.MustParse(body["id"].(string))
	if res := b.imports(token, request(nil, appSession)); statuses(res)[0] != "session rejected id_taken" {
		t.Fatalf("the app's session id: %v", statuses(res))
	}
	if n := b.count(`SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='app'`, user); n != 1 {
		t.Fatalf("the app's session is the app's: %d", n)
	}
}

// ---- PUT /v1/plans/{id}: the bodyweight target (T11) ---------------------------------------

func TestPutPlanBodyweightTarget(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	p := twoDayPlan()
	p.Days[0].Exercises[0].ExerciseID, p.Days[0].Exercises[0].TargetKind = pullUpID, model.TargetBodyweight
	p.Days[0].Exercises[0].TargetValue = ptrTo(600.0)
	rec := b.call(token, http.MethodPut, "/v1/plans/"+p.ID.String(), p)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "bodyweight needs target_value 0–500") {
		t.Fatalf("600 kg added: %d %s", rec.Code, rec.Body)
	}
	for _, v := range []*float64{nil, ptrTo(0.0), ptrTo(20.0)} {
		p.Days[0].Exercises[0].TargetValue = v
		if rec := b.call(token, http.MethodPut, "/v1/plans/"+p.ID.String(), p); rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("target_value %v: %d %s", v, rec.Code, rec.Body)
		}
	}
	// The import applies the same rule: invalid, the request goes on.
	p.ID, p.Days[0].ID, p.Days[1].ID = uuid.New(), uuid.New(), uuid.New()
	p.Days[0].Exercises[0].ID, p.Days[1].Exercises[0].ID = uuid.New(), uuid.New()
	p.Days[0].Exercises[0].TargetValue = ptrTo(-5.0)
	if res := b.imports(token, request([]model.Plan{p})); statuses(res)[0] != "plan rejected invalid" {
		t.Fatalf("import: %v", statuses(res))
	}
}

// ---- POST /v1/exercises un-archives (T12) ----------------------------------------------------

func TestCreateExerciseUnarchives(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	id := uuid.NewString()
	body := map[string]any{"id": id, "name": "Band pull-up", "kind": "bodyweight", "primary_muscles": []string{"lats"}, "load_type": "bodyweight"}
	b.want(b.call(token, http.MethodPost, "/v1/exercises", body), http.StatusCreated, nil)
	b.want(b.call(token, http.MethodDelete, "/v1/exercises/"+id, nil), http.StatusNoContent, nil)
	var ex model.Exercise
	b.want(b.call(token, http.MethodPost, "/v1/exercises", body), http.StatusOK, &ex)
	if ex.Archived || ex.ID.String() != id {
		t.Fatalf("sent again, an archived custom exercise is un-archived: %+v", ex)
	}
}

// ---- POST /v1/plans/{id}/enroll with a position (T8) ------------------------------------------

func TestEnrollWithAPosition(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	repeat := twoDayPlan() // no weeks, days 0 and 1
	week := func(n int) *int { return &n }
	fixed := twoDayPlan() // two weeks; week 2 has only day 0
	fixed.Weeks = week(2)
	fixed.Days[0].Week, fixed.Days[1].Week = week(1), week(1)
	tv := 100.0
	fixed.Days = append(fixed.Days, model.PlanDay{ID: uuid.New(), Week: week(2), DayIndex: 0, Name: "W2", Exercises: []model.PlanExercise{
		{ID: uuid.New(), ExerciseID: squatID, Sets: 3, RepsMin: 5, RepsMax: 5, TargetKind: model.TargetKG, TargetValue: &tv}}})
	for _, p := range []model.Plan{repeat, fixed} {
		b.want(b.call(token, http.MethodPut, "/v1/plans/"+p.ID.String(), p), http.StatusCreated, nil)
	}
	enroll := func(p model.Plan, body any, status int) model.Enrollment {
		t.Helper()
		var e model.Enrollment
		rec := b.call(token, http.MethodPost, "/v1/plans/"+p.ID.String()+"/enroll", body)
		if rec.Code != status {
			t.Fatalf("enroll %v: %d %s, want %d", body, rec.Code, rec.Body, status)
		}
		if status < 300 {
			_ = json.Unmarshal(rec.Body.Bytes(), &e)
		}
		return e
	}
	active := func() *model.Enrollment {
		e, err := b.st.ActiveEnrollment(context.Background(), userIDOf(token))
		if err != nil {
			t.Fatal(err)
		}
		return e
	}

	// No body, an empty one, {} and nulls: the behaviour before T8.
	e0 := enroll(repeat, nil, http.StatusCreated)
	if e0.CurrentWeek != 1 || e0.CurrentDayIndex != 0 || e0.Status != model.EnrollmentActive {
		t.Fatalf("new: %+v", e0)
	}
	for _, body := range []any{"", "{}", `{"current_week":null,"current_day_index":null,"started_at":null}`} {
		if e := enroll(repeat, body, http.StatusOK); !sameEnrollment(e, e0) {
			t.Fatalf("%q returns the active enrolment as is: %+v", body, e)
		}
	}
	// A field set: the active enrolment moves in place.
	e1 := enroll(repeat, map[string]any{"current_day_index": 1}, http.StatusOK)
	if e1.ID != e0.ID || e1.CurrentDayIndex != 1 || e1.CurrentWeek != 1 || !e1.StartedAt.Equal(e0.StartedAt) {
		t.Fatalf("moved: %+v", e1)
	}
	began := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	e2 := enroll(repeat, map[string]any{"current_week": 7, "started_at": began}, http.StatusOK)
	if e2.ID != e0.ID || e2.CurrentWeek != 7 || e2.CurrentDayIndex != 1 || !e2.StartedAt.Equal(began) {
		t.Fatalf("a plan without weeks takes any week, the index stays: %+v", e2)
	}
	for _, body := range []any{
		map[string]any{"current_day_index": 2}, // days_per_week 2
		map[string]any{"current_week": 0},      // 1-based
		map[string]any{"current_week": 1001},   // 1–1000 without weeks
		map[string]any{"started_at": "1999-12-31T00:00:00Z"},
		map[string]any{"started_at": time.Now().Add(48 * time.Hour)},
	} {
		enroll(repeat, body, http.StatusUnprocessableEntity)
	}
	enroll(repeat, `{"current_week":2,"week":2}`, http.StatusBadRequest)
	if e := active(); e == nil || !sameEnrollment(*e, e2) {
		t.Fatalf("a refused body changes nothing: %+v", e)
	}

	// Another plan: no day at week 2, index 1 → 422 and the active one is not paused.
	enroll(fixed, map[string]any{"current_week": 2, "current_day_index": 1}, http.StatusUnprocessableEntity)
	enroll(fixed, map[string]any{"current_week": 3}, http.StatusUnprocessableEntity) // weeks 2
	if e := active(); e == nil || e.ID != e0.ID {
		t.Fatalf("the refused position paused the active plan: %+v", e)
	}
	// A new enrolment at a position: 201, the other one paused.
	f := enroll(fixed, map[string]any{"current_week": 2}, http.StatusCreated)
	if f.CurrentWeek != 2 || f.CurrentDayIndex != 0 || f.PlanID != fixed.ID {
		t.Fatalf("new at week 2: %+v", f)
	}
	var today model.PlanToday
	b.want(b.call(token, http.MethodGet, "/v1/plans/today", nil), http.StatusOK, &today)
	if today.Day.Name != "W2" {
		t.Fatalf("today is week 2's day: %+v", today.Day)
	}
	// The paused enrolment of the first plan resumes and moves in place.
	r := enroll(repeat, map[string]any{"current_day_index": 0}, http.StatusOK)
	if r.ID != e0.ID || r.Status != model.EnrollmentActive || r.CurrentDayIndex != 0 || r.CurrentWeek != 7 {
		t.Fatalf("resumed and moved: %+v", r)
	}
	if e := active(); e == nil || e.ID != e0.ID {
		t.Fatalf("active: %+v", e)
	}
	enroll(model.Plan{ID: uuid.New()}, map[string]any{"current_week": 1}, http.StatusNotFound)
	enroll(model.Plan{ID: uuid.New()}, nil, http.StatusNotFound)
}

// sameEnrollment compares enrolments as values (the times as instants).
func sameEnrollment(a, b model.Enrollment) bool {
	return a.ID == b.ID && a.PlanID == b.PlanID && a.StartedAt.Equal(b.StartedAt) && a.CurrentWeek == b.CurrentWeek &&
		a.CurrentDayIndex == b.CurrentDayIndex && a.Status == b.Status
}

func userIDOf(token string) uuid.UUID {
	_, id, _ := strings.Cut(token, ":")
	return uuid.MustParse(id)
}

// ---- the consent gate of the Train writes (D338) ----------------------------------------------
// The Train writes need a current consent, CONSENT_ENFORCE=warn acting as on; the deletes and the reads do not.
// Postgres (RYFT_TEST_POSTGRES_URL) except the first test.

// trainConsentRig is the real route table with a handler that can write Train rows.
func trainConsentRig(t *testing.T) (*nutritionRig, *handler) {
	t.Helper()
	var h *handler
	rig := newNutritionRig(t, func(captured *handler) {
		captured.bus = &benchBus{}
		captured.cache = newInsightCache()
		captured.engine = scoring.NewEngine(captured.st, slog.New(slog.NewTextHandler(io.Discard, nil)))
		h = captured
	})
	// The built-in catalog (back squat, …): the plans and sessions below use it, as the bench does.
	if err := db.Seed(context.Background(), rig.pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	return rig, h
}

// sub is rig for a subtest: its helpers fail t, not the parent (a parent's FailNow from a subtest panics).
func (rig *nutritionRig) sub(t *testing.T) *nutritionRig {
	c := *rig
	c.t = t
	return &c
}

func (rig *nutritionRig) text(query string, args ...any) string {
	rig.t.Helper()
	var s string
	if err := rig.pool.QueryRow(context.Background(), query, args...).Scan(&s); err != nil {
		rig.t.Fatalf("%s: %v", query, err)
	}
	return s
}

// ok sends a request that must succeed (the set-up of a case, made while the user is consented).
func (rig *nutritionRig) ok(user uuid.UUID, method, path string, body any) {
	rig.t.Helper()
	if resp := rig.do(user, method, path, body); resp.Code/100 != 2 {
		rig.t.Fatalf("%s %s: %d %s", method, path, resp.Code, resp.Body)
	}
}

func trainExercise(id uuid.UUID, name string) map[string]any {
	return map[string]any{"id": id, "name": name, "kind": "bodyweight", "primary_muscles": []string{"lats"}, "load_type": "bodyweight"}
}

func trainPlan(id uuid.UUID, name string) model.Plan {
	p := twoDayPlan()
	p.ID, p.Name = id, name
	return p
}

func trainSession(id uuid.UUID, title string) map[string]any {
	return map[string]any{"id": id, "title": title, "started_at": daysAgo(1), "status": "in_progress"}
}

// The gate needs no database: every request carries a body that does not parse, which a handler that is reached
// answers with 400 before it touches its store (there is none). Without consent, on and warn answer 403
// consent_required first, so the body is never read; with CONSENT_ENFORCE=off the write is served (reaches the handler).
func TestTrainWritesRefuseWithoutConsentBeforeTheBody(t *testing.T) {
	id := uuid.New().String()
	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn, config.ModeOff} {
		want := http.StatusForbidden
		if mode == config.ModeOff {
			want = http.StatusBadRequest
		}
		h := &handler{log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			beta: config.Beta{Gate: config.ModeOff, Consent: mode, PrivacyPolicyVersion: nutritionPolicy}}
		mux := newMux(h, muxOptions{log: h.log, verifier: nutritionVerifier{}, ready: func(context.Context) error { return nil },
			tick: http.NotFoundHandler(), gate: h.beta.Gate, attest: config.AppAttest{Mode: config.ModeOff}, authMode: config.AuthAPIKey,
			clients:  httpx.NewClientKeys(1),
			loadUser: func(_ context.Context, p auth.Principal) (model.User, error) { return model.User{ID: p.UserID}, nil }})
		srv := httpx.Instrument(h.log, nil, httpx.Recover(httpx.SecurityHeaders(mux)))
		for _, c := range []struct{ method, path string }{
			{http.MethodPost, "/v1/exercises"},
			{http.MethodPatch, "/v1/exercises/" + id},
			{http.MethodPut, "/v1/plans/" + id},
			{http.MethodPost, "/v1/plans/" + id + "/enroll"},
			{http.MethodPut, "/v1/sessions/" + id},
			{http.MethodPost, "/v1/sessions/" + id + "/complete"},
		} {
			t.Run(c.method+" "+c.path+"/consent "+string(mode), func(t *testing.T) {
				req := httptest.NewRequest(c.method, c.path, strings.NewReader("{not json"))
				req.Header.Set("Authorization", "Bearer "+uuid.NewString())
				resp := httptest.NewRecorder()
				srv.ServeHTTP(resp, req)
				if resp.Code != want || (want == http.StatusForbidden && errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired) {
					t.Fatalf("%d %s, want %d", resp.Code, resp.Body, want)
				}
			})
		}
	}
}

func TestTrainWritesNeedConsent(t *testing.T) {
	base, h := trainConsentRig(t)
	const (
		exName   = `SELECT name_en FROM exercises WHERE user_id=$1`
		exCount  = `SELECT count(*)::text FROM exercises WHERE user_id=$1`
		planName = `SELECT name FROM plans WHERE user_id=$1`
		enrolled = `SELECT count(*)::text FROM plan_enrollments WHERE user_id=$1`
		title    = `SELECT title FROM sessions WHERE user_id=$1`
		status   = `SELECT status FROM sessions WHERE user_id=$1`
	)
	// The rows a case starts from, made while the user is consented.
	exercise := func(rig *nutritionRig, user, id uuid.UUID) {
		rig.ok(user, http.MethodPost, "/v1/exercises", trainExercise(id, "Band pull-up"))
	}
	plan := func(rig *nutritionRig, user, id uuid.UUID) {
		rig.ok(user, http.MethodPut, "/v1/plans/"+id.String(), trainPlan(id, "Upper / Lower"))
	}
	session := func(rig *nutritionRig, user, id uuid.UUID) {
		rig.ok(user, http.MethodPut, "/v1/sessions/"+id.String(), trainSession(id, "Pull"))
	}
	newExercise := func(id uuid.UUID) any { return trainExercise(id, "Band pull-up") }
	rename := func(uuid.UUID) any { return map[string]any{"name": "Assisted pull-up"} }
	replan := func(id uuid.UUID) any { return trainPlan(id, "Push / Pull") }
	retitle := func(id uuid.UUID) any { return trainSession(id, "Pull (edited)") }
	for _, c := range []struct {
		name, method, path string
		setup              func(rig *nutritionRig, user, id uuid.UUID)
		body               func(id uuid.UUID) any
		state              string // a query of one text column, of the user's rows
		status             int    // the answer of the consented write
	}{
		{"POST /v1/exercises", http.MethodPost, "/v1/exercises", nil, newExercise, exCount, http.StatusCreated},
		{"PATCH /v1/exercises/{id}", http.MethodPatch, "/v1/exercises/%s", exercise, rename, exName, http.StatusOK},
		{"PUT /v1/plans/{id}", http.MethodPut, "/v1/plans/%s", plan, replan, planName, http.StatusOK},
		{"POST /v1/plans/{id}/enroll", http.MethodPost, "/v1/plans/%s/enroll", plan, nil, enrolled, http.StatusCreated},
		{"PUT /v1/sessions/{id}", http.MethodPut, "/v1/sessions/%s", session, retitle, title, http.StatusOK},
		{"POST /v1/sessions/{id}/complete", http.MethodPost, "/v1/sessions/%s/complete", session, nil, status, http.StatusOK},
	} {
		for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn} { // warn acts as on for these writes
			t.Run(c.name+"/consent "+string(mode), func(t *testing.T) {
				h.beta.Consent = mode
				rig := base.sub(t)
				user, id := rig.account(), uuid.New()
				if c.setup != nil {
					c.setup(rig, user, id)
				}
				path := c.path
				if strings.Contains(path, "%s") {
					path = fmt.Sprintf(path, id)
				}
				var body any
				if c.body != nil {
					body = c.body(id)
				}
				before := rig.text(c.state, user)

				// Withdrawn: 403 consent_required, and the row is as it was.
				if err := rig.st.RevokeConsent(context.Background(), user); err != nil {
					t.Fatal(err)
				}
				resp := rig.do(user, c.method, path, body)
				if resp.Code != http.StatusForbidden || errorCode(t, resp.Body.Bytes()) != model.CodeConsentRequired {
					t.Fatalf("without consent: %d %s", resp.Code, resp.Body)
				}
				if got := rig.text(c.state, user); got != before {
					t.Fatalf("a refused write changed %q to %q", before, got)
				}

				// Granted: the normal path, and the row changed.
				if err := rig.st.GrantConsent(context.Background(), user, nutritionPolicy, nil); err != nil {
					t.Fatal(err)
				}
				if resp := rig.do(user, c.method, path, body); resp.Code != c.status {
					t.Fatalf("with consent: %d %s, want %d", resp.Code, resp.Body, c.status)
				}
				if got := rig.text(c.state, user); got == before {
					t.Fatalf("the consented write left %q as it was", before)
				}
			})
		}
	}
}

// Deleting or archiving one's own data needs no consent: none of the four DELETEs answers consent_required.
func TestTrainDeletesNeedNoConsent(t *testing.T) {
	base, h := trainConsentRig(t)
	for _, mode := range []config.Mode{config.ModeOn, config.ModeWarn} {
		t.Run("consent "+string(mode), func(t *testing.T) {
			h.beta.Consent = mode
			rig := base.sub(t)
			user := rig.account()
			exID, planID, enrolledID, sessID := uuid.New(), uuid.New(), uuid.New(), uuid.New()
			rig.ok(user, http.MethodPost, "/v1/exercises", trainExercise(exID, "Band pull-up"))
			rig.ok(user, http.MethodPut, "/v1/plans/"+planID.String(), trainPlan(planID, "Upper / Lower"))
			rig.ok(user, http.MethodPut, "/v1/plans/"+enrolledID.String(), trainPlan(enrolledID, "Push / Pull"))
			rig.ok(user, http.MethodPost, "/v1/plans/"+enrolledID.String()+"/enroll", nil)
			rig.ok(user, http.MethodPut, "/v1/sessions/"+sessID.String(), trainSession(sessID, "Pull"))
			if err := rig.st.RevokeConsent(context.Background(), user); err != nil {
				t.Fatal(err)
			}
			for _, c := range []struct {
				path        string
				query, want string // the row after the delete, as one text column
			}{
				{"/v1/exercises/" + exID.String(), `SELECT archived::text FROM exercises WHERE user_id=$1`, "true"},
				{"/v1/plans/" + planID.String(), `SELECT count(*)::text FROM plans WHERE user_id=$1 AND name='Upper / Lower'`, "0"},
				{"/v1/plans/enrollment", `SELECT status FROM plan_enrollments WHERE user_id=$1`, "paused"},
				{"/v1/sessions/" + sessID.String(), `SELECT count(*)::text FROM sessions WHERE user_id=$1`, "0"},
			} {
				if resp := rig.do(user, http.MethodDelete, c.path, nil); resp.Code != http.StatusNoContent {
					t.Errorf("DELETE %s without consent: %d %s", c.path, resp.Code, resp.Body)
				}
				if got := rig.text(c.query, user); got != c.want {
					t.Errorf("DELETE %s: the row is %q, want %q", c.path, got, c.want)
				}
			}
		})
	}
}
