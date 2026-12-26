package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

func TestHealthKitWithdrawalHonoredByBothSyncStages(t *testing.T) {
	ctx := context.Background()
	owner, root := testStore(t)
	cfg := root.Config()
	cfg.AfterConnect = func(ctx context.Context, c *pgx.Conn) error {
		_, err := c.Exec(ctx, `SET ROLE ryft_ingest`)
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	ingest := New(pool)
	user, device, sample := uuid.New(), uuid.New(), uuid.New()
	if _, err := owner.EnsureUser(ctx, Identity{ID: user}); err != nil {
		t.Fatal(err)
	}
	grant := func() *model.Consent {
		t.Helper()
		if err := owner.GrantConsent(ctx, user, "2026-01-01", nil); err != nil {
			t.Fatal(err)
		}
		profile, _, err := ingest.GetUser(ctx, user)
		if err != nil || profile.Consent == nil {
			t.Fatalf("read fixture grant: %v", err)
		}
		return profile.Consent
	}
	withdraw := func() {
		t.Helper()
		if err := owner.RevokeConsent(ctx, user); err != nil {
			t.Fatal(err)
		}
	}
	count := func(sql string, want int) {
		t.Helper()
		var got int
		if err := root.QueryRow(ctx, sql, user).Scan(&got); err != nil || got != want {
			t.Fatalf("%s: got %d, want %d (%v)", sql, got, want, err)
		}
	}
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	req := model.SyncRequest{DeviceID: device, Samples: []model.Sample{
		{ID: &sample, Type: "steps", Start: start, End: start.Add(time.Minute), Value: 10, Unit: "count", Source: "fixture"},
	}}
	old := grant()
	withdraw()
	if _, _, err := ingest.WriteHealthKitRecords(ctx, user, old, req); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("stale grant wrote health records: %v", err)
	}
	count(`SELECT count(*) FROM devices WHERE user_id=$1`, 0)
	count(`SELECT count(*) FROM samples WHERE user_id=$1`, 0)
	count(`SELECT count(*) FROM user_sources WHERE user_id=$1`, 0)
	active := grant()
	if _, _, err := ingest.WriteHealthKitRecords(ctx, user, old, req); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("new consent revived a withdrawn grant: %v", err)
	}
	if got, sourceErr, err := ingest.WriteHealthKitRecords(ctx, user, active, req); err != nil || sourceErr != nil || got.Samples != 1 {
		t.Fatalf("current grant: %+v, %v, %v", got, sourceErr, err)
	}
	withdraw()
	cursor := &model.HealthKitCursor{Stream: "steps", Sequence: 1, Value: "opaque-fixture"}
	workout := model.Workout{ID: uuid.New(), Activity: "walking", Start: start, End: start.Add(time.Hour), Source: "fixture"}
	apply := Apply{
		Days: []string{"2026-01-01"}, Workouts: []model.Workout{workout}, Loc: time.UTC,
		Deleted: []model.DeletedRecord{{Kind: model.DeletedSample, ID: sample}, {Kind: model.DeletedWorkout, ID: uuid.New()}},
	}
	if _, err := ingest.ApplyHealthKit(ctx, user, active, device, cursor, apply); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("withdrawal after upload allowed further processing: %v", err)
	}
	if err := ingest.RecordHealthKitSync(ctx, user, active, device, map[string]any{"samples": 1}); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("withdrawal after upload allowed summary write: %v", err)
	}
	count(`SELECT count(*) FROM samples WHERE user_id=$1`, 1)
	count(`SELECT count(*) FROM workouts WHERE user_id=$1`, 0)
	count(`SELECT count(*) FROM score_queue WHERE user_id=$1`, 0)
	count(`SELECT count(*) FROM workout_deletions WHERE user_id=$1`, 0)
	count(`SELECT count(*) FROM nutrition.wearable_sync_cursors WHERE user_id=$1`, 0)
	latest := grant()
	if out, err := ingest.ApplyHealthKit(ctx, user, latest, device, cursor, apply); err != nil || out.Deleted.Samples != 1 {
		t.Fatalf("fresh upload apply: %+v, %v", out, err)
	}
	count(`SELECT count(*) FROM samples WHERE user_id=$1`, 0)
	count(`SELECT count(*) FROM workouts WHERE user_id=$1`, 1)
	count(`SELECT count(*) FROM score_queue WHERE user_id=$1`, 1)
	count(`SELECT count(*) FROM nutrition.wearable_sync_cursors WHERE user_id=$1`, 1)
	count(`SELECT count(*) FROM workout_deletions WHERE user_id=$1`, 1)
}

func TestHealthKitAcceptsLiveWorkoutWithFoldRecord(t *testing.T) {
	owner, pool := testStore(t)
	ingest := New(dupRolePool(t, pool, "ryft_ingest"))
	ctx := t.Context()
	user := dupUser(t, owner)
	live, folded, kept := uuid.New(), uuid.New(), uuid.New()
	start := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	// A previous image reinserted live during rollback. Neither folded nor kept
	// is stored, but folded must still be rejected.
	if _, err := pool.Exec(ctx, `INSERT INTO workout_folds (user_id,id,kept_id)
		VALUES ($1,$2,$4), ($1,$3,$4)`, user, live, folded, kept); err != nil {
		t.Fatal(err)
	}
	liveWorkout := model.Workout{ID: live, Activity: "running", Start: start, End: start.Add(time.Hour), Source: "synthetic"}
	if _, err := owner.UpsertWorkouts(ctx, user, []model.Workout{liveWorkout}); err != nil {
		t.Fatal(err)
	}
	liveWorkout.Activity = "walking"
	foldedWorkout := liveWorkout
	foldedWorkout.ID = folded
	req := model.SyncRequest{DeviceID: uuid.New(), Workouts: []model.Workout{liveWorkout, foldedWorkout}}
	out, err := ingest.ApplyHealthKit(ctx, user, nil, req.DeviceID, nil, Apply{Workouts: req.Workouts, Loc: time.UTC})
	if err != nil || out.WorkoutSourceError != nil {
		t.Fatalf("write workouts: %v, source metadata: %v", err, out.WorkoutSourceError)
	}
	if out.Workouts != 1 {
		t.Fatal("only the live workout should be eligible and updated")
	}
	got, err := owner.WorkoutsBetween(ctx, user, start, start.Add(time.Hour))
	if err != nil || len(got) != 1 || got[0].ID != live || got[0].Activity != "walking" {
		t.Fatalf("live workout was not updated or the folded workout was reinserted: %v", err)
	}
}

func TestHealthKitWorkoutApplyRollsBack(t *testing.T) {
	owner, pool := testStore(t)
	ingest := New(dupRolePool(t, pool, "ryft_ingest"))
	ctx := t.Context()
	user := dupUser(t, owner)
	start := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	old := dupWorkout(t, pool, user, "fixture", start)
	replacement := model.Workout{ID: uuid.New(), Activity: "running", Start: start, End: start.Add(time.Hour), Source: "fixture"}
	fail := errors.New("fixture outbox failure")
	apply := Apply{
		Workouts: []model.Workout{replacement}, Loc: time.UTC,
		Deleted: []model.DeletedRecord{{Kind: model.DeletedWorkout, ID: old}},
		Emit:    func(pgx.Tx, []string) error { return fail },
	}
	device := uuid.New()
	if _, err := ingest.ApplyHealthKit(ctx, user, nil, device, nil, apply); !errors.Is(err, fail) {
		t.Fatalf("apply should reach the failing emit, got %v", err)
	}
	if count(t, pool, `SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2`, user, old) != 1 ||
		count(t, pool, `SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2`, user, replacement.ID) != 0 {
		t.Fatal("the failed transaction changed the live workouts")
	}
	for _, table := range []string{"workout_deletions", "workout_folds", "score_queue", "outbox"} {
		if count(t, pool, `SELECT count(*) FROM `+table+` WHERE user_id=$1`, user) != 0 {
			t.Errorf("the failed transaction committed a row in %s", table)
		}
	}
	apply.Emit = (&emitter{user: user}).emit
	out, err := ingest.ApplyHealthKit(ctx, user, nil, device, nil, apply)
	if err != nil || out.Workouts != 1 || out.Deleted.Workouts != 1 || out.Folded != 0 {
		t.Fatalf("retry result %+v, error %v", out, err)
	}
	if count(t, pool, `SELECT count(*) FROM workout_deletions WHERE user_id=$1 AND id=$2`, user, old) != 1 ||
		count(t, pool, `SELECT count(*) FROM outbox WHERE user_id=$1`, user) != 1 {
		t.Fatal("the successful retry should commit the deletion marker and outbox event")
	}
}

// Both the initial sign-in and the conflict branch of EnsureUser run as ingest.
func TestIngestIdentityColumns(t *testing.T) {
	_, root := testStore(t)
	ingest := New(dupRolePool(t, root, "ryft_ingest"))
	id := Identity{ID: uuid.New(), Name: "First", Provider: "apple", Email: "first@example.test"}
	for _, name := range []string{"First", "Second"} {
		id.Name = name
		user, err := ingest.EnsureUser(t.Context(), id)
		if err != nil || user.ID != id.ID || user.Name != name {
			t.Fatalf("identity upsert: %v", err)
		}
	}
}
