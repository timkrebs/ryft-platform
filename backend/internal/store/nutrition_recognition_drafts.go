package store

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

const recognitionDraftColumns = `id, state, failure_reason, input_method, consumed_at, timezone, meal_type, language,
	items, clarifications, generated_by, model, generated_at, created_at, expires_at, meal_id`

const clearRecognitionEchoes = `input_method=NULL, consumed_at=NULL, timezone=NULL, meal_type=NULL, language=NULL`
const clearRecognitionDraft = clearRecognitionEchoes + `, failure_reason=NULL, items='[]', clarifications='[]',
	generated_by=NULL, model=NULL, generated_at=NULL`

func scanRecognitionDraft(row pgx.Row) (model.NutritionRecognitionDraft, error) {
	var d model.NutritionRecognitionDraft
	err := row.Scan(&d.ID, &d.State, &d.FailureReason, &d.InputMethod, &d.ConsumedAt, &d.Timezone, &d.MealType, &d.Language,
		&d.Items, &d.Clarifications, &d.GeneratedBy, &d.Model, &d.GeneratedAt, &d.CreatedAt, &d.ExpiresAt, &d.MealID)
	return d, err
}

func recognitionTombstone(d model.NutritionRecognitionDraft, state string) model.NutritionRecognitionDraft {
	return model.NutritionRecognitionDraft{
		ID: d.ID, State: state, CreatedAt: d.CreatedAt, ExpiresAt: d.ExpiresAt, MealID: d.MealID,
		Items: []model.NutritionRecognitionItem{}, Clarifications: []string{},
	}
}

func recognitionDraftView(d model.NutritionRecognitionDraft, now time.Time) model.NutritionRecognitionDraft {
	switch d.State {
	case "expired", "confirmed", "discarded":
		return recognitionTombstone(d, d.State)
	}
	if !now.Before(d.ExpiresAt) {
		return recognitionTombstone(d, "expired")
	}
	return d
}

func recognitionDraftWithEchoes(d model.NutritionRecognitionDraft, a RecognitionAdmission) model.NutritionRecognitionDraft {
	d.ID, d.CreatedAt, d.ExpiresAt, d.MealID = a.ID, a.AdmittedAt, a.AdmittedAt.Add(recognitionLifetime), nil
	d.InputMethod, d.ConsumedAt, d.Timezone, d.MealType, d.Language = a.InputMethod, a.ConsumedAt, a.Timezone, a.MealType, a.Language
	if d.Items == nil {
		d.Items = []model.NutritionRecognitionItem{}
	}
	if d.Clarifications == nil {
		d.Clarifications = []string{}
	}
	return d
}

// The caller holds the admission lock. A claimed attempt can have sent even
// if its final transaction rolled back the write marker.
func persistRecoveredRecognitionDraft(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, now time.Time) (model.NutritionRecognitionDraft, error) {
	if a.ClaimedAt != nil && !a.usageRecorded {
		if err := lockRecognitionUsageAccount(ctx, tx, a.UserID); err != nil {
			return model.NutritionRecognitionDraft{}, err
		}
		if _, err := settleRecognitionSpend(ctx, tx, a.AttemptID, nil); err != nil {
			return model.NutritionRecognitionDraft{}, err
		}
		if err := recordRecognitionAccountUsage(ctx, tx, a); err != nil {
			return model.NutritionRecognitionDraft{}, err
		}
	}
	timeout := "timeout"
	d := recognitionDraftWithEchoes(model.NutritionRecognitionDraft{State: "failed", FailureReason: &timeout}, a)
	return persistRecognitionDraft(ctx, tx, a, recognitionDraftView(d, now), nil)
}

func persistRecognitionDraft(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, d model.NutritionRecognitionDraft,
	ordinary []model.NutritionRecognitionItem,
) (model.NutritionRecognitionDraft, error) {
	redact := false
	personal := slices.ContainsFunc(d.Items, func(item model.NutritionRecognitionItem) bool {
		return slices.ContainsFunc(item.Candidates, func(candidate model.NutritionRecognitionCandidate) bool {
			return slices.Contains(candidate.MatchBasis, model.RecognitionMatchPersonal)
		})
	})
	if personal {
		allowed, err := lockRecognitionMemoryRollout(ctx, tx, a.UserID)
		if err != nil {
			return model.NutritionRecognitionDraft{}, err
		}
		if allowed {
			err := tx.QueryRow(ctx, `SELECT COALESCE(recognition_memory_revision=$2::bigint,false) FROM users WHERE id=$1`,
				a.UserID, a.memoryRevision).Scan(&allowed)
			if err != nil {
				return model.NutritionRecognitionDraft{}, err
			}
		}
		if !allowed {
			if ordinary != nil {
				d.Items = ordinary
			} else {
				redact = true
			}
		}
	}
	items, err := json.Marshal(d.Items)
	if err != nil {
		return model.NutritionRecognitionDraft{}, err
	}
	clarifications, err := json.Marshal(d.Clarifications)
	if err != nil {
		return model.NutritionRecognitionDraft{}, err
	}
	out, err := scanRecognitionDraft(tx.QueryRow(ctx, `INSERT INTO nutrition_recognition_drafts
		(user_id, id, state, failure_reason, input_method, consumed_at, timezone, meal_type, language, items, clarifications,
		 generated_by, model, generated_at, created_at, expires_at, recognition_memory_revision)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,
			CASE WHEN $18 THEN public.redact_meal_photo_personal_candidates($10::jsonb) ELSE $10::jsonb END,
			$11::jsonb,$12,$13,$14,$15,$16,$17)
		RETURNING `+recognitionDraftColumns, a.UserID, d.ID, d.State, d.FailureReason, d.InputMethod, d.ConsumedAt, d.Timezone,
		d.MealType, d.Language, string(items), string(clarifications), d.GeneratedBy, d.Model, d.GeneratedAt, d.CreatedAt, d.ExpiresAt,
		a.memoryRevision, redact))
	if err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET drafted=true, market=NULL, `+clearRecognitionEchoes+
		` WHERE user_id=$1 AND id=$2`, a.UserID, d.ID)
	return out, err
}

func readRecognitionDraft(ctx context.Context, tx pgx.Tx, user, id uuid.UUID, lock bool) (model.NutritionRecognitionDraft, error) {
	q := `SELECT ` + recognitionDraftColumns + ` FROM nutrition_recognition_drafts WHERE user_id=$1 AND id=$2`
	if lock {
		q += ` FOR UPDATE`
	}
	d, err := scanRecognitionDraft(tx.QueryRow(ctx, q, user, id))
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return d, err
}

// RecognitionReplayInput identifies an existing request.
type RecognitionReplayInput struct {
	UserID, ClientRequestID uuid.UUID
	Now                     time.Time
}

// RecognitionReplay resolves an existing request without considering the
// incoming image or its echoes. After the budget, it persists crash recovery.
func (s *Store) RecognitionReplay(ctx context.Context, in RecognitionReplayInput) (draft model.NutritionRecognitionDraft, inflight, found bool, err error) {
	err = s.withApplyLock(ctx, in.UserID, func(tx pgx.Tx) error {
		a, err := scanRecognitionAdmission(tx.QueryRow(ctx, `SELECT `+recognitionAdmissionColumns+
			` FROM nutrition_recognition_admissions WHERE user_id=$1 AND client_request_id=$2 FOR UPDATE`, in.UserID, in.ClientRequestID))
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		if a.Drafted {
			draft, err = readRecognitionDraft(ctx, tx, a.UserID, a.ID, false)
			draft = recognitionDraftView(draft, in.Now)
			return err
		}
		if in.Now.Before(a.AdmittedAt.Add(RecognitionBudget)) {
			inflight = true
			return nil
		}
		draft, err = persistRecoveredRecognitionDraft(ctx, tx, a, in.Now)
		return err
	})
	return
}

// RecognitionUsage describes the token counts and cost of one provider call.
// At preserves the dispatch time if the final write marker failed to commit.
type RecognitionUsage struct {
	At                                      time.Time
	InputTokens, OutputTokens, CostMicroUSD int64
}

func (u RecognitionUsage) billingMonth() string {
	at := u.At
	if at.IsZero() {
		at = time.Now()
	}
	return recognitionMonth(at).Format(time.DateOnly)
}

// RecognitionDraftInput supplies the answer for a recognition admission.
type RecognitionDraftInput struct {
	Admission RecognitionAdmission
	Policy    RecognitionPolicy
	Draft     model.NutritionRecognitionDraft // Only the answer fields are used.
	// OrdinaryItems carries the same items with the original catalog ranking and amounts.
	OrdinaryItems []model.NutritionRecognitionItem
}

// StoreRecognitionDraft accepts an answer only while both admitting grants are
// current. RecordRecognitionAttemptUsage accounts for the call separately.
func (s *Store) StoreRecognitionDraft(ctx context.Context, in RecognitionDraftInput) (model.NutritionRecognitionDraft, error) {
	var d model.NutritionRecognitionDraft
	err := s.withApplyLock(ctx, in.Admission.UserID, func(tx pgx.Tx) error {
		a, err := scanRecognitionAdmission(tx.QueryRow(ctx, `SELECT `+recognitionAdmissionColumns+
			` FROM nutrition_recognition_admissions WHERE user_id=$1 AND id=$2 FOR UPDATE`, in.Admission.UserID, in.Admission.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			if _, err := checkRecognitionGrants(ctx, tx, in.Admission, in.Policy); err != nil {
				return err
			}
			return ErrClaimLost
		}
		if err != nil {
			return err
		}
		if _, err := checkRecognitionGrants(ctx, tx, a, in.Policy); err != nil {
			return err
		}
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return err
		}
		if a.Drafted {
			d, err = readRecognitionDraft(ctx, tx, a.UserID, a.ID, false)
		} else if !now.Before(a.AdmittedAt.Add(RecognitionBudget)) {
			d, err = persistRecoveredRecognitionDraft(ctx, tx, a, now)
		} else {
			d, err = persistRecognitionDraft(ctx, tx, a, recognitionDraftWithEchoes(in.Draft, a), in.OrdinaryItems)
		}
		if err != nil {
			return err
		}
		d = recognitionDraftView(d, now)
		return nil
	})
	if err != nil {
		return model.NutritionRecognitionDraft{}, err
	}
	return d, nil
}

// RecordRecognitionAttemptUsage commits global spend before taking any
// account locks for the separate per-account usage write. The global charge
// survives erasure and is idempotent by attempt ID.
func (s *Store) RecordRecognitionAttemptUsage(ctx context.Context, admission RecognitionAdmission, usage RecognitionUsage) error {
	var settled bool
	if err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var err error
		settled, err = settleRecognitionSpend(ctx, tx, admission.AttemptID, &usage)
		return err
	}); err != nil {
		return err
	}
	a := RecognitionAdmission{ID: admission.ID, UserID: admission.UserID, AttemptID: admission.AttemptID}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := lockRecognitionUsageAccount(ctx, tx, a.UserID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT usage_recorded,write_started_at FROM nutrition_recognition_admissions
			WHERE user_id=$1 AND id=$2 FOR NO KEY UPDATE`, a.UserID, a.ID).Scan(&a.usageRecorded, &a.writeStartedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			// A withdrawal may erase the usage marker during the call. Only
			// the caller that posted the charge can count it without that marker.
			if !settled {
				return nil
			}
		} else if err != nil {
			return err
		}
		return recordRecognitionAccountUsage(ctx, tx, a)
	})
}

// Match deletion and merge's lock order. The usage row's foreign key
// would take this key share lock anyway.
func lockRecognitionUsageAccount(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	_, err := tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR KEY SHARE`, user)
	return err
}

// Callers lock the account (the apply lock or users row) and the admission
// before projecting the receipt. The receipt marker prevents double counting
// if withdrawal removes the admission between the tick and the handler.
func recordRecognitionAccountUsage(ctx context.Context, tx pgx.Tx, a RecognitionAdmission) error {
	if a.usageRecorded {
		return nil
	}
	var month string
	var u RecognitionUsage
	err := tx.QueryRow(ctx, `UPDATE model_spend_attempts SET account_usage_recorded=true
		WHERE id=$1 AND state='settled' AND NOT account_usage_recorded
		RETURNING COALESCE(date_trunc('month',$2::timestamptz AT TIME ZONE 'UTC')::date,reported_month,month)::text,
			input_tokens,output_tokens,cost_micro_usd`, a.AttemptID, a.writeStartedAt).
		Scan(&month, &u.InputTokens, &u.OutputTokens, &u.CostMicroUSD)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO nutrition_recognition_usage (user_id,month,calls,input_tokens,output_tokens,cost_micro_usd)
		SELECT id,$2::date,1,$3::bigint,$4::bigint,$5::bigint FROM users WHERE id=$1
		ON CONFLICT (user_id,month) DO UPDATE SET calls=nutrition_recognition_usage.calls+1,
			input_tokens=nutrition_recognition_usage.input_tokens+EXCLUDED.input_tokens,
			output_tokens=nutrition_recognition_usage.output_tokens+EXCLUDED.output_tokens,
			cost_micro_usd=nutrition_recognition_usage.cost_micro_usd+EXCLUDED.cost_micro_usd`, a.UserID, month, u.InputTokens,
		u.OutputTokens, u.CostMicroUSD); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET usage_recorded=true WHERE user_id=$1 AND id=$2`, a.UserID, a.ID)
	return err
}

// RecognitionDraft reads the consents and draft from one snapshot.
// Consent withdrawal and draft erasure commit in the same transaction.
func (s *Store) RecognitionDraft(ctx context.Context, user, id uuid.UUID, now time.Time, healthVersion string) (model.NutritionRecognitionDraft, error) {
	var draft model.NutritionRecognitionDraft
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := RequireRecognitionHealth(ctx, tx, user, healthVersion); err != nil {
			if errors.Is(err, ErrConsentRequired) {
				return ErrNotFound
			}
			return err
		}
		ai, err := currentMealPhotoConsent(ctx, tx, user)
		if err != nil {
			return err
		}
		if ai.Choice == nil || *ai.Choice != "granted" {
			return ErrNotFound
		}
		draft, err = readRecognitionDraft(ctx, tx, user, id, false)
		return err
	})
	return recognitionDraftView(draft, now), err
}

const recognitionOpenStates = `('ready','no_food','failed')`

// DiscardRecognitionDraft erases an open draft's contents. Foreign, missing
// and already closed drafts are idempotent successes.
func (s *Store) DiscardRecognitionDraft(ctx context.Context, user, id uuid.UUID) error {
	return s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE nutrition_recognition_drafts SET
			state=CASE WHEN expires_at<=clock_timestamp() THEN 'expired' ELSE 'discarded' END, `+clearRecognitionDraft+
			` WHERE user_id=$1 AND id=$2 AND state IN `+recognitionOpenStates, user, id)
		return err
	})
}

// ConfirmRecognition writes the meal and its link on the tombstone atomically.
// healthOK applies the ordinary meal write's consent rule in this transaction.
// Use a nil callback only when that rule permits writes without a grant.
func (s *Store) ConfirmRecognition(ctx context.Context, user, id uuid.UUID, in model.NutritionMealInput,
	unedited map[int]bool, now time.Time, healthOK func(pgx.Tx) error) (model.NutritionMeal, bool, error) {
	return s.confirmRecognition(ctx, user, id, now, healthOK, nil, nil, func(model.NutritionRecognitionDraft) (model.NutritionMealInput, map[int]bool, error) {
		return in, unedited, nil
	})
}

// ConfirmRecognitionItems resolves provenance against the same locked draft that
// supplies the meal echoes and becomes the tombstone.
func (s *Store) ConfirmRecognitionItems(ctx context.Context, user, id uuid.UUID, body model.NutritionRecognitionConfirm,
	now time.Time, healthOK func(pgx.Tx) error, memory *RecognitionPolicy) (model.NutritionMeal, bool, error) {
	return s.confirmRecognition(ctx, user, id, now, healthOK, memory, body.Items, func(d model.NutritionRecognitionDraft) (model.NutritionMealInput, map[int]bool, error) {
		in := model.NutritionMealInput{Items: make([]model.NutritionMealItemInput, len(body.Items))}
		if body.ConsumedAt != nil {
			in.ConsumedAt = *body.ConsumedAt
		}
		if body.Timezone != nil {
			in.Timezone = *body.Timezone
		}
		if body.MealType != nil {
			in.MealType = *body.MealType
		}
		if body.Name != nil {
			in.Name = *body.Name
		}
		if body.Notes != nil {
			in.Notes = *body.Notes
		}
		byID := make(map[uuid.UUID][]model.NutritionRecognitionCandidate, len(d.Items))
		for _, item := range d.Items {
			byID[item.ID] = item.Candidates
		}
		unedited := make(map[int]bool, len(body.Items))
		for i, item := range body.Items {
			line := model.NutritionMealItemInput{FoodID: item.FoodID, Quantity: item.Quantity, Unit: item.Unit, Portion: item.PortionID}
			if item.Language != nil {
				line.Language = *item.Language
			}
			in.Items[i] = line
			if item.DraftItemID == nil {
				continue
			}
			candidates, found := byID[*item.DraftItemID]
			if !found {
				return model.NutritionMealInput{}, nil, nutrition.ErrInvalid
			}
			delete(byID, *item.DraftItemID)
			unedited[i] = false
			for _, candidate := range candidates {
				p := candidate.ProposedPortion
				if candidate.FoodID == line.FoodID && p != nil && p.Quantity == line.Quantity && p.Unit == line.Unit &&
					samePhotoPortion(p.PortionID, line.Portion) {
					unedited[i] = true
					break
				}
			}
		}
		return in, unedited, nil
	})
}

func samePhotoPortion(a, b *uuid.UUID) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

func (s *Store) confirmRecognition(ctx context.Context, user, id uuid.UUID, now time.Time, healthOK func(pgx.Tx) error,
	memory *RecognitionPolicy, confirmed []model.NutritionRecognitionConfirmItem,
	input func(model.NutritionRecognitionDraft) (model.NutritionMealInput, map[int]bool, error)) (model.NutritionMeal, bool, error) {
	var meal model.NutritionMeal
	var created bool
	err := s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		if err := setNutritionScope(ctx, tx, user); err != nil {
			return err
		}
		d, err := readRecognitionDraft(ctx, tx, user, id, true)
		if err != nil {
			return err
		}
		if healthOK != nil {
			if err := healthOK(tx); err != nil {
				return err
			}
		}
		// Saving the meal is a diary write: re-read the diary flags after the grant, as CreateNutritionMeal does
		// (D478). A confirmed replay is refused too, like a replayed POST /meals.
		if err := requireDiaryFlags(ctx, tx, user); err != nil {
			return err
		}
		if d.State == "confirmed" {
			if d.MealID == nil {
				return ErrNotFound
			}
			meal, err = readNutritionMeal(ctx, tx, user, *d.MealID, false)
			return err
		}
		var txTime time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&txTime); err != nil {
			return err
		}
		if d.State != "ready" || !txTime.Before(d.ExpiresAt) || !now.Before(d.ExpiresAt) {
			return ErrRecognitionNotOpen
		}
		in, unedited, err := input(d)
		if err != nil {
			return err
		}
		if d.InputMethod == nil || d.ConsumedAt == nil || d.Timezone == nil || d.MealType == nil {
			return ErrRecognitionNotOpen
		}
		in.ClientRequestID, in.InputMethod = d.ID, *d.InputMethod
		if in.ConsumedAt.IsZero() {
			in.ConsumedAt = *d.ConsumedAt
		}
		if in.Timezone == "" {
			in.Timezone = *d.Timezone
		}
		if in.MealType == "" {
			in.MealType = *d.MealType
		}
		prepared, err := prepareNutritionMeal(in)
		if err != nil {
			return err
		}
		meal, created, err = createNutritionMealInTx(ctx, tx, user, prepared, unedited)
		if err != nil {
			return err
		}
		if !created {
			return ErrNutritionConflict
		}
		if memory != nil {
			learn, err := recognitionConfirmMayLearn(ctx, tx, user, id, *memory)
			if err != nil {
				return err
			}
			if learn {
				if err := recordRecognitionCorrections(ctx, tx, user, d, confirmed, meal.Items, txTime); err != nil {
					return err
				}
			}
		}
		_, err = tx.Exec(ctx, `UPDATE nutrition_recognition_drafts SET state='confirmed', meal_id=$3, `+clearRecognitionDraft+
			` WHERE user_id=$1 AND id=$2`, user, id, meal.ID)
		return err
	})
	if err != nil {
		return model.NutritionMeal{}, false, err
	}
	return meal, created, nil
}
