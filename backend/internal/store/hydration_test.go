package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

func hydrationTestLog(t *testing.T) model.HydrationLogInput {
	t.Helper()
	at, err := time.Parse(time.RFC3339, "2026-12-07T23:15:00-03:00")
	if err != nil {
		t.Fatal(err)
	}
	return model.HydrationLogInput{ClientLogID: uuid.New(), VolumeML: 500, DrinkType: "coffee", LoggedAt: at,
		Timezone: "Europe/Berlin", Source: "nfc", CaffeineMG: new(17.5)}
}

func TestHydrationWritesAndChanges(t *testing.T) {
	st, _ := testStore(t)
	ctx := t.Context()
	user, other := applyUser(t, st), applyUser(t, st)
	id := uuid.New()
	tag := model.HydrationTagInput{Revision: new(0), Name: "  Bottle  ", VolumeML: 500, DrinkType: "water", DefaultMode: "ask_half"}
	got, created, err := st.PutHydrationTag(ctx, user, id, tag)
	if err != nil || !created || *got.Name != "Bottle" || got.Revision != 1 {
		t.Fatalf("create tag: %+v, %v, %v", got, created, err)
	}
	if _, created, err := st.PutHydrationTag(ctx, user, id, tag); err != nil || created {
		t.Fatalf("tag replay: %v, %v", created, err)
	}
	if _, err := st.HydrationTag(ctx, other, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign tag: %v", err)
	}
	tag.VolumeML++
	if _, _, err := st.PutHydrationTag(ctx, user, id, tag); !errors.Is(err, ErrHydrationRevision) {
		t.Fatalf("conflicting tag: %v", err)
	}
	in := hydrationTestLog(t)
	in.TagID = &id
	log, created, err := st.CreateHydrationLog(ctx, user, in)
	if err != nil || !created || *log.LocalDate != "2026-12-08" ||
		log.LoggedAt.Format(time.RFC3339) != in.LoggedAt.Format(time.RFC3339) {
		t.Fatalf("create log: %+v, %v, %v", log, created, err)
	}
	patch := model.HydrationLogPatch{Revision: new(1)}
	patch.VolumeML.Set, patch.VolumeML.Value = true, new(250)
	patch.CaffeineMG.Set = true
	if _, err := st.PatchHydrationLog(ctx, other, in.ClientLogID, patch); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign log: %v", err)
	}
	log, err = st.PatchHydrationLog(ctx, user, in.ClientLogID, patch)
	if err != nil || *log.VolumeML != 250 || log.CaffeineMG != nil || *log.EffectiveHydrationML != 250 {
		t.Fatalf("patch: %+v, %v", log, err)
	}
	if _, err := st.PatchHydrationLog(ctx, user, in.ClientLogID, patch); !errors.Is(err, ErrHydrationRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	replay, created, err := st.CreateHydrationLog(ctx, user, in)
	if err != nil || created || replay.Revision != 2 || *replay.VolumeML != 250 {
		t.Fatalf("replay after patch: %+v, %v, %v", replay, created, err)
	}
	conflict := in
	conflict.VolumeML++
	if _, _, err := st.CreateHydrationLog(ctx, user, conflict); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("conflicting replay: %v", err)
	}
	sampleID := uuid.New()
	samplePatch := model.HydrationLogPatch{Revision: new(2)}
	samplePatch.HealthKitSampleUUID.Set, samplePatch.HealthKitSampleUUID.Value = true, &sampleID
	withSample, err := st.PatchHydrationLog(ctx, user, in.ClientLogID, samplePatch)
	if err != nil || withSample.HealthKitSampleUUID == nil || *withSample.HealthKitSampleUUID != sampleID {
		t.Fatalf("set sample UUID: %v", err)
	}
	samplePatch.Revision, samplePatch.HealthKitSampleUUID.Value = new(3), nil
	withoutSample, err := st.PatchHydrationLog(ctx, user, in.ClientLogID, samplePatch)
	if err != nil || withoutSample.HealthKitSampleUUID != nil || *withoutSample.VolumeML != 250 {
		t.Fatalf("clear sample UUID while keeping volume: %v", err)
	}
	if err := st.DeleteHydrationTag(ctx, user, id); err != nil {
		t.Fatal(err)
	}
	days, err := st.HydrationDays(ctx, user, "2026-12-07", "2026-12-08")
	if err != nil || len(days) != 2 || days[0].LogCount != 0 || days[1].TotalML != 250 || days[1].LogCount != 1 {
		t.Fatalf("daily range: %+v, %v", days, err)
	}
	for range 2 {
		if err := st.DeleteHydrationLog(ctx, user, in.ClientLogID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, in); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("tombstone create: %v", err)
	}
	if _, err := st.PatchHydrationLog(ctx, user, in.ClientLogID, patch); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("tombstone patch: %v", err)
	}
	page, err := st.HydrationChanges(ctx, user, "", 1)
	if err != nil || !page.HasMore || len(page.Tags) != 1 || page.Tags[0].Name != nil ||
		page.Tags[0].CreatedAt != nil || page.Tags[0].DeletedAt == nil || len(page.Logs) != 0 {
		t.Fatalf("first page: %+v, %v", page, err)
	}
	page, err = st.HydrationChanges(ctx, user, page.NextCursor, 1)
	if err != nil || page.HasMore || len(page.Logs) != 1 || page.Logs[0].LoggedAt != nil ||
		page.Logs[0].LocalDate != nil || page.Logs[0].DeletedAt == nil {
		t.Fatalf("second page: %+v, %v", page, err)
	}
	empty, err := st.HydrationChanges(ctx, user, page.NextCursor, 1)
	if err != nil || empty.NextCursor != page.NextCursor || empty.HasMore || len(empty.Logs)+len(empty.Tags) != 0 {
		t.Fatalf("unchanged page: %+v, %v", empty, err)
	}
	if got, created, err := st.PutHydrationTag(ctx, user, id, tag); err != nil || !created || got.Revision != 3 {
		t.Fatalf("revived tag: %+v, %v, %v", got, created, err)
	}
	in.ClientLogID = uuid.New()
	if err := st.DeleteHydrationLog(ctx, user, in.ClientLogID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, in); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("unknown log tombstone: %v", err)
	}
}

func TestHydrationExportAndErasure(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	tag := model.HydrationTagInput{Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"}
	for range 100 {
		if _, _, err := st.PutHydrationTag(ctx, user, uuid.New(), tag); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.PutHydrationTag(ctx, user, uuid.New(), tag); !errors.Is(err, ErrHydrationTagLimit) {
		t.Fatalf("cap: %v", err)
	}
	first, second := hydrationTestLog(t), hydrationTestLog(t)
	first.ClientLogID, second.ClientLogID = uuid.MustParse("00000000-0000-4000-8000-000000000001"), uuid.MustParse("00000000-0000-4000-8000-000000000002")
	for _, in := range []model.HydrationLogInput{second, first} {
		if _, _, err := st.CreateHydrationLog(ctx, user, in); err != nil {
			t.Fatal(err)
		}
	}
	page, err := st.ExportHydration(ctx, user, "", 1)
	if err != nil || page.Tags == nil || len(*page.Tags) != 100 || len(page.Logs) != 1 || page.Logs[0].ClientLogID != first.ClientLogID || page.NextAfter == nil {
		t.Fatalf("first export page: %+v, %v", page, err)
	}
	if err := st.DeleteHydrationLog(ctx, user, first.ClientLogID); err != nil {
		t.Fatal(err)
	}
	page, err = st.ExportHydration(ctx, user, *page.NextAfter, 1)
	if err != nil || page.Tags != nil || len(page.Logs) != 1 || page.Logs[0].ClientLogID != second.ClientLogID || page.NextAfter != nil {
		t.Fatalf("second export page: %+v, %v", page, err)
	}
	if err := st.DeleteUser(ctx, user); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"hydration_tags", "hydration_logs", "hydration_sync_state"} {
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE user_id=$1", user).Scan(&count); err != nil || count != 0 {
			t.Fatalf("%s after account deletion: %d, %v", table, count, err)
		}
	}
}

func TestHydrationChangesCannotSkipConcurrentWrites(t *testing.T) {
	st, pool := testStore(t)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	user := applyUser(t, st)
	// Stall writer one after the sequence bump but before its insert commits.
	_, err := pool.Exec(ctx, `CREATE FUNCTION hold_hydration_tag() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN PERFORM pg_advisory_xact_lock(834014); RETURN NEW; END $$;
	CREATE TRIGGER hold_hydration_tag BEFORE INSERT ON hydration_tags
	FOR EACH ROW EXECUTE FUNCTION hold_hydration_tag()`)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = lock.Rollback(ctx) }()
	if _, err := lock.Exec(ctx, "SELECT pg_advisory_xact_lock(834014)"); err != nil {
		t.Fatal(err)
	}
	wait := func(query string) {
		t.Helper()
		for {
			var blocked bool
			if err := pool.QueryRow(ctx, query).Scan(&blocked); err != nil {
				t.Fatal(err)
			}
			if blocked {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	tagDone, logDone := make(chan error, 1), make(chan error, 1)
	tagID, input := uuid.New(), hydrationTestLog(t)
	go func() {
		_, _, err := st.PutHydrationTag(ctx, user, tagID, model.HydrationTagInput{
			Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"})
		tagDone <- err
	}()
	wait("SELECT EXISTS (SELECT FROM pg_stat_activity WHERE wait_event='advisory' AND query LIKE 'INSERT INTO hydration_tags%')")
	go func() {
		_, _, err := st.CreateHydrationLog(ctx, user, input)
		logDone <- err
	}()
	wait("SELECT EXISTS (SELECT FROM pg_stat_activity WHERE wait_event_type='Lock' AND query LIKE 'INSERT INTO hydration_sync_state%')")
	page, err := st.HydrationChanges(ctx, user, "", 1)
	if err != nil || len(page.Tags)+len(page.Logs) != 0 || page.HasMore {
		t.Fatalf("uncommitted page: %+v, %v", page, err)
	}
	if err := lock.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	for _, done := range []chan error{tagDone, logDone} {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	page, err = st.HydrationChanges(ctx, user, page.NextCursor, 1)
	if err != nil || !page.HasMore || len(page.Tags) != 1 || page.Tags[0].TagID != tagID {
		t.Fatalf("first committed page: %+v, %v", page, err)
	}
	page, err = st.HydrationChanges(ctx, user, page.NextCursor, 1)
	if err != nil || page.HasMore || len(page.Logs) != 1 || page.Logs[0].ClientLogID != input.ClientLogID {
		t.Fatalf("second committed page: %+v, %v", page, err)
	}
}
