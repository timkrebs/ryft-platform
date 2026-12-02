package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

// ErrProfileConsentRequired means the current policy grant does not cover a profile body write.
var ErrProfileConsentRequired = errors.New("profile consent required")

func requireProfileConsent(ctx context.Context, tx pgx.Tx, user uuid.UUID, namesProfileBody func(string) bool) error {
	// GrantConsent and RevokeConsent take this lock. At Read Committed the
	// SELECT sees any consent change that committed while we waited for it.
	if _, err := tx.Exec(ctx, lockApply, user); err != nil {
		return err
	}
	current, err := currentConsent(ctx, tx, user) // the one selection (currentConsentSQL, D319)
	if err != nil {
		return err
	}
	if current == nil || !namesProfileBody(current.PolicyVersion) {
		return ErrProfileConsentRequired
	}
	return nil
}

// FitnessTypesEnabled evaluates the account's sync.fitness_types flag. A missing row is off.
func (s *Store) FitnessTypesEnabled(ctx context.Context, user uuid.UUID) (bool, error) {
	return fitnessTypesOn(ctx, s.pool, user)
}

func fitnessTypesOn(ctx context.Context, q querier, user uuid.UUID) (bool, error) {
	f, err := scanFlag(q.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1`, model.FlagSyncFitnessTypes))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil && flags.On(f, user), err
}

// HealthKitWeighIn returns the newest HealthKit body mass and its measurement time.
// A nil weight means the account has no eligible sample.
func (s *Store) HealthKitWeighIn(ctx context.Context, user uuid.UUID) (*float64, time.Time, error) {
	return healthKitWeighIn(ctx, s.pool, user)
}

func healthKitWeighIn(ctx context.Context, q querier, user uuid.UUID) (*float64, time.Time, error) {
	// A profile PATCH runs this statement after taking lockApply. The
	// same eligible reading is compared against both profile weights.
	var kg float64
	var measuredAt time.Time
	err := q.QueryRow(ctx, `SELECT value, start_at FROM samples
		WHERE user_id=$1 AND type='body_mass' AND origin='healthkit' AND start_at <= statement_timestamp()
		  AND unit='kg' AND value BETWEEN 25 AND 350
		ORDER BY start_at DESC, id DESC LIMIT 1`, user).Scan(&kg, &measuredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	return &kg, measuredAt.UTC(), nil
}
