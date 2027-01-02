package main

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/logx/logcheck"
	"github.com/timkrebs/ryft/internal/metrics"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/train"
)

// The P0 cases of the automatic erasure after a withdrawal (#432, D442) for the food diary, water and the training
// import, through the handlers on the erasureRig (erase_job_test.go). Postgres-backed: they skip without
// RYFT_TEST_POSTGRES_URL.
//
// The fixtures are written under the 2026-12-08 consent that account() grants, the last text that names the food diary,
// hydration and the training import; the instance serves shownPolicy, which erases on a withdrawal. In this branch none
// of the three name lists (foodDiaryPolicyVersions, hydrationPolicyVersions, trainImportPolicyVersions) names shownPolicy
// yet, so the serving app names it for hydration the way hydration_test.go does (h.hydrationPolicyNames), and the refused
// writes are also sent to an instance still serving 2026-12-08, where the withdrawal is the only reason to refuse them.

const (
	shownPolicy  = "2026-12-31" // the text #522 publishes, which promises this erasure
	seededPolicy = "2026-12-08" // the consent account() grants
	p0Food       = "P0-Private-Food-Name"
	p0Bottle     = "P0-Private-Bottle-Name"
)

// p0Rig is the erasureRig serving shownPolicy with consent enforced, and the routes the cases send requests to.
type p0Rig struct {
	*erasureRig
	app    http.Handler // the instance serving shownPolicy
	before http.Handler // an instance still serving seededPolicy, consent enforced
}

// p0Routes are the routes of h the cases use, registered the way newMux registers them (path values, wrappers).
func p0Routes(h *handler) http.Handler {
	mux := http.NewServeMux()
	h.nutritionRoutes(mux)
	h.hydrationRoutes(mux) // with GET /v1/me/hydration-export
	mux.HandleFunc("GET "+nutritionDiaryExportPath, h.exportNutritionDiary)
	mux.HandleFunc("GET /v1/sessions", h.sessions)
	mux.HandleFunc("POST /v1/train/import", h.trainImport)
	mux.HandleFunc("DELETE /v1/me", h.deleteMe)
	return mux
}

func newP0Rig(t *testing.T) *p0Rig {
	t.Helper()
	g := newErasureRig(t, shownPolicy)
	g.h.beta.Consent = config.ModeOn
	g.h.accounts = &accounts{st: g.st, log: g.h.log}
	g.h.hydrationPolicyNames = func(v string) bool { return model.NamesHydration(v) || v == shownPolicy }
	before := &handler{st: g.st, log: g.h.log, cache: newInsightCache(), accounts: g.h.accounts,
		beta: config.Beta{Consent: config.ModeOn, PrivacyPolicyVersion: seededPolicy}}
	return &p0Rig{erasureRig: g, app: p0Routes(g.h), before: p0Routes(before)}
}

// do sends one request as the account, read fresh as the auth middleware does for every request.
func (g *p0Rig) do(t *testing.T, app http.Handler, id uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	app.ServeHTTP(w, asUser(r, g.user(t, id)))
	return w
}

func p0Expect(t *testing.T, w *httptest.ResponseRecorder, status int, code, what string) {
	t.Helper()
	if w.Code != status || codeOf(w) != code {
		t.Errorf("%s: %d %q, want %d %q", what, w.Code, codeOf(w), status, code)
	}
}

func p0JSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// flags turns the food diary, hydration and the import on for the acting account.
func (g *p0Rig) flags(t *testing.T, user uuid.UUID) {
	t.Helper()
	for _, key := range []string{model.FlagNutritionDiary, model.FlagHydration, model.FlagTrainImport} {
		if _, _, err := g.st.PutFlag(context.Background(), model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
			t.Fatal(err)
		}
	}
}

// noFlags removes the feature flags of the three features: absent, so nothing the erasure, the export or the deletion
// does may depend on them.
func (g *p0Rig) noFlags(t *testing.T) {
	t.Helper()
	keys := []string{model.FlagNutrition, model.FlagNutritionDiary, model.FlagHydration, model.FlagTrainImport}
	if _, err := g.pool.Exec(context.Background(), `DELETE FROM feature_flags WHERE key = ANY($1)`, keys); err != nil {
		t.Fatal(err)
	}
}

// p0Seed is what seed wrote for one account.
type p0Seed struct {
	food, meal, request, tag uuid.UUID
	drinks                   [2]model.HydrationLogInput
}

func p0Meal(request, food uuid.UUID) model.NutritionMealInput {
	return model.NutritionMealInput{ClientRequestID: request, ConsumedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC",
		MealType: "snack", InputMethod: "manual_entry", Items: []model.NutritionMealItemInput{{FoodID: food, Quantity: 100, Unit: "g"}}}
}

func p0Drink(id uuid.UUID, tag *uuid.UUID, ml int, drink, source string) model.HydrationLogInput {
	return model.HydrationLogInput{ClientLogID: id, TagID: tag, VolumeML: ml, DrinkType: drink,
		LoggedAt: time.Now().UTC().Truncate(time.Second), Timezone: "UTC", Source: source}
}

// seed writes, under the account's current (2026-12-08) grant and through the store methods the handlers call, a custom
// food, a diary meal with one item of it, a sticker and two drinks (one from the sticker). account() has already
// imported a session.
func (g *p0Rig) seed(t *testing.T, user uuid.UUID) p0Seed {
	t.Helper()
	ctx := context.Background()
	grant := currentGrant(t, g.st, user)
	energy := 200.0
	food, err := g.st.CreateCustomFood(ctx, user, grant, model.FoodCustomInput{ClientRequestID: uuid.New(), Name: p0Food,
		Nutrients: []model.FoodNutrientWrite{{Code: "energy_kcal", Amount: &energy, Unit: "kcal", ReferenceAmount: 100, ReferenceUnit: "g"}}})
	if err != nil {
		t.Fatal(err)
	}
	s := p0Seed{food: food.ID, request: uuid.New(), tag: uuid.New()}
	meal, _, err := g.st.CreateNutritionMeal(ctx, user, grant, p0Meal(s.request, food.ID))
	if err != nil {
		t.Fatal(err)
	}
	s.meal = meal.ID
	zero := 0
	if _, _, err := g.st.PutHydrationTag(ctx, user, grant, s.tag, model.HydrationTagInput{Revision: &zero, Name: p0Bottle, VolumeML: 750,
		DrinkType: model.HydrationWater, DefaultMode: model.HydrationInstant}); err != nil {
		t.Fatal(err)
	}
	tag := s.tag
	s.drinks = [2]model.HydrationLogInput{
		p0Drink(uuid.New(), &tag, 750, model.HydrationWater, model.HydrationNFC),
		p0Drink(uuid.New(), nil, 333, model.HydrationTea, model.HydrationManual),
	}
	for _, d := range s.drinks {
		if _, _, err := g.st.CreateHydrationLog(ctx, user, grant, d); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func (s p0Seed) drinkIDs() []uuid.UUID {
	return []uuid.UUID{s.drinks[0].ClientLogID, s.drinks[1].ClientLogID}
}

// diaryAndWaterStay is the account as seed made it.
func (g *p0Rig) diaryAndWaterStay(t *testing.T, user uuid.UUID, s p0Seed) {
	t.Helper()
	for _, c := range []struct {
		what    string
		got, of int
	}{
		{"meals", g.count(t, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1 AND id=$2`, user, s.meal), 1},
		{"meal items", g.count(t, `SELECT count(*) FROM nutrition.meal_items WHERE user_id=$1 AND meal_id=$2`, user, s.meal), 1},
		{"live drinks", g.count(t, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id = ANY($2) AND deleted_at IS NULL AND volume_ml IS NOT NULL`, user, s.drinkIDs()), 2},
		{"live stickers", g.count(t, `SELECT count(*) FROM hydration_tags WHERE user_id=$1 AND tag_id=$2 AND deleted_at IS NULL AND name IS NOT NULL`, user, s.tag), 1},
		{"imports", g.count(t, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='import'`, user), 1},
	} {
		if c.got != c.of {
			t.Errorf("%s of %s: %d, want the fixture's %d", c.what, user.String()[:8], c.got, c.of)
		}
	}
}

// diaryAndWaterErased is the account after the erasure: no meal, no item, no own food, no import; every drink and the
// sticker a tombstone (deleted_at set, contents NULL), not deleted, so that every device deletes them too.
func (g *p0Rig) diaryAndWaterErased(t *testing.T, user uuid.UUID, s p0Seed) {
	t.Helper()
	for what, q := range map[string]string{
		"meals":            `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`,
		"meal items":       `SELECT count(*) FROM nutrition.meal_items WHERE user_id=$1`,
		"own foods":        `SELECT count(*) FROM nutrition.foods WHERE owner_user_id=$1`,
		"imports":          `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='import'`,
		"drinks with data": `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND (deleted_at IS NULL OR volume_ml IS NOT NULL OR drink_type IS NOT NULL OR logged_at IS NOT NULL OR tag_id IS NOT NULL OR local_date IS NOT NULL)`,
		"tags with data":   `SELECT count(*) FROM hydration_tags WHERE user_id=$1 AND (deleted_at IS NULL OR name IS NOT NULL OR volume_ml IS NOT NULL OR drink_type IS NOT NULL)`,
	} {
		if n := g.count(t, q, user); n != 0 {
			t.Errorf("%s of %s after the erasure: %d, want 0", what, user.String()[:8], n)
		}
	}
	if n := g.count(t, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id = ANY($2) AND deleted_at IS NOT NULL`, user, s.drinkIDs()); n != 2 {
		t.Errorf("drink tombstones: %d, want the two drinks kept as tombstones", n)
	}
	if n := g.count(t, `SELECT count(*) FROM hydration_tags WHERE user_id=$1 AND tag_id=$2 AND deleted_at IS NOT NULL`, user, s.tag); n != 1 {
		t.Errorf("sticker tombstones: %d, want 1", n)
	}
}

// hydrationRevisions are the sums of the account's drink and sticker revisions and the bounds of their change
// sequence.
func (g *p0Rig) hydrationRevisions(t *testing.T, user uuid.UUID) (logs, tags, minSeq, maxSeq int) {
	t.Helper()
	q := `SELECT coalesce(sum(revision),0)::int, coalesce(min(change_seq),0)::int, coalesce(max(change_seq),0)::int FROM `
	var lmin, lmax, tmin, tmax int
	if err := g.pool.QueryRow(context.Background(), q+`hydration_logs WHERE user_id=$1`, user).Scan(&logs, &lmin, &lmax); err != nil {
		t.Fatal(err)
	}
	if err := g.pool.QueryRow(context.Background(), q+`hydration_tags WHERE user_id=$1`, user).Scan(&tags, &tmin, &tmax); err != nil {
		t.Fatal(err)
	}
	return logs, tags, min(lmin, tmin), max(lmax, tmax)
}

// p0Tables are the account's rows that a snapshot compares, every column.
var p0Tables = []struct{ table, column string }{
	{"public.users", "id"}, {"public.consents", "user_id"}, {"public.samples", "user_id"}, {"public.daily_scores", "user_id"},
	{"public.sessions", "user_id"}, {"public.session_exercises", "user_id"}, {"public.session_sets", "user_id"},
	{"public.personal_records", "user_id"}, {"public.outbox", "user_id"}, {"public.score_queue", "user_id"},
	{"public.hydration_tags", "user_id"}, {"public.hydration_logs", "user_id"}, {"public.hydration_sync_state", "user_id"},
	{"nutrition.meals", "user_id"}, {"nutrition.meal_items", "user_id"}, {"nutrition.meal_requests", "user_id"},
	{"nutrition.foods", "owner_user_id"},
}

// snapshot is every row of the account in p0Tables, as JSON per table.
func (g *p0Rig) snapshot(t *testing.T, user uuid.UUID) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, tc := range p0Tables {
		var rows string
		q := `SELECT coalesce(jsonb_agg(to_jsonb(r) ORDER BY to_jsonb(r)::text), '[]'::jsonb)::text FROM ` + tc.table + ` r WHERE r.` + tc.column + `=$1`
		if err := g.pool.QueryRow(context.Background(), q, user).Scan(&rows); err != nil {
			t.Fatalf("%s: %v", tc.table, err)
		}
		out[tc.table] = rows
	}
	return out
}

func p0SameRows(t *testing.T, before, after map[string]string) {
	t.Helper()
	for _, table := range slices.Sorted(maps.Keys(before)) {
		if before[table] != after[table] {
			t.Errorf("the other account's %s changed", table) // not the rows: they hold the fixture's values
		}
	}
}

// noPrivateText fails when a log line holds a name the fixture wrote.
func (g *p0Rig) noPrivateText(t *testing.T) {
	t.Helper()
	for _, s := range []string{p0Food, p0Bottle} {
		if strings.Contains(g.logs.String(), s) {
			t.Errorf("a log line holds %q", s)
		}
	}
}

// failErasureMark makes the erasure of one account fail at its very last statement, the mark of the job (erased_at),
// after every row was erased in its transaction: so all of it must roll back. Account deletion never sets erased_at
// and is not stopped by it. The returned function removes it.
func failErasureMark(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) (release func()) {
	t.Helper()
	ctx := context.Background()
	name := "fail_mark_" + strings.ReplaceAll(user.String(), "-", "")
	for _, q := range []string{
		`CREATE FUNCTION public.` + name + `() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'test: the erasure fails at its mark'; END $$`,
		`CREATE TRIGGER ` + name + ` BEFORE UPDATE OF erased_at ON public.consents FOR EACH ROW
			WHEN (OLD.user_id = '` + user.String() + `' AND OLD.erased_at IS NULL AND NEW.erased_at IS NOT NULL)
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
		for _, q := range []string{`DROP TRIGGER IF EXISTS ` + name + ` ON public.consents`, `DROP FUNCTION IF EXISTS public.` + name + `()`} {
			if _, err := pool.Exec(ctx, q); err != nil {
				t.Error(err)
			}
		}
	}
	t.Cleanup(release)
	return release
}

// A withdrawal under the policy that promises it erases the food diary (meals and their items, the own foods), the
// water (drinks and stickers become tombstones, revision one higher and a newer change sequence, so a device's stale
// copy cannot write back and every device deletes them) and the imported training of that account and of no other:
// the other account's rows are the same, every column. No feature flag is set: the erasure does not depend on one.
func TestP0WithdrawalErasesDiaryWaterAndImportOfThatAccountOnly(t *testing.T) {
	g := newP0Rig(t)
	g.noFlags(t)
	user, other := g.account(t), g.account(t)
	mine, theirs := g.seed(t, user), g.seed(t, other)
	g.everythingStays(t, user)
	g.diaryAndWaterStay(t, user, mine)
	before := g.snapshot(t, other)
	for _, table := range []string{"nutrition.meals", "nutrition.meal_items", "public.hydration_logs", "public.hydration_tags", "public.sessions"} {
		if before[table] == "[]" {
			t.Fatalf("the other account has no %s: the comparison would prove nothing", table)
		}
	}
	logRevs, tagRevs, _, lastSeq := g.hydrationRevisions(t, user)

	g.withdraw(t, user)

	g.erased(t, user)
	g.diaryAndWaterErased(t, user, mine)
	if l, tg, first, _ := g.hydrationRevisions(t, user); l != logRevs+2 || tg != tagRevs+1 || first <= lastSeq {
		t.Errorf("tombstones: drink revisions %d (was %d), sticker %d (was %d), first change %d after %d; want each one higher and newer changes",
			l, logRevs, tg, tagRevs, first, lastSeq)
	}
	p0SameRows(t, before, g.snapshot(t, other))
	g.diaryAndWaterStay(t, other, theirs)
	g.everythingStays(t, other)

	lines := g.checkLogs(t, user, other)
	if n := len(lines["health data erased"]); n != 1 {
		t.Errorf("erasure log lines: %d, want one, for the account that withdrew", n)
	}
	g.noPrivateText(t)
}

// After the erasure a withdrawn account's writes are refused when they are made, on the instance serving the new text
// and on one still serving 2026-12-08 (where the withdrawal is the only reason), and leave nothing: no row, no event,
// no queued day. A new grant brings nothing back: no meal, no live drink, no import, the refused writes absent, the
// diary read empty and the change feed from a device's cursor of before only tombstones. What is replayed from before
// is refused: a drink sent again, a sticker or drink edit at the revision read before the erasure, and a write admitted
// under the withdrawn grant that reaches the store after the new grant. A new write under the new grant lands and
// stays through the tick. The other account's writes on the same instance are served.
func TestP0RegrantRestoresNothingAndReplaysNothing(t *testing.T) {
	g := newP0Rig(t)
	ctx := context.Background()
	user, other := g.account(t), g.account(t)
	g.flags(t, user)
	mine, theirs := g.seed(t, user), g.seed(t, other)
	withdrawn := currentGrant(t, g.st, user) // what a request admitted before the withdrawal carries
	feed := decode[model.HydrationChanges](t, g.do(t, g.app, user, "GET", "/v1/hydration/changes", ""), http.StatusOK)
	if len(feed.Tags) != 1 || len(feed.Logs) != 2 || feed.NextCursor == "" {
		t.Fatalf("the device's feed before the withdrawal: %d tags, %d drinks", len(feed.Tags), len(feed.Logs))
	}
	staleTag, staleDrink := feed.Tags[0].Revision, 0
	for _, l := range feed.Logs {
		if l.ClientLogID == mine.drinks[1].ClientLogID {
			staleDrink = l.Revision
		}
	}

	g.withdraw(t, user)
	g.diaryAndWaterErased(t, user, mine)

	// Refused while withdrawn, before the body is read, on both instances.
	events := g.count(t, `SELECT count(*) FROM outbox WHERE user_id=$1`, user)
	queued := g.count(t, `SELECT count(*) FROM score_queue WHERE user_id=$1`, user)
	refusedMeal, refusedDrink, refusedSession := uuid.New(), uuid.New(), uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	ended := now.Add(-time.Hour)
	writes := []struct{ method, path, body string }{
		{"POST", "/v1/nutrition/meals", p0JSON(t, p0Meal(refusedMeal, mine.food))},
		{"POST", "/v1/hydration/logs", p0JSON(t, p0Drink(refusedDrink, nil, 500, model.HydrationWater, model.HydrationManual))},
		{"POST", "/v1/train/import", p0JSON(t, model.TrainImportRequest{Source: model.ImportSourceAlphaProgression, Plans: []model.Plan{},
			Sessions: []model.ImportSession{{ID: refusedSession, Title: "Refused", StartedAt: ended.Add(-time.Hour), EndedAt: &ended, Status: model.SessionCompleted}}})},
	}
	for name, app := range map[string]http.Handler{shownPolicy: g.app, seededPolicy: g.before} {
		for _, w := range writes {
			p0Expect(t, g.do(t, app, user, w.method, w.path, w.body), http.StatusForbidden, model.CodeConsentRequired,
				"withdrawn: "+w.method+" "+w.path+" on the instance serving "+name)
		}
	}
	// The same instance serves the other account, which still consents to the text it serves.
	g.flags(t, other) // D483: only the acting account is in the pilot.
	p0Expect(t, g.do(t, g.before, other, "POST", "/v1/nutrition/meals", p0JSON(t, p0Meal(uuid.New(), theirs.food))), http.StatusCreated, "",
		"the other account's meal")
	p0Expect(t, g.do(t, g.before, other, "POST", "/v1/hydration/logs", p0JSON(t, p0Drink(uuid.New(), nil, 400, model.HydrationWater, model.HydrationManual))),
		http.StatusCreated, "", "the other account's drink")
	g.flags(t, user)
	if e, q := g.count(t, `SELECT count(*) FROM outbox WHERE user_id=$1`, user), g.count(t, `SELECT count(*) FROM score_queue WHERE user_id=$1`, user); e != events || q != queued {
		t.Errorf("refused writes left events %d (was %d), queued days %d (was %d)", e, events, q, queued)
	}
	refusedLeft := func(when string) {
		t.Helper()
		for what, n := range map[string]int{
			"meal":         g.count(t, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1 AND client_request_id=$2`, user, refusedMeal),
			"meal request": g.count(t, `SELECT count(*) FROM nutrition.meal_requests WHERE user_id=$1 AND request_id=$2`, user, refusedMeal),
			"drink":        g.count(t, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2`, user, refusedDrink),
			"session":      g.count(t, `SELECT count(*) FROM sessions WHERE user_id=$1 AND id=$2`, user, refusedSession),
		} {
			if n != 0 {
				t.Errorf("%s: the refused %s is stored", when, what)
			}
		}
	}
	refusedLeft("withdrawn")

	// The new grant.
	if rec := call(t, g.h.postConsent, g.user(t, user), "POST", "/v1/me/consent", `{"policy_version": "`+shownPolicy+`"}`); rec.Code != http.StatusNoContent {
		t.Fatalf("POST /v1/me/consent: %d %s", rec.Code, rec.Body)
	}
	if c := g.user(t, user).Consent; c == nil || c.PolicyVersion != shownPolicy {
		t.Fatalf("consent after the grant: %+v", c)
	}
	g.erased(t, user)
	g.diaryAndWaterErased(t, user, mine)
	refusedLeft("after the new grant")

	day := now.Format(time.DateOnly)
	page := decode[model.NutritionMealPage](t, g.do(t, g.app, user, "GET", "/v1/nutrition/meals?from="+now.AddDate(0, 0, -1).Format(time.DateOnly)+"&to="+day, ""), http.StatusOK)
	if len(page.Meals) != 0 {
		t.Errorf("the diary after the new grant: %d meals", len(page.Meals))
	}
	changes := decode[model.HydrationChanges](t, g.do(t, g.app, user, "GET", "/v1/hydration/changes?since="+feed.NextCursor, ""), http.StatusOK)
	if len(changes.Tags) != 1 || len(changes.Logs) != 2 {
		t.Errorf("the change feed from the device's cursor: %d stickers, %d drinks; want the three tombstones", len(changes.Tags), len(changes.Logs))
	}
	for _, tg := range changes.Tags {
		if tg.TagID != mine.tag || tg.DeletedAt == nil || tg.Name != nil || tg.VolumeML != nil || tg.Revision != staleTag+1 {
			t.Errorf("a sticker in the feed is not the tombstone of the erased one (revision %d, was %d)", tg.Revision, staleTag)
		}
	}
	for _, l := range changes.Logs {
		if !slices.Contains(mine.drinkIDs(), l.ClientLogID) || l.DeletedAt == nil || l.VolumeML != nil || l.DrinkType != nil || l.LoggedAt != nil {
			t.Error("a drink in the feed is not a tombstone of an erased one")
		}
	}
	export := decode[model.HydrationExportPage](t, g.do(t, g.app, user, "GET", hydrationExportPath, ""), http.StatusOK)
	if len(export.Logs) != 0 || export.Tags == nil || len(*export.Tags) != 0 {
		t.Error("the hydration export after the new grant holds drinks or stickers")
	}

	// A copy from before the erasure cannot write back.
	sticker := model.HydrationTagInput{Revision: &staleTag, Name: p0Bottle, VolumeML: 750, DrinkType: model.HydrationWater, DefaultMode: model.HydrationInstant}
	p0Expect(t, g.do(t, g.app, user, "PUT", "/v1/hydration/tags/"+mine.tag.String(), p0JSON(t, sticker)), http.StatusConflict,
		model.CodeRevisionConflict, "the sticker saved at the revision read before the erasure")
	p0Expect(t, g.do(t, g.app, user, "POST", "/v1/hydration/logs", p0JSON(t, mine.drinks[0])), http.StatusConflict,
		model.CodeHydrationConflict, "an erased drink sent again")
	p0Expect(t, g.do(t, g.app, user, "PATCH", "/v1/hydration/logs/"+mine.drinks[1].ClientLogID.String(), `{"revision":`+strconv.Itoa(staleDrink)+`,"volume_ml":400}`),
		http.StatusConflict, model.CodeHydrationConflict, "an erased drink edited at the revision read before the erasure")

	// Writes admitted under the withdrawn grant that reach the store only now.
	staleMeal, staleLog, staleSession := uuid.New(), uuid.New(), uuid.New()
	if _, _, err := g.st.CreateNutritionMeal(ctx, user, withdrawn, p0Meal(staleMeal, mine.food)); !errors.Is(err, store.ErrConsentRequired) {
		t.Errorf("a meal under the withdrawn grant: %v, want ErrConsentRequired", err)
	}
	if _, _, err := g.st.CreateHydrationLog(ctx, user, withdrawn, p0Drink(staleLog, nil, 250, model.HydrationWater, model.HydrationManual)); !errors.Is(err, store.ErrHealthKitConsentChanged) {
		t.Errorf("a drink under the withdrawn grant: %v, want ErrHealthKitConsentChanged", err)
	}
	squat, reps, kg := train.BuiltinExerciseID("back-squat"), 5, 100.0
	session := model.Session{ID: staleSession, Title: "Stale", StartedAt: ended.Add(-time.Hour), EndedAt: &ended, Status: model.SessionCompleted,
		Exercises: []model.SessionExercise{{ID: uuid.New(), ExerciseID: squat, Sets: []model.Set{{ID: uuid.New(), Reps: &reps, WeightKG: &kg, CompletedAt: &ended, UpdatedAt: ended}}}}}
	if _, err := g.st.ImportSession(ctx, user, withdrawn, model.ImportSourceAlphaProgression, session, time.UTC, store.DayWindow{}); !errors.Is(err, store.ErrConsentRequired) {
		t.Errorf("an import under the withdrawn grant: %v, want ErrConsentRequired", err)
	}
	for what, n := range map[string]int{
		"meal":    g.count(t, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1 AND client_request_id=$2`, user, staleMeal),
		"drink":   g.count(t, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2`, user, staleLog),
		"session": g.count(t, `SELECT count(*) FROM sessions WHERE user_id=$1 AND id=$2`, user, staleSession),
	} {
		if n != 0 {
			t.Errorf("the %s under the withdrawn grant is stored", what)
		}
	}
	g.diaryAndWaterErased(t, user, mine)

	// A new write under the new grant lands and the tick leaves it.
	fresh := uuid.New()
	p0Expect(t, g.do(t, g.app, user, "POST", "/v1/hydration/logs", p0JSON(t, p0Drink(fresh, nil, 300, model.HydrationWater, model.HydrationManual))),
		http.StatusCreated, "", "a drink under the new grant")
	if err := g.h.runDueErasures(ctx); err != nil {
		t.Fatalf("the tick: %v", err)
	}
	if n := g.count(t, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND deleted_at IS NULL`, user); n != 1 ||
		g.count(t, `SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2 AND deleted_at IS NULL AND volume_ml=300`, user, fresh) != 1 {
		t.Errorf("live drinks after the tick: %d, want the one written under the new grant", n)
	}

	lines := g.checkLogs(t, user, other)
	if n := len(lines["health data erased"]); n != 1 {
		t.Errorf("erasure log lines: %d, want 1", n)
	}
	g.noPrivateText(t)
}

// The exports (the diary, water and training reads the app's data export is made of) answer for a withdrawn account
// after the erasure, need no feature flag, and hold nothing of what was erased, while the logged session stays.
func TestP0ExportAnswersAfterTheErasure(t *testing.T) {
	g := newP0Rig(t)
	g.noFlags(t)
	user := g.account(t)
	s := g.seed(t, user)
	exports := func(when string) string {
		t.Helper()
		var all strings.Builder
		for _, path := range []string{nutritionDiaryExportPath, hydrationExportPath, "/v1/sessions"} {
			w := g.do(t, g.app, user, "GET", path, "")
			if w.Code != http.StatusOK {
				t.Fatalf("%s GET %s: %d %s", when, path, w.Code, w.Body)
			}
			all.WriteString(w.Body.String())
		}
		return all.String()
	}
	held := []string{p0Food, p0Bottle, s.meal.String(), s.drinks[0].ClientLogID.String(), s.drinks[1].ClientLogID.String(), `"title":"Imported"`}
	before := exports("before the withdrawal")
	for _, text := range held {
		if !strings.Contains(before, text) {
			t.Fatalf("the export before the withdrawal lacks %q: the check after it would prove nothing", text)
		}
	}

	g.withdraw(t, user)

	after := exports("after the erasure")
	for _, text := range held {
		if strings.Contains(after, text) {
			t.Errorf("the export after the erasure holds %q", text)
		}
	}
	if !strings.Contains(after, `"title":"Logged"`) {
		t.Error("the export after the erasure lost the session logged in the app")
	}
	g.checkLogs(t, user)
	g.noPrivateText(t)
}

// An erasure that keeps failing (at its last statement, so nothing is half done) never blocks the account's export or
// its deletion: the exports answer with what is still stored, DELETE /v1/me removes every row of the account while
// the job is pending, the other account is untouched, and the job left behind neither resurrects nor fails anything:
// the tick finds nothing and a run of the job listed before the deletion is "nothing".
func TestP0PendingErasureNeverBlocksExportOrDeletion(t *testing.T) {
	g := newP0Rig(t)
	g.noFlags(t)
	ctx := context.Background()
	user, other := g.account(t), g.account(t)
	s := g.seed(t, user)
	theirs := g.seed(t, other)
	failErasureMark(t, g.pool, user)
	failed := count(metrics.HealthErasures.WithLabelValues("withdrawal", "error"))

	g.withdraw(t, user)
	if got := count(metrics.HealthErasures.WithLabelValues("withdrawal", "error")) - failed; got != 1 {
		t.Fatalf("{withdrawal,error} rose by %v, want 1: the fixture did not fail the erasure", got)
	}
	if n := g.count(t, `SELECT count(*) FROM consents WHERE user_id=$1 AND erase_due_at IS NOT NULL AND erased_at IS NULL`, user); n != 1 {
		t.Fatalf("pending jobs: %d, want 1", n)
	}
	g.everythingStays(t, user) // rolled back, every table, not only the last one
	g.diaryAndWaterStay(t, user, s)

	for _, path := range []string{nutritionDiaryExportPath, hydrationExportPath, "/v1/sessions"} {
		if w := g.do(t, g.app, user, "GET", path, ""); w.Code != http.StatusOK {
			t.Errorf("GET %s while the erasure is pending: %d", path, w.Code)
		}
	}
	diary := decode[model.NutritionMealExportPage](t, g.do(t, g.app, user, "GET", nutritionDiaryExportPath, ""), http.StatusOK)
	if len(diary.Meals) != 1 || diary.Meals[0].ID != s.meal {
		t.Error("the diary export while the erasure is pending lacks the stored meal")
	}
	g.checkLogs(t, user, other)
	g.noPrivateText(t)

	// The deletion, with the erasure still failing.
	before := g.snapshot(t, other)
	g.logs.Reset()
	if w := g.do(t, g.app, user, "DELETE", "/v1/me", ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"status":"deleted"`) {
		t.Fatalf("DELETE /v1/me with a pending erasure: %d %s", w.Code, w.Body)
	}
	for _, tc := range p0Tables {
		if n := g.count(t, `SELECT count(*) FROM `+tc.table+` WHERE `+tc.column+`=$1`, user); n != 0 {
			t.Errorf("%s after the deletion: %d rows of the account", tc.table, n)
		}
	}
	p0SameRows(t, before, g.snapshot(t, other))
	g.diaryAndWaterStay(t, other, theirs)

	nothing := count(metrics.HealthErasures.WithLabelValues("tick", "nothing"))
	if err := g.h.runDueErasures(ctx); err != nil {
		t.Errorf("the tick after the deletion: %v", err)
	}
	if err := g.h.runHealthErasure(ctx, user, "tick"); err != nil { // a job the tick listed just before the deletion
		t.Errorf("the job of a deleted account: %v", err)
	}
	if got := count(metrics.HealthErasures.WithLabelValues("tick", "nothing")) - nothing; got != 1 {
		t.Errorf("{tick,nothing} rose by %v, want 1", got)
	}
	if got := testutil.ToFloat64(metrics.HealthErasurePending); got != 0 {
		t.Errorf("ryft_health_erasure_pending after the deletion: %v", got)
	}
	if n := g.count(t, `SELECT count(*) FROM users WHERE id=$1`, user); n != 0 {
		t.Error("the account came back")
	}

	// After the deletion: the deletion's own line (it names the deleted account in full, docs/OBSERVABILITY.md) and no
	// erasure line; no email, no value, not the other account's id.
	lines := maps.Clone(erasureLogLines)
	lines["account deleted"] = logcheck.Keys{"deleted_user": logcheck.UUID, "auth_user_deleted": logcheck.Bool,
		"apple_token_revoked": nullableBool, "connections_deregistered": nullableBool}
	out, problems := logcheck.Check(g.logs.String(), logcheck.Standard("api"), lines,
		logcheck.Forbidden{Texts: []string{rigMail, rigHeartRate, rigBodyWeight, "female", other.String(), p0Food, p0Bottle}})
	for _, p := range problems {
		t.Error(p)
	}
	if len(out["account deleted"]) != 1 || len(out["health data erased"])+len(out["health data erasure failed"]) != 0 {
		t.Errorf("after the deletion: %d deletion lines, %d erasure lines; want one and none",
			len(out["account deleted"]), len(out["health data erased"])+len(out["health data erasure failed"]))
	}
}
