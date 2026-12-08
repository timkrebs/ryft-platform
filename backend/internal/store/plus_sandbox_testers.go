package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PlusSandboxTester is an account whose sandbox purchases count in allowlist mode.
type PlusSandboxTester struct {
	UserID  uuid.UUID `json:"user_id"`
	Reason  string    `json:"reason"`
	AddedBy string    `json:"added_by"`
	AddedAt time.Time `json:"added_at"`
}

// PlusSandboxTesters lists the sandbox testers by account ID.
func (s *Store) PlusSandboxTesters(ctx context.Context) ([]PlusSandboxTester, error) {
	rows, err := s.pool.Query(ctx, `SELECT user_id, reason, added_by, added_at FROM plus_sandbox_testers ORDER BY user_id`)
	if err != nil {
		return nil, err
	}
	testers, err := pgx.CollectRows(rows, pgx.RowToStructByPos[PlusSandboxTester])
	if testers == nil {
		testers = []PlusSandboxTester{}
	}
	return testers, err
}

// PutPlusSandboxTester adds an existing account or updates its reason.
func (s *Store) PutPlusSandboxTester(ctx context.Context, user uuid.UUID, reason, actor string) error {
	tag, err := s.pool.Exec(ctx, `INSERT INTO plus_sandbox_testers (user_id, reason, added_by)
		SELECT id, $2, $3 FROM users WHERE id=$1 FOR KEY SHARE
		ON CONFLICT (user_id) DO UPDATE SET reason=EXCLUDED.reason`, user, reason, actor)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// DeletePlusSandboxTester removes the entry if present.
func (s *Store) DeletePlusSandboxTester(ctx context.Context, user uuid.UUID) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM plus_sandbox_testers WHERE user_id=$1`, user)
	return err
}

// PlusSandboxListed reports current sandbox eligibility in allowlist mode.
func (s *Store) PlusSandboxListed(ctx context.Context, user uuid.UUID) (bool, error) {
	return plusSandboxListed(ctx, s.pool, user, false)
}

func plusSandboxListed(ctx context.Context, db plusReader, user uuid.UUID, lock bool) (bool, error) {
	query := `SELECT true FROM plus_sandbox_testers WHERE user_id=$1`
	if lock {
		query += ` FOR SHARE`
	}
	var listed bool
	err := db.QueryRow(ctx, query, user).Scan(&listed)
	if errors.Is(err, pgx.ErrNoRows) {
		err = nil
	}
	return listed, err
}
