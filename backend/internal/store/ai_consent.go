package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

func newAIConsentRevision() string {
	var revision [16]byte
	rand.Read(revision[:])
	return base64.RawURLEncoding.EncodeToString(revision[:])
}

func (s *Store) withApplyLock(ctx context.Context, user uuid.UUID, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockApply, user); err != nil {
			return err
		}
		return fn(tx)
	})
}

const aiConsentColumns = `choice, policy_version, decided_at, revision`

func scanAIConsent(row pgx.Row) (model.AIConsentPurposeState, error) {
	var state model.AIConsentPurposeState
	err := row.Scan(&state.Choice, &state.PolicyVersion, &state.DecidedAt, &state.Revision)
	if state.DecidedAt != nil {
		at := state.DecidedAt.UTC()
		state.DecidedAt = &at
	}
	return state, err
}

// AIConsents returns the meal photo choice, creating its revision on the first read.
func (s *Store) AIConsents(ctx context.Context, user uuid.UUID) (map[string]model.AIConsentPurposeState, error) {
	var state model.AIConsentPurposeState
	// Read Committed gives the SELECT a fresh snapshot even when the INSERT
	// had to wait for a concurrent consent writer to create the row.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO ai_consents (user_id, purpose, revision)
			VALUES ($1, $2, $3) ON CONFLICT (user_id, purpose) DO NOTHING`,
			user, model.AIPurposeMealPhoto, newAIConsentRevision()); err != nil {
			return err
		}
		var err error
		state, err = scanAIConsent(tx.QueryRow(ctx, `SELECT `+aiConsentColumns+` FROM ai_consents WHERE user_id=$1 AND purpose=$2`,
			user, model.AIPurposeMealPhoto))
		return err
	})
	if err != nil {
		return nil, err
	}
	return map[string]model.AIConsentPurposeState{model.AIPurposeMealPhoto: state}, nil
}

// GrantAIConsent records a choice with the screen's revision in the UPDATE predicate.
// The caller validates the purpose, policy version, age and flag for its use. It honours the consent.grants
// pause (D432) like every grant: ErrConsentGrantsPaused.
func (s *Store) GrantAIConsent(ctx context.Context, user uuid.UUID, purpose, policyVersion, appVersion, revision string) error {
	return s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		if err := consentGrantsOpen(ctx, tx); err != nil {
			return err
		}
		return grantAIConsent(ctx, tx, user, purpose, policyVersion, appVersion, revision)
	})
}

// GrantMealPhotoAIConsent rechecks the recognition audience under a flag row lock before writing the grant. Like
// the health grant it honours the consent.grants pause (D432) first, before any write: ErrConsentGrantsPaused.
func (s *Store) GrantMealPhotoAIConsent(ctx context.Context, user uuid.UUID, policyVersion, appVersion, revision string) error {
	return s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		if err := consentGrantsOpen(ctx, tx); err != nil {
			return err
		}
		flag, err := scanFlag(tx.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1 FOR SHARE`,
			model.FlagNutritionRecognition))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrGateClosed
		}
		if err != nil {
			return err
		}
		if !flags.On(flag, user) {
			return ErrGateClosed
		}
		if !flags.OnAllowList(flag, user) && !model.NamesMealPhotoPublic(policyVersion) {
			return ErrAIConsentRequired
		}
		return grantAIConsent(ctx, tx, user, model.AIPurposeMealPhoto, policyVersion, appVersion, revision)
	})
}

func grantAIConsent(ctx context.Context, tx pgx.Tx, user uuid.UUID, purpose, policyVersion, appVersion, revision string) error {
	tag, err := tx.Exec(ctx, `UPDATE ai_consents
		SET choice='granted', policy_version=$3, app_version=$4, decided_at=GREATEST(clock_timestamp(), decided_at + interval '1 microsecond'),
		    revision=$6, updated_at=GREATEST(clock_timestamp(), updated_at)
		WHERE user_id=$1 AND purpose=$2 AND revision=$5`,
		user, purpose, policyVersion, appVersion, revision, newAIConsentRevision())
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrConsentChanged
	}
	return recordAIConsentChoice(ctx, tx, user, purpose)
}

// DeclineAIConsent records the choice unconditionally. Meal-photo withdrawal erases
// its recognition data before the same transaction releases the consent lock.
func (s *Store) DeclineAIConsent(ctx context.Context, user uuid.UUID, purpose, policyVersion, appVersion string) error {
	return s.withApplyLock(ctx, user, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO ai_consents (user_id, purpose, choice, policy_version, app_version, decided_at, revision)
			VALUES ($1, $2, 'declined', $3, $4, clock_timestamp(), $5)
			ON CONFLICT (user_id, purpose) DO UPDATE SET choice=EXCLUDED.choice, policy_version=EXCLUDED.policy_version,
			    app_version=EXCLUDED.app_version, decided_at=GREATEST(EXCLUDED.decided_at, ai_consents.decided_at + interval '1 microsecond'),
			    revision=EXCLUDED.revision, updated_at=GREATEST(EXCLUDED.decided_at, ai_consents.updated_at)`,
			user, purpose, policyVersion, appVersion, newAIConsentRevision()); err != nil {
			return err
		}
		if err := recordAIConsentChoice(ctx, tx, user, purpose); err != nil {
			return err
		}
		if purpose == model.AIPurposeMealPhoto {
			return eraseRecognition(ctx, tx, user)
		}
		return nil
	})
}

func recordAIConsentChoice(ctx context.Context, tx pgx.Tx, user uuid.UUID, purpose string) error {
	_, err := tx.Exec(ctx, `INSERT INTO ai_consent_history (user_id, purpose, choice, policy_version, app_version, decided_at, revision)
		SELECT user_id, purpose, choice, policy_version, app_version, decided_at, revision
		FROM ai_consents WHERE user_id=$1 AND purpose=$2`, user, purpose)
	return err
}

func currentMealPhotoConsent(ctx context.Context, tx pgx.Tx, user uuid.UUID) (model.AIConsentPurposeState, error) {
	state, err := scanAIConsent(tx.QueryRow(ctx, `SELECT `+aiConsentColumns+` FROM ai_consents WHERE user_id=$1 AND purpose=$2`,
		user, model.AIPurposeMealPhoto))
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return state, err
}
