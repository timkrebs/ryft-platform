package store

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

// The automatic erasure of an account's health data after a withdrawal (erase_job.go, D442). The Postgres-backed tests
// need RYFT_TEST_POSTGRES_URL like the other store tests.

// jobPolicy is the first privacy policy version that says a withdrawal erases the health data.
const jobPolicy = "2026-12-22"

// policyStore is a store as the api serves under a policy version, on the role that serves the routes: a missing grant
// on the new columns fails here.
func policyStore(t *testing.T, pool *pgxpool.Pool, version string) *Store {
	t.Helper()
	s := New(dupRolePool(t, pool, "ryft_api"))
	s.PrivacyPolicyVersion = version
	return s
}

// jobAccount is an account with a consent, one sample and one scored day: enough for the erasure to have something
// to do, and for a failing test trigger on daily_scores to have a row to fire on.
func jobAccount(t *testing.T, root *Store, pool *pgxpool.Pool) uuid.UUID {
	t.Helper()
	ctx := context.Background()
	id := newAccount(t, root)
	if _, err := root.UpsertSamples(ctx, id, []model.Sample{sample(time.Now().UTC().Truncate(time.Second))}); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO daily_scores (user_id, day, resting_kcal) VALUES ($1, current_date, 1400)`, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func samplesOf(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) int {
	t.Helper()
	return count(t, pool, `SELECT count(*) FROM samples WHERE user_id=$1`, id)
}

// jobMarks counts the account's consent rows that carry each mark of the job.
func jobMarks(t *testing.T, pool *pgxpool.Pool, id uuid.UUID) (due, done, tried int) {
	t.Helper()
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FILTER (WHERE erase_due_at IS NOT NULL),
		count(*) FILTER (WHERE erased_at IS NOT NULL), count(*) FILTER (WHERE erase_attempted_at IS NOT NULL)
		FROM consents WHERE user_id=$1`, id).Scan(&due, &done, &tried); err != nil {
		t.Fatal(err)
	}
	return due, done, tried
}

// failErasure makes the erasure of one account fail when it reaches the scored days: a trigger of the test database
// that raises. Everything the erasure did before is then rolled back with it. The returned function removes it.
func failErasure(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) (release func()) {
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

// A withdrawal makes a job only under a serving policy that says so, and only for the rows it revokes: a repeated one
// makes none, and a withdrawal from before is never given one afterwards (no backfill).
func TestWithdrawalMakesAJobOnlyUnderAPolicyThatErases(t *testing.T) {
	root, pool := testStore(t)
	ctx := context.Background()
	for _, tc := range []struct {
		version string
		job     bool
	}{{"", false}, {"2026-12-17", false}, {jobPolicy, true}, {"2027-01-12", true}} {
		t.Run("policy "+tc.version, func(t *testing.T) {
			s := New(pool)
			s.PrivacyPolicyVersion = tc.version
			id := jobAccount(t, root, pool)
			if err := s.RevokeConsent(ctx, id); err != nil {
				t.Fatal(err)
			}
			due, done, tried := jobMarks(t, pool, id)
			if (due > 0) != tc.job || done != 0 || tried != 0 {
				t.Fatalf("marks after the withdrawal: due %d, done %d, tried %d, want a job: %v", due, done, tried, tc.job)
			}
			var first *time.Time
			if err := pool.QueryRow(ctx, `SELECT min(erase_due_at) FROM consents WHERE user_id=$1`, id).Scan(&first); err != nil {
				t.Fatal(err)
			}
			// A repeated withdrawal revokes nothing, so it moves nothing.
			if err := s.RevokeConsent(ctx, id); err != nil {
				t.Fatal(err)
			}
			var again *time.Time
			if err := pool.QueryRow(ctx, `SELECT min(erase_due_at) FROM consents WHERE user_id=$1`, id).Scan(&again); err != nil {
				t.Fatal(err)
			}
			if (first == nil) != (again == nil) || (first != nil && !first.Equal(*again)) {
				t.Errorf("a repeated withdrawal moved the due time: %v then %v", first, again)
			}
			// What the withdrawal erased before is all it erases without a job; with one, the run does the rest.
			_, ran, err := s.RunDueHealthErasure(ctx, id, erasureRules)
			if err != nil || ran != tc.job {
				t.Fatalf("run: ran %v err %v, want ran %v", ran, err, tc.job)
			}
			if got, want := samplesOf(t, pool, id), map[bool]int{false: 1, true: 0}[tc.job]; got != want {
				t.Errorf("samples left: %d, want %d", got, want)
			}
		})
	}
	t.Run("no backfill", func(t *testing.T) {
		old, current := New(pool), New(pool)
		old.PrivacyPolicyVersion, current.PrivacyPolicyVersion = "2026-12-17", jobPolicy
		id := jobAccount(t, root, pool)
		if err := old.RevokeConsent(ctx, id); err != nil {
			t.Fatal(err)
		}
		if err := current.RevokeConsent(ctx, id); err != nil { // nothing left to revoke
			t.Fatal(err)
		}
		if due, _, _ := jobMarks(t, pool, id); due != 0 {
			t.Fatalf("a withdrawal from before the policy got a job: %d", due)
		}
		if _, ran, err := current.RunDueHealthErasure(ctx, id, erasureRules); err != nil || ran || samplesOf(t, pool, id) != 1 {
			t.Fatalf("run: ran %v err %v, samples %d: a withdrawal from before must erase nothing by itself", ran, err, samplesOf(t, pool, id))
		}
	})
}

// The withdrawal's job erases the whole list of the operator's erasure, once: the data is gone, the job is marked done,
// the other account is untouched, a second run and a repeated withdrawal erase nothing, and what a later grant lets the
// account write is not touched by a later run.
func TestRunDueHealthErasureErasesOnce(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	a, b := uuid.New(), uuid.New()
	ids := seedErasable(t, root, pool, a)
	seedErasable(t, root, pool, b)
	if err := api.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	due, done, tried := jobMarks(t, pool, a)
	if due == 0 || done != 0 || tried != 0 {
		t.Fatalf("marks after the withdrawal: due %d, done %d, tried %d", due, done, tried)
	}
	before := healthRows(t, pool, a)
	if strings.Trim(before, "0 ") == "" {
		t.Fatal("the fixture holds no health data to erase")
	}
	otherRows, otherKept := healthRows(t, pool, b), kept(t, pool, b)
	keptBefore := kept(t, pool, a)
	rev := count(t, pool, `SELECT consent_rev FROM users WHERE id=$1`, a)

	got, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules)
	if err != nil || !ran {
		t.Fatalf("run: ran %v err %v", ran, err)
	}
	if got["samples"] == 0 || got["imported_sessions"] != 2 || got["profile"] != 1 {
		t.Errorf("counts: %v", got)
	}
	if rows := healthRows(t, pool, a); strings.Trim(rows, "0 ") != "" {
		t.Errorf("rows of the erased account are left: %s", rows)
	}
	if k := kept(t, pool, a); k != keptBefore {
		t.Errorf("the erasure changed what stays:\n%s\nwas\n%s", k, keptBefore)
	}
	// Imported training and the body weight in it are gone; the logged sessions stay.
	if n := count(t, pool, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin='import'`, a); n != 0 {
		t.Errorf("imported sessions left: %d", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM sessions WHERE user_id=$1 AND id IN ($2,$3,$4) AND bodyweight_kg IS NULL`, a,
		ids.logged, ids.loggedWeighted, ids.loggedFlipped); n != 3 {
		t.Errorf("logged sessions that stayed without a body weight: %d, want 3", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id=$1 AND weight_manual_kg IS NULL AND sex IS NULL`, a); n != 1 {
		t.Error("the body weight and the sex are still on the account")
	}
	if n := count(t, pool, `SELECT consent_rev FROM users WHERE id=$1`, a); n != rev {
		t.Errorf("the erasure moved consent_rev %d to %d: a grant read before it would be refused", rev, n)
	}
	due2, done2, _ := jobMarks(t, pool, a)
	if done2 != due2 || due2 != due {
		t.Errorf("job marks after the run: due %d, done %d, want every due row done (%d)", due2, done2, due)
	}
	if rows, k := healthRows(t, pool, b), kept(t, pool, b); rows != otherRows || k != otherKept {
		t.Error("the other account changed")
	}

	// A second run, and the same withdrawal again, erase nothing.
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err != nil || ran {
		t.Fatalf("second run: ran %v err %v", ran, err)
	}
	if err := api.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err != nil || ran {
		t.Fatalf("run after a repeated withdrawal: ran %v err %v", ran, err)
	}
	// Data written after a new grant survives every later run.
	if err := api.GrantConsent(ctx, a, jobPolicy, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := root.UpsertSamples(ctx, a, []model.Sample{sample(time.Now().UTC().Truncate(time.Second))}); err != nil { // ingest's write, not the api's
		t.Fatal(err)
	}
	for range 2 {
		if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err != nil || ran {
			t.Fatalf("run after a new grant: ran %v err %v", ran, err)
		}
	}
	if n := samplesOf(t, pool, a); n != 1 {
		t.Errorf("samples after a grant and two runs: %d, want the one written after the grant", n)
	}
	if list, err := api.DueHealthErasures(ctx, 10); err != nil || len(list) != 0 {
		t.Errorf("accounts still listed as due: %v %v", list, err)
	}
}

// Two runners at once, or the withdrawal's run and the tick's: the second finds the first one's mark under the locks and
// does nothing, so the account is erased exactly once.
func TestRunDueHealthErasureRunsOnceUnderConcurrency(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	id := jobAccount(t, root, pool)
	if err := api.RevokeConsent(ctx, id); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var ranCount atomic.Int32
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, ran, err := api.RunDueHealthErasure(ctx, id, erasureRules)
			if err != nil {
				t.Error(err)
				return
			}
			if ran {
				ranCount.Add(1)
			}
		}()
	}
	wg.Wait()
	if n := ranCount.Load(); n != 1 {
		t.Fatalf("%d of 4 concurrent runners erased, want exactly 1", n)
	}
	if n := samplesOf(t, pool, id); n != 0 {
		t.Errorf("samples left: %d", n)
	}
}

// A failure anywhere rolls the whole erasure back and leaves the job pending: nothing is half done, the withdrawal
// stands, the failed try is recorded, and the next run finishes it.
func TestAFailedErasureIsNeverHalfDoneAndIsRetried(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	a := uuid.New()
	seedErasable(t, root, pool, a)
	if err := api.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	rows, keptBefore := healthRows(t, pool, a), kept(t, pool, a)
	due, _, _ := jobMarks(t, pool, a)

	// The hook runs after every row of the account is erased and before the job is marked: the worst moment.
	afterHealthErasureRows = func() error { return errors.New("injected failure") }
	t.Cleanup(func() { afterHealthErasureRows = nil })
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err == nil || ran {
		t.Fatalf("run with a failure: ran %v err %v", ran, err)
	}
	if got := healthRows(t, pool, a); got != rows {
		t.Errorf("a failed erasure changed rows:\n%s\nwas\n%s", got, rows)
	}
	if got := kept(t, pool, a); got != keptBefore {
		t.Error("a failed erasure changed what stays")
	}
	d, done, tried := jobMarks(t, pool, a)
	if d != due || done != 0 || tried != due {
		t.Errorf("marks after the failure: due %d, done %d, tried %d, want %d pending and tried", d, done, tried, due)
	}
	if n := count(t, pool, `SELECT count(*) FROM consents WHERE user_id=$1 AND revoked_at IS NULL`, a); n != 0 {
		t.Error("the withdrawal did not stand")
	}
	if list, err := api.DueHealthErasures(ctx, 10); err != nil || len(list) != 1 || list[0].User != a {
		t.Fatalf("due after the failure: %v %v", list, err)
	}

	// Cleared, the next run (the tick's) finishes it.
	afterHealthErasureRows = nil
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err != nil || !ran {
		t.Fatalf("retry: ran %v err %v", ran, err)
	}
	if got := healthRows(t, pool, a); strings.Trim(got, "0 ") != "" {
		t.Errorf("rows left after the retry: %s", got)
	}
	if _, done, _ := jobMarks(t, pool, a); done != due {
		t.Errorf("done marks after the retry: %d, want %d", done, due)
	}
}

// One account that cannot be erased does not hold the others up: the list puts the one that was tried last and failed
// behind accounts that were never tried, and each account runs on its own.
func TestOneFailingAccountDoesNotBlockAnother(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	a, b := jobAccount(t, root, pool), jobAccount(t, root, pool)
	for _, id := range []uuid.UUID{a, b} {
		if err := api.RevokeConsent(ctx, id); err != nil {
			t.Fatal(err)
		}
	}
	release := failErasure(t, pool, a)
	list, err := api.DueHealthErasures(ctx, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("due: %v %v", list, err)
	}
	errs := map[uuid.UUID]error{}
	for _, d := range list {
		_, _, errs[d.User] = api.RunDueHealthErasure(ctx, d.User, erasureRules)
	}
	if errs[a] == nil || errs[b] != nil {
		t.Fatalf("errors: a %v, b %v, want a failing and b erased", errs[a], errs[b])
	}
	if samplesOf(t, pool, a) != 1 || samplesOf(t, pool, b) != 0 {
		t.Errorf("samples: a %d (kept), b %d (erased)", samplesOf(t, pool, a), samplesOf(t, pool, b))
	}
	// A new withdrawal after a's failed try goes first; a, tried and failed, goes last; the limit bounds the batch.
	c := jobAccount(t, root, pool)
	if err := api.RevokeConsent(ctx, c); err != nil {
		t.Fatal(err)
	}
	list, err = api.DueHealthErasures(ctx, 10)
	if err != nil || len(list) != 2 || list[0].User != c || list[1].User != a {
		t.Fatalf("due order: %v %v, want c then a", list, err)
	}
	if one, err := api.DueHealthErasures(ctx, 1); err != nil || len(one) != 1 || one[0].User != c {
		t.Fatalf("due with a limit of 1: %v %v", one, err)
	}
	// The backlog the tick reports: two accounts wait, none is overdue; then c is older than a day.
	bl, err := api.HealthErasureBacklog(ctx, 24*time.Hour)
	if err != nil || bl.Pending != 2 || bl.Overdue != 0 || bl.OldestDue == nil {
		t.Fatalf("backlog: %+v %v", bl, err)
	}
	if _, err := pool.Exec(ctx, `UPDATE consents SET erase_due_at = now() - interval '25 hours' WHERE user_id=$1`, c); err != nil {
		t.Fatal(err)
	}
	if bl, err = api.HealthErasureBacklog(ctx, 24*time.Hour); err != nil || bl.Pending != 2 || bl.Overdue != 1 || time.Since(*bl.OldestDue) < 25*time.Hour {
		t.Fatalf("backlog with an old job: %+v %v", bl, err)
	}
	release()
	for _, id := range []uuid.UUID{a, c} {
		if _, ran, err := api.RunDueHealthErasure(ctx, id, erasureRules); err != nil || !ran {
			t.Fatalf("run for %s after the failure was cleared: ran %v err %v", id.String()[:8], ran, err)
		}
	}
	if bl, err = api.HealthErasureBacklog(ctx, 24*time.Hour); err != nil || bl.Pending != 0 || bl.OldestDue != nil {
		t.Fatalf("backlog when all ran: %+v %v", bl, err)
	}
}

// A grant never brings erased data back: while the job is pending it records nothing, whatever the request read, and
// once the erasure ran the same request, with the same consent revision, is granted. The erasure does not move the
// revision.
func TestAGrantWhileTheErasureIsPendingRecordsNothing(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	a := jobAccount(t, root, pool)
	if err := api.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	rev := int64(count(t, pool, `SELECT consent_rev FROM users WHERE id=$1`, a)) // what the request read after the withdrawal
	rows := count(t, pool, `SELECT count(*) FROM consents WHERE user_id=$1`, a)
	release := failErasure(t, pool, a)

	for range 2 { // refused before any try, and after a failed one
		if err := api.GrantConsentSeen(ctx, a, jobPolicy, nil, rev); !errors.Is(err, ErrErasurePending) {
			t.Fatalf("a grant with a pending erasure: %v, want ErrErasurePending", err)
		}
		if n := count(t, pool, `SELECT count(*) FROM consents WHERE user_id=$1`, a); n != rows {
			t.Fatalf("a refused grant recorded a consent: %d rows, was %d", n, rows)
		}
		if cur, err := currentConsent(ctx, api.pool, a); err != nil || cur != nil {
			t.Fatalf("current consent after a refused grant: %v %v", cur, err)
		}
		if _, _, err := api.RunDueHealthErasure(ctx, a, erasureRules); err == nil {
			t.Fatal("the erasure should fail while the trigger is in place")
		}
	}
	if n := samplesOf(t, pool, a); n != 1 {
		t.Fatalf("a failed erasure removed the sample: %d", n)
	}

	release()
	// The handler's order: the erasure, then the same grant again.
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err != nil || !ran {
		t.Fatalf("the erasure: ran %v err %v", ran, err)
	}
	if err := api.GrantConsentSeen(ctx, a, jobPolicy, nil, rev); err != nil {
		t.Fatalf("the grant after the erasure: %v (the erasure must not move consent_rev)", err)
	}
	if cur, err := currentConsent(ctx, api.pool, a); err != nil || cur == nil || cur.PolicyVersion != jobPolicy {
		t.Fatalf("current consent: %v %v", cur, err)
	}
	if samplesOf(t, pool, a) != 0 || count(t, pool, `SELECT count(*) FROM daily_scores WHERE user_id=$1`, a) != 0 {
		t.Error("old data is there after the re-grant")
	}
}

// A job and a current consent together can only come from operator SQL. The erasure refuses it and erases nothing, and a
// grant of another version is refused as well.
func TestAPendingJobNextToACurrentConsentIsRefused(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	a := jobAccount(t, root, pool)
	if err := api.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO consents (user_id, kind, policy_version, granted_at) VALUES ($1, 'health_processing', $2, now())`, a, jobPolicy); err != nil {
		t.Fatal(err)
	}
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); !errors.Is(err, ErrConsentActive) || ran {
		t.Fatalf("run next to a current consent: ran %v err %v, want ErrConsentActive", ran, err)
	}
	if n := samplesOf(t, pool, a); n != 1 {
		t.Errorf("a refused run erased the sample: %d", n)
	}
	if _, _, tried := jobMarks(t, pool, a); tried == 0 {
		t.Error("the refused run left no trace on the job")
	}
	if err := api.GrantConsent(ctx, a, "2026-12-23", nil); !errors.Is(err, ErrErasurePending) {
		t.Errorf("a grant of another version next to a pending job: %v", err)
	}
}

// The merge refuses while either account has a pending erasure, with force too (the store has no force) and in the
// dry run, and works once it ran.
func TestMergeRefusesWhileAnErasureIsPending(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	from, to := jobAccount(t, root, pool), jobAccount(t, root, pool)
	if err := api.RevokeConsent(ctx, from); err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		if _, err := root.MergeUsers(ctx, from, to, dry); !errors.Is(err, ErrMergeErasurePending) {
			t.Fatalf("merge of a pending source, dry run %v: %v", dry, err)
		}
		if _, err := root.MergeUsers(ctx, to, from, dry); !errors.Is(err, ErrMergeErasurePending) {
			t.Fatalf("merge into a pending account, dry run %v: %v", dry, err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id IN ($1, $2)`, from, to); n != 2 {
		t.Fatalf("a refused merge deleted an account: %d left", n)
	}
	if _, ran, err := api.RunDueHealthErasure(ctx, from, erasureRules); err != nil || !ran {
		t.Fatalf("run: ran %v err %v", ran, err)
	}
	if _, err := root.MergeUsers(ctx, from, to, true); err != nil {
		t.Fatalf("the dry run after the erasure: %v", err)
	}
}

// The operator's route also marks the job done, in its transaction; a dry run does not.
func TestOperatorErasureMarksTheJobDone(t *testing.T) {
	root, pool := testStore(t)
	api := policyStore(t, pool, jobPolicy)
	ctx := context.Background()
	a := jobAccount(t, root, pool)
	if err := api.RevokeConsent(ctx, a); err != nil {
		t.Fatal(err)
	}
	due, _, _ := jobMarks(t, pool, a)
	if _, err := api.EraseHealthData(ctx, a, erasureRules, true); err != nil {
		t.Fatal(err)
	}
	if _, done, _ := jobMarks(t, pool, a); done != 0 || samplesOf(t, pool, a) != 1 {
		t.Fatal("a dry run marked the job or erased")
	}
	if _, err := api.EraseHealthData(ctx, a, erasureRules, false); err != nil {
		t.Fatal(err)
	}
	if _, done, _ := jobMarks(t, pool, a); done != due {
		t.Errorf("done marks after the operator's erasure: %d, want %d", done, due)
	}
	if _, ran, err := api.RunDueHealthErasure(ctx, a, erasureRules); err != nil || ran {
		t.Errorf("the tick after the operator's erasure: ran %v err %v, want nothing to do", ran, err)
	}
}
