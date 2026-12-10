package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/model"
)

// D432 (F3): a successful pause of consent.grants means every grant admitted before it has committed. Each test
// holds a grant after it has both locks (afterConsentGrantsCheck), starts the writer of the flag in a goroutine
// and proves the writer waits for the grant. They need a throwaway Postgres (testStore) and skip without one.

const pauseTestPolicy = "2026-12-08"

// grantHold blocks the first grant that passes the pause check until release is called; later grants pass.
type grantHold struct {
	entered chan struct{}
	release func()
}

// holdNextGrant installs the hook. t.Cleanup releases the hold first, waits for the goroutines the test started
// (so no grant still runs against the hook) and only then removes the hook; the hold also lets go on its own
// after 30 s, so a failing test cannot hang.
func holdNextGrant(t *testing.T, running *sync.WaitGroup) *grantHold {
	t.Helper()
	released := make(chan struct{})
	var releaseOnce, enterOnce sync.Once
	h := &grantHold{entered: make(chan struct{}), release: func() { releaseOnce.Do(func() { close(released) }) }}
	afterConsentGrantsCheck = func() {
		first := false
		enterOnce.Do(func() { first = true })
		if !first {
			return
		}
		close(h.entered)
		select {
		case <-released:
		case <-time.After(30 * time.Second):
		}
	}
	t.Cleanup(func() {
		h.release()
		done := make(chan struct{})
		go func() { running.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(40 * time.Second):
		}
		afterConsentGrantsCheck = nil
	})
	return h
}

func waitFor[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

func pauseFlag(enabled bool) model.FeatureFlag {
	return model.FeatureFlag{Key: model.FlagConsentGrants, Enabled: enabled, RolloutPct: 100}
}

// grantPath is one of the two consent grants: it prepares a user and returns the grant and the check of its row.
type grantPath struct {
	name string
	// prepare makes a user able to grant (the grant is refused only by the pause) and returns the grant call.
	prepare  func(t *testing.T, st *Store) (user uuid.UUID, grant func(ctx context.Context) error)
	withdraw func(*Store, context.Context, uuid.UUID) error
	// recorded counts the user's recorded grants.
	recorded func(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) int
}

func pauseGrantPaths() []grantPath {
	return []grantPath{{
		name: "health grant (GrantConsentSeen)",
		prepare: func(t *testing.T, st *Store) (uuid.UUID, func(context.Context) error) {
			user := consentUser(t, st, false)
			rev := consentRevOf(t, st.pool, user)
			return user, func(ctx context.Context) error {
				return st.GrantConsentSeen(ctx, user, pauseTestPolicy, nil, rev)
			}
		},
		withdraw: (*Store).RevokeConsent,
		recorded: func(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) int {
			return unrevokedGrants(t, pool, user)
		},
	}, {
		name: "meal-photo grant (GrantMealPhotoAIConsent)",
		prepare: func(t *testing.T, st *Store) (uuid.UUID, func(context.Context) error) {
			ctx := context.Background()
			user := consentUser(t, st, true)
			if _, _, err := st.PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionRecognition, Enabled: true, AllowUserIDs: []uuid.UUID{user}}); err != nil {
				t.Fatal(err)
			}
			states, err := st.AIConsents(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			revision := states[model.AIPurposeMealPhoto].Revision
			return user, func(ctx context.Context) error {
				return st.GrantMealPhotoAIConsent(ctx, user, pauseTestPolicy, "test-app", revision)
			}
		},
		withdraw: func(st *Store, ctx context.Context, user uuid.UUID) error {
			return st.DeclineAIConsent(ctx, user, model.AIPurposeMealPhoto, pauseTestPolicy, "test-app")
		},
		recorded: func(t *testing.T, pool *pgxpool.Pool, user uuid.UUID) int {
			return count(t, pool, `SELECT count(*) FROM ai_consent_history WHERE user_id=$1 AND purpose=$2 AND choice='granted'`,
				user, model.AIPurposeMealPhoto)
		},
	}}
}

func TestQueuedConsentGrantAllowsWithdrawalAndDeletion(t *testing.T) {
	for _, path := range pauseGrantPaths() {
		t.Run(path.name, func(t *testing.T) {
			st, pool := testStore(t)
			a, grantA := path.prepare(t, st)
			b, grantB := path.prepare(t, st)
			// The meal-photo path needs both accounts in the audience at the same time.
			if _, _, err := st.PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagNutritionRecognition,
				Enabled: true, AllowUserIDs: []uuid.UUID{a, b}}); err != nil {
				t.Fatal(err)
			}
			// Deleting B must also be able to remove B from the pause flag's allow-list.
			flag := pauseFlag(true)
			flag.AllowUserIDs = []uuid.UUID{b}
			if _, _, err := st.PutFlag(t.Context(), flag); err != nil {
				t.Fatal(err)
			}

			// Finish before the hold's 30 s safety release, including on a lock-order regression.
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			var running sync.WaitGroup
			hold := holdNextGrant(t, &running)
			start := func(fn func(context.Context) error) <-chan error {
				done := make(chan error, 1)
				running.Go(func() { done <- fn(ctx) })
				return done
			}
			admitted := start(grantA)
			waitFor(t, hold.entered, "A to hold both grant locks")
			writer := start(func(ctx context.Context) error {
				_, _, err := st.PutFlag(ctx, pauseFlag(false))
				return err
			})
			waitForBlockedBackend(t, pool, "the pause", writer)
			queued := start(grantB)
			for {
				var waiters int
				err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE database =
					(SELECT oid FROM pg_database WHERE datname=current_database())
					AND locktype='advisory' AND classid=7419011 AND NOT granted`).Scan(&waiters)
				if err != nil {
					t.Fatalf("waiting for the pause and B's grant to queue: %v", err)
				}
				if waiters == 2 {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
			if err := path.withdraw(st, ctx, b); err != nil {
				t.Fatalf("withdraw B while A holds both locks: %v", err)
			}
			if err := st.DeleteUser(ctx, b); err != nil {
				t.Fatalf("delete B while A holds both locks: %v", err)
			}
			hold.release()
			if err := waitFor(t, admitted, "A to commit"); err != nil {
				t.Fatal(err)
			}
			if err := waitFor(t, writer, "the pause to commit"); err != nil {
				t.Fatal(err)
			}
			// B was deleted before the queued grant resumed. Whatever it returns, B must stay erased.
			err := waitFor(t, queued, "B's grant to finish")
			if count(t, pool, `SELECT count(*) FROM users WHERE id=$1`, b) != 0 || path.recorded(t, pool, b) != 0 {
				t.Fatalf("B has an account or grant after deletion (queued grant returned %v)", err)
			}
			if got := path.recorded(t, pool, a); got != 1 {
				t.Fatalf("A's recorded grants = %d, want 1", got)
			}
		})
	}
}

// raceWriter holds a grant after its check, runs write in a goroutine, proves it waits, releases the grant and
// returns the grant's and the writer's results once both finished.
func raceWriter(t *testing.T, pool *pgxpool.Pool, grant func(context.Context) error, write func(context.Context) error) (grantErr, writeErr error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	var running sync.WaitGroup
	hold := holdNextGrant(t, &running)

	grantDone, writeDone := make(chan error, 1), make(chan error, 1)
	running.Add(2)
	go func() { defer running.Done(); grantDone <- grant(ctx) }()
	select {
	case <-hold.entered:
	case err := <-grantDone:
		t.Fatalf("the grant finished before it reached its pause check: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the grant to pass its pause check")
	}
	go func() { defer running.Done(); writeDone <- write(ctx) }()

	waitForBlockedBackend(t, pool, "the writer of consent.grants", writeDone)
	select {
	case err := <-writeDone:
		t.Fatalf("the writer returned (%v) while a grant it must wait for was still open", err)
	case <-time.After(300 * time.Millisecond):
	}
	select {
	case err := <-grantDone:
		t.Fatalf("the held grant finished before its release: %v", err)
	default:
	}

	hold.release()
	grantErr = waitFor(t, grantDone, "the grant to finish")
	writeErr = waitFor(t, writeDone, "the writer to finish")
	return grantErr, writeErr
}

func TestConsentGrantsPauseWaitsForAdmittedGrant(t *testing.T) {
	for _, path := range pauseGrantPaths() {
		for _, existing := range []bool{false, true} {
			name := path.name + " first creation"
			if existing {
				name = path.name + " existing enabled row"
			}
			t.Run(name, func(t *testing.T) {
				st, pool := testStore(t)
				ctx := context.Background()
				user, grant := path.prepare(t, st)
				if existing {
					if _, created, err := st.PutFlag(ctx, pauseFlag(true)); err != nil || !created {
						t.Fatalf("seed the enabled row: created %v, err %v", created, err)
					}
				}
				before := path.recorded(t, pool, user)

				var put model.FeatureFlag
				var created bool
				grantErr, putErr := raceWriter(t, pool, grant, func(ctx context.Context) (err error) {
					put, created, err = st.PutFlag(ctx, pauseFlag(false))
					return err
				})
				if grantErr != nil {
					t.Fatalf("the admitted grant: %v", grantErr)
				}
				if putErr != nil {
					t.Fatalf("the pause: %v", putErr)
				}
				if put.Enabled || created == existing {
					t.Fatalf("pause answered enabled=%v created=%v, want enabled=false created=%v", put.Enabled, created, !existing)
				}
				// The pause returned, so the admitted grant is committed: its row is visible to a fresh connection.
				if got := path.recorded(t, pool, user); got != before+1 {
					t.Fatalf("recorded grants = %d, want %d: the pause returned before the admitted grant committed", got, before+1)
				}
				// A grant after the pause is refused and records nothing.
				if err := grant(ctx); !errors.Is(err, ErrConsentGrantsPaused) {
					t.Fatalf("grant after the pause: %v, want ErrConsentGrantsPaused", err)
				}
				if got := path.recorded(t, pool, user); got != before+1 {
					t.Fatalf("recorded grants after the refused grant = %d, want %d", got, before+1)
				}
			})
		}
	}
}

// DeleteFlag reopens grants and is ordered against the grants in flight the same way.
func TestConsentGrantsDeleteWaitsForAdmittedGrant(t *testing.T) {
	st, pool := testStore(t)
	ctx := context.Background()
	user, grant := pauseGrantPaths()[0].prepare(t, st)
	if _, _, err := st.PutFlag(ctx, pauseFlag(true)); err != nil {
		t.Fatal(err)
	}
	grantErr, deleteErr := raceWriter(t, pool, grant, func(ctx context.Context) error {
		return st.DeleteFlag(ctx, model.FlagConsentGrants)
	})
	if grantErr != nil || deleteErr != nil {
		t.Fatalf("grant %v, delete %v", grantErr, deleteErr)
	}
	if got := unrevokedGrants(t, pool, user); got != 1 {
		t.Fatalf("grants after the delete = %d, want 1", got)
	}
	if got := count(t, pool, `SELECT count(*) FROM feature_flags WHERE key=$1`, model.FlagConsentGrants); got != 0 {
		t.Fatalf("flag rows after the delete = %d, want 0", got)
	}
}

// Only an explicit enabled=false pauses: an absent row and an enabled row at any rollout let both grants through.
func TestConsentGrantsOpenUnlessExplicitlyDisabled(t *testing.T) {
	for _, path := range pauseGrantPaths() {
		for name, row := range map[string]*model.FeatureFlag{
			"absent row":                 nil,
			"enabled row at 0 % rollout": {Key: model.FlagConsentGrants, Enabled: true, RolloutPct: 0},
		} {
			t.Run(path.name+" "+name, func(t *testing.T) {
				st, pool := testStore(t)
				user, grant := path.prepare(t, st)
				if row != nil {
					if _, _, err := st.PutFlag(t.Context(), *row); err != nil {
						t.Fatal(err)
					}
				}
				if err := grant(t.Context()); err != nil {
					t.Fatal(err)
				}
				if got := path.recorded(t, pool, user); got < 1 {
					t.Fatal("no grant recorded")
				}
			})
		}
	}
}
