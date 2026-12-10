package scoring

import (
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/train"
)

func TestEngineStrainGrantAtWrite(t *testing.T) {
	const day, policy = "2026-12-10", "2026-12-17"
	for _, tc := range []struct {
		name       string
		sex        string
		change     string
		writeFirst bool
		want       float64
	}{
		{"current grant", "female", "", false, 15.3},
		{"withdraw then write", "female", "withdraw", false, 0},
		{"replace then write", "female", "replace", false, 0},
		{"write then withdraw", "female", "withdraw", true, 15.3},
		{"write then replace", "female", "replace", true, 15.3},
		{"neutral then withdraw", "unspecified", "withdraw", false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st, engine, user := engineStore(t)
			ctx := t.Context()
			st.PrivacyPolicyVersion = policy
			if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
				t.Fatal(err)
			}
			patch := model.UserPatch{MaxHR: ptrTo(188)}
			patch.Sex.Set, patch.Sex.Value = true, &tc.sex
			if _, err := st.UpdateUser(ctx, user, patch, nil); err != nil {
				t.Fatal(err)
			}
			s := stepSeed{t: t, st: st, user: user, loc: time.UTC}
			s.heartRate(156, day+" 12:00", day+" 13:01")
			s.workoutAvg("running", 156, day+" 12:00", day+" 13:01")
			sameDay := s.workout
			s.workoutAvg("cycling", 156, "2026-12-09 23:30", day+" 00:30")
			crossing := s.workout
			p, err := engine.scoreSteps(ctx, user, day)
			if err != nil {
				t.Fatal(err)
			}
			if tc.change == "" {
				// Fail the daily SQL after the workout updates. Both updates must roll back.
				row := scoreRow(p)
				row.Day = "invalid-date"
				row.HeartZoneGrant = nil
				if _, err := st.UpsertDailyScore(ctx, user, row); err == nil {
					t.Fatal("invalid daily score was accepted")
				}
				for _, id := range []uuid.UUID{sameDay, crossing} {
					w, err := st.Workout(ctx, user, id)
					if err != nil || w.TRIMP != nil {
						t.Fatalf("failed day left a workout load (read error %v)", err)
					}
				}
			}
			write := func(wantErr error) {
				t.Helper()
				if _, err := engine.persist(ctx, user, p); !errors.Is(err, wantErr) {
					t.Fatalf("persist error %v, want %v", err, wantErr)
				}
			}
			if tc.writeFirst {
				write(nil)
			}
			if tc.change != "" {
				if err := st.RevokeConsent(ctx, user); err != nil {
					t.Fatal(err)
				}
				if tc.change == "replace" {
					// Even a new grant of the same naming version has a different row ID.
					if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
						t.Fatal(err)
					}
				}
			}
			var wantErr error
			if tc.change != "" {
				wantErr = store.ErrConsentChanged
			}
			write(wantErr) // includes a stale redelivery after a successful write
			rows := scoresByDay(t, st, user, day, day)
			if tc.want == 0 && len(rows) != 0 || tc.want != 0 && deref(rows[day].Strain) != tc.want {
				t.Fatalf("unexpected stored daily Strain for %s", tc.name)
			}
			for _, id := range []uuid.UUID{sameDay, crossing} {
				w, err := st.Workout(ctx, user, id)
				if err != nil {
					t.Fatal(err)
				}
				if tc.want == 0 {
					if w.Strain != nil || w.TRIMP != nil || w.ZoneMinutes != nil || w.ModelVersion != nil {
						t.Fatal("stale pass wrote a workout load")
					}
				} else if deref(w.Strain) != tc.want || deref(w.TRIMP) <= 0 {
					t.Fatalf("expected workout Strain %.1f and measured TRIMP", tc.want)
				}
			}
		})
	}
}

// An otherwise unguarded row must still take the Strain grant lock, even with no workouts.
// A valid same-version consent on another account cannot authorize the pass.
func TestStrainGrantBelongsToTheScoredAccount(t *testing.T) {
	st, _, owner := engineStore(t)
	ctx := t.Context()
	other := uuid.New()
	if _, err := st.EnsureUser(ctx, store.Identity{ID: other}); err != nil {
		t.Fatal(err)
	}
	const policy = "2026-12-17"
	for _, user := range []uuid.UUID{owner, other} {
		if err := st.GrantConsent(ctx, user, policy, nil); err != nil {
			t.Fatal(err)
		}
	}
	u, _, err := st.GetUser(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range []store.ScoreRow{{StrainSexGrant: u.Consent}, {AdmissionGrant: u.Consent}} {
		row.DailyScore = model.DailyScore{Day: "2026-12-10", Strain: ptrTo(15.3)}
		if _, err := st.UpsertDailyScore(ctx, other, row); !errors.Is(err, store.ErrConsentChanged) {
			t.Fatalf("expected the other account's grant to differ: %v", err)
		}
		if len(scoresByDay(t, st, other, row.Day, row.Day)) != 0 {
			t.Fatal("foreign grant wrote a daily score")
		}
	}
}

func TestMidpointWithdrawalWithoutWorkouts(t *testing.T) {
	st, engine, user := engineStore(t)
	ctx := t.Context()
	const day = "2026-12-10"
	p, err := engine.scoreSteps(ctx, user, day)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.persist(ctx, user, p); !errors.Is(err, store.ErrConsentChanged) {
		t.Fatalf("persist after withdrawal: %v", err)
	}
	if len(scoresByDay(t, st, user, day, day)) != 0 {
		t.Fatal("stale empty day was written")
	}
	if err := engine.ComputeDay(ctx, user, day); !errors.Is(err, ErrNoConsent) {
		t.Fatalf("redelivered day after withdrawal: %v", err)
	}
}

func TestMovedSessionWorkoutLoadAtWrite(t *testing.T) {
	admin := os.Getenv("RYFT_TEST_POSTGRES_URL")
	if admin == "" {
		t.Skip("set RYFT_TEST_POSTGRES_URL to a throwaway Postgres server")
	}
	st, pool, engine := engineDB(t, admin)
	user := restingUser(t, st, "2026-12-08")
	ctx := t.Context()
	day := start.Format(time.DateOnly)
	session := newBuilder().add(library(t)["back-squat"], 5, 5, kg(100)).s
	session.Status = model.SessionInProgress
	if _, err := st.SaveSession(ctx, user, session); err != nil {
		t.Fatal(err)
	}
	end := start.Add(time.Hour)
	if err := st.CompleteSession(ctx, user, session.ID, store.Completion{EndedAt: end}); err != nil {
		t.Fatal(err)
	}
	seed := stepSeed{t: t, st: st, user: user, loc: time.UTC}
	seed.heartRate(150, day+" 17:30", day+" 17:55")
	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	wid := train.SessionWorkoutID(user, session.ID)
	// Include strain_measured, which the workout detail reader does not expose.
	loadSnapshot := func() string {
		t.Helper()
		var snapshot string
		if err := pool.QueryRow(ctx, `SELECT jsonb_build_array(strain, strain_measured, trimp, zone_minutes, model_version)::text
			FROM workouts WHERE user_id=$1 AND id=$2`, user, wid).Scan(&snapshot); err != nil {
			t.Fatal(err)
		}
		return snapshot
	}
	priorLoad := loadSnapshot()
	before, err := st.Workout(ctx, user, wid)
	if err != nil || before.TRIMP == nil || *before.TRIMP <= 0 || before.Strain == nil || before.ZoneMinutes == nil || before.ModelVersion == nil {
		t.Fatalf("expected a scored session workout: %v", err)
	}
	priorDay := scoresByDay(t, st, user, day, day)[day]
	session, err = st.Session(ctx, user, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	shortEnd := start.Add(20 * time.Minute)
	session.EndedAt = &shortEnd
	if saved, err := st.SaveSession(ctx, user, session); err != nil || saved.Conflict {
		t.Fatalf("edit session end: %v", err)
	}
	p, err := engine.scoreSteps(ctx, user, day)
	if err != nil {
		t.Fatal(err)
	}
	if moved := scoreRow(p).ResetWorkoutLoads; len(moved) != 1 || moved[0].ID != wid {
		t.Fatal("moved workout did not reach the daily write")
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, err := engine.persist(ctx, user, p); !errors.Is(err, store.ErrConsentChanged) {
		t.Fatalf("stale session pass: %v", err)
	}
	after, err := st.Workout(ctx, user, wid)
	if err != nil || !after.End.Equal(shortEnd) || loadSnapshot() != priorLoad ||
		!reflect.DeepEqual(priorDay, scoresByDay(t, st, user, day, day)[day]) {
		t.Fatalf("time edit should keep the prior load and day on withdrawal: %v", err)
	}
	if err := st.GrantConsent(ctx, user, "2026-12-08", nil); err != nil {
		t.Fatal(err)
	}
	shortEnd = start.Add(25 * time.Minute)
	if saved, err := st.SaveSession(ctx, user, session); err != nil || saved.Conflict {
		t.Fatalf("second time edit: %v", err)
	}
	if err := engine.ComputeDay(ctx, user, day); err != nil {
		t.Fatal(err)
	}
	after, err = st.Workout(ctx, user, wid)
	if err != nil || after.TRIMP == nil || *after.TRIMP != 0 || after.Strain == nil || after.ModelVersion == nil ||
		!after.End.Equal(shortEnd) || deref(scoresByDay(t, st, user, day, day)[day].StrengthMin) != 25 {
		t.Fatalf("fresh pass should score the shortened workout and day: %v", err)
	}
}
