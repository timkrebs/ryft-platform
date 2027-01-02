package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/timkrebs/ryft/internal/model"
)

// The configured sample prices are $0.10/$0.50 per million tokens.
const (
	testPhotoReserve     = 1790
	testPhotoInputBound  = 7651
	testPhotoOutputBound = 2048
)

func (r recognitionFixture) spend(t *testing.T, calls, cost, reserved int64) {
	t.Helper()
	var gotCalls, gotCost, gotReserved int64
	err := r.db.QueryRow(t.Context(), `SELECT calls, cost_micro_usd, reserved_micro_usd
		FROM model_spend_monthly WHERE purpose='meal_photo'`).Scan(&gotCalls, &gotCost, &gotReserved)
	if err != nil || gotCalls != calls || gotCost != cost || gotReserved != reserved {
		t.Fatalf("spend (calls, cost, reserved) = (%d, %d, %d), want (%d, %d, %d): %v",
			gotCalls, gotCost, gotReserved, calls, cost, reserved, err)
	}
}

func (r recognitionFixture) attemptState(t *testing.T, a RecognitionAdmission, want string) {
	t.Helper()
	var state string
	err := r.db.QueryRow(t.Context(), `SELECT state FROM model_spend_attempts WHERE id=$1`, a.AttemptID).Scan(&state)
	if err != nil || state != want {
		t.Fatalf("attempt state = %q, want %q: %v", state, want, err)
	}
}

func recognitionCeiling(t *testing.T, err error) {
	t.Helper()
	recognitionError(t, err, ErrCeiling)
	var limit *RecognitionLimitError
	if !errors.As(err, &limit) || limit.RetryAfter < 1 {
		t.Fatalf("ceiling response lacks Retry-After: %v", err)
	}
}

func TestRecognitionConcurrentSpendReservations(t *testing.T) {
	r := recognitionTest(t, true, true)
	third := uuid.New()
	_, err := r.st.EnsureUser(t.Context(), Identity{ID: third})
	recognitionOK(t, err)
	r.exec(t, `UPDATE users SET birth_year=2000 WHERE id=$1`, third)
	for _, user := range []uuid.UUID{r.other, third} {
		recognitionOK(t, r.st.GrantConsent(t.Context(), user, recognitionTestPolicy, nil))
		r.grant(t, user)
	}
	r.flag(t, model.FlagNutritionRecognition, r.user, r.other, third)
	// The diary is a single-account pilot (D483); nutrition.enabled opens the same admission leg for a cohort.
	r.flag(t, model.FlagNutrition, r.user, r.other, third)
	const fits = 3
	type result struct {
		a   RecognitionAdmission
		err error
	}
	start := make(chan struct{})
	done := make(chan result, 3*fits)
	for _, user := range []uuid.UUID{r.user, r.user, r.user, r.user, r.user, r.other, r.other, third, third} {
		in := r.input(t)
		in.UserID = user
		in.Request.AIConsentRevision = r.state(t, user).Revision
		in.CeilingMicroUSD = fits * testPhotoReserve
		go func() {
			<-start
			a, err := r.st.AdmitRecognition(t.Context(), in)
			done <- result{a, err}
		}()
	}
	close(start)
	var admitted []RecognitionAdmission
	for range 3 * fits {
		got := <-done
		if got.err == nil {
			admitted = append(admitted, got.a)
		} else {
			recognitionCeiling(t, got.err)
		}
	}
	if len(admitted) != fits {
		t.Fatalf("got %d admissions, want %d", len(admitted), fits)
	}
	r.spend(t, 0, 0, fits*testPhotoReserve)

	for _, a := range admitted {
		claim := r.dispatch(a)
		claim.CeilingMicroUSD = fits * testPhotoReserve
		recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
		recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))
		recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, recognitionTestUsage(a.AdmittedAt)))
	}
	r.spend(t, fits, fits*12, 0)
}

func TestRecognitionReservationMustFitRemainingBalance(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	claim := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, recognitionTestUsage(a.AdmittedAt)))

	in := r.input(t)
	in.CeilingMicroUSD = testPhotoReserve + 11
	recognitionCeiling(t, r.st.CheckRecognitionQuota(t.Context(), RecognitionQuotaInput{
		UserID: r.user, PhotoLimit: 20, UnsupportedLimit: 20, CeilingMicroUSD: in.CeilingMicroUSD, ReserveMicroUSD: in.Reservation.CostMicroUSD,
	}))
	_, err := r.st.AdmitRecognition(t.Context(), in)
	recognitionCeiling(t, err)
	r.counts(t, 1, 1)
	r.spend(t, 1, 12, 0)
}

func TestRecognitionSweepChargesSendAfterWithdrawal(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	claim := r.dispatch(a)
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))
	r.decline(t)
	r.counts(t, 0, 1)

	now := time.Now().Add(RecognitionBudget + 2*time.Minute)
	out, err := r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	if got := count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND calls=1`); got != 1 {
		t.Fatalf("sweep left %d month rows with one call after erasure, want 1", got)
	}
	r.spend(t, 1, testPhotoReserve, 0)
	r.attemptState(t, a, "settled")
	if out.SettledAttempts != 1 {
		t.Fatalf("sweep settled %d attempts, want 1", out.SettledAttempts)
	}
	out, err = r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	if out.SettledAttempts != 0 {
		t.Fatalf("second sweep settled %d attempts, want 0", out.SettledAttempts)
	}
	r.spend(t, 1, testPhotoReserve, 0)

	// A late handler sees the same attempt, even though its admission is gone.
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, recognitionTestUsage(a.AdmittedAt)))
	r.spend(t, 1, testPhotoReserve, 0)
}

func TestRecognitionSweepReleasesUnclaimedAndPrunesTerminalAttempts(t *testing.T) {
	r := recognitionTest(t, true, true)
	a := r.admit(t, r.input(t))
	now := time.Now().Add(RecognitionBudget + 2*time.Minute)
	out, err := r.st.CleanUpRecognition(t.Context(), now)
	recognitionOK(t, err)
	r.attemptState(t, a, "released")
	r.spend(t, 0, 0, 0)
	if out.ReleasedAttempts != 1 {
		t.Fatalf("sweep released %d attempts, want 1", out.ReleasedAttempts)
	}
	recognitionError(t, r.st.ClaimRecognition(t.Context(), r.dispatch(a), nil), ErrClaimLost)
	out, err = r.st.CleanUpRecognition(t.Context(), now.Add(recognitionRetention+time.Second))
	recognitionOK(t, err)
	if out.DeletedAttempts != 1 {
		t.Fatalf("sweep deleted %d attempts, want 1", out.DeletedAttempts)
	}
	r.spend(t, 0, 0, 0)
}

func TestRecognitionAccountErasureReleasesOnlyUnclaimedAttempts(t *testing.T) {
	for _, merge := range []bool{false, true} {
		name := "delete"
		if merge {
			name = "merge"
		}
		t.Run(name, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			unclaimed := r.admit(t, r.input(t))
			claimed := r.admit(t, r.input(t))
			recognitionOK(t, r.st.ClaimRecognition(t.Context(), r.dispatch(claimed), nil))

			if merge {
				_, err := r.st.MergeUsers(t.Context(), r.user, r.other, false)
				recognitionOK(t, err)
			} else {
				recognitionOK(t, r.st.DeleteUser(t.Context(), r.user))
			}
			r.counts(t, 0, 0)
			r.attemptState(t, unclaimed, "released")
			r.attemptState(t, claimed, "armed")
			r.spend(t, 0, 0, testPhotoReserve)
			usage := recognitionTestUsage(claimed.AdmittedAt)
			recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), claimed, usage))
			recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), claimed, usage))
			r.spend(t, 1, usage.CostMicroUSD, 0)
		})
	}
}

func TestRecognitionUnclaimedRefusalsRefundSpend(t *testing.T) {
	for _, withdraw := range []bool{false, true} {
		name := "rollback"
		if withdraw {
			name = "withdraw"
		}
		t.Run(name, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			a := r.admit(t, r.input(t))
			if withdraw {
				r.decline(t)
			} else {
				recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, a.ID))
				recognitionOK(t, r.st.RollbackAdmission(t.Context(), r.user, a.ID))
			}
			r.counts(t, 0, 0)
			r.attemptState(t, a, "released")
			r.spend(t, 0, 0, 0)
			_, err := r.st.CleanUpRecognition(t.Context(), time.Now().Add(RecognitionBudget+2*time.Minute))
			recognitionOK(t, err)
			r.spend(t, 0, 0, 0)
		})
	}
}

func TestRecognitionSettlementStaysWithinCeiling(t *testing.T) {
	r := recognitionTest(t, true, true)
	in := r.input(t)
	in.CeilingMicroUSD = testPhotoReserve
	a := r.admit(t, in)
	r.spend(t, 0, 0, testPhotoReserve)
	claim := r.dispatch(a)
	claim.CeilingMicroUSD = in.CeilingMicroUSD
	recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
	recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))

	usage := recognitionTestUsage(a.AdmittedAt)
	usage.InputTokens = testPhotoInputBound
	usage.OutputTokens = testPhotoOutputBound
	usage.CostMicroUSD = testPhotoReserve
	recognitionOK(t, r.st.RecordRecognitionAttemptUsage(t.Context(), a, usage))
	r.spend(t, 1, usage.CostMicroUSD, 0)
	if count(t, r.db, `SELECT count(*) FROM model_spend_monthly WHERE purpose='meal_photo' AND cost_micro_usd<=$1`,
		in.CeilingMicroUSD) != 1 {
		t.Fatal("usage within the bounds exceeded the ceiling")
	}
	in.Request.ClientRequestID = uuid.New()
	_, err := r.st.AdmitRecognition(t.Context(), in)
	recognitionCeiling(t, err)
}

func TestRecognitionTickRepairsAccountUsageBeforePruning(t *testing.T) {
	for _, scenario := range []string{"settled receipt", "settled receipt past retention", "swept armed attempt"} {
		t.Run(scenario, func(t *testing.T) {
			r := recognitionTest(t, true, true)
			in := r.input(t)
			a := r.admit(t, in)
			claim := r.dispatch(a)
			recognitionOK(t, r.st.ClaimRecognition(t.Context(), claim, nil))
			recognitionOK(t, r.st.FinalCheckRecognition(t.Context(), claim, nil, func(context.Context) error { return nil }))

			want := recognitionTestUsage(a.AdmittedAt)
			now := a.AdmittedAt.Add(RecognitionBudget + 2*time.Minute)
			if scenario == "swept armed attempt" {
				want = in.Reservation
			} else {
				// Stop after the global transaction, at the same boundary as a
				// process crash, without calling the account usage recorder.
				tx, err := r.db.Begin(t.Context())
				recognitionOK(t, err)
				defer func() { _ = tx.Rollback(t.Context()) }()
				settled, err := settleRecognitionSpend(t.Context(), tx, a.AttemptID, &want)
				recognitionOK(t, err)
				if !settled {
					t.Fatal("global charge did not settle")
				}
				recognitionOK(t, tx.Commit(t.Context()))
			}
			if scenario == "settled receipt past retention" {
				now = a.AdmittedAt.Add(recognitionRetention + time.Hour)
			}
			assertUsage := func(calls int64) {
				t.Helper()
				export, err := r.st.RecognitionExport(t.Context(), r.user, now)
				recognitionOK(t, err)
				if calls == 0 && len(export.Usage) == 0 {
					return
				}
				if len(export.Usage) != 1 || export.Usage[0].Calls != calls ||
					export.Usage[0].CostMicroUSD != want.CostMicroUSD ||
					export.Usage[0].InputTokens != want.InputTokens || export.Usage[0].OutputTokens != want.OutputTokens {
					t.Fatalf("usage = %+v, want %d call(s) with %d input, %d output and %d micro-USD",
						export.Usage, calls, want.InputTokens, want.OutputTokens, want.CostMicroUSD)
				}
			}
			assertUsage(0)
			out, err := r.st.CleanUpRecognition(t.Context(), now)
			recognitionOK(t, err)
			assertUsage(1)
			if out.RepairedUsage != 1 {
				t.Fatalf("tick repaired %d calls, want one", out.RepairedUsage)
			}
			r.spend(t, 1, want.CostMicroUSD, 0)
			if scenario == "settled receipt past retention" {
				if out.DeletedAdmissions != 1 || out.DeletedAttempts != 1 {
					t.Fatalf("cleanup pruned admissions/attempts = %d/%d, want 1/1", out.DeletedAdmissions, out.DeletedAttempts)
				}
			} else {
				again, err := r.st.CleanUpRecognition(t.Context(), now)
				recognitionOK(t, err)
				if again.RepairedUsage != 0 {
					t.Fatalf("second tick repaired %d calls, want zero", again.RepairedUsage)
				}
				assertUsage(1)
				_, inflight, found, err := r.replay(t, in.Request.ClientRequestID, now)
				recognitionOK(t, err)
				if inflight || !found {
					t.Fatal("replay did not find the recovered request")
				}
				assertUsage(1)
				now = now.Add(recognitionRetention + time.Hour)
			}
			_, err = r.st.CleanUpRecognition(t.Context(), now)
			recognitionOK(t, err)
			assertUsage(1)
			if count(t, r.db, `SELECT count(*) FROM nutrition_recognition_admissions WHERE id=$1`, a.ID) != 0 {
				t.Fatal("past-retention admission was not pruned")
			}
		})
	}
}

func TestRecognitionMonthlySpendReadsUTCAndPurpose(t *testing.T) {
	st, db := testStore(t)
	ctx := t.Context()
	if _, err := db.Exec(ctx, `INSERT INTO model_spend_monthly (purpose,month,calls,cost_micro_usd,reserved_micro_usd)
		VALUES ('meal_photo','2026-12-01',1,700,100), ('meal_photo','2027-01-01',1,900,0),
		       ('coach','2026-12-01',1,1000,0)`); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2027, 1, 1, 0, 30, 0, 0, time.FixedZone("test", 3600))
	got, err := st.RecognitionMonthlySpend(ctx, now)
	if err != nil || got != 800 {
		t.Errorf("December spend = %d, want 800: %v", got, err)
	}
	got, err = st.RecognitionMonthlySpend(ctx, now.AddDate(0, 2, 0))
	if err != nil || got != 0 {
		t.Errorf("empty month spend = %d, want 0: %v", got, err)
	}
}
