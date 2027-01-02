package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/train"
)

func countOf(t *testing.T, d *adminDB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := d.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// DELETE /v1/admin/users/{id}/health-data: the operator's erasure after a withdrawal, key only, audited. Unknown
// account 404; consent_active 409 while a consent is current; 200 with the counts per group, zeros on a repeat; the
// records of an exercise an import used are recomputed with scoring.PersonalRecords; the logs hold no value and no email.
func TestAdminEraseHealthData(t *testing.T) {
	buf := &bytes.Buffer{}
	log := logx.NewWriter(buf, "api", slog.LevelDebug)
	prev := slog.Default()
	slog.SetDefault(log)
	t.Cleanup(func() { slog.SetDefault(prev) })
	d := newAdminDBLog(t, log)
	ctx := context.Background()
	if err := db.Seed(ctx, d.pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	st := d.st.WithImportRules(importRules())
	user := d.target.ID
	const mail, heartRate, weight = "anna.private@example.test", "4242.4242", "77.7"
	path := "/v1/admin/users/" + user.String() + "/health-data"

	// An account with health data: a sample, sex and weight, an imported session and a session logged in the app on
	// the same exercise, and the record the import holds.
	if _, err := d.pool.Exec(ctx, `UPDATE users SET email=$2, sex='female', weight_manual_kg=`+weight+`, weight_manual_at=now() WHERE id=$1`, user, mail); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := st.UpsertSamples(ctx, user, []model.Sample{{Type: "heart_rate", Start: now, End: now, Value: 4242.4242, Unit: "bpm", Source: "test"}}); err != nil {
		t.Fatal(err)
	}
	squat := train.BuiltinExerciseID("back-squat")
	set := func(reps int, kg float64, at time.Time) model.Set {
		return model.Set{ID: uuid.New(), SetIndex: 0, Reps: &reps, WeightKG: &kg, CompletedAt: &at, UpdatedAt: at}
	}
	started := now.Add(-48 * time.Hour)
	ended := started.Add(time.Hour)
	imported := model.Session{ID: uuid.New(), Title: "Imported", StartedAt: started, EndedAt: &ended, Status: model.SessionCompleted,
		Exercises: []model.SessionExercise{{ID: uuid.New(), ExerciseID: squat, Sets: []model.Set{set(5, 100, started)}}}}
	if out, err := st.ImportSession(ctx, user, currentGrant(t, st, user), model.ImportSourceAlphaProgression, imported, time.UTC, store.DayWindow{}); err != nil || out.Status != store.ImportCreated {
		t.Fatalf("import: %+v %v", out, err)
	}
	logged := model.Session{ID: uuid.New(), Title: "Logged", StartedAt: now.Add(-24 * time.Hour), Status: model.SessionInProgress,
		Exercises: []model.SessionExercise{{ID: uuid.New(), ExerciseID: squat, Sets: []model.Set{set(5, 80, now.Add(-24*time.Hour))}}}}
	if _, err := st.SaveSession(ctx, user, logged); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE sessions SET status='completed', ended_at=started_at + interval '1 hour', bodyweight_kg=82 WHERE user_id=$1 AND id=$2`, user, logged.ID); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplacePRs(ctx, user, squat, []model.PR{{ExerciseID: squat, Kind: model.PRMaxWeight, Value: 100,
		SetID: imported.Exercises[0].Sets[0].ID, SessionID: imported.ID, AchievedAt: started}}); err != nil {
		t.Fatal(err)
	}

	// 404: a short id (the route takes the whole id) and an account that does not exist.
	for _, id := range []string{user.String()[:8], uuid.NewString()} {
		if a := do(d.srv, http.MethodDelete, "/v1/admin/users/"+id+"/health-data", testAdminKey, ""); a.status != http.StatusNotFound || a.code() != "" {
			t.Errorf("DELETE for %s: %d %s, want 404", id, a.status, a.body)
		}
	}
	// Key only: an operator's token gets the plain 403 and nothing is erased.
	if a := do(d.srv, http.MethodDelete, path, d.token(d.op, nil), ""); a.status != http.StatusForbidden || a.code() != "" {
		t.Errorf("with an operator's token: %d %s, want 403 without a code", a.status, a.body)
	}
	// 409 consent_active while the consent is current; nothing erased.
	invalid := adminReq("invalid")
	if a := do(d.srv, http.MethodDelete, path, testAdminKey, ""); a.status != http.StatusConflict || a.code() != model.CodeConsentActive {
		t.Fatalf("with a current consent: %d %s, want 409 %s", a.status, a.body, model.CodeConsentActive)
	}
	if got := adminReq("invalid") - invalid; got != 1 {
		t.Errorf("invalid admin requests rose by %v for the 409, want 1", got)
	}
	if n := countOf(t, d, `SELECT count(*) FROM samples WHERE user_id=$1`, user); n != 1 {
		t.Fatalf("a refused erasure removed the sample: %d left", n)
	}

	// An account that never withdrew a consent (a wrong id, say) is refused with a plain 409 and nothing is erased.
	never, err := st.EnsureUser(ctx, store.Identity{ID: uuid.New()})
	if err != nil {
		t.Fatal(err)
	}
	if a := do(d.srv, http.MethodDelete, "/v1/admin/users/"+never.ID.String()+"/health-data", testAdminKey, ""); a.status != http.StatusConflict || a.code() != "" ||
		!strings.Contains(a.body, "has not withdrawn") {
		t.Errorf("an account that never consented: %d %s, want a plain 409", a.status, a.body)
	}

	// The user withdraws. A dry run answers with the counts and writes nothing; the erasure answers with the same.
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	// Only an absent dry_run or exactly dry_run=1 is understood: anything else is 422 and nothing is erased (a destructive
	// route never guesses what a flag meant).
	for _, query := range []string{"?dry_run=true", "?dry_run=0", "?dry_run=", "?dry_run", "?dry_run=1&dry_run=1", "?dry_run=1&x=1", "?x=1;dry_run=1"} {
		if a := do(d.srv, http.MethodDelete, path+query, testAdminKey, ""); a.status != http.StatusUnprocessableEntity || a.code() != "" {
			t.Errorf("DELETE %s: %d %s, want 422", query, a.status, a.body)
		}
	}
	if n := countOf(t, d, `SELECT count(*) FROM samples WHERE user_id=$1`, user); n != 1 {
		t.Fatalf("a refused query erased the sample: %d left", n)
	}
	var dry HealthErased
	if a := do(d.srv, http.MethodDelete, path+"?dry_run=1", testAdminKey, ""); a.status != http.StatusOK || json.Unmarshal([]byte(a.body), &dry) != nil ||
		!dry.DryRun || dry.Erased["samples"] != 1 || dry.Erased["imported_sessions"] != 1 {
		t.Fatalf("dry run: %d %s", a.status, a.body)
	}
	if n := countOf(t, d, `SELECT count(*) FROM samples WHERE user_id=$1`, user); n != 1 {
		t.Fatalf("a dry run erased the sample: %d left", n)
	}
	if n := countOf(t, d, `SELECT count(*) FROM users WHERE id=$1 AND sex IS NOT NULL`, user); n != 1 {
		t.Fatal("a dry run cleared the profile")
	}
	ok := adminReq("ok")
	a := do(d.srv, http.MethodDelete, path, testAdminKey, "")
	if a.status != http.StatusOK {
		t.Fatalf("after the withdrawal: %d %s", a.status, a.body)
	}
	if got := adminReq("ok") - ok; got != 1 {
		t.Errorf("ok admin requests rose by %v, want 1", got)
	}
	var body HealthErased
	if err := json.Unmarshal([]byte(a.body), &body); err != nil || body.ID != user || body.DryRun || !maps.Equal(body.Erased, dry.Erased) {
		t.Fatalf("answer: %s (%v), want the dry run's counts %v", a.body, err, dry.Erased)
	}
	for _, g := range store.HealthErasureGroups {
		if _, present := body.Erased[g]; !present {
			t.Errorf("group %s is missing from %s", g, a.body)
		}
	}
	if len(body.Erased) != len(store.HealthErasureGroups) {
		t.Errorf("the answer holds %d groups, want %d", len(body.Erased), len(store.HealthErasureGroups))
	}
	for group, want := range map[string]int64{"samples": 1, "imported_sessions": 1, "records": 1, "profile": 1, "sessions_cleared": 1} {
		if body.Erased[group] != want {
			t.Errorf("group %s: %d, want %d (%s)", group, body.Erased[group], want, a.body)
		}
	}
	if n := countOf(t, d, `SELECT count(*) FROM samples WHERE user_id=$1`, user); n != 0 {
		t.Errorf("samples left: %d", n)
	}
	if n := countOf(t, d, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='import'`, user); n != 0 {
		t.Errorf("imported sessions left: %d", n)
	}
	// The record is the logged session's, computed by scoring.PersonalRecords from the sets that stay.
	var recSession uuid.UUID
	var recValue float64
	if err := d.pool.QueryRow(ctx, `SELECT session_id, value::float8 FROM personal_records WHERE user_id=$1 AND exercise_id=$2 AND kind='max_weight'`,
		user, squat).Scan(&recSession, &recValue); err != nil || recSession != logged.ID || recValue != 80 {
		t.Errorf("max_weight record: session %s value %v (%v), want the logged session's 80", recSession, recValue, err)
	}
	if n := countOf(t, d, `SELECT count(*) FROM sessions WHERE user_id=$1 AND id=$2 AND bodyweight_kg IS NULL`, user, logged.ID); n != 1 {
		t.Error("the logged session kept its body weight")
	}
	if n := countOf(t, d, `SELECT count(*) FROM users WHERE id=$1 AND email=$2 AND sex IS NULL AND weight_manual_kg IS NULL`, user, mail); n != 1 {
		t.Error("the account row: sex and weight cleared, email kept")
	}

	// Repeating it is safe: 200 and zeros.
	a = do(d.srv, http.MethodDelete, path, testAdminKey, "")
	var again HealthErased
	if a.status != http.StatusOK || json.Unmarshal([]byte(a.body), &again) != nil || again.Erased.Total() != 0 || len(again.Erased) != len(store.HealthErasureGroups) {
		t.Errorf("a repeat: %d %s, want 200 with zeros", a.status, a.body)
	}

	// The audit names the route, the target and the actor, with the counts and nothing else.
	var rows []model.AuditRecord
	for _, r := range d.audit() {
		if r.Action == "DELETE /v1/admin/users/{id}/health-data" {
			rows = append(rows, r)
		}
	}
	// Newest first: the repeat, the 200, the dry run, the seven refused queries (422), the plain 409, the 409
	// consent_active, the operator's 403, the two 404s.
	wantStatus := []int{200, 200, 200, 422, 422, 422, 422, 422, 422, 422, 409, 409, 403, 404, 404}
	if len(rows) != len(wantStatus) {
		t.Fatalf("audit rows of the route: %d, want %d: %+v", len(rows), len(wantStatus), rows)
	}
	for i, r := range rows {
		if r.Status != wantStatus[i] {
			t.Errorf("audit row %d: status %d, want %d", i, r.Status, wantStatus[i])
		}
		if (r.Status == 200 || r.Status == 409) && r.TargetUser == nil {
			t.Errorf("audit row %d does not name the account: %+v", i, r)
		}
		if r.Status == 200 && *r.TargetUser != user {
			t.Errorf("audit row %d names another account: %+v", i, r)
		}
	}
	var details map[string]any
	if err := json.Unmarshal(rows[1].Details, &details); err != nil || len(details) != 2 || details["rows"] != float64(body.Erased.Total()) || details["dry_run"] != false {
		t.Errorf("audit details of the erasure: %s, want the row count and dry_run only", rows[1].Details)
	}

	// No health value, no email and no token in the logs; the erasure line holds the short id and a count.
	lines := maps.Clone(adminLogKeys)
	lines["http"] = logcheck.HTTP(model.CodeConsentActive, "key_only")
	lines["health data erased"] = logcheck.Keys{"target_user": logcheck.Pattern(shortHex), "rows": logcheck.Count,
		"admin_actor": logcheck.Pattern(actorLabel), "admin_key": logcheck.Pattern(shortHex)}
	lines["health data erasure checked"] = lines["health data erased"]
	forbid := logcheck.Forbidden{Texts: []string{mail, heartRate, weight, "female", testAdminKey}}
	out, problems := logcheck.Check(buf.String(), logcheck.Standard("api"), lines, forbid)
	for _, p := range problems {
		t.Error(p)
	}
	if n := len(out["health data erased"]); n != 2 {
		t.Errorf("erasure log lines: %d, want one per successful call", n)
	}
	if n := len(out["health data erasure checked"]); n != 1 {
		t.Errorf("dry run log lines: %d, want 1", n)
	}
}

// A record refresh must not copy imported sets across an erasure, even for
// the administrative merge path, which has no user grant.
func TestRecordsForWaitsForErasure(t *testing.T) {
	d := newAdminDBLog(t, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := db.Seed(t.Context(), d.pool, slog.Default()); err != nil {
		t.Fatal(err)
	}
	h := &handler{st: d.st}
	user := d.target.ID
	ids := []uuid.UUID{train.BuiltinExerciseID("back-squat")}
	release := holdApplyLock(t, d.pool, user)
	defer release()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if err := h.recordsFor(ctx, user, nil, ids); err == nil || ctx.Err() == nil {
		t.Fatal("record refresh ran while erasure held the account lock")
	}
	release()
	if err := h.recordsFor(t.Context(), user, nil, ids); err != nil {
		t.Fatal(err)
	}
}
