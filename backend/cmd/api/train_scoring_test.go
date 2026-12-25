package main

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
)

// Model 2026.10.2 through the api (docs/SCORING.md, D134, D135).

// D134 on the api's paths: an assisted set moves max(0, body weight × factor + added −
// assist_kg) (volume), holds no record however many reps, and gives no e1RM chart point;
// an unassisted set of the same exercise holds the record. Completing (the load the api
// answers with) and importing (the records after the batch) agree.
func TestAssistedSetsThroughTheAPI(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	// complete logs a pull-up session `back` days ago at 80 kg body weight and completes it.
	complete := func(back int, reps []int, assist *float64) model.Session {
		t.Helper()
		start := daysAgo(back)
		id := uuid.New()
		var sets []any
		for k, r := range reps {
			at := start.Add(time.Duration(5+3*k) * time.Minute)
			sets = append(sets, map[string]any{"id": uuid.NewString(), "set_index": k, "reps": r, "weight_kg": nil, "assist_kg": assist,
				"completed_at": at, "updated_at": at})
		}
		body := map[string]any{"id": id, "title": "Pull", "started_at": start, "status": "in_progress", "bodyweight_kg": 80,
			"exercises": []any{map[string]any{"id": uuid.NewString(), "exercise_id": pullUpID, "position": 0, "notes": "", "sets": sets}}}
		b.want(b.call(token, http.MethodPut, "/v1/sessions/"+id.String(), body), http.StatusCreated, nil)
		var s model.Session
		b.want(b.call(token, http.MethodPost, "/v1/sessions/"+id.String()+"/complete",
			map[string]any{"ended_at": start.Add(time.Hour)}), http.StatusOK, &s)
		return s
	}
	assisted := complete(20, []int{8, 8}, ptrTo(30.0))
	if assisted.VolumeKG == nil || *assisted.VolumeKG != 2*8*(80*1.0-30) || len(assisted.PRs) != 0 ||
		assisted.MuscularTRIMP == nil || *assisted.MuscularTRIMP <= 0 {
		t.Fatalf("assisted: volume %v (want %v: the support off the moved weight), load %v, records %+v",
			assisted.VolumeKG, 2*8*(80*1.0-30), assisted.MuscularTRIMP, assisted.PRs)
	}
	plain := complete(15, []int{5, 5}, nil)
	if *plain.VolumeKG != 2*5*80 || !slices.ContainsFunc(plain.PRs, func(p model.PR) bool { return p.Kind == model.PRMaxReps && p.Value == 5 }) {
		t.Fatalf("unassisted: volume %v, records %+v", *plain.VolumeKG, plain.PRs)
	}
	more := complete(10, []int{12}, ptrTo(30.0))
	overdone := complete(9, []int{4}, ptrTo(120.0)) // more support than the moved weight: 0, not negative
	if len(more.PRs) != 0 || *more.VolumeKG != 12*50 || *overdone.VolumeKG != 0 {
		t.Fatalf("twelve assisted reps take no record: %+v, volume %v; over-supported volume %v", more.PRs, *more.VolumeKG, *overdone.VolumeKG)
	}
	// An imported assisted set takes no record either.
	imp := done(daysAgo(5), pullUpID, 0)
	imp.BodyweightKG = ptrTo(80.0)
	imp.Exercises[0].Sets[0].WeightKG, imp.Exercises[0].Sets[0].AssistKG = nil, ptrTo(20.0)
	imp.Exercises[0].Sets[0].Reps = ptrTo(15)
	b.imports(token, request(nil, imp))

	var hist model.ExerciseHistory
	b.want(b.call(token, http.MethodGet, "/v1/exercises/"+pullUpID.String()+"/history", nil), http.StatusOK, &hist)
	if len(hist.Sessions) != 5 || len(hist.E1RM) != 0 {
		t.Fatalf("history: %d sessions, e1RM points %+v (unloaded bodyweight sets give none)", len(hist.Sessions), hist.E1RM)
	}
	if len(hist.PRs) != 1 || hist.PRs[0].Kind != model.PRMaxReps || hist.PRs[0].Value != 5 || hist.PRs[0].SessionID != plain.ID {
		t.Fatalf("the only record is the unassisted session's: %+v", hist.PRs)
	}
}

// D135: a pct_1rm target is a share of the best e1RM of the last 90 days; a best from
// before them gives no target (target_kg null) rather than 80 % of an old max.
func TestPct1RMTargetUsesTheLast90Days(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	pct := 80.0
	p := model.Plan{ID: uuid.New(), Name: "Percent", Goal: "strength", DaysPerWeek: 1, Days: []model.PlanDay{{ID: uuid.New(), Name: "A",
		Exercises: []model.PlanExercise{{ID: uuid.New(), ExerciseID: squatID, Sets: 5, RepsMin: 5, RepsMax: 5,
			TargetKind: model.TargetPct1RM, TargetValue: &pct, RestSec: 180}}}}}
	b.want(b.call(token, http.MethodPut, "/v1/plans/"+p.ID.String(), p), http.StatusCreated, nil)
	b.want(b.call(token, http.MethodPost, "/v1/plans/"+p.ID.String()+"/enroll", nil), http.StatusCreated, nil)
	target := func() *float64 {
		t.Helper()
		var today model.PlanToday
		b.want(b.call(token, http.MethodGet, "/v1/plans/today", nil), http.StatusOK, &today)
		if len(today.Targets) != 1 || today.Targets[0].TargetKind != model.TargetPct1RM {
			t.Fatalf("targets: %+v", today.Targets)
		}
		return today.Targets[0].TargetKG
	}
	if kg := target(); kg != nil {
		t.Fatalf("no sets at all: %v", *kg)
	}
	b.imports(token, request(nil, done(daysAgo(120), squatID, 140, 140)))
	if kg := target(); kg != nil {
		t.Fatalf("a best older than 90 days gives no target: %v", *kg)
	}
	b.imports(token, request(nil, done(daysAgo(10), squatID, 100, 100)))
	want := math.Round(pct/100*scoring.E1RM(100, 5)/2.5) * 2.5
	if kg := target(); kg == nil || *kg != want {
		t.Fatalf("80 %% of the last 90 days' best (5 × 100 kg): %v, want %v (not of the old 140 kg)", kg, want)
	}
}

// D349, the architect's review of #305, finding 1: sessions that started before the plan's
// progression_as_shown_from (0092: the migration's instant, -infinity for plans made later) keep the rule they were
// shown under. Start 150 kg, increment 1 kg, deload after
// 3 misses; the user lifted every target the old rule served (4 × 150, 4 × 135, 3 × 122.5): the plan still serves
// 122.5, not the 112.5 a replay under the new rule gives. A session after the cutover at the shown 122.5 is met: 125.
func TestPlanTargetKeepsTheRuleItWasShownUnder(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	start, inc, three := 150.0, 1.0, 3
	pe := model.PlanExercise{ID: uuid.New(), ExerciseID: squatID, Sets: 3, RepsMin: 5, RepsMax: 5,
		TargetKind: model.TargetKG, TargetValue: &start, RestSec: 180}
	p := model.Plan{ID: uuid.New(), Name: "Linear", Goal: "strength", DaysPerWeek: 1,
		Progression: &model.Progression{Type: model.ProgressionLinear, IncrementKG: &inc, DeloadAfter: &three},
		Days:        []model.PlanDay{{ID: uuid.New(), Name: "A", Exercises: []model.PlanExercise{pe}}}}
	b.want(b.call(token, http.MethodPut, "/v1/plans/"+p.ID.String(), p), http.StatusCreated, nil)
	b.want(b.call(token, http.MethodPost, "/v1/plans/"+p.ID.String()+"/enroll", nil), http.StatusCreated, nil)
	target := func() *float64 {
		t.Helper()
		var today model.PlanToday
		b.want(b.call(token, http.MethodGet, "/v1/plans/today", nil), http.StatusOK, &today)
		if len(today.Targets) != 1 {
			t.Fatalf("targets: %+v", today.Targets)
		}
		return today.Targets[0].TargetKG
	}
	session := func(back int, w float64) model.ImportSession {
		s := done(daysAgo(back), squatID, w, w, w)
		s.Exercises[0].PlanExerciseID = &pe.ID
		return s
	}
	cutover := func(at time.Time) {
		t.Helper()
		if _, err := b.pool.Exec(context.Background(), `UPDATE plans SET progression_as_shown_from = $2 WHERE id = $1`,
			p.ID, at); err != nil {
			t.Fatal(err)
		}
	}
	var history []model.ImportSession
	for k, w := range []float64{150, 150, 150, 150, 135, 135, 135, 135, 122.5, 122.5, 122.5} {
		history = append(history, session(40-k, w))
	}
	b.imports(token, request(nil, history...))
	// A plan made after 0092 has no cutover (-infinity): the same history under the new rule.
	if kg := target(); kg == nil || *kg != 112.5 {
		t.Fatalf("a new plan, the same history under the new rule: %s, want 112.5 kg", kgOrNull(kg))
	}
	// A plan that existed at 0092: the migration's instant, after this history.
	cutover(daysAgo(20))
	if kg := target(); kg == nil || *kg != 122.5 {
		t.Fatalf("after the legacy history: %s, want 122.5 kg (the old rule's target)", kgOrNull(kg))
	}
	b.imports(token, request(nil, session(2, 122.5)))
	if kg := target(); kg == nil || *kg != 125 {
		t.Fatalf("a session after the cutover at the shown 122.5 kg: %s, want 125 kg", kgOrNull(kg))
	}
}

// Completing a session twice with the same ended_at (the offline queue replays it) is one session: both 200 with the
// same load and workout_id, one row, and the enrolment advanced once. A 1-day plan keeps the same day current after
// an advance, so a second advance would show as a second week. Contract: docs/API.md, POST /v1/sessions/{id}/complete
// ("repeating it recomputes and returns the same").
func TestCompleteTwiceIsOneSession(t *testing.T) {
	b := newBench(t, defaultBeta())
	user, token := b.user("UTC", true)
	start := 100.0
	p := model.Plan{ID: uuid.New(), Name: "Once", Goal: "strength", DaysPerWeek: 1, Days: []model.PlanDay{{ID: uuid.New(), Name: "A",
		Exercises: []model.PlanExercise{{ID: uuid.New(), ExerciseID: squatID, Sets: 2, RepsMin: 5, RepsMax: 5,
			TargetKind: model.TargetKG, TargetValue: &start, RestSec: 180}}}}}
	b.want(b.call(token, http.MethodPut, "/v1/plans/"+p.ID.String(), p), http.StatusCreated, nil)
	b.want(b.call(token, http.MethodPost, "/v1/plans/"+p.ID.String()+"/enroll", nil), http.StatusCreated, nil)
	enrolment := func() (week, idx int) {
		t.Helper()
		if err := b.pool.QueryRow(context.Background(), `SELECT current_week, current_day_index FROM plan_enrollments
			WHERE user_id = $1 AND status = 'active'`, user).Scan(&week, &idx); err != nil {
			t.Fatal(err)
		}
		return week, idx
	}
	week0, idx0 := enrolment()

	at := daysAgo(3)
	id := uuid.New()
	var sets []any
	for k := 0; k < 2; k++ {
		done := at.Add(time.Duration(5+3*k) * time.Minute)
		sets = append(sets, map[string]any{"id": uuid.NewString(), "set_index": k, "reps": 5, "weight_kg": 100,
			"completed_at": done, "updated_at": done})
	}
	b.want(b.call(token, http.MethodPut, "/v1/sessions/"+id.String(), map[string]any{"id": id, "title": "A", "started_at": at,
		"status": "in_progress", "plan_day_id": p.Days[0].ID, "exercises": []any{map[string]any{"id": uuid.NewString(),
			"exercise_id": squatID, "plan_exercise_id": p.Days[0].Exercises[0].ID, "position": 0, "notes": "", "sets": sets}}}),
		http.StatusCreated, nil)

	ended := at.Add(time.Hour)
	var first, again model.Session
	b.want(b.call(token, http.MethodPost, "/v1/sessions/"+id.String()+"/complete", map[string]any{"ended_at": ended}), http.StatusOK, &first)
	b.want(b.call(token, http.MethodPost, "/v1/sessions/"+id.String()+"/complete", map[string]any{"ended_at": ended}), http.StatusOK, &again)

	if first.MuscularTRIMP == nil || *first.MuscularTRIMP <= 0 || first.Strain == nil || first.VolumeKG == nil || first.WorkoutID == nil {
		t.Fatalf("the first completion carries its load and workout: %+v", first)
	}
	if again.MuscularTRIMP == nil || *again.MuscularTRIMP != *first.MuscularTRIMP || again.Strain == nil || *again.Strain != *first.Strain ||
		again.VolumeKG == nil || *again.VolumeKG != *first.VolumeKG || again.WorkoutID == nil || *again.WorkoutID != *first.WorkoutID {
		t.Fatalf("the repeat returns the same load and workout: first %+v, again %+v", first, again)
	}
	if again.Status != model.SessionCompleted || again.EndedAt == nil || !again.EndedAt.Equal(ended) {
		t.Fatalf("the repeat keeps the session completed at ended_at: %s %v", again.Status, again.EndedAt)
	}
	if n := b.count(`SELECT count(*) FROM sessions WHERE user_id = $1`, user); n != 1 {
		t.Fatalf("%d session rows, want 1", n)
	}
	if week, idx := enrolment(); week != week0+1 || idx != idx0 {
		t.Fatalf("enrolment at week %d day %d, want week %d day %d (advanced once from week %d)", week, idx, week0+1, idx0, week0)
	}
}

func kgOrNull(v *float64) string {
	if v == nil {
		return "null"
	}
	return strconv.FormatFloat(*v, 'g', -1, 64) + " kg"
}

func TestSessionShownTargetSavesAndImportIgnores(t *testing.T) {
	b := newBench(t, defaultBeta())
	_, token := b.user("UTC", true)
	s := done(daysAgo(2), squatID, 100).ToSession()
	s.Status = model.SessionInProgress
	path := "/v1/sessions/" + s.ID.String()
	body := func(v any, present bool) map[string]any {
		t.Helper()
		var out map[string]any
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &out); err != nil {
			t.Fatal(err)
		}
		exercise := out["exercises"].([]any)[0].(map[string]any)
		delete(exercise, "shown_target_kg")
		if present {
			exercise["shown_target_kg"] = v
		}
		return out
	}
	check := func(rec *httptest.ResponseRecorder, status int, want any) {
		t.Helper()
		var out struct{ Exercises []map[string]any }
		b.want(rec, status, &out)
		got, ok := out.Exercises[0]["shown_target_kg"]
		if !ok || got != want {
			t.Fatalf("shown_target_kg = %v (present %t), want %v", got, ok, want)
		}
	}
	check(b.call(token, http.MethodPut, path, body(float64(100), true)), http.StatusCreated, float64(100))
	check(b.call(token, http.MethodPut, path, body(nil, false)), http.StatusOK, float64(100))
	check(b.call(token, http.MethodPut, path, body(nil, true)), http.StatusOK, float64(100))
	check(b.call(token, http.MethodPut, path, body(float64(501), true)), http.StatusOK, nil)
	check(b.call(token, http.MethodGet, path, nil), http.StatusOK, nil)

	s = done(daysAgo(2), squatID, 100).ToSession()
	importBody := body(float64(100), true)
	delete(importBody, "origin")
	delete(importBody, "import_source")
	var imported model.TrainImportResponse
	b.want(b.call(token, http.MethodPost, "/v1/train/import", map[string]any{
		"source": model.ImportSourceAlphaProgression, "sessions": []any{importBody},
	}), http.StatusOK, &imported)
	if got := statuses(imported); !slices.Equal(got, []string{"session created"}) {
		t.Fatalf("import = %v, want session created", got)
	}
	check(b.call(token, http.MethodGet, "/v1/sessions/"+s.ID.String(), nil), http.StatusOK, nil)
}
