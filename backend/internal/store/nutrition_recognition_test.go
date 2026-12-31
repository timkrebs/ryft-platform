package store

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

const recognitionTestPolicy = "test-policy"

type recognitionFixture struct {
	st          *Store
	db          *pgxpool.Pool
	user, other uuid.UUID
	policy      RecognitionPolicy
}

func recognitionTest(t *testing.T, health, ai bool) recognitionFixture {
	t.Helper()
	st, db, user, other := nutritionTestStore(t)
	r := recognitionFixture{st: st, db: db, user: user, other: other, policy: RecognitionPolicy{
		HealthVersion: recognitionTestPolicy, ProviderRoute: model.MealPhotoRouteAnthropic,
		NamesMealPhotoAI: func(version, route string) bool {
			return version == recognitionTestPolicy && route == model.MealPhotoRouteAnthropic
		},
	}}
	r.exec(t, `UPDATE users SET birth_year=2000 WHERE id IN ($1,$2)`, user, other)
	if health {
		recognitionOK(t, st.GrantConsent(t.Context(), user, recognitionTestPolicy, nil))
	}
	if ai {
		r.grant(t, user)
	}
	r.flag(t, model.FlagNutritionRecognition, user, other)
	r.flag(t, model.FlagNutritionDiary, user) // a single-account pilot (D483): a second id would close it for both
	r.flag(t, model.FlagNutrition)
	return r
}

func recognitionOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func recognitionError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func (r recognitionFixture) exec(t *testing.T, q string, args ...any) {
	t.Helper()
	_, err := r.db.Exec(t.Context(), q, args...)
	recognitionOK(t, err)
}

func (r recognitionFixture) flag(t *testing.T, key string, allowed ...uuid.UUID) {
	t.Helper()
	_, _, err := New(r.db).PutFlag(t.Context(), model.FeatureFlag{Key: key, Enabled: true, AllowUserIDs: allowed})
	recognitionOK(t, err)
}

func (r recognitionFixture) state(t *testing.T, user uuid.UUID) model.AIConsentPurposeState {
	t.Helper()
	m, err := r.st.AIConsents(t.Context(), user)
	recognitionOK(t, err)
	if len(m) != 1 || m[model.AIPurposeMealPhoto].Revision == "" {
		t.Fatalf("unexpected AI consent state: %+v", m)
	}
	return m[model.AIPurposeMealPhoto]
}

func (r recognitionFixture) grant(t *testing.T, user uuid.UUID) {
	t.Helper()
	recognitionOK(t, r.st.GrantAIConsent(t.Context(), user, model.AIPurposeMealPhoto, recognitionTestPolicy, "test-app", r.state(t, user).Revision))
}

func (r recognitionFixture) decline(t *testing.T) {
	t.Helper()
	recognitionOK(t, r.st.DeclineAIConsent(t.Context(), r.user, model.AIPurposeMealPhoto, recognitionTestPolicy, "test-app"))
}

func (r recognitionFixture) input(t *testing.T) AdmitInput {
	t.Helper()
	market := "DE"
	return AdmitInput{
		UserID: r.user, Policy: r.policy, PhotoLimit: 20, CeilingMicroUSD: 1_000_000,
		Reservation: RecognitionUsage{InputTokens: testPhotoInputBound, OutputTokens: testPhotoOutputBound, CostMicroUSD: testPhotoReserve},
		Request: model.NutritionRecognitionImagePost{
			ClientRequestID: uuid.New(), InputMethod: "photo_capture", ConsumedAt: time.Now().UTC(),
			Timezone: "Europe/Berlin", MealType: "snack", Language: "de", Market: &market,
			AIConsentRevision: r.state(t, r.user).Revision,
		},
	}
}

func (r recognitionFixture) admit(t *testing.T, in AdmitInput) RecognitionAdmission {
	t.Helper()
	a, err := r.st.AdmitRecognition(t.Context(), in)
	recognitionOK(t, err)
	return a
}

func (r recognitionFixture) dispatch(a RecognitionAdmission) ClaimInput {
	return ClaimInput{UserID: a.UserID, ID: a.ID, Policy: r.policy, SendWindow: 15 * time.Second, CeilingMicroUSD: 1_000_000,
		Plus: RecognitionPlusPolicy{Features: map[string]bool{"nutrition.photo": false}}}
}

func (r recognitionFixture) store(t *testing.T, a RecognitionAdmission) model.NutritionRecognitionDraft {
	t.Helper()
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, recognitionTestUsage(a.AdmittedAt)))
	out, err := r.st.StoreRecognitionDraft(t.Context(), r.draft(a))
	recognitionOK(t, err)
	return out
}

func (r recognitionFixture) draft(a RecognitionAdmission) RecognitionDraftInput {
	return RecognitionDraftInput{Admission: a, Policy: r.policy,
		Draft: model.NutritionRecognitionDraft{State: "ready", Items: []model.NutritionRecognitionItem{
			{ID: uuid.New(), Label: "Test apple", Kind: "food"},
		}, Clarifications: []string{"Test hint"}},
	}
}

func (r recognitionFixture) replay(t *testing.T, request uuid.UUID, now time.Time) (model.NutritionRecognitionDraft, bool, bool, error) {
	t.Helper()
	return r.st.RecognitionReplay(t.Context(), RecognitionReplayInput{
		UserID: r.user, ClientRequestID: request, Now: now,
	})
}

func recognitionTestUsage(at time.Time) RecognitionUsage {
	return RecognitionUsage{At: at, InputTokens: 50, OutputTokens: 25, CostMicroUSD: 12}
}

func (r recognitionFixture) counts(t *testing.T, n, photos int) {
	t.Helper()
	if got := count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE user_id=$1`, r.user); got != n {
		t.Fatalf("admission count %d, want %d", got, n)
	}
	if got := count(t, r.db, `SELECT COALESCE(sum(photos),0) FROM nutrition_recognition_quota WHERE user_id=$1`, r.user); got != photos {
		t.Fatalf("photo count %d, want %d", got, photos)
	}
}

func requireRecognitionTombstone(t *testing.T, d model.NutritionRecognitionDraft, state string) {
	t.Helper()
	if d.State != state || d.ID == uuid.Nil || d.CreatedAt.IsZero() || d.ExpiresAt.IsZero() || d.InputMethod != nil ||
		d.ConsumedAt != nil || d.Timezone != nil || d.MealType != nil || d.Language != nil || d.FailureReason != nil ||
		d.GeneratedAt != nil || d.GeneratedBy != nil || d.Model != nil || d.Items == nil || len(d.Items) != 0 ||
		d.Clarifications == nil || len(d.Clarifications) != 0 {
		t.Fatalf("unexpected %s tombstone: %+v", state, d)
	}
}

func TestRecognitionReplay(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	a := r.admit(t, in)
	replay := func(now time.Time) (model.NutritionRecognitionDraft, bool) {
		t.Helper()
		d, inflight, found, err := r.replay(t, in.Request.ClientRequestID, now)
		recognitionOK(t, err)
		if !found {
			t.Fatal("replay did not find the admission")
		}
		return d, inflight
	}
	if _, inflight := replay(a.AdmittedAt.Add(time.Second)); !inflight {
		t.Fatal("fresh admission must be in flight")
	}
	d, inflight := replay(a.AdmittedAt.Add(35 * time.Second))
	if inflight || d.ID != a.ID || d.State != "failed" || d.FailureReason == nil || *d.FailureReason != "timeout" ||
		d.Language == nil || *d.Language != "de" || !d.CreatedAt.Equal(a.AdmittedAt) ||
		!d.ExpiresAt.Equal(a.AdmittedAt.Add(24*time.Hour)) {
		t.Fatalf("unexpected recovered draft: %+v", d)
	}
	if again, _ := replay(a.AdmittedAt.Add(time.Minute)); !reflect.DeepEqual(d, again) {
		t.Fatalf("recovered timeout did not stay stable: %+v", again)
	}
	if got := count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE id=$1 AND language IS NULL AND market IS NULL`, a.ID); got != 1 {
		t.Fatal("draft storage left admission echoes")
	}
	expired, _ := replay(a.AdmittedAt.Add(24 * time.Hour))
	requireRecognitionTombstone(t, expired, "expired")
	r.counts(t, 1, 1)

	in = r.input(t)
	a = r.admit(t, in)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	stored := r.store(t, a)
	if !stored.CreatedAt.Equal(a.AdmittedAt) || !stored.ExpiresAt.Equal(a.AdmittedAt.Add(24*time.Hour)) {
		t.Fatalf("stored draft did not use the admission's creation time: %+v", stored)
	}
	if got, inflight := replay(time.Now()); inflight || !reflect.DeepEqual(stored, got) {
		t.Fatalf("stored replay: %+v, want %+v", got, stored)
	}
	_, err := r.st.RecognitionDraft(t.Context(), r.other, a.ID, time.Now(), recognitionTestPolicy)
	recognitionError(t, err, ErrNotFound)
}

func TestRecognitionDispatchEligibility(t *testing.T) {
	for _, stage := range []string{"claim", "final"} {
		for _, gate := range []string{"age", "Plus"} {
			t.Run(stage+"/"+gate, func(t *testing.T) {
				r := recognitionTest(t, true, true)
				now := time.Now()
				until := now.Add(time.Hour)
				recognitionOK(t, r.st.WritePlusGrant(t.Context(), r.user, &until, "other", nil, PlusActor{Kind: "key", Key: "synthetic"}, now))
				a := r.admit(t, r.input(t))
				claim := r.dispatch(a)
				claim.Plus.Features["nutrition.photo"] = true
				claim.Plus.IsEntitled = func(facts PlusAccountFacts, now time.Time) bool {
					return facts.Grant != nil && facts.Grant.After(now)
				}
				if stage == "final" {
					recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
				}
				want := ErrRecognitionPlus
				if gate == "age" {
					want = ErrRecognitionAge
					r.exec(t, `UPDATE users SET birth_year=$2 WHERE id=$1`, r.user, now.Year()-10)
				} else {
					r.exec(t, `UPDATE plus_grants SET until_at=clock_timestamp() WHERE user_id=$1`, r.user)
				}
				var err error
				if stage == "claim" {
					err = r.st.ClaimRecognition(t.Context(), claim, nil)
				} else {
					err = r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error {
						t.Error("final check invoked the writer after eligibility was lost")
						return nil
					})
				}
				recognitionError(t, err, want)
				r.counts(t, 0, 0)
				r.attemptState(t, a, "released")
				r.spend(t, 0, 0, 0)
			})
		}
	}
}

func TestRecognitionClaimRefusesRevokedBetaAccess(t *testing.T) {
	r := recognitionTest(t, true, true)
	r.exec(t, `UPDATE users SET beta_access_at=clock_timestamp() WHERE id=$1`, r.user)
	a := r.admit(t, r.input(t))
	claim := r.dispatch(a)
	claim.RequireBetaAccess = true
	r.exec(t, `UPDATE users SET beta_access_at=NULL WHERE id=$1`, r.user)
	recognitionError(t, r.st.ClaimRecognition(t.Context(), claim, nil), ErrRecognitionBeta)
	r.counts(t, 0, 0)
	r.attemptState(t, a, "released")
	r.spend(t, 0, 0, 0)
}

func TestRecognitionFinalCheckBlocksTimezoneWrite(t *testing.T) {
	r := recognitionTest(t, true, true)
	claim := r.dispatch(r.admit(t, r.input(t)))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	writer, err := r.db.Acquire(ctx)
	recognitionOK(t, err)
	defer writer.Release()
	pid := writer.Conn().PgConn().PID()
	done := make(chan struct{})
	var writeErr error
	var started bool
	err = r.st.FinalCheckRecognition(ctx, claim, nil, func(writeCtx context.Context) error {
		started = true
		go func() {
			defer close(done)
			_, writeErr = writer.Exec(ctx, `UPDATE users SET tz='UTC' WHERE id=$1`, r.user)
		}()
		for {
			select {
			case <-done:
				return errors.New("timezone update finished during dispatch")
			default:
			}
			var blocked bool
			if err := r.db.QueryRow(writeCtx, `SELECT cardinality(pg_blocking_pids($1)) > 0`, int32(pid)).Scan(&blocked); err != nil {
				return err
			}
			if blocked {
				return nil
			}
			time.Sleep(5 * time.Millisecond)
		}
	})
	if started {
		<-done // The writer uses the bounded test context and owns the connection until it returns.
	}
	recognitionOK(t, writeErr)
	recognitionOK(t, err)
}

func TestRecognitionAdmissionRefusals(t *testing.T) {
	for _, tc := range []struct {
		name       string
		health, ai bool
		want       error
		change     func(*testing.T, recognitionFixture, *AdmitInput)
	}{
		{name: "stale AI revision", health: true, ai: true, want: ErrConsentChanged, change: func(_ *testing.T, _ recognitionFixture, in *AdmitInput) { in.Request.AIConsentRevision = "stale" }},
		{name: "never asked", health: true, want: ErrAIConsentRequired},
		{name: "missing AI row", health: true, want: ErrAIConsentRequired, change: func(t *testing.T, r recognitionFixture, _ *AdmitInput) {
			r.exec(t, `DELETE FROM ai_consents WHERE user_id=$1`, r.user)
		}},
		{name: "declined", health: true, want: ErrAIConsentRequired, change: func(t *testing.T, r recognitionFixture, in *AdmitInput) {
			r.decline(t)
			in.Request.AIConsentRevision = r.state(t, r.user).Revision
		}},
		{name: "AI policy no longer names photos", health: true, ai: true, want: ErrAIConsentRequired, change: func(_ *testing.T, _ recognitionFixture, in *AdmitInput) {
			in.Policy.NamesMealPhotoAI = func(string, string) bool { return false }
		}},
		{name: "missing health grant", ai: true, want: ErrConsentRequired},
		{name: "older health grant", health: true, ai: true, want: ErrConsentRequired, change: func(_ *testing.T, _ recognitionFixture, in *AdmitInput) { in.Policy.HealthVersion = "later-policy" }},
		{name: "no active privacy version", health: true, ai: true, want: ErrConsentRequired, change: func(_ *testing.T, _ recognitionFixture, in *AdmitInput) { in.Policy.HealthVersion = "" }},
		{name: "ceiling closed", health: true, ai: true, want: ErrCeiling, change: func(_ *testing.T, _ recognitionFixture, in *AdmitInput) { in.CeilingMicroUSD = 0 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := recognitionTest(t, tc.health, tc.ai)
			in := r.input(t)
			if tc.change != nil {
				tc.change(t, r, &in)
			}
			_, err := r.st.AdmitRecognition(t.Context(), in)
			recognitionError(t, err, tc.want)
			r.counts(t, 0, 0)
			if errors.Is(tc.want, ErrCeiling) {
				var limit *RecognitionLimitError
				if !errors.As(err, &limit) || limit.RetryAfter < 1 {
					t.Fatalf("ceiling response lacks Retry-After: %v", err)
				}
			}
		})
	}
	t.Run("21st photo", func(t *testing.T) {
		r := recognitionTest(t, true, true)
		for range 20 {
			r.admit(t, r.input(t))
		}
		_, err := r.st.AdmitRecognition(t.Context(), r.input(t))
		recognitionError(t, err, ErrQuota)
		var limit *RecognitionLimitError
		if !errors.As(err, &limit) || limit.RetryAfter < 1 || limit.RetryAfter > 25*60*60 {
			t.Fatalf("quota response lacks a local-day Retry-After: %v", err)
		}
		r.counts(t, 20, 20)
	})
}

func TestRecognitionUniqueAdmission(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	start := make(chan struct{})
	done := make(chan error, 2)
	for range 2 {
		go func() {
			<-start
			_, err := r.st.AdmitRecognition(t.Context(), in)
			done <- err
		}()
	}
	close(start)
	a, b := <-done, <-done
	if a != nil {
		a, b = b, a
	}
	recognitionOK(t, a)
	recognitionError(t, b, ErrRecognitionReplay)
	r.counts(t, 1, 1)
}

func TestRecognitionRollbackAndClaim(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	old := r.admit(t, in)
	recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, old.ID))
	recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, old.ID))
	r.counts(t, 0, 0)
	a := r.admit(t, in)
	if old.ID == a.ID {
		t.Fatal("re-admission reused a draft ID")
	}
	recognitionError(t, r.st.ClaimRecognition(t.Context(), r.dispatch(old), nil), ErrClaimLost)
	r.counts(t, 1, 1)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	recognitionError(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil), ErrClaimLost)
	recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, a.ID))
	r.counts(t, 1, 1)
	unclaimed := r.admit(t, r.input(t))
	r.decline(t)
	r.counts(t, 0, 1)
	recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, unclaimed.ID))
	recognitionError(t, r.st.FinalCheckRecognition(t.Context(), r.dispatch(a), nil, func(context.Context) error {
		t.Error("write after withdrawal")
		return nil
	}), ErrClaimLost)
	r.counts(t, 0, 1)
}

func TestRecognitionDispatchRefusals(t *testing.T) {
	for _, final := range []bool{false, true} {
		stage := "claim"
		if final {
			stage = "final"
		}
		for _, tc := range []struct {
			name   string
			change func(*testing.T, recognitionFixture, *ClaimInput)
			gate   func() error
			want   error
			count  int
		}{
			{name: "allow-list", change: func(t *testing.T, r recognitionFixture, _ *ClaimInput) {
				r.flag(t, model.FlagNutritionRecognition, r.other)
			}, want: ErrGateClosed},
			{name: "outside rollout", change: func(t *testing.T, r recognitionFixture, _ *ClaimInput) {
				_, _, err := New(r.db).PutFlag(t.Context(), model.FeatureFlag{Key: model.FlagNutritionRecognition,
					Enabled: true, RolloutPct: flags.Bucket(r.user, model.FlagNutritionRecognition)})
				recognitionOK(t, err)
			}, want: ErrGateClosed},
			{name: "diary", change: func(t *testing.T, r recognitionFixture, _ *ClaimInput) { r.flag(t, model.FlagNutritionDiary) }, want: ErrGateClosed},
			{name: "deadline", change: func(t *testing.T, r recognitionFixture, in *ClaimInput) {
				r.exec(t, `UPDATE nutrition_recognition_admissions SET admitted_at=clock_timestamp()-interval '16 seconds' WHERE id=$1`, in.ID)
			}, want: ErrSendDeadline, count: 1},
			{name: "request deadline", change: func(_ *testing.T, _ recognitionFixture, in *ClaimInput) {
				in.SendBy = time.Now().Add(-time.Second)
			}, want: ErrSendDeadline, count: 1},
			{name: "consents", change: func(t *testing.T, r recognitionFixture, _ *ClaimInput) {
				recognitionOK(t, r.st.GrantConsent(t.Context(), r.user, "later-policy", nil))
			}, want: ErrConsentChanged},
			{name: "ceiling", change: func(_ *testing.T, _ recognitionFixture, in *ClaimInput) { in.CeilingMicroUSD = 0 }, want: ErrCeiling},
			{name: "ceiling lowered", change: func(_ *testing.T, _ recognitionFixture, in *ClaimInput) {
				in.CeilingMicroUSD = testPhotoReserve - 1
			}, want: ErrCeiling},
			{name: "gateway", gate: func() error { return errRecognitionFakeGateway }, want: errRecognitionFakeGateway},
			{name: "closed flag after send window", change: func(t *testing.T, r recognitionFixture, in *ClaimInput) {
				r.flag(t, model.FlagNutritionRecognition, r.other)
				in.SendWindow = 0
			}, want: ErrGateClosed},
			{name: "closed gateway after send window", change: func(_ *testing.T, _ recognitionFixture, in *ClaimInput) {
				in.SendWindow = 0
			}, gate: func() error { return errRecognitionFakeGateway }, want: errRecognitionFakeGateway},
		} {
			t.Run(stage+"/"+tc.name, func(t *testing.T) {
				r := recognitionTest(t, true, true)
				a := r.admit(t, r.input(t))
				in := r.dispatch(a)
				if final {
					recognitionOK(t, r.st.ClaimRecognition(t.Context(), in, nil))
				}
				if tc.change != nil {
					tc.change(t, r, &in)
				}
				var err error
				if final {
					err = r.st.FinalCheckRecognition(t.Context(), in, tc.gate, func(context.Context) error {
						t.Error("write ran despite dispatch refusal")
						return nil
					})
				} else {
					err = r.st.ClaimRecognition(t.Context(), in, tc.gate)
				}
				recognitionError(t, err, tc.want)
				r.counts(t, tc.count, tc.count)
				r.attemptState(t, a, "released")
				r.spend(t, 0, 0, 0)
				if errors.Is(tc.want, ErrSendDeadline) &&
					count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE id=$1 AND NOT write_started`, a.ID) != 1 {
					t.Fatal("send deadline left a write marker")
				}
				_, err = r.st.CleanUpRecognition(t.Context(), time.Now().Add(RecognitionBudget+2*time.Minute))
				recognitionOK(t, err)
				r.spend(t, 0, 0, 0)
			})
		}
	}
}

var errRecognitionFakeGateway = errors.New("test gateway closed")

func TestRecognitionFinalCheckHoldsConsentLockDuringWrite(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	in := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), in, nil))
	entered, release := make(chan struct{}, 1), make(chan struct{})
	done, withdrawn := make(chan error, 1), make(chan error, 1)
	writeErr := errors.New("test write error")
	go func() {
		done <- r.st.FinalCheckRecognition(t.Context(), in, nil, func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok || time.Until(deadline) > 2*time.Second {
				t.Error("write context has no two-second bound")
			}
			select {
			case entered <- struct{}{}:
			default:
				t.Error("write was invoked twice")
			}
			select {
			case <-release:
				return writeErr
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("final check ended before write: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("final check did not reach write")
	}
	go func() {
		withdrawn <- r.st.DeclineAIConsent(t.Context(), r.user, model.AIPurposeMealPhoto, recognitionTestPolicy, "test-app")
	}()
	waitForBlockedBackend(t, r.db, "AI withdrawal", withdrawn)
	close(release)
	recognitionError(t, <-done, writeErr)
	recognitionOK(t, <-withdrawn)
	r.counts(t, 0, 1)
}

func TestRecognitionDoesNotStoreAfterWithdrawal(t *testing.T) {
	for _, name := range []string{"AI", "health", "both"} {
		want := ErrAIConsentRequired
		if name == "health" {
			want = ErrConsentRequired
		}
		t.Run(name, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			in := r.input(t)
			a := r.admit(t, in)
			recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
			recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), r.dispatch(a), nil, func(context.Context) error { return nil }))
			if name == "health" || name == "both" {
				recognitionOK(t, r.st.RevokeConsent(t.Context(), r.user))
				recognitionOK(t, r.st.GrantConsent(t.Context(), r.user, recognitionTestPolicy, nil))
			}
			if name == "AI" || name == "both" {
				r.decline(t)
				r.grant(t, r.user)
			}
			recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, recognitionTestUsage(a.AdmittedAt)))
			_, err := r.st.StoreRecognitionDraft(t.Context(), r.draft(a))
			recognitionError(t, err, want)
			_, err = r.st.RecognitionDraft(t.Context(), r.user, a.ID, time.Now(), recognitionTestPolicy)
			recognitionError(t, err, ErrNotFound)
			_, err = r.st.AdmitRecognition(t.Context(), in)
			recognitionError(t, err, ErrConsentChanged)
			r.counts(t, 0, 1)
			if got := count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND calls=1 AND cost_micro_usd=12`); got != 1 {
				t.Fatal("recording a call without a draft lost the global spend")
			}
		})
	}
}

func TestRecognitionConfirmTransactions(t *testing.T) {
	for _, name := range []string{"discard first", "withdrawal first", "confirm first", "abort before commit", "expired", "expired in database", "replay after expiry"} {
		t.Run(name, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			a := r.admit(t, r.input(t))
			recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
			d := r.store(t, a)
			in := model.NutritionMealInput{Items: []model.NutritionMealItemInput{
				{FoodID: fixtureApple, Quantity: 100, Unit: "g"},
				{FoodID: fixtureApple, Quantity: 120, Unit: "g"},
				{FoodID: fixtureApple, Quantity: 140, Unit: "g"},
			}}
			now := time.Now()
			confirm := func(user uuid.UUID) (model.NutritionMeal, bool, error) {
				return r.st.ConfirmRecognition(t.Context(), user, a.ID, in, map[int]bool{0: true, 1: false}, now,
					func(tx pgx.Tx) error { return RequireRecognitionHealth(t.Context(), tx, user, recognitionTestPolicy) })
			}
			_, _, err := confirm(r.other)
			recognitionError(t, err, ErrNotFound)
			var want error
			switch name {
			case "discard first":
				recognitionOK(t, r.st.DiscardRecognitionDraft(t.Context(), r.other, d.ID))
				kept, err := r.st.RecognitionDraft(t.Context(), r.user, d.ID, now, recognitionTestPolicy)
				recognitionOK(t, err)
				if kept.State != "ready" {
					t.Fatal("discard by another account changed the draft")
				}
				recognitionOK(t, r.st.DiscardRecognitionDraft(t.Context(), r.user, d.ID))
				want = ErrRecognitionNotOpen
			case "withdrawal first":
				r.decline(t)
				want = ErrNotFound
			case "abort before commit":
				r.exec(t, `CREATE FUNCTION refuse_recognition_commit() RETURNS trigger LANGUAGE plpgsql AS $$
					BEGIN RAISE EXCEPTION 'synthetic commit failure'; END; $$;
					CREATE CONSTRAINT TRIGGER refuse_recognition_commit AFTER UPDATE ON nutrition_recognition_drafts
					DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_recognition_commit()`)
			case "expired":
				now = d.ExpiresAt.Add(time.Millisecond)
				want = ErrRecognitionNotOpen
			case "expired in database":
				r.exec(t, `UPDATE nutrition_recognition_drafts SET expires_at=clock_timestamp()-interval '1 millisecond'
					WHERE id=$1`, d.ID)
				now = d.CreatedAt
				want = ErrRecognitionNotOpen
			}
			meal, created, err := confirm(r.user)
			if name == "abort before commit" {
				if created || err == nil {
					t.Fatalf("deferred commit failure: created=%t err=%v", created, err)
				}
				got, err := r.st.RecognitionDraft(t.Context(), r.user, d.ID, now, recognitionTestPolicy)
				recognitionOK(t, err)
				if got.State != "ready" {
					t.Fatal("aborted confirm altered the draft")
				}
			} else if want != nil {
				recognitionError(t, err, want)
				if created {
					t.Fatal("refusal created a meal")
				}
			} else {
				recognitionOK(t, err)
				if !created || meal.ClientRequestID != d.ID || meal.InputMethod != "photo_capture" || len(meal.Items) != 3 ||
					meal.Items[0].WeightG == nil || *meal.Items[0].WeightG != 100 || len(meal.Items[0].Nutrients) == 0 {
					t.Fatalf("confirm did not calculate a photo meal: %+v", meal)
				}
				if got := count(t, r.db, `SELECT count(*) FROM nutrition.meal_items WHERE meal_id=$1 AND
					((position=0 AND photo_amount_unedited) OR (position=1 AND NOT photo_amount_unedited) OR
					(position=2 AND photo_amount_unedited IS NULL))`, meal.ID); got != 3 {
					t.Fatalf("unexpected item provenance count: %d", got)
				}
				if name == "confirm first" {
					recognitionOK(t, r.st.DiscardRecognitionDraft(t.Context(), r.user, d.ID))
					tombstone, err := r.st.RecognitionDraft(t.Context(), r.user, d.ID, now, recognitionTestPolicy)
					recognitionOK(t, err)
					requireRecognitionTombstone(t, tombstone, "confirmed")
					r.decline(t)
					_, err = r.st.RecognitionDraft(t.Context(), r.user, d.ID, time.Now(), recognitionTestPolicy)
					recognitionError(t, err, ErrNotFound)
				} else {
					now = d.ExpiresAt.Add(time.Hour)
					replay, created, err := confirm(r.user)
					recognitionOK(t, err)
					if created || !reflect.DeepEqual(meal, replay) {
						t.Fatalf("confirmed replay did not return the saved meal: %+v", replay)
					}
				}
			}
			expected := 0
			if name == "confirm first" || name == "replay after expiry" {
				expected = 1
			}
			if got := count(t, r.db, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`, r.user); got != expected {
				t.Fatalf("meal count %d, want %d", got, expected)
			}
		})
	}
}

func TestRecognitionRetentionAndExport(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	orphan := r.admit(t, in)
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	d := r.store(t, a)
	export := func(now time.Time) RecognitionExport {
		t.Helper()
		e, err := r.st.RecognitionExport(t.Context(), r.user, now)
		recognitionOK(t, err)
		return e
	}
	before := export(d.ExpiresAt.Add(-time.Minute))
	if len(before.Drafts) != 1 || len(before.Drafts[0].Items) != 1 || len(before.Usage) != 1 ||
		len(before.Quota) != 1 || len(before.AIConsents) != 1 || len(before.AIConsentHistory) != 1 || len(before.Retention) == 0 {
		t.Fatalf("incomplete export: %+v", before)
	}
	now := d.ExpiresAt.Add(time.Hour)
	after := export(now)
	if len(after.Drafts) != 1 || len(after.Admissions) != 2 {
		t.Fatalf("incomplete expiry export: %+v", after)
	}
	requireRecognitionTombstone(t, after.Drafts[0], "expired")
	for _, row := range after.Admissions {
		if row.InputMethod != nil || row.ConsumedAt != nil || row.Timezone != nil || row.MealType != nil || row.Language != nil || row.Market != nil {
			t.Fatalf("export disclosed expired echoes: %+v", row)
		}
	}
	res, err := r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	if res.ExpiredDrafts != 1 || res.ClearedAdmissions != 1 {
		t.Fatalf("unexpected cleanup: %+v", res)
	}
	if got := count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE id=$1 AND input_method IS NULL
		AND consumed_at IS NULL AND timezone IS NULL AND meal_type IS NULL AND language IS NULL AND market IS NULL`, orphan.ID); got != 1 {
		t.Fatal("cleanup failed to clear all admission echoes")
	}
	replay, inflight, found, err := r.replay(t, in.Request.ClientRequestID, now)
	recognitionOK(t, err)
	if !found || inflight {
		t.Fatal("expired orphan was not replayed")
	}
	requireRecognitionTombstone(t, replay, "expired")
	now = d.CreatedAt.Add(7 * 24 * time.Hour)
	_, err = r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	res, err = r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	if res != (CleanUpResult{}) || len(export(now).Admissions) != 0 || len(export(now).Drafts) != 0 || len(export(now).Quota) != 0 {
		t.Fatalf("cleanup did not finish idempotently: %+v", res)
	}
	a = r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	d = r.store(t, a)
	recognitionOK(t, r.st.DiscardRecognitionDraft(t.Context(), r.user, d.ID))
	after = export(d.ExpiresAt.Add(time.Minute))
	if len(after.Drafts) != 1 {
		t.Fatalf("expected discarded tombstone: %+v", after)
	}
	requireRecognitionTombstone(t, after.Drafts[0], "discarded")
	r.decline(t)
	after = export(time.Now())
	if len(after.Drafts) != 0 || len(after.Admissions) != 0 {
		t.Fatalf("export disclosed withdrawn recognition data: %+v", after)
	}
}

func TestAIConsentsDoesNotWaitForApplyLock(t *testing.T) {
	r := recognitionTest(t, false, false)
	tx, err := r.db.Begin(t.Context())
	recognitionOK(t, err)
	defer func() { _ = tx.Rollback(context.Background()) }()
	_, err = tx.Exec(t.Context(), lockApply, r.user)
	recognitionOK(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	states, err := r.st.AIConsents(ctx, r.user)
	recognitionOK(t, err)
	first := states[model.AIPurposeMealPhoto]
	states, err = r.st.AIConsents(ctx, r.user)
	recognitionOK(t, err)
	if first.Revision == "" || first.Choice != nil || states[model.AIPurposeMealPhoto].Revision != first.Revision {
		t.Fatal("first read under a held apply lock did not create a stable unasked revision")
	}
}

func TestAIConsentRevisionAndHistory(t *testing.T) {
	r := recognitionTest(t, false, false)
	first := r.state(t, r.user)
	decoded, err := base64.RawURLEncoding.DecodeString(first.Revision)
	if err != nil || len(decoded) != 16 || first.Choice != nil || first.DecidedAt != nil || first.PolicyVersion != nil ||
		r.state(t, r.user).Revision != first.Revision {
		t.Fatalf("unstable or invalid unasked state: %+v", first)
	}
	recognitionOK(t, r.st.GrantConsent(t.Context(), r.user, recognitionTestPolicy, nil))
	healthGranted := r.state(t, r.user)
	if healthGranted.Revision == first.Revision {
		t.Fatal("health grant did not rotate the photo revision")
	}
	recognitionError(t, r.st.GrantAIConsent(t.Context(), r.user, model.AIPurposeMealPhoto, recognitionTestPolicy, "test-app", first.Revision), ErrConsentChanged)
	r.grant(t, r.user)
	recognitionError(t, r.st.GrantAIConsent(t.Context(), r.user, model.AIPurposeMealPhoto, recognitionTestPolicy, "test-app", healthGranted.Revision), ErrConsentChanged)
	granted := r.state(t, r.user)
	healthGrants := count(t, r.db, "SELECT count(*) FROM consents WHERE user_id=$1 AND kind='health_processing'", r.user)
	recognitionOK(t, r.st.GrantConsent(t.Context(), r.user, recognitionTestPolicy, nil))
	if got := r.state(t, r.user); !reflect.DeepEqual(got, granted) {
		t.Fatal("repeated health grant changed the current AI choice or revision")
	}
	if got := count(t, r.db, "SELECT count(*) FROM consents WHERE user_id=$1 AND kind='health_processing'", r.user); got != healthGrants {
		t.Fatal("repeated health grant created a history row")
	}
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	r.store(t, a)
	r.admit(t, r.input(t))
	recognitionOK(t, r.st.RevokeConsent(t.Context(), r.user))
	revoked := r.state(t, r.user)
	if revoked.Revision == granted.Revision || revoked.Choice == nil || *revoked.Choice != "granted" {
		t.Fatalf("health withdrawal did not rotate the revision and preserve the AI choice: %+v", revoked)
	}
	r.counts(t, 0, 1)
	_, err = r.st.RecognitionDraft(t.Context(), r.user, a.ID, time.Now(), recognitionTestPolicy)
	recognitionError(t, err, ErrNotFound)
	r.decline(t)
	declined := r.state(t, r.user)
	r.decline(t)
	if r.state(t, r.user).Revision == declined.Revision {
		t.Fatal("repeated decline did not replace the revision")
	}
	if got := count(t, r.db, `SELECT count(*) FROM ai_consent_history WHERE user_id=$1 AND app_version='test-app'`, r.user); got != 3 {
		t.Fatalf("recorded %d choices, want 3", got)
	}
}

func TestRecognitionAccountMergeAndDeletion(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	r.store(t, a)
	recognitionOK(t, r.st.GrantConsent(t.Context(), r.other, recognitionTestPolicy, nil))
	r.grant(t, r.other)
	targetRevision := r.state(t, r.other).Revision
	res, err := r.st.MergeUsers(t.Context(), r.user, r.other, false)
	recognitionOK(t, err)
	merged := make(map[string]MergeTable)
	for _, table := range res.Tables {
		merged[table.Table] = table
	}
	for _, table := range []string{"ai_consents", "ai_consent_history", "nutrition_recognition_admissions", "nutrition_recognition_drafts", "nutrition_recognition_quota", "nutrition_recognition_usage"} {
		if got := merged[table]; got.Moved != 0 || got.Dropped != 1 {
			t.Fatalf("merge report for %s: %+v", table, got)
		}
		if got := count(t, r.db, `SELECT count(*) FROM `+table+` WHERE user_id=$1`, r.user); got != 0 {
			t.Fatalf("source rows survived in %s", table)
		}
	}
	if r.state(t, r.other).Revision != targetRevision {
		t.Fatal("merge replaced the target's choice")
	}
	target, err := r.st.RecognitionExport(t.Context(), r.other, time.Now())
	recognitionOK(t, err)
	if len(target.Drafts) != 0 || len(target.Admissions) != 0 || len(target.Quota) != 0 || len(target.Usage) != 0 ||
		len(target.AIConsentHistory) != 1 {
		t.Fatalf("merge transferred recognition account data: %+v", target)
	}
	r.user = r.other
	r.flag(t, model.FlagNutritionDiary, r.user)
	a = r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	r.store(t, a)
	recognitionOK(t, r.st.DeleteUser(t.Context(), r.user))
	for table := range merged {
		switch table {
		case "ai_consents", "ai_consent_history", "nutrition_recognition_admissions", "nutrition_recognition_drafts", "nutrition_recognition_quota", "nutrition_recognition_usage":
			if got := count(t, r.db, `SELECT count(*) FROM `+table+` WHERE user_id=$1`, r.user); got != 0 {
				t.Fatalf("%s survived account deletion", table)
			}
		}
	}
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, RecognitionUsage{At: a.AdmittedAt, CostMicroUSD: 3}))
	if got := count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND calls=2 AND cost_micro_usd=24`); got != 1 {
		t.Fatal("account deletion changed historical global spend or allowed duplicate billing")
	}
}

func TestRecognitionUnsupportedQuota(t *testing.T) {
	r := recognitionTest(t, true, true)
	q := RecognitionQuotaInput{UserID: r.user, PhotoLimit: 20, UnsupportedLimit: 2, CeilingMicroUSD: 1_000_000}
	for range 2 {
		recognitionOK(t, r.st.CheckRecognitionQuota(t.Context(), q))
		recognitionOK(t, r.st.RecordUnsupportedRecognition(t.Context(), q))
	}
	recognitionError(t, r.st.CheckRecognitionQuota(t.Context(), q), ErrQuota)
	recognitionError(t, r.st.RecordUnsupportedRecognition(t.Context(), q), ErrQuota)
	r.counts(t, 0, 0)
	if got := count(t, r.db, `SELECT coalesce(sum(unsupported),0) FROM nutrition_recognition_quota WHERE user_id=$1`, r.user); got != 2 {
		t.Fatalf("unsupported count %d, want 2", got)
	}
}

func TestRecognitionLateUsageAndRepeatedFinalCheck(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	a := r.admit(t, in)
	claim := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))
	recognitionError(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error {
		t.Error("repeated final check wrote to the connection")
		return nil
	}), ErrClaimLost)
	r.exec(t, `UPDATE nutrition_recognition_admissions SET admitted_at=clock_timestamp()-interval '36 seconds' WHERE id=$1`, a.ID)
	got, inflight, found, err := r.replay(t, in.Request.ClientRequestID, time.Now())
	recognitionOK(t, err)
	if inflight || !found || got.State != "failed" {
		t.Fatalf("recovered timeout missing: %+v", got)
	}
	for range 2 {
		saved := r.store(t, a)
		if !reflect.DeepEqual(got, saved) {
			t.Fatalf("late model answer replaced the recovered timeout: %+v", saved)
		}
	}
	if got := count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND calls=1 AND cost_micro_usd=$1`, testPhotoReserve); got != 1 {
		t.Fatal("late usage was lost or counted twice")
	}
}

func TestRecognitionStoreAfterBudgetProducesTimeout(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	r.exec(t, `UPDATE nutrition_recognition_admissions SET admitted_at=clock_timestamp()-interval '36 seconds' WHERE id=$1`, a.ID)
	d := r.store(t, a)
	if d.State != "failed" || d.FailureReason == nil || *d.FailureReason != "timeout" || len(d.Items) != 0 ||
		d.ConsumedAt == nil || !d.ExpiresAt.Equal(d.CreatedAt.Add(24*time.Hour)) {
		t.Fatalf("late draft did not use the admission's timeout: %+v", d)
	}
}

func TestRecognitionReplayUsesReservationMonthForGlobalSpend(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	a := r.admit(t, in)
	claim := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))
	// Admission precedes midnight and dispatch falls in the next UTC month.
	reservedMonth := recognitionMonth(a.AdmittedAt)
	sent := reservedMonth.AddDate(0, 1, 0).Add(time.Second)
	r.exec(t, `UPDATE nutrition_recognition_admissions SET admitted_at=$2, write_started_at=$3 WHERE id=$1`,
		a.ID, sent.Add(-2*time.Second), sent)
	d, inflight, found, err := r.replay(t, in.Request.ClientRequestID, sent.Add(time.Minute))
	recognitionOK(t, err)
	if inflight || !found || d.State != "failed" {
		t.Fatalf("recovered timeout missing: %+v", d)
	}
	if count(t, r.db, `SELECT count(*) FROM model_spend_monthly
		WHERE month=$1::date AND calls=1 AND reserved_micro_usd=0`, reservedMonth.Format(time.DateOnly)) != 1 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_usage
			WHERE month=$1::date AND calls=1`, sent.Format(time.DateOnly)) != 1 {
		t.Fatal("replay did not settle the reservation month and record account usage in the dispatch month")
	}
}

func TestRecognitionStoreAfterBudgetAccountsForUnrecordedSend(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	claim := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))
	r.exec(t, `UPDATE nutrition_recognition_admissions SET admitted_at=clock_timestamp()-interval '36 seconds' WHERE id=$1`, a.ID)
	r.exec(t, `CREATE FUNCTION refuse_recognition_draft() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'synthetic draft commit failure'; END; $$;
		CREATE CONSTRAINT TRIGGER refuse_recognition_draft AFTER INSERT ON nutrition_recognition_drafts
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION refuse_recognition_draft()`)
	in := r.draft(a)
	if _, err := r.st.StoreRecognitionDraft(t.Context(), in); err == nil {
		t.Fatal("draft commit unexpectedly succeeded")
	}
	r.spend(t, 0, 0, testPhotoReserve)
	r.attemptState(t, a, "armed")
	if count(t, r.db, `SELECT count(*) FROM nutrition_recognition_usage`) != 0 ||
		count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE id=$1 AND (drafted OR usage_recorded)`, a.ID) != 0 {
		t.Fatal("failed draft commit left accounting behind")
	}
	r.exec(t, `DROP TRIGGER refuse_recognition_draft ON nutrition_recognition_drafts`)
	for range 2 {
		d, err := r.st.StoreRecognitionDraft(t.Context(), in)
		recognitionOK(t, err)
		if d.State != "failed" || d.FailureReason == nil || *d.FailureReason != "timeout" {
			t.Fatalf("late answer did not recover as a timeout: %+v", d)
		}
		if count(t, r.db, `SELECT count(*) FROM nutrition_recognition_usage WHERE user_id=$1 AND calls=1`, r.user) != 1 ||
			count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND calls=1`) != 1 ||
			count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE id=$1 AND drafted AND usage_recorded`, a.ID) != 1 {
			t.Fatal("recovered timeout did not record exactly one call")
		}
		r.attemptState(t, a, "settled")
		r.spend(t, 1, testPhotoReserve, 0)
	}
}

func TestRecognitionWithdrawalRefundsUnclaimedRecovery(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	a := r.admit(t, in)
	d, inflight, found, err := r.replay(t, in.Request.ClientRequestID, a.AdmittedAt.Add(time.Minute))
	recognitionOK(t, err)
	if inflight || !found || d.State != "failed" {
		t.Fatalf("unclaimed admission did not recover as a timeout: %+v", d)
	}
	recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, a.ID))
	r.counts(t, 1, 1)
	r.decline(t)
	r.counts(t, 0, 0)
}

func TestRecognitionFinalCommitFailurePreservesClaim(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	in := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), in, nil))
	r.exec(t, `CREATE FUNCTION refuse_recognition_send_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN RAISE EXCEPTION 'synthetic dispatch commit failure'; END; $$;
		CREATE CONSTRAINT TRIGGER refuse_recognition_send_commit AFTER UPDATE ON nutrition_recognition_admissions
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (NEW.write_started AND NOT OLD.write_started)
		EXECUTE FUNCTION refuse_recognition_send_commit()`)
	writes := 0
	err := r.st.FinalCheckRecognition(t.Context(), in, nil, func(context.Context) error {
		writes++
		return nil
	})
	if err == nil || writes != 1 {
		t.Fatalf("writes=%d after failed commit: %v", writes, err)
	}
	recognitionError(t, r.st.ClaimRecognition(t.Context(), in, nil), ErrClaimLost)
	r.counts(t, 1, 1)
	r.attemptState(t, a, "armed")
	_, err = r.st.CleanUpRecognition(t.Context(), time.Now().Add(RecognitionBudget+2*time.Minute))
	recognitionOK(t, err)
	r.spend(t, 1, testPhotoReserve, 0)
}

func TestRecognitionConfirmedMealDeletionDoesNotAllowAnotherConfirm(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	r.store(t, a)
	in := model.NutritionMealInput{Items: []model.NutritionMealItemInput{
		{FoodID: fixtureApple, Quantity: 100, Unit: "g"},
	}}
	confirm := func() (model.NutritionMeal, bool, error) {
		return r.st.ConfirmRecognition(t.Context(), r.user, a.ID, in, nil, time.Now(), func(tx pgx.Tx) error {
			return RequireRecognitionHealth(t.Context(), tx, r.user, recognitionTestPolicy)
		})
	}
	meal, created, err := confirm()
	recognitionOK(t, err)
	if !created {
		t.Fatal("initial confirm did not create a meal")
	}
	r.exec(t, `DELETE FROM nutrition.meals WHERE id=$1`, meal.ID)
	_, created, err = confirm()
	recognitionError(t, err, ErrNotFound)
	if created || count(t, r.db, `SELECT count(*) FROM nutrition.meals WHERE user_id=$1`, r.user) != 0 {
		t.Fatal("confirm replay re-created the deleted meal")
	}
}

func TestRecognitionUsageDoesNotDoubleCountStoredCall(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil))
	usage := RecognitionUsage{At: a.AdmittedAt, InputTokens: 10, OutputTokens: 5, CostMicroUSD: 3}
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, usage))
	_, err := r.st.StoreRecognitionDraft(t.Context(), r.draft(a))
	recognitionOK(t, err)
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, usage))
	if got := count(t, r.db, "SELECT calls FROM nutrition_recognition_usage WHERE user_id=$1", r.user); got != 1 {
		t.Fatalf("usage recorded a stored call twice: %d", got)
	}
	if got := count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND calls=1 AND cost_micro_usd=3`); got != 1 {
		t.Fatal("global spend counted a stored call twice")
	}
}

func TestRecognitionLegacyHealthConsentTransactions(t *testing.T) {
	r := recognitionTest(t, true, true)
	unclaimed := r.admit(t, r.input(t))
	claimed := r.admit(t, r.input(t))
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(claimed), nil))
	// The fixture only needs a draft on the armed admission. Leave its
	// receipt armed so withdrawal must preserve its reservation.
	_, err := r.st.StoreRecognitionDraft(t.Context(), r.draft(claimed))
	recognitionOK(t, err)
	r.spend(t, 0, 0, 2*testPhotoReserve)

	// These are the SQL statements of the pre-D2 API on origin/main,
	// including the apply lock, upstream erasures and consent revision bump.
	const legacyLock = `SELECT pg_advisory_xact_lock(7419005, hashtext($1::text))`
	const legacyEventAt = `SELECT GREATEST(clock_timestamp(),
	(SELECT max(GREATEST(granted_at, COALESCE(revoked_at, granted_at))) FROM public.consents
	  WHERE user_id=$1 AND kind='health_processing') + interval '1 microsecond')`
	const legacyBump = `UPDATE public.users SET consent_rev = consent_rev + 1 WHERE id=$1`
	legacyTx := func(run func(pgx.Tx) error) {
		t.Helper()
		recognitionOK(t, pgx.BeginFunc(t.Context(), r.db, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "SET LOCAL ROLE ryft_api"); err != nil {
				return err
			}
			if _, err := tx.Exec(t.Context(), legacyLock, r.user); err != nil {
				return err
			}
			return run(tx)
		}))
	}
	before := r.state(t, r.user)
	legacyTx(func(tx pgx.Tx) error {
		for _, sql := range []string{
			`UPDATE consents SET revoked_at = (` + legacyEventAt + `)
			WHERE user_id=$1 AND kind='health_processing' AND revoked_at IS NULL`,
			`DELETE FROM ryft_age_weeks WHERE user_id=$1`,
			`UPDATE daily_scores SET details = details - 'heart_zone_minutes' - 'hr_minutes_awake' WHERE user_id=$1 AND details ?| array['heart_zone_minutes','hr_minutes_awake']`,
			`DELETE FROM coach_decisions WHERE user_id=$1`,
			`DELETE FROM coach_decision_pending WHERE user_id=$1`,
			`DELETE FROM notifications_sent WHERE user_id=$1 AND category='COACH_GUARDRAIL'`,
			`DELETE FROM coach_guardrail_periods WHERE user_id=$1`,
			legacyBump,
		} {
			if _, err := tx.Exec(t.Context(), sql, r.user); err != nil {
				return err
			}
		}
		return nil
	})
	r.counts(t, 0, 1)
	if count(t, r.db, `SELECT count(*) FROM nutrition_recognition_drafts WHERE user_id=$1`, r.user) != 0 {
		t.Fatal("legacy withdrawal left a draft")
	}
	r.attemptState(t, unclaimed, "released")
	r.attemptState(t, claimed, "armed")
	r.spend(t, 0, 0, testPhotoReserve)

	assertRotated := func(before, after model.AIConsentPurposeState) {
		t.Helper()
		revision, err := base64.RawURLEncoding.DecodeString(after.Revision)
		if err != nil || len(revision) != 16 || before.Revision == after.Revision ||
			!reflect.DeepEqual(before.Choice, after.Choice) || !reflect.DeepEqual(before.PolicyVersion, after.PolicyVersion) ||
			!reflect.DeepEqual(before.DecidedAt, after.DecidedAt) {
			t.Fatal("health event did not replace just the existing opaque revision")
		}
	}
	withdrawn := r.state(t, r.user)
	assertRotated(before, withdrawn)
	legacyTx(func(tx pgx.Tx) error {
		var grantID int64
		if err := tx.QueryRow(t.Context(), `INSERT INTO consents (user_id, kind, policy_version, app_version, granted_at)
			VALUES ($1, 'health_processing', $2, $3, (`+legacyEventAt+`)) RETURNING id`,
			r.user, recognitionTestPolicy, nil).Scan(&grantID); err != nil {
			return err
		}
		if _, err := tx.Exec(t.Context(), `DELETE FROM coach_decision_pending WHERE user_id=$1`, r.user); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), legacyBump, r.user)
		return err
	})
	granted := r.state(t, r.user)
	assertRotated(withdrawn, granted)

	// 0125: ingest cannot advance the health revision or rotate the AI grant.
	err = pgx.BeginFunc(t.Context(), r.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(t.Context(), "SET LOCAL ROLE ryft_ingest"); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), legacyBump, r.user)
		return err
	})
	var denied *pgconn.PgError
	if !errors.As(err, &denied) || denied.Code != "42501" {
		t.Fatalf("ingest health revision: expected insufficient privilege, got %v", err)
	}
	ingest := r.state(t, r.user)
	if !reflect.DeepEqual(granted, ingest) {
		t.Fatal("refused ingest write changed the AI grant")
	}
	// The schema owner's consent smoke script uses the same revision bump.
	r.exec(t, legacyBump, r.user)
	assertRotated(ingest, r.state(t, r.user))
}

func TestRecognitionAdmissionReadsLiveRollout(t *testing.T) {
	r := recognitionTest(t, true, false)
	ctx := t.Context()
	r.grant(t, r.user)
	set := func(enabled bool, pct int, allowed ...uuid.UUID) {
		t.Helper()
		_, _, err := New(r.db).PutFlag(ctx, model.FeatureFlag{Key: model.FlagNutritionRecognition,
			Enabled: enabled, RolloutPct: pct, AllowUserIDs: allowed})
		recognitionOK(t, err)
	}
	bucket := flags.Bucket(r.user, model.FlagNutritionRecognition)
	set(true, bucket+1)
	_, err := r.st.AdmitRecognition(ctx, r.input(t))
	recognitionError(t, err, ErrAIConsentRequired)
	set(true, 0, r.user)
	a := r.admit(t, r.input(t))
	recognitionOK(t, r.st.RollbackAdmission(ctx, r.user, a.ID))
	set(true, bucket)
	_, err = r.st.AdmitRecognition(ctx, r.input(t))
	recognitionError(t, err, ErrGateClosed)
	set(false, 100, r.user)
	_, err = r.st.AdmitRecognition(ctx, r.input(t))
	recognitionError(t, err, ErrGateClosed)
	r.counts(t, 0, 0)
}
