package scoring

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/testsupport/testdb"
	"github.com/timkrebs/ryft/internal/train"
)

// Integration test, opt-in like internal/db's: RYFT_TEST_POSTGRES_URL.
func engineStore(t *testing.T) (*store.Store, *Engine, uuid.UUID) {
	t.Helper()
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, _, engine := engineDB(t, admin)
	ctx := context.Background()
	user := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: ptrTo("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "test", nil); err != nil {
		t.Fatal(err)
	}
	return st, engine, user
}

// engineDB is a fresh database on the server admin names, migrated and seeded,
// dropped after the test: the store, its pool and an engine on it.
func engineDB(t *testing.T, admin string) (*store.Store, *pgxpool.Pool, *Engine) {
	t.Helper()
	ctx := context.Background()
	root, err := db.Connect(ctx, admin, 2)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	// The roles first: tests of other packages migrate on this server at the same time.
	if err := db.EnsureServiceRoles(ctx, root); err != nil {
		t.Fatal(err)
	}
	// A copy of the migrated template (testdb), dropped after the test; seeded here, as
	// Seed is Go code the template's key does not cover.
	_, dsn := testdb.Fresh(t, admin, "ryft_enginetest")
	pool, err := db.Connect(ctx, dsn, 4)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	if err := db.Seed(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	return st, pool, NewEngine(st, quiet)
}

func ptrTo[T any](v T) *T { return &v }

// A completed session on a day without heart rate: the day gets a strain from
// the muscular load, a workout is created for the session, and when a
// matching HealthKit strength workout syncs later the load moves to it.
func TestEngineScoresStrengthSessions(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	lib := library(t)
	sq, bp, row := lib["back-squat"], lib["bench-press"], lib["barbell-row"]
	day := "2026-10-18"
	b := newBuilder().add(sq, 5, 5, kg(112)).add(bp, 5, 5, kg(80)).add(row, 5, 5, kg(72))
	s := b.s
	s.Status = model.SessionInProgress
	end := start.Add(60 * time.Minute)
	s.EndedAt = &end
	if _, err := st.SaveSession(ctx, user, s); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteSession(ctx, user, s.ID, store.Completion{EndedAt: end}); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	scores, err := st.DailyScores(ctx, user, day, day)
	if err != nil || len(scores) != 1 {
		t.Fatalf("scores: %v %v", scores, err)
	}
	d := scores[0]
	if d.Strain == nil || *d.Strain < 7 || d.StrengthMin == nil || *d.StrengthMin != 60 || d.VolumeKG == nil || *d.VolumeKG != 6600 {
		t.Fatalf("day without heart rate scored from the session: strain %v min %v volume %v", d.Strain, d.StrengthMin, d.VolumeKG)
	}
	load, _ := st.DayLoadOf(ctx, user, day)
	if ds := DayStrainFrom(load); ds == nil || ds.MuscularTRIMP == 0 || ds.HRMin != 0 {
		t.Fatalf("DayStrain on a session-only day: %+v", ds)
	}
	wid := train.SessionWorkoutID(user, s.ID)
	w, err := st.Workout(ctx, user, wid)
	if err != nil || w.Source != model.SessionSource || w.Strain == nil || *w.Strain != *d.Strain || w.SessionID == nil ||
		w.ModelVersion == nil || *w.ModelVersion != ModelVersion {
		t.Fatalf("created workout: %+v %v", w, err)
	}
	got, _ := st.Session(ctx, user, s.ID)
	if got.WorkoutID == nil || *got.WorkoutID != wid || got.MuscularTRIMP == nil || *got.Strain != *d.Strain {
		t.Fatalf("session load and workout: %+v", got)
	}

	// The watch's strength workout arrives and overlaps the session.
	hk := model.Workout{ID: uuid.New(), Activity: "strength", Start: start.Add(-5 * time.Minute), End: end.Add(2 * time.Minute), Source: "Apple Watch"}
	if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{hk}); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Workout(ctx, user, wid); err == nil {
		t.Fatal("the created workout goes once a HealthKit workout carries the load")
	}
	w, err = st.Workout(ctx, user, hk.ID)
	if err != nil || w.SessionID == nil || *w.SessionID != s.ID || w.MuscularLoad == nil {
		t.Fatalf("the HealthKit workout carries the session: %+v %v", w, err)
	}
	got, _ = st.Session(ctx, user, s.ID)
	if *got.WorkoutID != hk.ID {
		t.Fatal("the session points at the HealthKit workout")
	}

	// Deleting the session takes its load off the workout and the day.
	if _, err := st.DeleteSession(ctx, user, s.ID); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	w, _ = st.Workout(ctx, user, hk.ID)
	if w.SessionID != nil || w.MuscularLoad != nil {
		t.Fatalf("detached after deletion: %+v", w)
	}
	scores, _ = st.DailyScores(ctx, user, day, day)
	if scores[0].Strain != nil || scores[0].StrengthMin != nil {
		t.Fatalf("no strain left without heart rate or sessions: %+v", scores[0])
	}
}

// When a matching HealthKit strength workout syncs after a session was scored, the load moves to it but the day's
// strain and muscular TRIMP stay as they were: the inputs differ only by the workout row (no heart rate). One
// workout carries the session, the created one is gone. Contract: docs/API.md, POST /v1/sessions/{id}/complete
// (the load moves, workout_id changes).
func TestEngineStrainUnchangedByTheMatch(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server to run engine tests")
	}
	st, pool, engine := engineDB(t, admin)
	ctx := context.Background()
	user := uuid.New() // engineStore's account, built here so the test has the pool
	if _, err := st.EnsureUser(ctx, store.Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpdateUser(ctx, user, model.UserPatch{TZ: ptrTo("UTC")}, nil); err != nil {
		t.Fatal(err)
	}
	if err := st.GrantConsent(ctx, user, "test", nil); err != nil {
		t.Fatal(err)
	}
	lib := library(t)
	day := "2026-10-18"
	s := newBuilder().add(lib["back-squat"], 5, 5, kg(112)).add(lib["bench-press"], 5, 5, kg(80)).s
	s.Status = model.SessionInProgress
	end := start.Add(60 * time.Minute)
	s.EndedAt = &end
	if _, err := st.SaveSession(ctx, user, s); err != nil {
		t.Fatal(err)
	}
	if err := st.CompleteSession(ctx, user, s.ID, store.Completion{EndedAt: end}); err != nil {
		t.Fatal(err)
	}
	scored := func() (strain, muscular float64) {
		t.Helper()
		if err := engine.ComputeDay(ctx, user, day); err != nil {
			t.Fatal(err)
		}
		scores, err := st.DailyScores(ctx, user, day, day)
		if err != nil || len(scores) != 1 || scores[0].Strain == nil {
			t.Fatalf("scores: %+v %v", scores, err)
		}
		load, err := st.DayLoadOf(ctx, user, day)
		if err != nil {
			t.Fatal(err)
		}
		if ds := DayStrainFrom(load); ds == nil || ds.HRMin != 0 || load.MuscularTRIMP == nil || *load.MuscularTRIMP <= 0 {
			t.Fatalf("a session-only day: %+v %+v", ds, load)
		}
		return *scores[0].Strain, *load.MuscularTRIMP
	}
	strain0, muscular0 := scored()

	hk := model.Workout{ID: uuid.New(), Activity: "strength", Start: start.Add(-5 * time.Minute), End: end.Add(2 * time.Minute), Source: "Apple Watch"}
	if _, err := st.UpsertWorkouts(ctx, user, []model.Workout{hk}); err != nil {
		t.Fatal(err)
	}
	strain1, muscular1 := scored()
	if strain1 != strain0 || muscular1 != muscular0 {
		t.Fatalf("the match moved the day: strain %v -> %v, muscular TRIMP %v -> %v", strain0, strain1, muscular0, muscular1)
	}
	var carrying, carryingHK, created int
	if err := pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE session_id = $2), count(*) FILTER (WHERE session_id = $2 AND id = $3),
		count(*) FILTER (WHERE source = $4) FROM workouts WHERE user_id = $1`, user, s.ID, hk.ID, model.SessionSource).
		Scan(&carrying, &carryingHK, &created); err != nil {
		t.Fatal(err)
	}
	if carrying != 1 || carryingHK != 1 || created != 0 {
		t.Fatalf("workouts carrying the session %d (the HealthKit one %d), want 1 and 1; %s workouts left %d, want 0",
			carrying, carryingHK, model.SessionSource, created)
	}
}

// D135 and D138 through the day pass: a session is scored against the best
// e1RM of the 90 days before it, so a peak 200 days earlier (an imported one,
// say) leaves it alone, and its own sets count even when stamped after
// ended_at. The numbers are strength_import_test.go's: 32.0 (not 16.3) and
// 28.1 (not 30.2). A day with nothing but the session has a strain, no
// recovery and no readiness (D137).
func TestEngineScoresAgainstTheE1RMWindow(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	lib := library(t)
	sq := lib["back-squat"]
	at := func(days int) *sessionBuilder {
		b := newBuilder()
		b.s.StartedAt = start.AddDate(0, 0, days)
		b.clock = b.s.StartedAt
		return b
	}
	save := func(b *sessionBuilder, end time.Time) {
		t.Helper()
		s := b.s
		s.Status = model.SessionInProgress
		if _, err := st.SaveSession(ctx, user, s); err != nil {
			t.Fatal(err)
		}
		if err := st.CompleteSession(ctx, user, s.ID, store.Completion{EndedAt: end}); err != nil {
			t.Fatal(err)
		}
	}
	peak := at(-200).add(sq, 1, 5, kg(140))
	save(peak, peak.clock.Add(time.Minute))
	cur := at(0).add(sq, 5, 5, kg(100))
	save(cur, start.Add(60*time.Minute))
	if err := engine.ComputeDay(ctx, user, "2026-10-18"); err != nil {
		t.Fatal(err)
	}
	got, err := st.Session(ctx, user, cur.s.ID)
	if err != nil || got.MuscularTRIMP == nil || *got.MuscularTRIMP != 32.0 || *got.Strain != 6.9 {
		t.Fatalf("scored against the 90-day best, not the old peak: %+v %v", got, err)
	}
	day, _ := st.DailyScores(ctx, user, "2026-10-18", "2026-10-18")
	if len(day) != 1 || day[0].Strain == nil || *day[0].Strain != 6.9 || day[0].Recovery != nil || day[0].Readiness != nil ||
		day[0].State != model.StateCalibrating {
		t.Fatalf("a session-only day: %+v", day)
	}

	// Two days later: 4 × 5 at 100 kg, then a top set of 3 at 110 kg at +70 min,
	// in a session that says it ended at +60 (an assumed hour).
	late := at(2).add(sq, 4, 5, kg(100))
	top := late.s.StartedAt.Add(70 * time.Minute)
	three := 3
	late.s.Exercises[0].Sets = append(late.s.Exercises[0].Sets,
		model.Set{ID: uuid.New(), SetIndex: 4, Reps: &three, WeightKG: kg(110), CompletedAt: &top, UpdatedAt: top})
	save(late, late.s.StartedAt.Add(60*time.Minute))
	if err := engine.ComputeDay(ctx, user, "2026-10-20"); err != nil {
		t.Fatal(err)
	}
	got, _ = st.Session(ctx, user, late.s.ID)
	if got.MuscularTRIMP == nil || *got.MuscularTRIMP != 28.1 {
		t.Fatalf("the top set after ended_at is part of the session's e1RM: %v", got.MuscularTRIMP)
	}
	if day, _ := st.DailyScores(ctx, user, "2026-10-20", "2026-10-20"); len(day) != 1 || day[0].StrengthMin == nil || *day[0].StrengthMin != 60 {
		t.Fatalf("minutes still come from ended_at: %+v", day)
	}
}

// D78: after a withdrawal nothing is scored, neither one day nor a range.
func TestEngineSkipsWithoutConsent(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := context.Background()
	if err := engine.ComputeDay(ctx, user, "2026-10-18"); err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := engine.ComputeDay(ctx, user, "2026-10-19"); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("ComputeDay without consent: %v", err)
	}
	if err := engine.ComputeRange(ctx, user, "2026-10-17", "2026-10-19"); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("ComputeRange without consent: %v", err)
	}
	days, err := st.DailyScores(ctx, user, "2026-10-01", "2026-10-31")
	if err != nil || len(days) != 1 || days[0].Day != "2026-10-18" {
		t.Fatalf("only the day before the withdrawal is scored: %+v %v", days, err)
	}
	// CONSENT_ENFORCE=warn (or off), before the beta opens: scored all the same (D87).
	for _, m := range []config.Mode{config.ModeWarn, config.ModeOff} {
		engine.SetConsentMode(m)
		if err := engine.ComputeDay(ctx, user, "2026-10-19"); err != nil {
			t.Fatalf("%s: %v", m, err)
		}
	}
	if days, _ := st.DailyScores(ctx, user, "2026-10-19", "2026-10-19"); len(days) != 1 {
		t.Fatal("warn scores without consent")
	}
}
