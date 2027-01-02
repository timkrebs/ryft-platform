package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/model"
)

// P0 (D478): the meal and drink writes re-read their purpose flags inside the write transaction, after the grant
// check. Deletes never read them. Synthetic accounts only.

const p0Draft = "2026-12-31"

func TestP0MealWritesRecheckDiaryFlag(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := t.Context()
	if err := st.GrantConsent(ctx, a, p0Draft, nil); err != nil {
		t.Fatal(err)
	}
	grant := currentGrant(t, st, a)
	energy := 60.
	drink := model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "P0 drink",
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &energy, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "ml"}}}
	// The custom food is a diary write too: refused with the template's flags, stored once the cohort admits.
	if _, err := st.CreateCustomFood(ctx, a, grant, drink); !errors.Is(err, ErrPurposeOff) ||
		countRows(t, root, `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`, a) != 0 {
		t.Fatalf("custom food with the flag off: %v", err)
	}
	allowFlag(t, st, model.FlagNutritionDiary, a)
	food, err := st.CreateCustomFood(ctx, a, grant, drink)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary}); err != nil {
		t.Fatal(err)
	}
	meal := func() model.NutritionMealInput {
		return model.NutritionMealInput{ClientRequestID: uuid.New(), ConsumedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC),
			Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
			Items: []model.NutritionMealItemInput{{FoodID: food.ID, Quantity: 250, Unit: "ml"}}}
	}
	count := func() int {
		return countRows(t, root, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`, a) +
			countRows(t, root, `SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1`, a)
	}
	// nutrition.diary_enabled disabled and nutrition.enabled at the template's 0 %: off for the account.
	if _, _, err := st.CreateNutritionMeal(ctx, a, grant, meal()); !errors.Is(err, ErrPurposeOff) || count() != 0 {
		t.Fatalf("flag off: %v, %d rows", err, count())
	}
	allowFlag(t, st, model.FlagNutritionDiary, a)
	saved, created, err := st.CreateNutritionMeal(ctx, a, grant, meal())
	if err != nil || !created || saved.Items[0].Nutrients["energy_kcal"].Amount != 150 {
		t.Fatalf("cohort on: %v", err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary}); err != nil {
		t.Fatal(err)
	}
	notes := "late"
	if _, err := st.PatchNutritionMeal(ctx, a, saved.ID, grant, model.NutritionMealPatch{Revision: 1, Notes: &notes}); !errors.Is(err, ErrPurposeOff) {
		t.Fatalf("patch with the flag off: %v", err)
	}
	if countRows(t, root, `SELECT count(*) FROM nutrition.meals WHERE id=$1 AND revision=1 AND coalesce(notes,'')=''`, saved.ID) != 1 {
		t.Fatal("a refused patch changed the meal")
	}
	allowFlag(t, st, model.FlagNutrition, a) // the pilot alone opens the diary
	if _, _, err := st.CreateNutritionMeal(ctx, a, grant, meal()); err != nil {
		t.Fatalf("pilot on: %v", err)
	}
	if _, err := root.Exec(ctx, `DELETE FROM feature_flags WHERE key = ANY($1)`, []string{model.FlagNutrition, model.FlagNutritionDiary}); err != nil {
		t.Fatal(err)
	}
	before := count()
	if _, _, err := st.CreateNutritionMeal(ctx, a, grant, meal()); !errors.Is(err, ErrPurposeOff) || count() != before {
		t.Fatalf("absent rows: %v", err)
	}
	// Erasure never reads the flag.
	if err := st.DeleteNutritionMeal(ctx, a, saved.ID); err != nil ||
		countRows(t, root, `SELECT count(*) FROM nutrition.meals WHERE id=$1`, saved.ID) != 0 {
		t.Fatalf("delete with the flags absent: %v", err)
	}
	// The grant is checked first: a withdrawal answers consent, not the flag.
	if err := st.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateNutritionMeal(ctx, a, grant, meal()); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("withdrawn grant with the flag off: %v", err)
	}
}

// The other diary writes (custom food, submission, favourite, goals) re-read the diary flags after the grant too:
// with the flag row off or absent each is ErrPurposeOff and stores nothing; the favourite delete still works.
func TestP0DiaryCatalogWritesRecheckDiaryFlag(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := t.Context()
	if err := st.GrantConsent(ctx, a, p0Draft, nil); err != nil {
		t.Fatal(err)
	}
	grant := currentGrant(t, st, a)
	allowFlag(t, st, model.FlagNutritionDiary, a)
	food, err := st.CreateCustomFood(ctx, a, grant, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "P0 bar"})
	if err != nil {
		t.Fatal(err)
	}
	stored := func() int {
		return countRows(t, root, `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`, a) +
			countRows(t, root, `SELECT count(*) FROM nutrition.submissions WHERE user_id=$1`, a) +
			countRows(t, root, `SELECT count(*) FROM nutrition.food_favorites WHERE user_id=$1`, a) +
			countRows(t, root, `SELECT count(*) FROM nutrition.goal_revisions WHERE user_id=$1`, a)
	}
	for _, state := range []string{"off", "absent"} {
		if err := st.PutFoodFavorite(ctx, a, fixtureApple, grant); err != nil {
			t.Fatalf("%s: favourite with the cohort on: %v", state, err)
		}
		switch state {
		case "off":
			if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary}); err != nil {
				t.Fatal(err)
			}
		case "absent":
			if _, err := root.Exec(ctx, `DELETE FROM feature_flags WHERE key = ANY($1)`, []string{model.FlagNutrition, model.FlagNutritionDiary}); err != nil {
				t.Fatal(err)
			}
		}
		before := stored()
		refused := func(write string, err error) {
			t.Helper()
			if !errors.Is(err, ErrPurposeOff) {
				t.Fatalf("%s: %s: %v, want ErrPurposeOff", state, write, err)
			}
		}
		_, err := st.CreateCustomFood(ctx, a, grant, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: "P0 refused"})
		refused("custom food", err)
		_, err = st.SubmitFood(ctx, a, grant, model.FoodSubmissionInput{FoodID: food.ID, Status: "submitted"})
		refused("submission", err)
		refused("favourite", st.PutFoodFavorite(ctx, a, food.ID, grant))
		_, err = st.PutNutritionGoals(ctx, a, grant, model.NutritionGoalInput{Targets: map[string]float64{"energy_kcal": 2000}})
		refused("goals", err)
		if got := stored(); got != before {
			t.Fatalf("%s: refused writes stored rows: %d, want %d", state, got, before)
		}
		// Erasure never reads the flag.
		if err := st.DeleteFoodFavorite(ctx, a, fixtureApple); err != nil ||
			countRows(t, root, `SELECT count(*) FROM nutrition.food_favorites WHERE user_id=$1`, a) != 0 {
			t.Fatalf("%s: favourite delete with the flag closed: %v", state, err)
		}
		allowFlag(t, st, model.FlagNutritionDiary, a)
	}
	// The cohort open again: every write lands.
	if _, err := st.SubmitFood(ctx, a, grant, model.FoodSubmissionInput{FoodID: food.ID, Status: "submitted"}); err != nil {
		t.Fatalf("submission: %v", err)
	}
	if _, err := st.PutNutritionGoals(ctx, a, grant, model.NutritionGoalInput{Targets: map[string]float64{"energy_kcal": 2000}}); err != nil {
		t.Fatalf("goals: %v", err)
	}
}

// The meal-photo confirm creates the meal through createNutritionMealInTx: it re-reads the diary flags after its
// health check. Off or absent, the confirm is ErrPurposeOff, no meal exists, the draft stays ready, and its discard
// still works.
func TestP0PhotoConfirmRechecksDiaryFlag(t *testing.T) {
	for _, state := range []string{"off", "absent"} {
		t.Run(state, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			a := r.admit(t, r.input(t))
			recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
			d := r.store(t, a)
			in := model.NutritionMealInput{Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 100, Unit: "g"}}}
			switch state {
			case "off": // enabled for nobody; the fixture's nutrition.enabled admits nobody either
				r.flag(t, model.FlagNutritionDiary)
			case "absent":
				r.exec(t, `DELETE FROM feature_flags WHERE key = ANY($1)`, []string{model.FlagNutrition, model.FlagNutritionDiary})
			}
			_, created, err := r.st.ConfirmRecognition(t.Context(), r.user, a.ID, in, nil, time.Now(), func(tx pgx.Tx) error {
				return RequireRecognitionHealth(t.Context(), tx, r.user, recognitionTestPolicy)
			})
			recognitionError(t, err, ErrPurposeOff)
			if created || count(t, r.db, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`, r.user) != 0 {
				t.Fatal("a refused confirm stored a meal")
			}
			kept, err := r.st.RecognitionDraft(t.Context(), r.user, d.ID, time.Now(), recognitionTestPolicy)
			recognitionOK(t, err)
			if kept.State != "ready" {
				t.Fatalf("a refused confirm moved the draft to %s", kept.State)
			}
			recognitionOK(t, r.st.DiscardRecognitionDraft(t.Context(), r.user, d.ID))
		})
	}
}

// A diary flag closed after the meal write took its snapshot: the re-read is 40001, nutritionSnapshot retries with a
// fresh snapshot, and the retry ends in ErrPurposeOff (the api's 404), not in a 40001 (its 503). Nothing is stored.
func TestP0MealSnapshotRetryEndsInPurposeOff(t *testing.T) {
	st, root, a, _ := nutritionTestStore(t)
	ctx := t.Context()
	grant := diaryGrant(t, st, a)
	attempts := 0
	afterMealSnapshot = func() {
		attempts++
		if attempts == 1 { // from another connection, while this attempt's snapshot is open
			if _, _, err := New(root).PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary}); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(func() { afterMealSnapshot = nil })
	_, created, err := st.CreateNutritionMeal(ctx, a, grant, model.NutritionMealInput{ClientRequestID: uuid.New(),
		ConsumedAt: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC), Timezone: "UTC", MealType: "snack", InputMethod: "manual_entry",
		Items: []model.NutritionMealItemInput{{FoodID: fixtureApple, Quantity: 100, Unit: "g"}}})
	var pgErr *pgconn.PgError
	if !errors.Is(err, ErrPurposeOff) || errors.As(err, &pgErr) || created {
		t.Fatalf("flag closed after the snapshot: created=%t err=%v", created, err)
	}
	if attempts != 2 {
		t.Fatalf("%d attempts, want 2 (the 40001 retried once)", attempts)
	}
	if n := countRows(t, root, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`, a) +
		countRows(t, root, `SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1`, a); n != 0 {
		t.Fatalf("%d rows stored", n)
	}
}

func TestP0HydrationWritesRecheckFlag(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	at := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	drink := func() model.HydrationLogInput {
		return model.HydrationLogInput{ClientLogID: uuid.New(), VolumeML: 250, DrinkType: "water", LoggedAt: at, Timezone: "UTC", Source: "manual"}
	}
	tagID := uuid.New()
	tag := model.HydrationTagInput{Revision: new(0), Name: "Bottle", VolumeML: 500, DrinkType: "water", DefaultMode: "instant"}
	stored := func() int {
		return countRows(t, pool, `SELECT count(*) FROM hydration_logs WHERE user_id=$1`, user) +
			countRows(t, pool, `SELECT count(*) FROM hydration_tags WHERE user_id=$1`, user) +
			countRows(t, pool, `SELECT count(*) FROM hydration_sync_state WHERE user_id=$1`, user)
	}
	// The template has hydration.enabled at 0 %: off for the account.
	if _, _, err := st.CreateHydrationLog(ctx, user, nil, drink()); !errors.Is(err, ErrPurposeOff) {
		t.Fatalf("log with the flag off: %v", err)
	}
	if _, _, err := st.PutHydrationTag(ctx, user, nil, tagID, tag); !errors.Is(err, ErrPurposeOff) || stored() != 0 {
		t.Fatalf("tag with the flag off: %v, %d rows", err, stored())
	}
	allowFlag(t, st, model.FlagHydration, user)
	log := drink()
	if _, created, err := st.CreateHydrationLog(ctx, user, nil, log); err != nil || !created {
		t.Fatalf("log: %v", err)
	}
	if _, created, err := st.PutHydrationTag(ctx, user, nil, tagID, tag); err != nil || !created {
		t.Fatalf("tag: %v", err)
	}
	if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration}); err != nil {
		t.Fatal(err)
	}
	patch := model.HydrationLogPatch{Revision: new(1)}
	patch.VolumeML.Set, patch.VolumeML.Value = true, new(300)
	if _, err := st.PatchHydrationLog(ctx, user, nil, log.ClientLogID, patch); !errors.Is(err, ErrPurposeOff) {
		t.Fatalf("patch with the flag off: %v", err)
	}
	tag.Revision, tag.Name = new(1), "Renamed"
	if _, _, err := st.PutHydrationTag(ctx, user, nil, tagID, tag); !errors.Is(err, ErrPurposeOff) {
		t.Fatalf("tag update with the flag off: %v", err)
	}
	if countRows(t, pool, `SELECT count(*) FROM hydration_logs WHERE client_log_id=$1 AND revision=1 AND volume_ml=250`, log.ClientLogID) != 1 ||
		countRows(t, pool, `SELECT count(*) FROM hydration_tags WHERE tag_id=$1 AND revision=1 AND name='Bottle'`, tagID) != 1 {
		t.Fatal("a refused write changed a record")
	}
	// Deletes never read the flag; a restore does.
	if err := st.DeleteHydrationTag(ctx, user, tagID, 1); err != nil {
		t.Fatalf("tag delete with the flag off: %v", err)
	}
	tag.Revision = new(2)
	if _, err := st.RestoreHydrationTag(ctx, user, nil, tagID, tag); !errors.Is(err, ErrPurposeOff) {
		t.Fatalf("restore with the flag off: %v", err)
	}
	if err := st.DeleteHydrationLog(ctx, user, log.ClientLogID, false); err != nil ||
		countRows(t, pool, `SELECT count(*) FROM hydration_logs WHERE client_log_id=$1 AND deleted_at IS NOT NULL AND volume_ml IS NULL`, log.ClientLogID) != 1 {
		t.Fatalf("log delete with the flag off: %v", err)
	}
	// The grant is checked first.
	if err := st.GrantConsent(ctx, user, p0Draft, nil); err != nil {
		t.Fatal(err)
	}
	grant := currentGrant(t, st, user)
	if err := st.RevokeConsent(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.CreateHydrationLog(ctx, user, grant, drink()); !errors.Is(err, ErrHealthKitConsentChanged) {
		t.Fatalf("withdrawn grant with the flag off: %v", err)
	}
}

// The re-read holds the flag rows FOR SHARE until commit: an admin change waits for the write.
func TestP0PurposeFlagReadHoldsAdminChange(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	allowFlag(t, st, model.FlagHydration, user)
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := requireHydrationFlag(ctx, tx, user); err != nil {
		t.Fatal(err)
	}
	admin := New(pool)
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	if _, _, err := admin.PutFlag(short, model.FeatureFlag{Key: model.FlagHydration}); err == nil {
		t.Fatal("the flag changed under an open write")
	}
	if err := tx.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := admin.PutFlag(ctx, model.FeatureFlag{Key: model.FlagHydration}); err != nil {
		t.Fatalf("after the write: %v", err)
	}
}

// Under Repeatable Read (the meal writes' snapshot) a flag row changed after the snapshot is 40001, which
// nutritionSnapshot retries with a fresh snapshot.
func TestP0DiaryFlagChangeAfterSnapshotIsSerializationFailure(t *testing.T) {
	st, pool := testStore(t)
	ctx := t.Context()
	user := applyUser(t, st)
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1`); err != nil { // takes the snapshot
		t.Fatal(err)
	}
	if _, _, err := New(pool).PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionDiary, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
		t.Fatal(err)
	}
	var pgErr *pgconn.PgError
	if err := requireDiaryFlags(ctx, tx, user); !errors.As(err, &pgErr) || pgErr.Code != "40001" {
		t.Fatalf("stale snapshot: %v", err)
	}
}
