package store

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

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

// hydrationTestStore is testStore with hydration.enabled on for every account: the gated writes re-read it in their
// transaction (D478).
func hydrationTestStore(t *testing.T) (*Store, *pgxpool.Pool) {
	t.Helper()
	st, pool := testStore(t)
	if _, err := pool.Exec(t.Context(), `INSERT INTO feature_flags (key, enabled, rollout_pct) VALUES ($1, true, 100)
		ON CONFLICT (key) DO UPDATE SET enabled = true, rollout_pct = 100`, model.FlagHydration); err != nil {
		t.Fatal(err)
	}
	return st, pool
}

func TestHydrationWritesAndChanges(t *testing.T) {
	st, _ := hydrationTestStore(t)
	ctx := t.Context()
	user, other := applyUser(t, st), applyUser(t, st)
	id := uuid.New()
	tag := model.HydrationTagInput{Revision: new(0), Name: "  Bottle  ", VolumeML: 500, DrinkType: "water", DefaultMode: "ask_half"}
	got, created, err := st.PutHydrationTag(ctx, user, nil, id, tag)
	if err != nil || !created || *got.Name != "Bottle" || got.Revision != 1 {
		t.Fatalf("create tag: %+v, %v, %v", got, created, err)
	}
	if _, created, err := st.PutHydrationTag(ctx, user, nil, id, tag); err != nil || created {
		t.Fatalf("tag replay: %v, %v", created, err)
	}
	if _, err := st.HydrationTag(ctx, other, id); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign tag: %v", err)
	}
	tag.VolumeML++
	if _, _, err := st.PutHydrationTag(ctx, user, nil, id, tag); !errors.Is(err, ErrHydrationRevision) {
		t.Fatalf("conflicting tag: %v", err)
	}
	in := hydrationTestLog(t)
	in.TagID = &id
	log, created, err := st.CreateHydrationLog(ctx, user, nil, in)
	if err != nil || !created || *log.LocalDate != "2026-12-08" ||
		log.LoggedAt.Format(time.RFC3339) != in.LoggedAt.Format(time.RFC3339) {
		t.Fatalf("create log: %+v, %v, %v", log, created, err)
	}
	patch := model.HydrationLogPatch{Revision: new(1)}
	patch.VolumeML.Set, patch.VolumeML.Value = true, new(250)
	patch.CaffeineMG.Set = true
	if _, err := st.PatchHydrationLog(ctx, other, nil, in.ClientLogID, patch); !errors.Is(err, ErrNotFound) {
		t.Fatalf("foreign log: %v", err)
	}
	log, err = st.PatchHydrationLog(ctx, user, nil, in.ClientLogID, patch)
	if err != nil || *log.VolumeML != 250 || log.CaffeineMG != nil || *log.EffectiveHydrationML != 250 {
		t.Fatalf("patch: %+v, %v", log, err)
	}
	if _, err := st.PatchHydrationLog(ctx, user, nil, in.ClientLogID, patch); !errors.Is(err, ErrHydrationRevision) {
		t.Fatalf("stale revision: %v", err)
	}
	replay, created, err := st.CreateHydrationLog(ctx, user, nil, in)
	if err != nil || created || replay.Revision != 2 || *replay.VolumeML != 250 {
		t.Fatalf("replay after patch: %+v, %v, %v", replay, created, err)
	}
	conflict := in
	conflict.VolumeML++
	if _, _, err := st.CreateHydrationLog(ctx, user, nil, conflict); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("conflicting replay: %v", err)
	}
	sampleID := uuid.New()
	samplePatch := model.HydrationLogPatch{Revision: new(2)}
	samplePatch.HealthKitSampleUUID.Set, samplePatch.HealthKitSampleUUID.Value = true, &sampleID
	withSample, err := st.PatchHydrationLog(ctx, user, nil, in.ClientLogID, samplePatch)
	if err != nil || withSample.HealthKitSampleUUID == nil || *withSample.HealthKitSampleUUID != sampleID {
		t.Fatalf("set sample UUID: %v", err)
	}
	samplePatch.Revision, samplePatch.HealthKitSampleUUID.Value = new(3), nil
	withoutSample, err := st.PatchHydrationLog(ctx, user, nil, in.ClientLogID, samplePatch)
	if err != nil || withoutSample.HealthKitSampleUUID != nil || *withoutSample.VolumeML != 250 {
		t.Fatalf("clear sample UUID while keeping volume: %v", err)
	}
	if err := st.DeleteHydrationTag(ctx, user, id, 1); err != nil {
		t.Fatal(err)
	}
	days, err := st.HydrationDays(ctx, user, "2026-12-07", "2026-12-08")
	if err != nil || len(days) != 2 || days[0].LogCount != 0 || days[1].TotalML != 250 || days[1].LogCount != 1 {
		t.Fatalf("daily range: %+v, %v", days, err)
	}
	for range 2 {
		if err := st.DeleteHydrationLog(ctx, user, in.ClientLogID, false); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, nil, in); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("tombstone create: %v", err)
	}
	if _, err := st.PatchHydrationLog(ctx, user, nil, in.ClientLogID, patch); !errors.Is(err, ErrHydrationConflict) {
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
	if _, _, err := st.PutHydrationTag(ctx, user, nil, id, tag); !errors.Is(err, ErrHydrationTagDeleted) {
		t.Fatalf("setup on deleted tag: %v", err)
	}
	restore := tag
	restore.Revision = new(2)
	if got, err := st.RestoreHydrationTag(ctx, user, nil, id, restore); err != nil || got.Revision != 3 {
		t.Fatalf("restored tag revision = %d, err = %v", got.Revision, err)
	}
	in.ClientLogID = uuid.New()
	if err := st.DeleteHydrationLog(ctx, user, in.ClientLogID, false); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, nil, in); !errors.Is(err, ErrHydrationConflict) {
		t.Fatalf("unknown log tombstone: %v", err)
	}
}

func TestHydrationExportAndErasure(t *testing.T) {
	st, pool := hydrationTestStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	tag := model.HydrationTagInput{Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"}
	for range 100 {
		if _, _, err := st.PutHydrationTag(ctx, user, nil, uuid.New(), tag); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := st.PutHydrationTag(ctx, user, nil, uuid.New(), tag); !errors.Is(err, ErrHydrationTagLimit) {
		t.Fatalf("cap: %v", err)
	}
	first, second := hydrationTestLog(t), hydrationTestLog(t)
	first.ClientLogID, second.ClientLogID = uuid.MustParse("00000000-0000-4000-8000-000000000001"), uuid.MustParse("00000000-0000-4000-8000-000000000002")
	for _, in := range []model.HydrationLogInput{second, first} {
		if _, _, err := st.CreateHydrationLog(ctx, user, nil, in); err != nil {
			t.Fatal(err)
		}
	}
	page, err := st.ExportHydration(ctx, user, "", 1)
	if err != nil || page.Tags == nil || len(*page.Tags) != 100 || len(page.Logs) != 1 || page.Logs[0].ClientLogID != first.ClientLogID || page.NextAfter == nil {
		t.Fatalf("first export page: %+v, %v", page, err)
	}
	if err := st.DeleteHydrationLog(ctx, user, first.ClientLogID, false); err != nil {
		t.Fatal(err)
	}
	page, err = st.ExportHydration(ctx, user, *page.NextAfter, 1)
	if err != nil || page.Tags != nil || len(page.Logs) != 1 || page.Logs[0].ClientLogID != second.ClientLogID || page.NextAfter != nil {
		t.Fatalf("second export page: %+v, %v", page, err)
	}
	var generation uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT generation FROM hydration_sync_generation").Scan(&generation); err != nil {
		t.Fatal(err)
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
	var afterErase uuid.UUID
	if err := pool.QueryRow(ctx, "SELECT generation FROM hydration_sync_generation").Scan(&afterErase); err != nil || afterErase != generation {
		t.Fatalf("global sync generation changed on account deletion: %v", err)
	}
}

func TestHydrationChangesCannotSkipConcurrentWrites(t *testing.T) {
	st, pool := hydrationTestStore(t)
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
		_, _, err := st.PutHydrationTag(ctx, user, nil, tagID, model.HydrationTagInput{
			Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"})
		tagDone <- err
	}()
	wait("SELECT EXISTS (SELECT FROM pg_stat_activity WHERE wait_event='advisory' AND query LIKE 'INSERT INTO hydration_tags%')")
	go func() {
		_, _, err := st.CreateHydrationLog(ctx, user, nil, input)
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

// Codex r1 finding 1
func TestHydrationWriteRejectsWithdrawnGrant(t *testing.T) {
	st, pool := hydrationTestStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	if err := st.GrantConsent(ctx, user, "test-policy", nil); err != nil {
		t.Fatal(err)
	}
	admitted, _, err := st.GetUser(ctx, user)
	if err != nil || admitted.Consent == nil {
		t.Fatalf("read admitted grant: %v", err)
	}
	first, second := hydrationTestLog(t), hydrationTestLog(t)
	if _, _, err := st.CreateHydrationLog(ctx, user, admitted.Consent, first); err != nil {
		t.Fatal(err)
	}
	before, err := st.HydrationChanges(ctx, user, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, admitted.Consent, second); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Errorf("create with withdrawn grant: %v", err)
	}
	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2", user, second.ClientLogID).Scan(&count); err != nil || count != 0 {
		t.Errorf("rejected row count = %d, err = %v", count, err)
	}
	var head int64
	if err := pool.QueryRow(ctx, "SELECT last_seq FROM hydration_sync_state WHERE user_id=$1", user).Scan(&head); err != nil || head != 1 {
		t.Errorf("head after refusal = %d, err = %v", head, err)
	}
	if err := st.DeleteHydrationLog(ctx, user, first.ClientLogID, false); err != nil {
		t.Fatal(err)
	}
	deleted, err := st.HydrationChanges(ctx, user, before.NextCursor, 10)
	if err != nil || len(deleted.Logs) != 1 || deleted.Logs[0].ClientLogID != first.ClientLogID || deleted.Logs[0].DeletedAt == nil {
		t.Fatalf("change feed after erasure: %v", err)
	}
}

// Codex r1 finding 4
func TestHydrationChangesResetAfterRewind(t *testing.T) {
	st, pool := hydrationTestStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	logs := []model.HydrationLogInput{hydrationTestLog(t), hydrationTestLog(t), hydrationTestLog(t)}
	for _, in := range logs {
		if _, _, err := st.CreateHydrationLog(ctx, user, nil, in); err != nil {
			t.Fatal(err)
		}
	}
	before, err := st.HydrationChanges(ctx, user, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "DELETE FROM hydration_logs WHERE user_id=$1 AND change_seq>1", user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE hydration_sync_state SET last_seq=1 WHERE user_id=$1", user); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteHydrationLog(ctx, user, logs[0].ClientLogID, false); err != nil {
		t.Fatal(err)
	}
	if _, err := st.HydrationChanges(ctx, user, before.NextCursor, 10); !errors.Is(err, ErrHydrationSyncReset) {
		t.Errorf("ahead of head after rewind and new erasure: %v", err)
	}
	// Once the sequence catches up, only the generation can detect the rewind.
	if _, err := pool.Exec(ctx, "UPDATE hydration_sync_generation SET generation=gen_random_uuid()"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, nil, hydrationTestLog(t)); err != nil {
		t.Fatal(err)
	}
	if _, err := st.HydrationChanges(ctx, user, before.NextCursor, 10); !errors.Is(err, ErrHydrationSyncReset) {
		t.Errorf("stale generation at the new head: %v", err)
	}
	restart, err := st.HydrationChanges(ctx, user, "", 10)
	if err != nil || len(restart.Logs) != 2 || restart.Logs[0].DeletedAt == nil || restart.NextCursor == before.NextCursor {
		t.Fatalf("restart includes the missed erasure: %v", err)
	}
}

// Codex r1 finding 4
func TestHydrationRestoreTombstones(t *testing.T) {
	sql, err := os.ReadFile("../../../scripts/sql/hydration_restore_tombstones.sql")
	if err != nil {
		t.Fatal(err)
	}
	st, pool := hydrationTestStore(t)
	ctx := t.Context()
	user, absentUser := applyUser(t, st), applyUser(t, st)
	tagID, absentID, otherID := uuid.New(), uuid.New(), uuid.New()
	tag := model.HydrationTagInput{Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"}
	if _, _, err := st.PutHydrationTag(ctx, user, nil, tagID, tag); err != nil {
		t.Fatal(err)
	}
	log := hydrationTestLog(t)
	log.TagID = &tagID
	if _, _, err := st.CreateHydrationLog(ctx, user, nil, log); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteHydrationLog(ctx, user, otherID, false); err != nil {
		t.Fatal(err)
	}
	before, err := st.HydrationChanges(ctx, user, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, "UPDATE hydration_tags SET revision=4 WHERE user_id=$1 AND tag_id=$2", user, tagID); err != nil {
		t.Fatal(err)
	}
	deleted := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	reapply := func() {
		t.Helper()
		err := pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `CREATE TEMP TABLE hydration_restore_tombstones (
				kind text NOT NULL CHECK (kind IN ('tag', 'log')),
				user_id uuid NOT NULL, id uuid NOT NULL, revision int NOT NULL CHECK (revision > 0),
				deleted_at timestamptz NOT NULL,
				PRIMARY KEY (kind, user_id, id)) ON COMMIT DROP`); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO hydration_restore_tombstones VALUES
				('tag',$1,$4,3,$7), ('log',$1,$5,5,$7), ('log',$1,$6,2,$7),
				('tag',$2,$8,2,$7), ('log',$3,$8,2,$7)`,
				user, absentUser, uuid.New(), tagID, log.ClientLogID, otherID, deleted, absentID); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, string(sql))
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	reapply()
	if _, err := st.HydrationChanges(ctx, user, before.NextCursor, 10); !errors.Is(err, ErrHydrationSyncReset) {
		t.Errorf("restore must rotate the generation: %v", err)
	}
	feed, err := st.HydrationChanges(ctx, user, "", 10)
	if err != nil || len(feed.Tags) != 1 || len(feed.Logs) != 2 {
		t.Fatalf("restored feed counts: %v", err)
	}
	wantRevisions := map[uuid.UUID]int{otherID: 2, log.ClientLogID: 5}
	for _, saved := range feed.Logs {
		if saved.DeletedAt == nil || !saved.DeletedAt.Equal(deleted) || saved.TagID != nil || saved.LoggedAt != nil || saved.CaffeineMG != nil || saved.Revision != wantRevisions[saved.ClientLogID] {
			t.Error("restored log must carry only tombstone data at the required revision")
		}
	}
	if tag := feed.Tags[0]; tag.DeletedAt == nil || !tag.DeletedAt.Equal(deleted) || tag.Name != nil || tag.Revision != 5 {
		t.Error("restored tag must carry only tombstone data at copy revision plus one")
	}
	absent, err := st.HydrationChanges(ctx, absentUser, "", 10)
	if err != nil || len(absent.Tags) != 1 || absent.Tags[0].TagID != absentID || absent.Tags[0].DeletedAt == nil || absent.Tags[0].Revision != 2 {
		t.Fatalf("an absent tag and sync state are recreated as a tombstone: %v", err)
	}
	var lastSeq, uniqueSeq int64
	if err := pool.QueryRow(ctx, `SELECT last_seq, (SELECT count(DISTINCT seq) FROM (
		SELECT change_seq AS seq FROM hydration_tags WHERE user_id=$1 AND change_seq>3
		UNION ALL SELECT change_seq FROM hydration_logs WHERE user_id=$1 AND change_seq>3
	) changes) FROM hydration_sync_state WHERE user_id=$1`, user).Scan(&lastSeq, &uniqueSeq); err != nil || lastSeq != 6 || uniqueSeq != 3 {
		t.Fatalf("restored sequences = %d, %d, err = %v", lastSeq, uniqueSeq, err)
	}
	reapply()
	if err := pool.QueryRow(ctx, "SELECT last_seq FROM hydration_sync_state WHERE user_id=$1", user).Scan(&lastSeq); err != nil || lastSeq != 6 {
		t.Fatalf("equal tombstone revisions reserve no more sequences: %d, %v", lastSeq, err)
	}
}

// D396: exercise the same snapshot projection and repair used by the restore runbook.
func repairHydration(t *testing.T, tx pgx.Tx, rewind func()) {
	t.Helper()
	ctx := t.Context()
	export, err := os.ReadFile("../../../scripts/sql/hydration_restore_export.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, "CREATE TEMP TABLE hydration_restore_snapshot ON COMMIT DROP AS "+string(export)); err != nil {
		t.Fatal(err)
	}
	rewind()
	repair, err := os.ReadFile("../../../scripts/sql/hydration_restore_tombstones.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, string(repair)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestHydrationRestorePreservesReplacementPreset(t *testing.T) {
	st, pool := hydrationTestStore(t)
	ctx := t.Context()
	user, id, absent := applyUser(t, st), uuid.New(), uuid.New()
	preset := model.HydrationTagInput{Revision: new(0), Name: "Original", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"}
	for _, tagID := range []uuid.UUID{id, absent} {
		if _, _, err := st.PutHydrationTag(ctx, user, nil, tagID, preset); err != nil {
			t.Fatal(err)
		}
		if err := st.DeleteHydrationTag(ctx, user, tagID, 1); err != nil {
			t.Fatal(err)
		}
		replacement := model.HydrationTagInput{Revision: new(2), Name: "Replacement", VolumeML: 750, DrinkType: "tea", DefaultMode: "ask_half", CaffeineMG: new(25.0)}
		if _, err := st.RestoreHydrationTag(ctx, user, nil, tagID, replacement); err != nil {
			t.Fatal(err)
		}
		replacement.Revision, replacement.Name = new(3), "Edited replacement"
		if _, _, err := st.PutHydrationTag(ctx, user, nil, tagID, replacement); err != nil {
			t.Fatal(err)
		}
	}
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	repairHydration(t, tx, func() {
		if _, err := tx.Exec(ctx, "DELETE FROM hydration_tags WHERE tag_id=$1", absent); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(ctx, `UPDATE hydration_tags SET revision=1,name='Original',volume_ml=500,
			drink_type='water',default_mode='instant',caffeine_mg=NULL,erased_revision=NULL,erased_at=NULL WHERE tag_id=$1`, id); err != nil {
			t.Fatal(err)
		}
	})
	page, err := st.HydrationChanges(ctx, user, "", 10)
	if err != nil || len(page.Tags) != 2 {
		t.Fatalf("read restored presets: %v", err)
	}
	for _, tag := range page.Tags {
		if tag.Revision != 5 || tag.DeletedAt != nil || tag.Name == nil || *tag.Name != "Edited replacement" ||
			tag.VolumeML == nil || *tag.VolumeML != 750 || tag.DrinkType == nil || *tag.DrinkType != "tea" ||
			tag.DefaultMode == nil || *tag.DefaultMode != "ask_half" || tag.CaffeineMG == nil || *tag.CaffeineMG != 25 {
			t.Error("repair failed to preserve the replacement")
		}
		var erasedRevision int
		if err := pool.QueryRow(ctx, "SELECT erased_revision FROM hydration_tags WHERE user_id=$1 AND tag_id=$2", user, tag.TagID).Scan(&erasedRevision); err != nil || erasedRevision != 2 {
			t.Errorf("repair failed to preserve erasure metadata: %v", err)
		}
	}
}
