package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/coach"
	"github.com/timkrebs/ryft/internal/config"
	"github.com/timkrebs/ryft/internal/db"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/scoring"
	"github.com/timkrebs/ryft/internal/store"
	"github.com/timkrebs/ryft/internal/testsupport"
)

// Tests of the same-source workout fold (docs/API.md -> Duplicate workouts; design D-c):
// on ingest inside the apply transaction, and the one-off `ingest fold-workouts`
// subcommand. Everything that writes runs through a pool opened AS ryft_ingest (and
// ryft_scoring for the re-score), never the superuser, because a statement that works
// as superuser failed as a service role in PR 1 and the tests did not catch it.
// Postgres-backed: they skip without RYFT_TEST_POSTGRES_URL like the rest of the package.

// ---- helpers --------------------------------------------------------------------

// foldRolePool opens a pool as role on admin's database. The password is the same string
// in every package (SetRolePassword is per server, tests of other packages run at once).
func foldRolePool(t *testing.T, admin *pgxpool.Pool, role string) (*pgxpool.Pool, string) {
	t.Helper()
	ctx := context.Background()
	pw := testsupport.RolePassword(role)
	if err := testsupport.WithRoleLock(ctx, func() error { return db.SetRolePassword(ctx, admin, role, pw) }); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(admin.Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, pw)
	pool, err := pgxpool.New(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, u.String()
}

// foldEnv is a delEnv whose sync handlers use ryft_ingest's pool; e.pool and e.st stay the
// superuser's, for setup and for looking at the rows.
type foldEnv struct {
	*delEnv
	ingest    *pgxpool.Pool
	ingestURL string
	bin       string // the built ingest binary (lazily)
}

func newFoldEnv(t *testing.T) *foldEnv {
	t.Helper()
	pool := testPool(t)
	st := store.New(pool)
	ip, iurl := foldRolePool(t, pool, "ryft_ingest")
	e := &delEnv{t: t, pool: pool, st: st}
	e.user = e.newUser()
	f := &foldEnv{delEnv: e, ingest: ip, ingestURL: iurl}
	e.srv, e.buf = syncServer(t, store.New(ip), ip, e.user)
	return f
}

// with is f for the (sub)test t.
func (f *foldEnv) with(t *testing.T) *foldEnv {
	d := *f.delEnv
	d.t = t
	g := *f
	g.delEnv = &d
	return &g
}

// as is a sync handler (ryft_ingest) serving u.
func (f *foldEnv) as(u model.User) http.Handler {
	srv, _ := syncServer(f.t, store.New(f.ingest), f.ingest, u)
	return srv
}

// fresh is a new account (tz UTC in the database as well) and its handler.
func (f *foldEnv) fresh() (model.User, http.Handler) {
	f.t.Helper()
	u := f.newUser()
	f.exec(`UPDATE users SET tz = 'UTC' WHERE id = $1`, u.ID)
	return u, f.as(u)
}

// wk is a workout record.
func wk(id uuid.UUID, activity, source string, start, end time.Time) map[string]any {
	return map[string]any{"id": id.String(), "activity": activity, "start": start, "end": end, "source": source}
}

// put syncs ws through h and wants a 200.
func (f *foldEnv) put(h http.Handler, ws ...map[string]any) delOut {
	f.t.Helper()
	rec, out := send(h, part{workouts: ws}.body())
	if rec.Code != http.StatusOK {
		f.t.Fatalf("%d %s, want 200", rec.Code, rec.Body)
	}
	return out
}

// stored is the ids of the user's workouts, sorted.
func (f *foldEnv) stored(u model.User) []uuid.UUID {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT id FROM workouts WHERE user_id = $1`, u.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []uuid.UUID
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, id)
	}
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

func sortedIDs(ids ...uuid.UUID) []uuid.UUID {
	out := slices.Clone(ids)
	slices.SortFunc(out, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	return out
}

// higher is the id Postgres orders last (the tie-break: the higher id is kept).
func higher(ids ...uuid.UUID) uuid.UUID { s := sortedIDs(ids...); return s[len(s)-1] }

func (f *foldEnv) wantStored(u model.User, what string, want ...uuid.UUID) {
	f.t.Helper()
	if got := f.stored(u); !slices.Equal(got, sortedIDs(want...)) {
		f.t.Errorf("%s: stored %v, want %v", what, got, sortedIDs(want...))
	}
}

func (f *foldEnv) pendingDays(u model.User) []string {
	f.t.Helper()
	rows, err := f.pool.Query(context.Background(), `SELECT day::text FROM score_queue WHERE user_id = $1 AND scored_at IS NULL ORDER BY day`, u.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var d string
		_ = rows.Scan(&d)
		out = append(out, d)
	}
	return out
}

// ---- same-source fold on ingest -------------------------------------------------

// The D427 timestamp boundary is one second. A two-minute match can
// identify a candidate group, but a fingerprint mismatch keeps both rows.
func TestFoldSameSourceTable(t *testing.T) {
	f := newFoldEnv(t)
	s := func(n int) time.Duration { return time.Duration(n) * time.Second }
	for _, c := range []struct {
		name       string
		dStart     time.Duration
		dEnd       time.Duration
		activity2  string // of the second copy
		source2    string
		wantFolded bool
	}{
		{"identical times", 0, 0, "running", "Garmin Connect", true},
		{"one second later", s(1), s(1), "running", "Garmin Connect", true},
		{"one second earlier", s(-1), s(-1), "running", "Garmin Connect", true},
		{"two minutes apart", s(120), s(-120), "running", "Garmin Connect", false},
		{"ends two seconds apart", 0, s(2), "running", "Garmin Connect", false},
		{"121 s on the start", s(121), 0, "running", "Garmin Connect", false},
		{"121 s before on the start", s(-121), 0, "running", "Garmin Connect", false},
		{"121 s on the end", 0, s(121), "running", "Garmin Connect", false},
		{"121 s before on the end", 0, s(-121), "running", "Garmin Connect", false},
		{"121 s on both", s(121), s(121), "running", "Garmin Connect", false},
		{"120 s start, 121 s end", s(120), s(121), "running", "Garmin Connect", false},
		{"other source", 0, 0, "running", "Apple Watch", false},
		{"other activity", 0, 0, "cycling", "Garmin Connect", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := f.with(t)
			u, h := g.fresh()
			at := base()
			older, newer := uuid.New(), uuid.New()
			g.put(h, wk(older, "running", "Garmin Connect", at, at.Add(time.Hour)))
			out := g.put(h, wk(newer, c.activity2, c.source2, at.Add(c.dStart), at.Add(time.Hour+c.dEnd)))
			if c.wantFolded {
				g.wantStored(u, "the older upload is folded into the newer", newer)
			} else {
				g.wantStored(u, "no fold", older, newer)
			}
			if out.Deleted.Workouts != 0 {
				t.Errorf("a fold is not a requested deletion: deleted %+v", out.Deleted)
			}
		})
	}
}

// "Most recently uploaded" is created_at, not start time: of three copies uploaded in
// the order X, Y, Z (starts not in that order) Z stays. Replaying a folded id
// counts as a duplicate and leaves Z in place.
func TestFoldKeepsTheMostRecentlyUploaded(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	at := base()
	x, y, z := uuid.New(), uuid.New(), uuid.New()
	f.put(h, wk(x, "running", "Garmin Connect", at.Add(time.Second), at.Add(time.Hour)))
	f.put(h, wk(y, "running", "Garmin Connect", at.Add(time.Second), at.Add(time.Hour+time.Second)))
	f.put(h, wk(z, "running", "Garmin Connect", at, at.Add(time.Hour+time.Second)))
	f.wantStored(u, "the last upload stays, though it starts first", z)

	out := f.put(h, wk(x, "running", "Garmin Connect", at.Add(time.Second), at.Add(time.Hour)))
	if out.Ignored.Workouts.Duplicate != 1 {
		t.Errorf("folded replay counted %d duplicates, want 1", out.Ignored.Workouts.Duplicate)
	}
	f.wantStored(u, "the folded id cannot replace the last upload", z)
}

// Copies of one request share one created_at; the higher id stays, whatever their order
// in the request.
func TestFoldTieKeepsTheHigherID(t *testing.T) {
	f := newFoldEnv(t)
	at := base()
	for _, reversed := range []bool{false, true} {
		u, h := f.fresh()
		a, b := uuid.New(), uuid.New()
		ws := []map[string]any{
			wk(a, "running", "Garmin Connect", at, at.Add(time.Hour)),
			wk(b, "running", "Garmin Connect", at.Add(time.Second), at.Add(time.Hour+time.Second)),
		}
		if reversed {
			ws[0], ws[1] = ws[1], ws[0]
		}
		out := f.put(h, ws...)
		f.wantStored(u, fmt.Sprintf("one request, reversed=%v: the higher id", reversed), higher(a, b))
		if out.Accepted.Workouts != 2 || out.Deleted.Workouts != 0 {
			t.Errorf("both copies were accepted, none deleted on request: accepted %+v, deleted %+v", out.Accepted, out.Deleted)
		}
	}
}

// One run, seven UUIDs (the Garmin pattern of 2026-10-20): re-written seven times in
// seven syncs, one row remains after each, the last upload; sent in one request, the
// highest id remains. A D146 chain with different fingerprints stays intact.
func TestFoldGarminSevenCopies(t *testing.T) {
	f := newFoldEnv(t)
	at := base()
	copyOf := func(id uuid.UUID) map[string]any {
		w := wk(id, "running", "Garmin Connect", at, at.Add(time.Hour))
		w["distance_m"] = 10000
		return w
	}

	u, h := f.fresh()
	var last uuid.UUID
	for k := 0; k < 7; k++ {
		last = uuid.New()
		f.put(h, copyOf(last))
		if f.ratedOn(u, at, 1)[0].ID != last {
			t.Fatalf("after copy %d: the day did not list the latest upload", k+1)
		}
	}
	f.wantStored(u, "seven syncs", last)

	u, h = f.fresh()
	ids := make([]uuid.UUID, 7)
	ws := make([]map[string]any, 7)
	for k := range ids {
		ids[k] = uuid.New()
		ws[k] = copyOf(ids[k])
	}
	out := f.put(h, ws...)
	f.wantStored(u, "one request with seven copies", higher(ids...))
	if got := f.count(`SELECT count(*) FROM workout_folds WHERE user_id=$1 AND kept_id=$2`, u.ID, higher(ids...)); got != 6 {
		t.Fatalf("seven exact copies recorded %d folds, want 6", got)
	}
	if out.Accepted.Workouts != 7 || out.Deleted.Workouts != 0 {
		t.Errorf("accepted %+v, deleted %+v", out.Accepted, out.Deleted)
	}

	u, h = f.fresh()
	chain := make([]uuid.UUID, 4)
	ws = ws[:0]
	for k := range chain {
		chain[k] = uuid.New()
		off := time.Duration(k*100) * time.Second // 0, 100, 200, 300 s: neighbours within 120 s, the ends not
		ws = append(ws, wk(chain[k], "running", "Garmin Connect", at.Add(off), at.Add(time.Hour+off)))
	}
	f.put(h, ws...)
	f.wantStored(u, "the ambiguous candidate components stay intact", chain...)
}

// A fold is not a requested deletion: deleted stays 0, but the days of the removed rows
// are queued and announced (here the removed copy is on the day before the kept one) in
// one event. The removed id then answers unknown_id to a deletion and is no workout.
func TestFoldQueuesDaysAndIsNotCountedAsDeleted(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	d := base()
	d = time.Date(d.Year(), d.Month(), d.Day(), 23, 59, 59, 0, time.UTC) // final second of D
	older, newer := uuid.New(), uuid.New()
	f.put(h, wk(older, "running", "Garmin Connect", d, d.Add(time.Hour)))
	f.exec(`DELETE FROM score_queue WHERE user_id = $1`, u.ID)
	f.exec(`DELETE FROM outbox WHERE user_id = $1`, u.ID)

	out := f.put(h, wk(newer, "running", "Garmin Connect", d.Add(time.Second), d.Add(time.Hour+time.Second))) // midnight on D+1
	f.wantStored(u, "folded", newer)
	wantCounts(t, "deleted", out.Deleted, delCounts{})
	wantCounts(t, "accepted", out.Accepted, delCounts{Workouts: 1})
	want := []string{day(d), day(d.AddDate(0, 0, 1)), day(d.AddDate(0, 0, 2))} // the removed row's D and D+1, the kept row's D+1 and D+2
	if strings.Join(out.Days, ",") != strings.Join(want, ",") || strings.Join(out.Scoring.QueuedDays, ",") != strings.Join(want, ",") {
		t.Errorf("days_touched %v, queued_days %v, want %v", out.Days, out.Scoring.QueuedDays, want)
	}
	if got := f.pendingDays(u); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("score_queue %v, want %v pending", got, want)
	}
	if n := f.count(`SELECT count(*) FROM outbox WHERE user_id = $1 AND publisher = 'ingest' AND routing_key = 'ingested' AND published_at IS NULL`, u.ID); n != 1 {
		t.Errorf("%d outbox events, want 1", n)
	}

	rec, del := send(h, part{deleted: []map[string]any{{"kind": "workout", "id": older.String()}, {"kind": "workout", "id": newer.String()}}}.body())
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	wantCounts(t, "deleting the folded id and the kept id: deleted", del.Deleted, delCounts{Workouts: 1})
	wantCounts(t, "deleting the folded id: unknown_id", del.unknownIDs(), delCounts{Workouts: 1})
	if _, err := f.st.Workout(context.Background(), u.ID, older); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the folded id is no workout (GET /v1/workouts/{id} answers 404): %v", err)
	}
}

// A workout of RYFT's own (source ryft-session) is never folded, whether a sync carries
// its source, carries another one, or the copies are older; the HealthKit copies next
// to it fold as usual.
func TestFoldNeverFoldsRyftSessionWorkouts(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	at := base()
	s1, s2, hk1, hk2 := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for k, id := range []uuid.UUID{s1, s2} {
		f.exec(`INSERT INTO workouts (id, user_id, activity, start_at, end_at, source) VALUES ($1, $2, 'strength', $3, $4, 'ryft-session')`,
			id, u.ID, at.Add(time.Duration(k*30)*time.Second), at.Add(time.Hour))
	}
	f.put(h, wk(hk1, "strength", "Apple Watch", at, at.Add(time.Hour)))
	f.put(h, wk(hk2, "strength", "Apple Watch", at, at.Add(time.Hour)))
	f.wantStored(u, "the session workouts stay, the HealthKit copies fold", s1, s2, hk2)

	// A phone claiming the source: the rows are not touched either way.
	sent := uuid.New()
	f.put(h, wk(sent, "strength", "ryft-session", at.Add(10*time.Second), at.Add(time.Hour)))
	for _, id := range []uuid.UUID{s1, s2} {
		if f.hasWorkout(u, id) != 1 {
			t.Errorf("ryft-session workout %s must stay", id)
		}
	}
}

// What a sync folds: the request's workout sources in [min start - 1 day, max start + 1 day].
// Copies stored earlier next to the request fold with it (legacy rows); the same source far
// away, and another source, wait for the one-off subcommand. Another account is never touched.
func TestFoldSyncScope(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	other, _ := f.fresh()
	at := base()
	pair := func(user model.User, source string, start time.Time) (uuid.UUID, uuid.UUID) {
		a, b := uuid.New(), uuid.New()
		for k, id := range []uuid.UUID{a, b} {
			f.exec(`INSERT INTO workouts (id, user_id, activity, start_at, end_at, source, created_at) VALUES ($1, $2, 'running', $3, $4, $5, now() - interval '1 hour' + $6 * interval '1 second')`,
				id, user.ID, start, start.Add(time.Hour), source, k)
		}
		return a, b
	}
	nearA, nearB := pair(u, "Garmin Connect", at.Add(-6*time.Hour))
	farA, farB := pair(u, "Garmin Connect", at.AddDate(0, 0, -10))
	wA, wB := pair(u, "Apple Watch", at.Add(-6*time.Hour))
	oA, oB := pair(other, "Garmin Connect", at.Add(-6*time.Hour))

	f.put(h, wk(uuid.New(), "cycling", "Garmin Connect", at, at.Add(time.Hour)))
	for _, id := range []uuid.UUID{nearA, nearB} {
		if (id == nearA) == (f.hasWorkout(u, id) == 1) { // the older upload (nearA) goes
			t.Errorf("legacy pair next to the request: %s present=%v, want only the newer one kept", id, f.hasWorkout(u, id))
		}
	}
	for _, id := range []uuid.UUID{farA, farB} {
		if f.hasWorkout(u, id) != 1 {
			t.Errorf("a pair 10 days away is out of the sync's scope (left to the subcommand): %s", id)
		}
	}
	for _, id := range []uuid.UUID{wA, wB} {
		if f.hasWorkout(u, id) != 1 {
			t.Errorf("another source than the request's is out of scope: %s", id)
		}
	}
	for _, id := range []uuid.UUID{oA, oB} {
		if f.hasWorkout(other, id) != 1 {
			t.Errorf("another account's rows are never touched: %s", id)
		}
	}
}

// Two syncs of one user at once, each inserting a copy of one run: whatever the
// interleaving, exactly one row remains and both answer 200 (the apply lock serialises
// the two transactions; the last one sees every committed copy).
func TestFoldConcurrentSyncsConverge(t *testing.T) {
	f := newFoldEnv(t)
	at := base()
	for round := 0; round < 12; round++ {
		u, _ := f.fresh()
		s1, s2 := f.as(u), f.as(u) // built before the goroutines: syncServer sets the default logger
		a, b := uuid.New(), uuid.New()
		bodies := []string{
			part{workouts: []map[string]any{wk(a, "running", "Garmin Connect", at, at.Add(time.Hour))}}.body(),
			part{workouts: []map[string]any{wk(b, "running", "Garmin Connect", at, at.Add(time.Hour))}}.body(),
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		codes := make([]int, 2)
		for i, srv := range []http.Handler{s1, s2} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				rec, _ := send(srv, bodies[i])
				codes[i] = rec.Code
			}()
		}
		close(start)
		wg.Wait()
		if codes[0] != 200 || codes[1] != 200 {
			t.Fatalf("round %d: status %v, want 200 and 200", round, codes)
		}
		if got := f.stored(u); len(got) != 1 || (got[0] != a && got[0] != b) {
			t.Fatalf("round %d: stored %v, want exactly one of the two copies", round, got)
		}
	}
}

// A Train session attached to the folded copy stays (the row is kept) and is re-attached to
// the kept workout when the day is re-scored, by ryft_scoring: the fold moves no session_id.
func TestFoldedCopyWithASessionIsReattachedOnRescore(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	sp, _ := foldRolePool(t, f.pool, "ryft_scoring")
	engine := scoring.NewEngine(store.New(sp), slog.New(slog.NewTextHandler(io.Discard, nil)))
	engine.SetConsentMode(config.ModeOff)

	at := time.Date(base().Year(), base().Month(), base().Day(), 10, 0, 0, 0, time.UTC)
	older, newer, session := uuid.New(), uuid.New(), uuid.New()
	f.put(h, wk(older, "strength", "Apple Watch", at, at.Add(time.Hour)))
	f.exec(`INSERT INTO sessions (user_id, id, started_at, ended_at, status, workout_id) VALUES ($1, $2, $3, $4, 'completed', $5)`,
		u.ID, session, at, at.Add(time.Hour), older)
	f.exec(`UPDATE workouts SET session_id = $1, muscular_load = 40 WHERE id = $2`, session, older)

	f.put(h, wk(newer, "strength", "Apple Watch", at, at.Add(time.Hour)))
	f.wantStored(u, "the older copy is folded", newer)
	if f.count(`SELECT count(*) FROM sessions WHERE user_id = $1 AND id = $2`, u.ID, session) != 1 {
		t.Fatal("the session row is kept")
	}

	if err := engine.ComputeDay(context.Background(), u.ID, day(at)); err != nil {
		t.Fatal(err)
	}
	if n := f.count(`SELECT count(*) FROM workouts WHERE user_id = $1 AND id = $2 AND session_id = $3 AND muscular_load IS NOT NULL`, u.ID, newer, session); n != 1 {
		t.Errorf("the kept workout carries the session after the re-score: %d", n)
	}
	if n := f.count(`SELECT count(*) FROM sessions WHERE user_id = $1 AND id = $2 AND workout_id = $3`, u.ID, session, newer); n != 1 {
		t.Errorf("sessions.workout_id points at the kept workout: %d", n)
	}
	if f.count(`SELECT count(*) FROM workouts WHERE user_id = $1`, u.ID) != 1 {
		t.Error("no extra workout (no ryft-session one) is created for the session")
	}
}

// ---- ingest fold-workouts --------------------------------------------------------

// binary builds cmd/ingest once per environment.
func (f *foldEnv) binary() string {
	f.t.Helper()
	if f.bin == "" {
		f.bin = f.t.TempDir() + "/ingest"
		if out, err := exec.Command("go", "build", "-o", f.bin, ".").CombinedOutput(); err != nil {
			f.t.Fatalf("go build: %v\n%s", err, out)
		}
	}
	return f.bin
}

// fold runs `ingest fold-workouts args...` with ryft_ingest's credentials (databaseURL
// overrides them: "-" removes DATABASE_URL) and returns the combined output and exit code.
func (f *foldEnv) fold(databaseURL string, args ...string) (string, int) {
	f.t.Helper()
	bin := f.binary()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append([]string{"fold-workouts"}, args...)...)
	cmd.Dir = f.t.TempDir()
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "DATABASE_URL=") && !strings.HasPrefix(kv, "RYFT_TEST_") && !strings.HasPrefix(kv, "CONSENT_ENFORCE=") && !strings.HasPrefix(kv, "BETA_GATE=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	// The subcommand reads ingest's settings with config.Load, Pub/Sub's included: compose's local ones (it
	// publishes nothing; its rows wait for ingest's tick).
	cmd.Env = append(cmd.Env, "PUBSUB_EMULATOR_HOST=127.0.0.1:1", "ALLOW_INSECURE_PUSH=true")
	switch databaseURL {
	case "":
		cmd.Env = append(cmd.Env, "DATABASE_URL="+f.ingestURL)
	case "-":
	default:
		cmd.Env = append(cmd.Env, "DATABASE_URL="+databaseURL)
	}
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &ee):
		return string(out), ee.ExitCode()
	default:
		f.t.Fatalf("run: %v", err)
		return "", -1
	}
}

// legacy stores a workout the way an old upload did, with a chosen created_at.
func (f *foldEnv) legacy(u model.User, id uuid.UUID, activity, source string, start, end, created time.Time) {
	f.t.Helper()
	f.exec(`INSERT INTO workouts (id, user_id, activity, start_at, end_at, source, created_at) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		id, u.ID, activity, start, end, source, created)
}

// oneOff is the data of the subcommand tests: a user with a 3-copy cluster (day d1), a 2-copy
// cluster with a session (day d2), a lone workout, ryft-session rows and a different-source copy;
// another user with a pair whose created_at is equal (higher id stays).
type oneOff struct {
	u1, u2                           model.User
	d1, d2                           time.Time
	a1, a2, a3                       uuid.UUID // d1: a3 is the newest upload
	b1, b2                           uuid.UUID // d2: b2 is the newest upload; b1 carries the session
	lone, garmin, sess1, sess2, ride uuid.UUID
	x, y                             uuid.UUID // u2: same created_at
	session                          uuid.UUID
}

func (f *foldEnv) seedOneOff() oneOff {
	f.t.Helper()
	var o oneOff
	o.u1, _ = f.fresh()
	o.u2, _ = f.fresh()
	for _, u := range []model.User{o.u1, o.u2} {
		f.grant(u)
	}
	n := base()
	o.d1 = time.Date(n.Year(), n.Month(), n.Day(), 12, 0, 0, 0, time.UTC).AddDate(0, 0, -3)
	o.d2 = o.d1.AddDate(0, 0, -4)
	t0 := time.Now().Add(-48 * time.Hour).UTC()
	mn := time.Minute
	h := time.Hour
	o.a1, o.a2, o.a3 = uuid.New(), uuid.New(), uuid.New()
	f.legacy(o.u1, o.a1, "running", "Garmin Connect", o.d1, o.d1.Add(h), t0)
	f.legacy(o.u1, o.a2, "running", "Garmin Connect", o.d1, o.d1.Add(h), t0.Add(mn))
	f.legacy(o.u1, o.a3, "running", "Garmin Connect", o.d1, o.d1.Add(h), t0.Add(2*mn))
	o.b1, o.b2, o.session = uuid.New(), uuid.New(), uuid.New()
	f.legacy(o.u1, o.b1, "strength", "Apple Watch", o.d2, o.d2.Add(h), t0)
	f.legacy(o.u1, o.b2, "strength", "Apple Watch", o.d2, o.d2.Add(h), t0.Add(mn))
	f.exec(`INSERT INTO sessions (user_id, id, started_at, ended_at, status, workout_id) VALUES ($1, $2, $3, $4, 'completed', $5)`,
		o.u1.ID, o.session, o.d2, o.d2.Add(h), o.b1)
	f.exec(`UPDATE workouts SET session_id = $1, muscular_load = 40 WHERE id = $2`, o.session, o.b1)
	o.lone, o.garmin, o.ride = uuid.New(), uuid.New(), uuid.New()
	f.legacy(o.u1, o.lone, "running", "Garmin Connect", o.d1.Add(6*h), o.d1.Add(7*h), t0) // far from the cluster
	f.legacy(o.u1, o.garmin, "running", "Apple Watch", o.d1, o.d1.Add(h), t0)             // same times, other source
	f.legacy(o.u1, o.ride, "cycling", "Garmin Connect", o.d1, o.d1.Add(h), t0)            // same times, other activity
	o.sess1, o.sess2 = uuid.New(), uuid.New()
	f.legacy(o.u1, o.sess1, "strength", "ryft-session", o.d1.Add(8*h), o.d1.Add(9*h), t0)
	f.legacy(o.u1, o.sess2, "strength", "ryft-session", o.d1.Add(8*h+time.Second), o.d1.Add(9*h), t0.Add(mn))
	o.x, o.y = uuid.New(), uuid.New()
	f.legacy(o.u2, o.x, "running", "Garmin Connect", o.d1, o.d1.Add(h), t0)
	f.legacy(o.u2, o.y, "running", "Garmin Connect", o.d1, o.d1.Add(h), t0)
	return o
}

func (o oneOff) u1Kept() []uuid.UUID {
	return []uuid.UUID{o.a3, o.b2, o.lone, o.garmin, o.ride, o.sess1, o.sess2}
}

// A dry run reports counts and leaves workouts, queue and outbox alone.
func TestFoldWorkoutsDryRunListsAndChangesNothing(t *testing.T) {
	f := newFoldEnv(t)
	f.seedOneOff()
	f.exec(`DELETE FROM score_queue`)
	f.exec(`DELETE FROM outbox`)
	before := f.count(`SELECT count(*) FROM workouts`)

	out, code := f.fold("", "-dry-run")
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if want := "would fold 4 workouts in 3 groups on 3 days of 2 of 3 accounts, 0 ambiguous groups left intact, 1 skipped without consent, 0 skipped deleted, 0 failed"; strings.TrimSpace(out) != want {
		t.Errorf("dry-run output = %q, want %q", out, want)
	}
	if got := f.count(`SELECT count(*) FROM workouts`); got != before {
		t.Errorf("a dry run folded: %d rows, was %d", got, before)
	}
	if n := f.count(`SELECT count(*) FROM score_queue`) + f.count(`SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("a dry run queues no day and writes no event: %d rows", n)
	}
}

func TestFoldWorkoutsScopedOutputInCloudRun(t *testing.T) {
	f := newFoldEnv(t)
	o := f.seedOneOff()
	summary := "would fold 1 workouts in 1 groups on 1 days of 1 of 1 accounts, 0 ambiguous groups left intact, 0 skipped without consent, 0 skipped deleted, 0 failed\n"
	for _, c := range []struct {
		name     string
		showDays bool
		want     string
	}{
		{"local", true, "day=" + day(o.d1) + " folded=1\n" + summary},
		{"Cloud Run job", false, summary},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			log := slog.New(slog.NewTextHandler(&out, nil))
			code := runFold(t.Context(), store.New(f.ingest), config.ModeOn, c.showDays, []string{"-dry-run", "-user", o.u2.ID.String()}, &out, log)
			if code != 0 || out.String() != c.want {
				t.Errorf("scoped fold exited %d or returned unexpected output", code)
			}
		})
	}
}

// A real run folds to the newest upload (equal created_at: the higher id), queues the
// folded rows' days, writes one event per user, keeps the session row and the ryft-session
// rows; -user leaves other accounts alone; the next run folds nothing and writes nothing.
func TestFoldWorkoutsRealRunIsIdempotentAndScoped(t *testing.T) {
	f := newFoldEnv(t)
	o := f.seedOneOff()
	f.exec(`DELETE FROM score_queue`)
	f.exec(`DELETE FROM outbox`)

	out, code := f.fold("", "-user", o.u1.ID.String())
	if code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	f.wantStored(o.u1, "u1 folded to the newest upload of each cluster", o.u1Kept()...)
	f.wantStored(o.u2, "u2 is out of -user", o.x, o.y)
	for _, d := range []time.Time{o.d1, o.d2} {
		if !slices.Contains(f.pendingDays(o.u1), day(d)) {
			t.Errorf("day %s queued for u1: %v", day(d), f.pendingDays(o.u1))
		}
	}
	if got := f.pendingDays(o.u2); len(got) != 0 {
		t.Errorf("u2 has no day queued: %v", got)
	}
	var payload string
	if n := f.count(`SELECT count(*) FROM outbox WHERE user_id = $1 AND publisher = 'ingest' AND routing_key = 'ingested' AND published_at IS NULL`, o.u1.ID); n != 1 {
		t.Fatalf("%d events for u1, want 1", n)
	}
	if err := f.pool.QueryRow(context.Background(), `SELECT payload::text FROM outbox WHERE user_id = $1`, o.u1.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	for _, d := range []time.Time{o.d1, o.d2} {
		if !strings.Contains(payload, day(d)) {
			t.Errorf("the event %s lacks day %s", payload, day(d))
		}
	}
	if f.count(`SELECT count(*) FROM outbox WHERE user_id = $1`, o.u2.ID) != 0 {
		t.Error("no event for u2")
	}
	if f.count(`SELECT count(*) FROM sessions WHERE user_id = $1 AND id = $2`, o.u1.ID, o.session) != 1 {
		t.Error("the session row is kept (scoring re-attaches it)")
	}

	// All accounts now: only u2 has anything left.
	f.exec(`DELETE FROM score_queue`)
	f.exec(`DELETE FROM outbox`)
	if out, code = f.fold("", "-all"); code != 0 {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	f.wantStored(o.u2, "equal created_at: the higher id stays", higher(o.x, o.y))
	f.wantStored(o.u1, "u1 unchanged", o.u1Kept()...)

	// And again: nothing to fold, nothing queued, nothing written.
	f.exec(`DELETE FROM score_queue`)
	f.exec(`DELETE FROM outbox`)
	rows := f.count(`SELECT count(*) FROM workouts`)
	if out, code = f.fold("", "-all"); code != 0 {
		t.Fatalf("second run: exit %d:\n%s", code, out)
	}
	if got := f.count(`SELECT count(*) FROM workouts`); got != rows {
		t.Errorf("the second run folded: %d rows, was %d", got, rows)
	}
	if n := f.count(`SELECT count(*) FROM score_queue`) + f.count(`SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("the second run queues and publishes nothing: %d rows", n)
	}
}

// Exit codes: 0 on success, 2 for a bad flag or a -user that is no
// UUID (nothing touched), 1 when the configuration is missing.
func TestFoldWorkoutsExitCodes(t *testing.T) {
	f := newFoldEnv(t)
	o := f.seedOneOff()
	rows := f.count(`SELECT count(*) FROM workouts`)

	for name, c := range map[string]struct {
		url  string
		args []string
		want int
	}{
		"unknown flag":        {"", []string{"-nonsense"}, 2},
		"user not a uuid":     {"", []string{"-user", "not-a-uuid"}, 2},
		"user without value":  {"", []string{"-user"}, 2},
		"no DATABASE_URL":     {"-", []string{"-dry-run"}, 1},
		"uuid as argument":    {"", []string{o.u1.ID.String(), "-dry-run"}, 2},
		"dry-run w/o dash":    {"", []string{"dry-run"}, 2},
		"-user then dry-run":  {"", []string{"-user", o.u1.ID.String(), "dry-run"}, 2},
		"-user then -all":     {"", []string{"-user", o.u1.ID.String(), "dry-run", "-all"}, 2},
		"everyone needs -all": {"", nil, 2},
	} {
		if out, code := f.fold(c.url, c.args...); code != c.want {
			t.Errorf("%s: exit %d, want %d:\n%s", name, code, c.want, out)
		} else if strings.Contains(out, o.u1.ID.String()) {
			t.Error("an invalid argument leaked an account id")
		}
	}
	if got := f.count(`SELECT count(*) FROM workouts`); got != rows {
		t.Errorf("none of these runs folds anything: %d rows, was %d", got, rows)
	}
}

// grant records consent to the current policy for u (the subcommand skips accounts without).
func (f *foldEnv) grant(u model.User) {
	f.t.Helper()
	if err := f.st.GrantConsent(context.Background(), u.ID, "2026-10-01", nil); err != nil {
		f.t.Fatal(err)
	}
}

func (f *foldEnv) ratedOn(u model.User, at time.Time, want int) []model.Workout {
	f.t.Helper()
	from := at.Truncate(24 * time.Hour)
	ws, err := f.st.RatedWorkoutsBetween(f.t.Context(), u.ID, from, from.AddDate(0, 0, 1))
	if err != nil || len(ws) != want {
		f.t.Fatalf("day listed %d workouts, want %d: %v", len(ws), want, err)
	}
	return ws
}

func (f *foldEnv) scoringEngine() *scoring.Engine {
	f.t.Helper()
	pool, _ := foldRolePool(f.t, f.pool, "ryft_scoring")
	engine := scoring.NewEngine(store.New(pool), slog.New(slog.NewTextHandler(io.Discard, nil)))
	engine.SetConsentMode(config.ModeOff)
	return engine
}

func (f *foldEnv) score(engine *scoring.Engine, u model.User, at time.Time) model.DailyScore {
	f.t.Helper()
	if err := engine.ComputeDay(f.t.Context(), u.ID, day(at)); err != nil {
		f.t.Fatal(err)
	}
	days, err := f.st.DailyScores(f.t.Context(), u.ID, day(at), day(at))
	if err != nil || len(days) != 1 {
		f.t.Fatalf("score read returned %d days: %v", len(days), err)
	}
	return days[0]
}

func (f *foldEnv) heartRate(u model.User, at time.Time) {
	f.t.Helper()
	var samples []model.Sample
	for i := range 12 {
		ts := at.Add(time.Duration(i) * time.Minute)
		samples = append(samples, model.Sample{Type: "heart_rate", Start: ts, End: ts, Value: 145, Unit: "bpm", Source: "synthetic"})
	}
	if _, err := f.st.UpsertSamples(f.t.Context(), u.ID, samples); err != nil {
		f.t.Fatal(err)
	}
}

func TestLegacyWorkoutCopiesStayVisibleUntilOneOff(t *testing.T) {
	f := newFoldEnv(t)
	engine := f.scoringEngine()
	at := base()
	withHR, syncHR := f.fresh()
	avgOnly, _ := f.fresh()
	for _, u := range []model.User{withHR, avgOnly} {
		f.grant(u)
	}
	f.heartRate(withHR, at)

	var newest uuid.UUID
	var single model.DailyScore
	for i := range 7 {
		for _, u := range []model.User{withHR, avgOnly} {
			id := uuid.New()
			f.legacy(u, id, "running", "synthetic", at, at.Add(time.Hour), at.Add(time.Duration(i)*time.Minute))
			f.exec(`UPDATE workouts SET avg_hr=145, distance_m=5000 WHERE user_id=$1 AND id=$2`, u.ID, id)
			if u.ID == withHR.ID {
				newest = id
			}
		}
		if i == 0 {
			single = f.score(engine, withHR, at)
		}
	}
	f.put(syncHR, recWorkout(uuid.New(), at.Add(-72*time.Hour), "synthetic"))
	listed := f.ratedOn(withHR, at, 7)
	for _, w := range listed {
		if w.DistanceM == nil || *w.DistanceM != 5000 {
			t.Fatal("each visible copy carries the full distance")
		}
	}
	seven := f.score(engine, withHR, at)
	if single.Strain == nil || seven.Strain == nil || *single.Strain != *seven.Strain {
		t.Fatal("day strain changed with identical workout copies and the same heart rate")
	}
	if single.Details["workouts"] != float64(1) || seven.Details["workouts"] != float64(7) {
		t.Fatal("score details did not count each visible workout")
	}

	fallback := func() float64 {
		f.score(engine, avgOnly, at)
		inputs, _, _, err := coach.TrainingLoadInputs(t.Context(), f.st, avgOnly.ID, time.UTC, day(at), day(at), false, false, nil)
		if err != nil || !inputs[day(at)].HasHR {
			t.Fatalf("read training-load fallback: %v", err)
		}
		return inputs[day(at)].CardioTRIMP
	}
	before := fallback()
	var output bytes.Buffer
	job := store.New(f.ingest)
	logger := slog.New(slog.DiscardHandler)
	if code := runFold(t.Context(), job, config.ModeOn, false, []string{"-dry-run"}, &output, logger); code != 0 {
		t.Fatalf("dry run exit %d: %s", code, &output)
	}
	const drySummary = "would fold 12 workouts in 2 groups on 2 days of 2 of 3 accounts, 0 ambiguous groups left intact, 1 skipped without consent, 0 skipped deleted, 0 failed"
	if strings.TrimSpace(output.String()) != drySummary {
		t.Fatalf("dry run = %q, want %q", &output, drySummary)
	}
	f.ratedOn(withHR, at, 7)
	f.ratedOn(avgOnly, at, 7)
	output.Reset()
	if code := runFold(t.Context(), job, config.ModeOn, false, []string{"-all"}, &output, logger); code != 0 {
		t.Fatalf("one-off exit %d: %s", code, &output)
	}
	if f.ratedOn(withHR, at, 1)[0].ID != newest {
		t.Fatal("one-off did not keep the most recently created copy")
	}
	f.ratedOn(avgOnly, at, 1)
	after := fallback()
	if after <= 0 || math.Abs(before/after-7) > 1e-9 {
		t.Fatal("expected seven times the average-HR fallback before folding")
	}
}

func TestSyncBackToBackPartsStaySeparate(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	start := base()
	f.put(h, wk(uuid.New(), "running", "synthetic", start, start.Add(time.Minute)),
		wk(uuid.New(), "running", "synthetic", start.Add(time.Minute), start.Add(2*time.Minute)))
	f.ratedOn(u, start, 2)
}

func TestSyncLateCopyAndStaleReplay(t *testing.T) {
	f := newFoldEnv(t)
	engine := f.scoringEngine()
	u, h := f.fresh()
	at := base()
	a, b := uuid.New(), uuid.New()
	old, newer := recWorkout(a, at, "synthetic"), recWorkout(b, at, "synthetic")
	f.heartRate(u, at)
	f.put(h, old)
	f.score(engine, u, at)

	if out := f.put(h, newer); !slices.Contains(out.Days, day(at)) {
		t.Fatal("the late copy did not queue its day")
	}
	f.wantStored(u, "the newer copy stays", b)
	f.score(engine, u, at)
	if w := f.ratedOn(u, at, 1)[0]; w.ID != b || w.Strain == nil {
		t.Fatal("the kept workout did not receive strain on rescore")
	}

	f.exec(`DELETE FROM score_queue WHERE user_id=$1`, u.ID)
	events := f.count(`SELECT count(*) FROM outbox WHERE user_id=$1`, u.ID)
	body := (part{workouts: []map[string]any{old}}).body()
	for range 2 {
		res, out := send(h, body)
		if res.Code != http.StatusOK || out.Accepted.Workouts != 0 || out.Ignored.Workouts.Duplicate != 1 || len(out.Days) != 0 {
			t.Errorf("stale upload status %d, accepted=%d, duplicate=%d, days=%d", res.Code, out.Accepted.Workouts, out.Ignored.Workouts.Duplicate, len(out.Days))
		}
		f.wantStored(u, "stale upload keeps the newer copy", b)
	}
	if len(f.pendingDays(u)) != 0 || f.count(`SELECT count(*) FROM outbox WHERE user_id=$1`, u.ID) != events {
		t.Error("the stale page queued days or inserted an outbox event")
	}
	rec, out := send(h, (part{deleted: []map[string]any{del("workout", a)}}).body())
	if rec.Code != http.StatusOK || out.Ignored.Workouts.UnknownID != 1 || out.Deleted.Workouts != 0 || len(out.Days) != 0 {
		t.Error("a deletion of a folded id must count as unknown without queuing a day")
	}
	if f.count(`SELECT count(*) FROM workout_folds WHERE user_id=$1 AND id=$2 AND kept_id=$3`, u.ID, a, b) != 1 {
		t.Fatal("the fold mapping was not retained")
	}
}

func TestSyncPairedCopiesReplayKeepsIdentity(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	at := base()
	a, b := uuid.New(), uuid.New()
	body := (part{workouts: []map[string]any{recWorkout(a, at, "synthetic"), recWorkout(b, at, "synthetic")}}).body()
	for i := range 2 {
		res, out := send(h, body)
		if res.Code != http.StatusOK || (i == 1 && (out.Accepted.Workouts != 0 || out.Ignored.Workouts.Duplicate != 2)) {
			t.Errorf("paired upload %d: status %d, accepted=%d, duplicate=%d", i+1, res.Code, out.Accepted.Workouts, out.Ignored.Workouts.Duplicate)
		}
		f.wantStored(u, "the tie-break stays stable on replay", higher(a, b))
	}
}

func TestSyncWaitsForOneOffFold(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	at := base()
	a, b, other := uuid.New(), uuid.New(), uuid.New()
	f.legacy(u, a, "running", "synthetic", at, at.Add(time.Hour), at)
	f.legacy(u, b, "running", "synthetic", at, at.Add(time.Hour), at.Add(time.Minute))

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	held, release := make(chan struct{}), make(chan struct{})
	unlocked := false
	defer func() {
		if !unlocked {
			close(release)
		}
	}()
	fold := make(chan error, 1)
	go func() {
		_, err := store.New(f.ingest).FoldWorkouts(ctx, u.ID, false, false, func(pgx.Tx, []string) error {
			close(held)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		fold <- err
	}()
	select {
	case <-held:
	case err := <-fold:
		t.Fatalf("fold stopped before it could hold the lock: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	body := (part{workouts: []map[string]any{recWorkout(a, at, "synthetic"), recWorkout(other, at.Add(3*time.Hour), "synthetic")}}).body()
	type syncResult struct {
		code int
		out  delOut
	}
	synced := make(chan syncResult, 1)
	go func() {
		res, out := send(h, body)
		synced <- syncResult{res.Code, out}
	}()
	for f.count(`SELECT count(*) FROM pg_locks WHERE locktype='advisory'
		AND classid=7419005 AND objid::bigint=(hashtext($1::text)::bigint & 4294967295) AND NOT granted`, u.ID) == 0 {
		select {
		case <-ctx.Done():
			t.Fatal("sync did not wait for the fold's apply lock")
		case <-time.After(5 * time.Millisecond):
		}
	}
	close(release)
	unlocked = true
	if err := <-fold; err != nil {
		t.Fatal(err)
	}
	select {
	case res := <-synced:
		if res.code != http.StatusOK || res.out.Accepted.Workouts != 1 || res.out.Ignored.Workouts.Duplicate != 1 {
			t.Errorf("concurrent sync status=%d, accepted=%d, duplicate=%d", res.code, res.out.Accepted.Workouts, res.out.Ignored.Workouts.Duplicate)
		}
	case <-ctx.Done():
		t.Fatal("sync did not finish after the fold released the lock")
	}
	f.wantStored(u, "the sync stores its new workout and leaves the kept copy alone", b, other)
}

func TestOneOffRollsBackFailedAccountAndContinues(t *testing.T) {
	f := newFoldEnv(t)
	u1, _ := f.fresh()
	u2, _ := f.fresh()
	if higher(u1.ID, u2.ID) == u1.ID {
		u1, u2 = u2, u1
	}
	at := base()
	for _, u := range []model.User{u1, u2} {
		f.grant(u)
		f.legacy(u, uuid.New(), "running", "synthetic", at, at.Add(time.Hour), at)
		f.legacy(u, uuid.New(), "running", "synthetic", at, at.Add(time.Hour), at.Add(time.Minute))
	}
	f.exec(`CREATE FUNCTION fail_fold_event() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			IF NEW.user_id::text = TG_ARGV[0] THEN RAISE EXCEPTION 'fold failed for %', NEW.user_id; END IF;
			RETURN NEW;
		END $$`)
	f.exec(fmt.Sprintf("CREATE TRIGGER fail_fold_event AFTER INSERT ON outbox FOR EACH ROW EXECUTE FUNCTION fail_fold_event('%s')", u1.ID))
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, nil))
	code := runFold(t.Context(), store.New(f.ingest), config.ModeOn, false, []string{"-all"}, &out, log)
	// The unused account can sort ahead of the failing one.
	position := 1
	if higher(u1.ID, f.user.ID) == u1.ID {
		position = 2
	}
	if code != 1 || !strings.Contains(out.String(), fmt.Sprintf("n=%d of=3", position)) ||
		!strings.Contains(out.String(), "reason=P0001") ||
		!strings.HasSuffix(out.String(), "folded 1 workouts in 1 groups on 1 days of 1 of 3 accounts, 0 ambiguous groups left intact, 1 skipped without consent, 0 skipped deleted, 1 failed\n") {
		t.Errorf("failed account was not reported by position and counts (exit %d)", code)
	}
	for _, u := range []model.User{u1, u2} {
		if strings.Contains(out.String(), u.ID.String()) {
			t.Error("a fold failure leaked an account id")
		}
	}
	for _, c := range []struct {
		u       model.User
		removed int
	}{{u1, 0}, {u2, 1}} {
		f.ratedOn(c.u, at, 2-c.removed)
		if f.count(`SELECT count(*) FROM workout_folds WHERE user_id=$1`, c.u.ID) != c.removed ||
			f.count(`SELECT count(*) FROM outbox WHERE user_id=$1`, c.u.ID) != c.removed ||
			len(f.pendingDays(c.u)) != 2*c.removed {
			t.Errorf("fold and its side effects did not commit or roll back together (expected %d removed)", c.removed)
		}
	}
}

func TestFoldErrorReason(t *testing.T) {
	message := "failed for " + uuid.NewString()
	for _, c := range []struct {
		err  error
		want string
	}{
		{store.ErrHealthKitConsentChanged, "consent"},
		{context.Canceled, "canceled"},
		{context.DeadlineExceeded, "timeout"},
		{&pgconn.PgError{Code: "P0001", Message: message}, "P0001"},
		{errors.New(message), "other"},
	} {
		if got := foldErrorReason(fmt.Errorf("fold: %w", c.err)); got != c.want {
			t.Errorf("fold reason classified incorrectly, want %s", c.want)
		}
	}
}

func TestSyncReplacementRejectsStaleDeletedWorkout(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	other, otherHandler := f.fresh()
	at := base()
	a, b, unseen, session := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	old, replacement := recWorkout(a, at, "fixture"), recWorkout(b, at, "fixture")
	f.put(h, old)
	sessionAt := at.Add(3 * time.Hour)
	f.legacy(u, session, "strength", model.SessionSource, sessionAt, sessionAt.Add(time.Hour), at)

	page := part{workouts: []map[string]any{replacement}, deleted: []map[string]any{
		del("workout", a), del("workout", unseen), del("workout", unseen), del("workout", session),
	}}
	out := f.putPage(h, page)
	wantCounts(t, "replacement", out.Deleted, delCounts{Workouts: 1})
	wantCounts(t, "unknown deletions", out.unknownIDs(), delCounts{Workouts: 2})
	if n := f.count(`SELECT count(*) FROM workout_deletions WHERE user_id=$1`, u.ID); n != 2 {
		t.Fatalf("got %d markers, want the old id and the distinct unseen id", n)
	}
	stale := f.put(h, old, recWorkout(unseen, at, "fixture"))
	if stale.Accepted.Workouts != 0 || stale.Ignored.Workouts.Duplicate != 2 || len(stale.Days) != 0 {
		t.Fatalf("stale upload: accepted=%d, duplicate=%d, days=%d", stale.Accepted.Workouts, stale.Ignored.Workouts.Duplicate, len(stale.Days))
	}
	replay := f.putPage(h, page)
	wantCounts(t, "replay accepted", replay.Accepted, delCounts{})
	wantCounts(t, "replay deleted", replay.Deleted, delCounts{})
	wantCounts(t, "replay unknown", replay.unknownIDs(), delCounts{Workouts: 3})
	f.wantStored(u, "only the replacement and the unrelated Train workout remain", b, session)
	apiPool, _ := foldRolePool(t, f.pool, "ryft_api")
	api := store.New(apiPool)
	listed, err := api.VisibleWorkoutsBetween(t.Context(), u.ID, at, at.Add(time.Hour))
	if err != nil || len(listed) != 1 || listed[0].ID != b {
		t.Fatalf("the replacement should be the only workout in its window: %d rows, %v", len(listed), err)
	}
	f.put(otherHandler, old)
	f.wantStored(other, "another account can upload the same id", a)
}

func (f *foldEnv) putPage(h http.Handler, p part) delOut {
	f.t.Helper()
	res, out := send(h, p.body())
	if res.Code != http.StatusOK {
		f.t.Fatalf("sync returned %d, want 200", res.Code)
	}
	return out
}

func (f *foldEnv) waitForFoldTestLock(ctx context.Context, class uint32, user uuid.UUID) {
	f.t.Helper()
	for {
		var waiting bool
		err := f.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks WHERE locktype='advisory'
			AND classid::bigint=$1 AND objid::bigint=(hashtext($2::text)::bigint & 4294967295) AND NOT granted)`, class, user).Scan(&waiting)
		if err != nil {
			f.t.Fatalf("waiting for advisory lock %d: %v", class, err)
		}
		if waiting {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestBackfillWaitsForSyncUploadAndDeletion(t *testing.T) {
	f := newFoldEnv(t)
	u, h := f.fresh()
	at := base()
	a, b := uuid.New(), uuid.New()
	f.legacy(u, a, "running", "fixture", at, at.Add(time.Hour), at)
	f.exec(`CREATE FUNCTION hold_sync_workout() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			PERFORM pg_advisory_xact_lock(7419216, hashtext(NEW.user_id::text));
			RETURN NEW;
		END $$`)
	f.exec(`CREATE TRIGGER hold_sync_workout AFTER INSERT ON workouts FOR EACH ROW EXECUTE FUNCTION hold_sync_workout()`)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	block, err := f.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer block.Rollback(context.Background())
	if _, err := block.Exec(ctx, `SELECT pg_advisory_xact_lock(7419216, hashtext($1::text))`, u.ID); err != nil {
		t.Fatal(err)
	}
	synced := make(chan int, 1)
	go func() {
		res, _ := send(h, (part{workouts: []map[string]any{recWorkout(b, at, "fixture")}, deleted: []map[string]any{del("workout", b)}}).body())
		synced <- res.Code
	}()
	f.waitForFoldTestLock(ctx, 7419216, u.ID) // B has been inserted while sync holds the apply lock.
	folded := make(chan error, 1)
	go func() {
		_, err := store.New(f.ingest).FoldWorkouts(ctx, u.ID, false, false, nil)
		folded <- err
	}()
	f.waitForFoldTestLock(ctx, 7419005, u.ID)
	if err := block.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case code := <-synced:
		if code != http.StatusOK {
			t.Fatalf("sync status %d, want 200", code)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := <-folded; err != nil {
		t.Fatal(err)
	}
	f.wantStored(u, "backfill never sees the transient upload", a)
	if f.count(`SELECT count(*) FROM workout_folds WHERE user_id=$1 AND id=$2`, u.ID, a) != 0 ||
		f.count(`SELECT count(*) FROM workout_deletions WHERE user_id=$1 AND id=$2`, u.ID, b) != 1 {
		t.Fatal("wanted only an explicit deletion marker for B")
	}
	update := recWorkout(a, at, "fixture")
	update["distance_m"] = 1000
	if out := f.put(h, update); out.Accepted.Workouts != 1 {
		t.Fatal("later upload of A should update it normally")
	}
	f.wantStored(u, "the later upload still leaves A live", a)
}

func TestBackfillRatingFollowsSessionToVisiblePrimary(t *testing.T) {
	f := newFoldEnv(t)
	u, _ := f.fresh()
	at := base()
	a, b, c, session := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	f.legacy(u, a, "other", "fixture-a", at, at.Add(time.Hour), at)
	f.legacy(u, b, "other", "fixture-a", at, at.Add(time.Hour), at.Add(time.Minute))
	// The sources have equal own-source HR rank. C wins D147 on its specific activity.
	// Seed A's previous attachment as if its source relabelled it after scoring.
	f.legacy(u, c, "strength", "fixture-c", at, at.Add(59*time.Minute), at)
	f.exec(`INSERT INTO sessions (user_id,id,started_at,ended_at,status,workout_id) VALUES ($1,$2,$3,$4,'completed',$5)`,
		u.ID, session, at, at.Add(time.Hour), a)
	f.exec(`UPDATE workouts SET session_id=$3, muscular_load=40 WHERE user_id=$1 AND id=$2`, u.ID, a, session)
	f.exec(`INSERT INTO workout_ratings (user_id, workout_id, session_rpe) VALUES ($1,$2,7)`, u.ID, a)
	if _, err := store.New(f.ingest).FoldWorkouts(t.Context(), u.ID, false, false, nil); err != nil {
		t.Fatal(err)
	}
	f.wantStored(u, "backfill folds A into B", b, c)
	if f.count(`SELECT count(*) FROM workout_ratings WHERE user_id=$1 AND workout_id=$2 AND session_rpe=7`, u.ID, b) != 1 {
		t.Fatal("the fold should move the rating to B")
	}
	f.score(f.scoringEngine(), u, at)
	if f.count(`SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2 AND duplicate_of=$3 AND session_id IS NULL`, u.ID, b, c) != 1 ||
		f.count(`SELECT count(*) FROM workouts WHERE user_id=$1 AND id=$2 AND duplicate_of IS NULL AND session_id=$3`, u.ID, c, session) != 1 ||
		f.count(`SELECT count(*) FROM sessions WHERE user_id=$1 AND id=$2 AND workout_id=$3`, u.ID, session, c) != 1 ||
		f.count(`SELECT count(*) FROM workout_ratings WHERE user_id=$1 AND workout_id=$2 AND session_rpe=7`, u.ID, c) != 1 ||
		f.count(`SELECT count(*) FROM workout_ratings WHERE user_id=$1 AND workout_id=$2`, u.ID, b) != 0 {
		t.Fatal("the session and its rating should follow the visible primary C")
	}
}

func TestBackfillRatingFollowsVisiblePrimaryWithoutSession(t *testing.T) {
	f := newFoldEnv(t)
	engine := f.scoringEngine()
	api, _ := foldRolePool(t, f.pool, "ryft_api")
	read := store.New(api)
	for _, tc := range []struct {
		name         string
		primaryRated bool
	}{
		{name: "unrated_primary"},
		{name: "rated_primary", primaryRated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := f.with(t)
			u, h := f.fresh()
			at := base()
			a, b, c := uuid.New(), uuid.New(), uuid.New()
			f.legacy(u, a, "other", "synthetic-a", at, at.Add(time.Hour), at)
			f.legacy(u, b, "other", "synthetic-a", at, at.Add(time.Hour), at.Add(time.Minute))
			if _, err := read.PutWorkoutRating(t.Context(), u.ID, nil, a, 7); err != nil {
				t.Fatal(err)
			}
			if _, err := store.New(f.ingest).FoldWorkouts(t.Context(), u.ID, false, false, nil); err != nil {
				t.Fatal(err)
			}
			f.wantStored(u, "backfill folds A into B", b)
			if f.count(`SELECT count(*) FROM workout_ratings WHERE user_id=$1 AND workout_id=$2 AND session_rpe=7`, u.ID, b) != 1 {
				t.Fatal("the fold should move the rating to B")
			}

			// C arrives after the fold and wins with its specific activity.
			f.put(h, wk(c, "running", "synthetic-c", at, at.Add(time.Hour)))
			want := 7.0
			var survivorRatings int
			if tc.primaryRated {
				want, survivorRatings = 4, 1
				if _, err := read.PutWorkoutRating(t.Context(), u.ID, nil, c, want); err != nil {
					t.Fatal(err)
				}
			}
			f.score(engine, u, at)
			start := at.Truncate(24 * time.Hour)
			visible, err := read.RatedWorkoutsBetween(t.Context(), u.ID, start, start.Add(24*time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if len(visible) != 1 || visible[0].ID != c || visible[0].SessionRPE == nil || *visible[0].SessionRPE != want {
				t.Fatal("the workout list should show only C with its expected rating")
			}
			if f.count(`SELECT count(*) FROM workout_ratings WHERE user_id=$1 AND workout_id=$2 AND session_rpe=7`, u.ID, b) != survivorRatings ||
				f.count(`SELECT count(*) FROM workout_ratings WHERE user_id=$1`, u.ID) != 1+survivorRatings {
				t.Fatal("unexpected ratings after rescoring")
			}
		})
	}
}

func TestBackfillSkipsDeletedAccounts(t *testing.T) {
	f := newFoldEnv(t)
	u, _ := f.fresh()
	f.grant(u)
	at := base()
	a, b := uuid.New(), uuid.New()
	f.legacy(u, a, "running", "fixture", at, at.Add(time.Hour), at)
	f.legacy(u, b, "running", "fixture", at, at.Add(time.Hour), at.Add(time.Minute))
	f.exec(`INSERT INTO deleted_users (id) VALUES ($1)`, u.ID)
	for _, args := range [][]string{{"-all"}, {"-dry-run"}, {"-user", u.ID.String()}, {"-user", u.ID.String(), "-dry-run"}} {
		var out bytes.Buffer
		if code := runFold(t.Context(), store.New(f.ingest), config.ModeOn, false, args, &out, slog.New(slog.DiscardHandler)); code != 0 ||
			!strings.Contains(out.String(), "0 workouts in 0 groups") || !strings.HasSuffix(out.String(), "1 skipped deleted, 0 failed\n") {
			t.Fatalf("backfill exit %d, summary %q", code, &out)
		}
	}
	f.wantStored(u, "restored workouts are left for account erasure", a, b)
	for _, table := range []string{"workout_folds", "score_queue", "outbox"} {
		if f.count(`SELECT count(*) FROM `+table+` WHERE user_id=$1`, u.ID) != 0 {
			t.Fatalf("a skipped account wrote to %s", table)
		}
	}
}

func TestBackfillRechecksTombstoneAfterEnumeration(t *testing.T) {
	for _, mode := range []string{"-all", "-dry-run"} {
		t.Run(mode, func(t *testing.T) {
			f := newFoldEnv(t)
			u, _ := f.fresh()
			f.grant(u)
			at := base()
			a, b := uuid.New(), uuid.New()
			f.legacy(u, a, "running", "fixture", at, at.Add(time.Hour), at)
			f.legacy(u, b, "running", "fixture", at, at.Add(time.Hour), at.Add(time.Minute))
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			tx, err := f.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer tx.Rollback(context.Background())
			if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`, u.ID); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			done := make(chan int, 1)
			go func() {
				done <- runFold(ctx, store.New(f.ingest), config.ModeOn, false, []string{mode}, &out, slog.New(slog.DiscardHandler))
			}()
			f.waitForFoldTestLock(ctx, 7419005, u.ID)
			if _, err := tx.Exec(ctx, `INSERT INTO deleted_users (id) VALUES ($1)`, u.ID); err != nil {
				t.Fatal(err)
			}
			if err := tx.Commit(ctx); err != nil {
				t.Fatal(err)
			}
			if code := <-done; code != 0 || !strings.Contains(out.String(), "0 workouts in 0 groups") ||
				!strings.HasSuffix(out.String(), "1 skipped deleted, 0 failed\n") {
				t.Fatalf("backfill exit %d, summary %q", code, &out)
			}
			f.wantStored(u, "the locked recheck left the workouts untouched", a, b)
			for _, table := range []string{"workout_folds", "score_queue", "outbox"} {
				if f.count(`SELECT count(*) FROM `+table+` WHERE user_id=$1`, u.ID) != 0 {
					t.Fatalf("a skipped account wrote to %s", table)
				}
			}
		})
	}
}

func TestSyncAndBackfillKeepAmbiguousWorkoutGroups(t *testing.T) {
	f := newFoldEnv(t)
	at := base()
	for _, tc := range []struct {
		name      string
		intervals [][2]time.Duration
		distances []float64
	}{
		{"different distances", [][2]time.Duration{{0, 8 * time.Minute}, {0, 8 * time.Minute}}, []float64{1000, 1100}},
		{"different ends", [][2]time.Duration{{0, 8 * time.Minute}, {0, 8*time.Minute + 2*time.Second}}, []float64{1000, 1000}},
		{"eight and ten minutes", [][2]time.Duration{{0, 8 * time.Minute}, {0, 10 * time.Minute}}, nil},
		{"bridge between adjacent workouts", [][2]time.Duration{{0, time.Minute}, {time.Minute, 2 * time.Minute}, {30 * time.Second, 90 * time.Second}}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := f.with(t)
			u, h := f.fresh()
			f.grant(u)
			var ids []uuid.UUID
			var records []map[string]any
			for i, span := range tc.intervals {
				id := uuid.New()
				ids = append(ids, id)
				w := wk(id, "running", "fixture", at.Add(span[0]), at.Add(span[1]))
				if tc.distances != nil {
					w["distance_m"] = tc.distances[i]
				}
				records = append(records, w)
			}
			labels := map[string]string{"reason": "ambiguous"}
			gotBefore := counter(t, "ryft_workouts_fold_skipped_total", labels)
			f.put(h, records...)
			f.wantStored(u, "sync keeps every candidate", ids...)
			if got := counter(t, "ryft_workouts_fold_skipped_total", labels) - gotBefore; got != 1 {
				t.Fatalf("sync counted %v ambiguous groups, want 1", got)
			}
			for _, dry := range []bool{true, false} {
				args := []string{"-user", u.ID.String()}
				if dry {
					args = append(args, "-dry-run")
				}
				var out bytes.Buffer
				if code := runFold(t.Context(), store.New(f.ingest), config.ModeOn, false, args, &out, slog.New(slog.DiscardHandler)); code != 0 ||
					!strings.Contains(out.String(), "0 workouts in 0 groups") ||
					!strings.Contains(out.String(), "1 ambiguous groups left intact") {
					t.Fatalf("backfill exit %d, summary %q", code, &out)
				}
				f.wantStored(u, "backfill keeps every candidate", ids...)
				if f.count(`SELECT count(*) FROM workout_folds WHERE user_id=$1`, u.ID) != 0 {
					t.Fatal("an ambiguous group recorded a fold")
				}
			}
		})
	}
}
