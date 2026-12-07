package store

import (
	"context"
	"encoding/json"
	"errors"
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

// The caller holds the admission row lock, which serializes recovery and normal accounting.
func persistRecoveredRecognitionDraft(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, now time.Time,
	estimate RecognitionUsage) (model.NutritionRecognitionDraft, error) {
	if a.writeStarted && !a.usageRecorded {
		estimate.At = a.AdmittedAt
		month := estimate.billingMonth(a.writeStartedAt)
		if err := recordRecognitionSpend(ctx, tx, a, month, estimate.CostMicroUSD); err != nil {
			return model.NutritionRecognitionDraft{}, err
		}
		if err := recordRecognitionAccountUsage(ctx, tx, a, month, estimate); err != nil {
			return model.NutritionRecognitionDraft{}, err
		}
	}
	timeout := "timeout"
	d := recognitionDraftWithEchoes(model.NutritionRecognitionDraft{State: "failed", FailureReason: &timeout}, a)
	return persistRecognitionDraft(ctx, tx, a.UserID, recognitionDraftView(d, now))
}

func persistRecognitionDraft(ctx context.Context, tx pgx.Tx, user uuid.UUID, d model.NutritionRecognitionDraft) (model.NutritionRecognitionDraft, error) {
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
		 generated_by, model, generated_at, created_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10::jsonb,$11::jsonb,$12,$13,$14,$15,$16)
		RETURNING `+recognitionDraftColumns, user, d.ID, d.State, d.FailureReason, d.InputMethod, d.ConsumedAt, d.Timezone,
		d.MealType, d.Language, string(items), string(clarifications), d.GeneratedBy, d.Model, d.GeneratedAt, d.CreatedAt, d.ExpiresAt))
	if err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET drafted=true, market=NULL, `+clearRecognitionEchoes+
		` WHERE user_id=$1 AND id=$2`, user, d.ID)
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

// RecognitionReplayInput supplies the request identity and the usage estimate
// for a dispatch that has to be recovered after the budget expires.
type RecognitionReplayInput struct {
	UserID, ClientRequestID uuid.UUID
	Now                     time.Time
	EstimatedUsage          RecognitionUsage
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
		draft, err = persistRecoveredRecognitionDraft(ctx, tx, a, in.Now, in.EstimatedUsage)
		return err
	})
	return
}

// RecognitionUsage describes a single provider call. Without a persisted send
// time, At selects the UTC billing month. A zero At uses the recording time.
type RecognitionUsage struct {
	At                                      time.Time
	InputTokens, OutputTokens, CostMicroUSD int64
}

func (u RecognitionUsage) billingMonth(writeStartedAt *time.Time) string {
	at := u.At
	if writeStartedAt != nil {
		at = *writeStartedAt
	}
	if at.IsZero() {
		at = time.Now()
	}
	return recognitionMonth(at).Format(time.DateOnly)
}

// RecognitionDraftInput supplies the answer for a recognition admission.
type RecognitionDraftInput struct {
	Admission      RecognitionAdmission
	Policy         RecognitionPolicy
	Draft          model.NutritionRecognitionDraft // Only the answer fields are used.
	EstimatedUsage RecognitionUsage                // Used for recovery after the budget.
}

// StoreRecognitionDraft accepts an answer only while both admitting grants are
// current. RecordRecognitionAttemptUsage accounts for the call separately.
func (s *Store) StoreRecognitionDraft(ctx context.Context, in RecognitionDraftInput) (model.NutritionRecognitionDraft, error) {
	var d model.NutritionRecognitionDraft
	err := s.withApplyLock(ctx, in.Admission.UserID, func(tx pgx.Tx) error {
		a, err := scanRecognitionAdmission(tx.QueryRow(ctx, `SELECT `+recognitionAdmissionColumns+
			` FROM nutrition_recognition_admissions WHERE user_id=$1 AND id=$2 FOR UPDATE`, in.Admission.UserID, in.Admission.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			if err := checkRecognitionGrants(ctx, tx, in.Admission, in.Policy); err != nil {
				return err
			}
			return ErrClaimLost
		}
		if err != nil {
			return err
		}
		if err := checkRecognitionGrants(ctx, tx, a, in.Policy); err != nil {
			return err
		}
		var now time.Time
		if err := tx.QueryRow(ctx, `SELECT clock_timestamp()`).Scan(&now); err != nil {
			return err
		}
		if a.Drafted {
			d, err = readRecognitionDraft(ctx, tx, a.UserID, a.ID, false)
		} else if !now.Before(a.AdmittedAt.Add(RecognitionBudget)) {
			d, err = persistRecoveredRecognitionDraft(ctx, tx, a, now, in.EstimatedUsage)
		} else {
			d, err = persistRecognitionDraft(ctx, tx, a.UserID, recognitionDraftWithEchoes(in.Draft, a))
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

// RecordRecognitionAttemptUsage accounts for one call independently of the
// apply lock and draft. It commits global spend before taking a users row lock
// for per-account usage. A surviving admission guards against double counting.
// The global bill still counts if the account or admission was erased.
func (s *Store) RecordRecognitionAttemptUsage(ctx context.Context, admission RecognitionAdmission, usage RecognitionUsage) error {
	a := RecognitionAdmission{ID: admission.ID, UserID: admission.UserID}
	var month string
	if err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT spend_recorded,write_started_at FROM nutrition_recognition_admissions
			WHERE user_id=$1 AND id=$2 FOR NO KEY UPDATE`, a.UserID, a.ID).Scan(&a.spendRecorded, &a.writeStartedAt)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		month = usage.billingMonth(a.writeStartedAt)
		return recordRecognitionSpend(ctx, tx, a, month, usage.CostMicroUSD)
	}); err != nil {
		return err
	}
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		// Match deletion and merge's lock order. Inserting a user's usage row
		// would take this key share lock through the foreign key anyway.
		if _, err := tx.Exec(ctx, `SELECT id FROM users WHERE id=$1 FOR KEY SHARE`, a.UserID); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT usage_recorded FROM nutrition_recognition_admissions WHERE user_id=$1 AND id=$2 FOR NO KEY UPDATE`,
			a.UserID, a.ID).Scan(&a.usageRecorded)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		return recordRecognitionAccountUsage(ctx, tx, a, month, usage)
	})
}

func recordRecognitionSpend(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, month string, cost int64) error {
	if a.spendRecorded {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO model_spend_monthly (purpose,month,calls,cost_micro_usd) VALUES ($1,$2::date,1,$3)
		ON CONFLICT (purpose,month) DO UPDATE SET calls=model_spend_monthly.calls+1,
			cost_micro_usd=model_spend_monthly.cost_micro_usd+EXCLUDED.cost_micro_usd`, model.AIPurposeMealPhoto, month, cost); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET spend_recorded=true WHERE user_id=$1 AND id=$2`, a.UserID, a.ID)
	return err
}

func recordRecognitionAccountUsage(ctx context.Context, tx pgx.Tx, a RecognitionAdmission, month string, u RecognitionUsage) error {
	if a.usageRecorded {
		return nil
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
	_, err := tx.Exec(ctx, `UPDATE nutrition_recognition_admissions SET usage_recorded=true WHERE user_id=$1 AND id=$2`, a.UserID, a.ID)
	return err
}

// RecognitionDraft returns the user-facing view even before cleanup has run.
func (s *Store) RecognitionDraft(ctx context.Context, user, id uuid.UUID, now time.Time) (model.NutritionRecognitionDraft, error) {
	d, err := scanRecognitionDraft(s.pool.QueryRow(ctx, `SELECT `+recognitionDraftColumns+
		` FROM nutrition_recognition_drafts WHERE user_id=$1 AND id=$2`, user, id))
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return recognitionDraftView(d, now), err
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
	return s.confirmRecognition(ctx, user, id, now, healthOK, func(model.NutritionRecognitionDraft) (model.NutritionMealInput, map[int]bool, error) {
		return in, unedited, nil
	})
}

// ConfirmRecognitionItems resolves provenance against the same locked draft that
// supplies the meal echoes and becomes the tombstone.
func (s *Store) ConfirmRecognitionItems(ctx context.Context, user, id uuid.UUID, body model.NutritionRecognitionConfirm,
	now time.Time, healthOK func(pgx.Tx) error) (model.NutritionMeal, bool, error) {
	return s.confirmRecognition(ctx, user, id, now, healthOK, func(d model.NutritionRecognitionDraft) (model.NutritionMealInput, map[int]bool, error) {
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
		_, err = tx.Exec(ctx, `UPDATE nutrition_recognition_drafts SET state='confirmed', meal_id=$3, `+clearRecognitionDraft+
			` WHERE user_id=$1 AND id=$2`, user, id, meal.ID)
		return err
	})
	if err != nil {
		return model.NutritionMeal{}, false, err
	}
	return meal, created, nil
}
