package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/eventbus"
	"github.com/timkrebs/ryft/internal/logx"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/train"
)

// The automatic erasure after a withdrawal (erase_job.go, D442), through the handlers: DELETE and POST /v1/me/consent
// and the tick's step. The Postgres-backed tests need RYFT_TEST_POSTGRES_URL.

const (
	erasingPolicy  = "2026-12-23" // the first policy version that says a withdrawal erases
	keepingPolicy  = "2026-12-17" // the text in force before it: stored data stays until the user asks
	rigMail        = "anna.private@example.test"
	rigHeartRate   = "4242.4242"
	rigBodyWeight  = "77.7"
	rigLoggedBody  = "82"
	rigPendingText = "temporarily unavailable, send the request again"
)

// erasureRig is the api's handlers on a fresh database, with a log the tests read.
type erasureRig struct {
	h    *handler
	st   *store.Store
	pool *pgxpool.Pool
	logs *bytes.Buffer
}

func newErasureRig(t *testing.T, policy string) *erasureRig {
	t.Helper()
	pool := testPool(t)
	if err := db.Seed(context.Background(), pool, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	buf := &bytes.Buffer{}
	log := logx.NewWriter(buf, "api", slog.LevelDebug)
	st := store.New(pool).WithImportRules(importRules())
	st.PrivacyPolicyVersion = policy
	h := &handler{st: st, log: log, cache: newInsightCache(), beta: config.Beta{PrivacyPolicyVersion: policy}}
	return &erasureRig{h: h, st: st, pool: pool, logs: buf}
}

func (g *erasureRig) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := g.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// account is a consenting account with what the erasure has to remove and what has to stay: a heart-rate sample, a
// scored day, sex and a manual weight, an imported session, and a session logged in the app with a body weight.
func (g *erasureRig) account(t *testing.T) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	user := uuid.New()
	if _, err := g.st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.pool.Exec(ctx, `UPDATE users SET email=$2, sex='female', weight_manual_kg=`+rigBodyWeight+`, weight_manual_at=now() WHERE id=$1`, user, rigMail); err != nil {
		t.Fatal(err)
	}
	// A version that names the training import, which the fixture's imported session needs (model.NamesTrainImport).
	if err := g.st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	if _, err := g.st.UpsertSamples(ctx, user, []model.Sample{{Type: "heart_rate", Start: now, End: now, Value: 4242.4242, Unit: "bpm", Source: "test"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, resting_kcal) VALUES ($1, current_date, 1400)`, user); err != nil {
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
	grant := currentGrant(t, g.st, user)
	if out, err := g.st.ImportSession(ctx, user, grant, model.ImportSourceAlphaProgression, imported, time.UTC, store.DayWindow{}); err != nil || out.Status != store.ImportCreated {
		t.Fatalf("import: %+v %v", out, err)
	}
	logged := model.Session{ID: uuid.New(), Title: "Logged", StartedAt: now.Add(-24 * time.Hour), Status: model.SessionInProgress,
		Exercises: []model.SessionExercise{{ID: uuid.New(), ExerciseID: squat, Sets: []model.Set{set(5, 80, now.Add(-24*time.Hour))}}}}
	if _, err := g.st.SaveSession(ctx, user, logged); err != nil {
		t.Fatal(err)
	}
	if _, err := g.pool.Exec(ctx, `UPDATE sessions SET status='completed', ended_at=started_at + interval '1 hour', bodyweight_kg=`+rigLoggedBody+`
		WHERE user_id=$1 AND id=$2`, user, logged.ID); err != nil {
		t.Fatal(err)
	}
	return user
}

// has says whether the account still holds what the erasure removes.
func (g *erasureRig) has(t *testing.T, user uuid.UUID) (samples, days, imports, logged, weight int) {
	t.Helper()
	return g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1`, user),
		g.count(t, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND resting_kcal=1400`, user), // the day the fixture scored
		g.count(t, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='import'`, user),
		g.count(t, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin<>'import' AND bodyweight_kg IS NOT NULL`, user),
		g.count(t, `SELECT count(*) FROM users WHERE id=$1 AND (weight_manual_kg IS NOT NULL OR sex IS NOT NULL)`, user)
}

// everythingStays is the account as the fixture made it.
func (g *erasureRig) everythingStays(t *testing.T, user uuid.UUID) {
	t.Helper()
	if s, d, i, l, w := g.has(t, user); s != 1 || d != 1 || i != 1 || l != 1 || w != 1 {
		t.Errorf("the account lost data: samples %d, days %d, imports %d, logged with weight %d, profile %d; want 1 each", s, d, i, l, w)
	}
}

// erased is the account after the erasure: the data and the body weight gone, the logged session and the account stay.
func (g *erasureRig) erased(t *testing.T, user uuid.UUID) {
	t.Helper()
	if s, d, i, l, w := g.has(t, user); s != 0 || d != 0 || i != 0 || l != 0 || w != 0 {
		t.Errorf("health data is left: samples %d, days %d, imports %d, logged with weight %d, profile %d; want 0", s, d, i, l, w)
	}
	if n := g.count(t, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin<>'import'`, user); n != 1 {
		t.Errorf("logged sessions after the erasure: %d, want the one the user logged", n)
	}
	if n := g.count(t, `SELECT count(*) FROM users WHERE id=$1 AND email=$2`, user, rigMail); n != 1 {
		t.Error("the account row lost its email")
	}
}

func (g *erasureRig) user(t *testing.T, id uuid.UUID) model.User {
	t.Helper()
	u, _, err := g.st.GetUser(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (g *erasureRig) withdraw(t *testing.T, id uuid.UUID) {
	t.Helper()
	if rec := call(t, g.h.deleteConsent, g.user(t, id), "DELETE", "/v1/me/consent", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE /v1/me/consent: %d %s, want 204 whatever happens to the erasure", rec.Code, rec.Body)
	}
}

// failAccountErasure makes the erasure of one account fail when it reaches the scored days: a trigger of the test
// database that raises, so everything the erasure did before is rolled back with it. The returned function removes it.
func failAccountErasure(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) (release func()) {
	t.Helper()
	ctx := context.Background()
	name := "fail_erase_" + strings.ReplaceAll(user.String(), "-", "")
	for _, q := range []string{
		`CREATE FUNCTION public.` + name + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test: the erasure fails'; END $$`,
		`CREATE TRIGGER ` + name + ` BEFORE DELETE ON public.daily_scores FOR EACH ROW WHEN (OLD.user_id = '` + user.String() + `')
			EXECUTE FUNCTION public.` + name + `()`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	released := false
	release = func() {
		if released {
			return
		}
		released = true
		for _, q := range []string{`DROP TRIGGER IF EXISTS ` + name + ` ON public.daily_scores`, `DROP FUNCTION IF EXISTS public.` + name + `()`} {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(release)
	return release
}

// erasureLogLines is every line the erasure writes, with its keys: the account by its first eight hex digits, a
// closed trigger, counts. Never a value, an email or a whole id.
var erasureLogLines = logcheck.Lines{
	"consent revoked":                        {},
	"consent granted":                        {"policy_version": logcheck.Pattern(regexp.MustCompile(`^2026-12-\d\d$`))},
	"health data erased":                     {"target_user": logcheck.Pattern(shortHex), "trigger": logcheck.Enum("withdrawal", "grant", "tick"), "rows": logcheck.Count},
	"health data erasure failed":             {"target_user": logcheck.Pattern(shortHex), "trigger": logcheck.Enum("withdrawal", "grant", "tick"), "err": logcheck.Text(1024)},
	"health data erasure overdue":            {"accounts": logcheck.Count, "oldest_hours": logcheck.Count},
	"health data erasure backlog unreadable": {"err": logcheck.Text(1024)},
}

func (g *erasureRig) checkLogs(t *testing.T, users ...uuid.UUID) map[string][]map[string]any {
	t.Helper()
	forbid := logcheck.Forbidden{Texts: []string{rigMail, rigHeartRate, rigBodyWeight, "female"}}
	for _, u := range users {
		forbid.Texts = append(forbid.Texts, u.String()) // the whole id: only its first eight digits are logged
	}
	out, problems := logcheck.Check(g.logs.String(), logcheck.Standard("api"), erasureLogLines, forbid)
	for _, p := range problems {
		t.Error(p)
	}
	return out
}

// The withdrawal under a policy that says so erases the account's health data before it answers 204, once: the data is
// gone, imported training and the body weight in it with it, the logged session stays, the job is marked done, a repeated
// DELETE and the tick erase nothing, and what a later grant lets the account write stays. The logs hold no value.
func TestWithdrawalErasesTheHealthDataBeforeItAnswers(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	ctx := context.Background()
	user := g.account(t)
	other := g.account(t)
	g.everythingStays(t, user)
	ok, nothing := metrics.HealthErasures.WithLabelValues("withdrawal", "ok"), metrics.HealthErasures.WithLabelValues("withdrawal", "nothing")
	okBefore, nothingBefore := count(ok), count(nothing)

	g.withdraw(t, user)
	g.erased(t, user)
	g.everythingStays(t, other)
	if g.user(t, user).Consent != nil {
		t.Error("the withdrawal is not recorded")
	}
	if due, done := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erase_due_at IS NOT NULL`, user),
		g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erased_at IS NOT NULL`, user); due != 1 || done != 1 {
		t.Errorf("job marks: due %d, done %d, want 1 and 1", due, done)
	}
	if got := count(ok) - okBefore; got != 1 {
		t.Errorf("ryft_health_erasures_total{withdrawal,ok} rose by %v, want 1", got)
	}

	// A repeated DELETE finds no job by a read with no lock and never opens the erasure's transaction.
	g.withdraw(t, user)
	if got := count(nothing) - nothingBefore; got != 0 {
		t.Errorf("a repeated DELETE ran the erasure: {withdrawal,nothing} rose by %v, want 0", got)
	}
	if got := count(ok) - okBefore; got != 1 {
		t.Errorf("a repeated DELETE erased again: {withdrawal,ok} rose by %v", got)
	}

	// A new grant, new data, and the tick: the data of the new consent is not touched.
	if rec := call(t, g.h.postConsent, g.user(t, user), "POST", "/v1/me/consent", `{"policy_version": "`+erasingPolicy+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("POST /v1/me/consent after the erasure: %d %s", rec.Code, rec.Body)
	}
	if _, err := g.st.UpsertSamples(ctx, user, []model.Sample{{Type: "steps", Start: time.Now().UTC().Truncate(time.Second), End: time.Now().UTC().Truncate(time.Second),
		Value: 10, Unit: "count", Source: "test"}}); err != nil {
		t.Fatal(err)
	}
	g.withdraw(t, other) // its own job, not the first account's
	if err := g.h.runDueErasures(ctx); err != nil {
		t.Fatalf("the tick with nothing pending: %v", err)
	}
	if n := g.count(t, `SELECT count(*) FROM samples WHERE user_id=$1`, user); n != 1 {
		t.Errorf("samples written under the new grant after the tick: %d, want 1", n)
	}
	if got := testutil.ToFloat64(metrics.HealthErasurePending); got != 0 {
		t.Errorf("ryft_health_erasure_pending after the tick: %v", got)
	}

	lines := g.checkLogs(t, user, other)
	if n := len(lines["health data erased"]); n != 2 {
		t.Errorf("erasure log lines: %d, want one per erasure (the two accounts)", n)
	}
}

// Under the policy in force before 2026-12-23 a withdrawal erases only what it did before: no job, nothing else.
func TestWithdrawalUnderTheCurrentPolicyErasesNothingMore(t *testing.T) {
	g := newErasureRig(t, keepingPolicy)
	user := g.account(t)
	before := [3]float64{count(metrics.HealthErasures.WithLabelValues("withdrawal", "ok")), count(metrics.HealthErasures.WithLabelValues("withdrawal", "nothing")),
		count(metrics.HealthErasures.WithLabelValues("withdrawal", "error"))}
	g.withdraw(t, user)
	g.everythingStays(t, user)
	if n := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erase_due_at IS NOT NULL`, user); n != 0 {
		t.Errorf("a withdrawal under the keeping policy made %d jobs", n)
	}
	after := [3]float64{count(metrics.HealthErasures.WithLabelValues("withdrawal", "ok")), count(metrics.HealthErasures.WithLabelValues("withdrawal", "nothing")),
		count(metrics.HealthErasures.WithLabelValues("withdrawal", "error"))}
	if before != after {
		t.Errorf("the erasure ran under the keeping policy: %v then %v", before, after)
	}
	if err := g.h.runDueErasures(context.Background()); err != nil {
		t.Fatal(err)
	}
	g.everythingStays(t, user)
}

// A failing erasure never fails the withdrawal: 204, the consent withdrawn, and nothing erased, not even in part. The tick
// retries it; one account that keeps failing does not stop another, and the step's error names no account and no value.
func TestAFailedErasureKeepsTheWithdrawalAndTheTickFinishesIt(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	ctx := context.Background()
	stuck, fine := g.account(t), g.account(t)
	releaseStuck, releaseFine := failAccountErasure(t, g.pool, stuck), failAccountErasure(t, g.pool, fine)
	failed := metrics.HealthErasures.WithLabelValues("withdrawal", "error")
	failedBefore := count(failed)

	g.withdraw(t, stuck)
	g.withdraw(t, fine)
	if got := count(failed) - failedBefore; got != 2 {
		t.Errorf("{withdrawal,error} rose by %v, want 2", got)
	}
	for _, u := range []uuid.UUID{stuck, fine} {
		if g.user(t, u).Consent != nil {
			t.Error("the withdrawal is not recorded")
		}
		g.everythingStays(t, u) // nothing half done
		if pending, err := g.pool.Exec(ctx, `SELECT 1 FROM consents WHERE user_id=$1 AND revoked_at IS NOT NULL AND erase_due_at IS NOT NULL
			AND erased_at IS NULL AND erase_attempted_at IS NOT NULL`, u); err != nil || pending.RowsAffected() != 1 {
			t.Errorf("the job of %s is not pending and tried: %v", u.String()[:8], err)
		}
	}

	// The tick: the failing one stays, the other is erased, and the step says it failed without naming anyone.
	releaseFine()
	tickErr := count(metrics.HealthErasures.WithLabelValues("tick", "error"))
	err := g.h.runDueErasures(ctx)
	if err == nil || !strings.Contains(err.Error(), "1 of 2") {
		t.Fatalf("the tick step with one failing account: %v, want an error naming the counts", err)
	}
	for _, secret := range []string{stuck.String(), stuck.String()[:8], fine.String()[:8], rigMail, rigHeartRate} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("the step's error holds %q: %v", secret, err)
		}
	}
	g.erased(t, fine)
	g.everythingStays(t, stuck)
	if got := count(metrics.HealthErasures.WithLabelValues("tick", "error")) - tickErr; got != 1 {
		t.Errorf("{tick,error} rose by %v, want 1", got)
	}
	if got := testutil.ToFloat64(metrics.HealthErasurePending); got != 1 {
		t.Errorf("ryft_health_erasure_pending: %v, want the one that still fails", got)
	}

	// Once it can, the next tick completes it and the step is quiet again.
	releaseStuck()
	if err := g.h.runDueErasures(ctx); err != nil {
		t.Fatalf("the tick after the failure was cleared: %v", err)
	}
	g.erased(t, stuck)
	if got := testutil.ToFloat64(metrics.HealthErasurePending); got != 0 {
		t.Errorf("ryft_health_erasure_pending: %v, want 0", got)
	}
	lines := g.checkLogs(t, stuck, fine)
	if n := len(lines["health data erasure failed"]); n != 3 {
		t.Errorf("failure log lines: %d, want 3 (two withdrawals, one tick)", n)
	}
	if n := len(lines["health data erased"]); n != 2 {
		t.Errorf("erasure log lines: %d, want 2", n)
	}
}

// A job older than 24 hours is an ERROR line with counts only, and the step still fails, so the tick says so.
func TestAnOverdueErasureIsAnErrorLine(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	ctx := context.Background()
	user := g.account(t)
	failAccountErasure(t, g.pool, user)
	g.withdraw(t, user)
	if err := g.h.runDueErasures(ctx); err == nil {
		t.Fatal("the tick step passed while the erasure fails")
	}
	lines := g.checkLogs(t, user)
	if n := len(lines["health data erasure overdue"]); n != 0 {
		t.Fatalf("an erasure that is minutes old is overdue: %d lines", n)
	}
	if _, err := g.pool.Exec(ctx, `UPDATE consents SET erase_due_at = now() - interval '25 hours' WHERE user_id=$1`, user); err != nil {
		t.Fatal(err)
	}
	g.logs.Reset()
	// The job was tried a moment ago, so this tick leaves it alone (an hour of rest after a failed try), and the step
	// still fails because the job is overdue: the tick's alert opens even when this tick tried nothing.
	tried := count(metrics.HealthErasures.WithLabelValues("tick", "error"))
	err := g.h.runDueErasures(ctx)
	if err == nil || !strings.Contains(err.Error(), "overdue for 1 accounts") {
		t.Fatalf("the tick step with an overdue job it did not try: %v, want the overdue error", err)
	}
	if got := count(metrics.HealthErasures.WithLabelValues("tick", "error")) - tried; got != 0 {
		t.Errorf("the tick tried a job in its hour of rest: {tick,error} rose by %v", got)
	}
	overdue := g.checkLogs(t, user)["health data erasure overdue"]
	if len(overdue) != 1 || overdue[0]["level"] != "ERROR" || overdue[0]["accounts"] != float64(1) || overdue[0]["oldest_hours"].(float64) < 25 {
		t.Fatalf("the overdue line: %v, want one ERROR line with accounts 1 and oldest_hours 25 or more", overdue)
	}
	if got := testutil.ToFloat64(metrics.HealthErasureOldestSeconds); got < 25*3600 {
		t.Errorf("ryft_health_erasure_oldest_seconds: %v, want at least 25 hours", got)
	}
}

// A grant never brings erased data back. While the erasure after the last withdrawal is stuck, the grant answers 503 with
// Retry-After and records nothing; once the erasure can run, the same grant finishes it first and then lands, and the old
// data is not there.
func TestAGrantFinishesThePendingErasureFirst(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	user := g.account(t)
	release := failAccountErasure(t, g.pool, user)
	g.withdraw(t, user)
	g.everythingStays(t, user)
	rows := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1`, user)
	pendingAnswers := count(metrics.Consents.WithLabelValues("erasure_pending"))
	grantErrors := count(metrics.HealthErasures.WithLabelValues("grant", "error"))

	grant := func() *httptest.ResponseRecorder {
		return call(t, g.h.postConsent, g.user(t, user), "POST", "/v1/me/consent", `{"policy_version": "`+erasingPolicy+`"}`)
	}
	rec := grant()
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" ||
		!strings.Contains(rec.Body.String(), rigPendingText) || strings.Contains(rec.Body.String(), `"code"`) {
		t.Fatalf("a grant while the erasure fails: %d %s (Retry-After %q), want 503 without a code", rec.Code, rec.Body, rec.Header().Get("Retry-After"))
	}
	if g.user(t, user).Consent != nil || g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1`, user) != rows {
		t.Error("a refused grant recorded a consent")
	}
	g.everythingStays(t, user)
	if got := count(metrics.Consents.WithLabelValues("erasure_pending")) - pendingAnswers; got != 1 {
		t.Errorf("ryft_consents_total{erasure_pending} rose by %v, want 1", got)
	}
	if got := count(metrics.HealthErasures.WithLabelValues("grant", "error")) - grantErrors; got != 1 {
		t.Errorf("{grant,error} rose by %v, want 1", got)
	}

	release()
	if rec := grant(); rec.Code != http.StatusNoContent {
		t.Fatalf("the grant once the erasure can run: %d %s", rec.Code, rec.Body)
	}
	if c := g.user(t, user).Consent; c == nil || c.PolicyVersion != erasingPolicy {
		t.Errorf("consent after the grant: %+v", c)
	}
	g.erased(t, user) // the old data is not there after the re-grant
	if n := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erase_due_at IS NOT NULL AND erased_at IS NOT NULL`, user); n != 1 {
		t.Errorf("the grant left the job undone: %d", n)
	}
	g.checkLogs(t, user)
}

// The tick runs the erasure right after its database steps, before every optional, provider and Plus step, inside its own
// 25 s; a step that fails is reported, and without the wiring the tick has no such step.
func TestTickRunsTheErasureBeforeTheProviderSteps(t *testing.T) {
	noop := func(context.Context) error { return nil }
	var budget time.Duration
	want := errors.New("failed")
	steps := tickSteps{ping: noop, sweep: noop, reconcile: func(context.Context) {}, settings: func(context.Context) {}, purge: noop, attest: noop,
		healthErasure: func(ctx context.Context) error {
			dl, _ := ctx.Deadline()
			budget = time.Until(dl)
			return want
		},
		recognitionCleanup: noop, recognitionSpend: noop, hydrationCleanup: noop, ageSweep: noop, wearables: noop, n2r: noop, coaching: noop,
		plus:    []eventbus.Tick{{Name: "plus purge", Run: noop}},
		connect: []eventbus.Tick{{Name: "connect refresh", Run: noop}}}.ticks()
	at := -1
	for i, s := range steps {
		if s.Name == "health data erasure" {
			at = i
			if err := s.Run(context.Background()); !errors.Is(err, want) {
				t.Errorf("the step's error: %v, want the erasure's", err)
			}
		}
	}
	if at != 6 || steps[5].Name != "app attest purge" {
		t.Fatalf("the erasure is step %d, after %q: want right after the six database steps", at, steps[max(at-1, 0)].Name)
	}
	if budget <= tickErasureBudget-time.Second || budget > tickErasureBudget {
		t.Errorf("the step's deadline: %v, want %v", budget, tickErasureBudget)
	}
	for _, s := range (tickSteps{}).ticks() {
		if s.Name == "health data erasure" {
			t.Error("a tick without the wiring has the erasure step")
		}
	}
}

// The merge's refusals are plain 409s like the hydration one, also with force.
func TestAdminMergeErasureErrorResponses(t *testing.T) {
	for err, want := range map[error]string{
		store.ErrMergeErasurePending: "erasure pending",
		store.ErrMergeTargetErased:   "was erased",
	} {
		r := httptest.NewRequest(http.MethodPost, "/v1/admin/users/from/merge-into/to?force=1", nil)
		w := httptest.NewRecorder()
		writeMergeError(w, r, err)
		if w.Code != http.StatusConflict || strings.Contains(w.Body.String(), `"code"`) || !strings.Contains(w.Body.String(), want) {
			t.Errorf("merge refusal for %v: %d %s, want a plain 409 saying %q", err, w.Code, w.Body, want)
		}
	}
}

// The job does not depend on the version this instance serves: a service rolled back to the 2026-12-17 config still
// erases the withdrawal of a consent given under 2026-12-23, on the request, and leaves an older consent's row alone.
func TestWithdrawalOfANewerConsentErasesOnARolledBackService(t *testing.T) {
	g := newErasureRig(t, keepingPolicy)
	user := g.account(t) // consent 2026-12-08
	if err := g.st.GrantConsent(context.Background(), user, erasingPolicy, nil); err != nil {
		t.Fatal(err)
	}
	g.withdraw(t, user)
	g.erased(t, user)
	if due, done := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erase_due_at IS NOT NULL`, user),
		g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erased_at IS NOT NULL`, user); due != 1 || done != 1 {
		t.Errorf("job marks: due %d, done %d, want the newer consent's row only", due, done)
	}
}

// One inline erasure at a time per instance: while one runs, a withdrawal answers 204 and leaves its job to the tick, a
// grant answers 503, and the tick finishes the job.
func TestOnlyOneInlineErasureRunsPerInstance(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	ctx := context.Background()
	user := g.account(t)
	busy := count(metrics.HealthErasures.WithLabelValues("withdrawal", "busy"))
	g.h.inlineErasure.Lock() // an erasure of another request is running
	g.withdraw(t, user)
	g.everythingStays(t, user)
	if got := count(metrics.HealthErasures.WithLabelValues("withdrawal", "busy")) - busy; got != 1 {
		t.Errorf("{withdrawal,busy} rose by %v, want 1", got)
	}
	rec := call(t, g.h.postConsent, g.user(t, user), "POST", "/v1/me/consent", `{"policy_version": "`+erasingPolicy+`"}`)
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" {
		t.Errorf("a grant while an erasure runs on the instance: %d %s", rec.Code, rec.Body)
	}
	g.h.inlineErasure.Unlock()
	if err := g.h.runDueErasures(ctx); err != nil {
		t.Fatalf("the tick: %v", err)
	}
	g.erased(t, user)
}

// slowAccountErasure makes the erasure of one account take a while without failing it.
func slowAccountErasure(t *testing.T, pool *pgxpool.Pool, user uuid.UUID, seconds float64) {
	t.Helper()
	ctx := context.Background()
	name := "slow_erase_" + strings.ReplaceAll(user.String(), "-", "")
	for _, q := range []string{
		fmt.Sprintf(`CREATE FUNCTION public.%s() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN PERFORM pg_sleep(%g); RETURN OLD; END $$`, name, seconds),
		`CREATE TRIGGER ` + name + ` BEFORE DELETE ON public.daily_scores FOR EACH ROW WHEN (OLD.user_id = '` + user.String() + `')
			EXECUTE FUNCTION public.` + name + `()`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS `+name+` ON public.daily_scores`)
		_, _ = pool.Exec(ctx, `DROP FUNCTION IF EXISTS public.`+name+`()`)
	})
}

// The grant's second attempt does not use the request's own context: the erasure before it may have spent it. Here the
// request's deadline passes while the erasure runs, and the grant still lands.
func TestTheGrantsSecondAttemptOutlivesTheRequestContext(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	user := g.account(t)
	release := failAccountErasure(t, g.pool, user)
	g.withdraw(t, user) // the inline erasure fails: the job is pending
	release()
	slowAccountErasure(t, g.pool, user, 2)

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	r := httptest.NewRequest(http.MethodPost, "/v1/me/consent", strings.NewReader(`{"policy_version": "`+erasingPolicy+`"}`)).WithContext(ctx)
	rec := httptest.NewRecorder()
	g.h.postConsent(rec, asUser(r, g.user(t, user)))
	if ctx.Err() == nil {
		t.Fatal("the fixture's erasure did not outlast the request's deadline")
	}
	if rec.Code != http.StatusNoContent {
		t.Fatalf("a grant whose request context expired during the erasure: %d %s, want 204", rec.Code, rec.Body)
	}
	if c := g.user(t, user).Consent; c == nil || c.PolicyVersion != erasingPolicy {
		t.Errorf("consent after the grant: %+v", c)
	}
	g.erased(t, user)
}

// holdApplyLock holds the account's apply lock the way a running erasure does, until the returned function runs.
func holdApplyLock(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) (release func()) {
	t.Helper()
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`, user.String()); err != nil {
		t.Fatal(err)
	}
	released := false
	var mu sync.Mutex
	release = func() {
		mu.Lock()
		defer mu.Unlock()
		if !released {
			released = true
			_ = tx.Rollback(ctx)
		}
	}
	t.Cleanup(release)
	return release
}

// While an erasure of the account is pending (it may be running and holding the apply lock), a repeated withdrawal and a
// grant wait two seconds at most for the lock and then answer 503 with Retry-After, recording nothing, so they cannot take
// the instance's database connections. Once the lock is free the withdrawal is recorded and finishes the erasure.
func TestConsentChangesDoNotWaitBehindARunningErasure(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	user := g.account(t)
	release := failAccountErasure(t, g.pool, user)
	g.withdraw(t, user) // the inline erasure fails: the job is pending
	release()
	rev := g.count(t, `SELECT consent_rev FROM users WHERE id=$1`, user)
	rows := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1`, user)
	unlock := holdApplyLock(t, g.pool, user)

	for name, do := range map[string]func() *httptest.ResponseRecorder{
		"DELETE": func() *httptest.ResponseRecorder {
			return call(t, g.h.deleteConsent, g.user(t, user), "DELETE", "/v1/me/consent", "")
		},
		"POST": func() *httptest.ResponseRecorder {
			return call(t, g.h.postConsent, g.user(t, user), "POST", "/v1/me/consent", `{"policy_version": "`+erasingPolicy+`"}`)
		},
	} {
		start := time.Now()
		rec := do()
		if took := time.Since(start); rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "30" || took < time.Second || took > 8*time.Second {
			t.Errorf("%s behind a held lock: %d %s after %v, want 503 with Retry-After after about two seconds", name, rec.Code, rec.Body, took)
		}
	}
	if g.count(t, `SELECT consent_rev FROM users WHERE id=$1`, user) != rev || g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1`, user) != rows {
		t.Error("a request that gave up waiting recorded something")
	}
	g.everythingStays(t, user)

	unlock()
	g.withdraw(t, user) // 204: the revision moves, the pending erasure runs
	g.erased(t, user)
	if g.count(t, `SELECT consent_rev FROM users WHERE id=$1`, user) <= rev {
		t.Error("the repeated withdrawal did not move the consent revision")
	}
}

// A first withdrawal, with no pending job, keeps waiting for the lock as it always did: a busy account is no reason to
// refuse it.
func TestAFirstWithdrawalWaitsForTheLockAsBefore(t *testing.T) {
	g := newErasureRig(t, erasingPolicy)
	user := g.account(t)
	unlock := holdApplyLock(t, g.pool, user)
	time.AfterFunc(3*time.Second, unlock) // longer than the two seconds a pending account would wait
	start := time.Now()
	g.withdraw(t, user)
	if took := time.Since(start); took < 2500*time.Millisecond {
		t.Errorf("the first withdrawal answered after %v: it must wait for the lock, not give up after two seconds", took)
	}
	if g.user(t, user).Consent != nil {
		t.Error("the withdrawal is not recorded")
	}
	g.erased(t, user)
}
