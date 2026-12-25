package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/flags"
	"github.com/timkrebs/ryft/internal/model"
)

// ErrCompanionConflict requires the client to reload before confirming another edit.
var ErrCompanionConflict = errors.New("companion revision conflict")

func readCompanion(ctx context.Context, q querier, user uuid.UUID) (model.CompanionPreference, uuid.UUID, error) {
	var p model.CompanionPreference
	var id uuid.UUID
	err := q.QueryRow(ctx, `SELECT kind,mode,motion,revision,request_id FROM companion_preferences WHERE user_id=$1`, user).Scan(&p.Kind, &p.Mode, &p.Motion, &p.Revision, &id)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.CompanionPreference{Mode: "unchosen"}, uuid.Nil, nil
	}
	return p, id, err
}

// Companion reads the account preference without initializing a row.
func (s *Store) Companion(ctx context.Context, user uuid.UUID) (model.CompanionPreference, error) {
	p, _, err := readCompanion(ctx, s.pool, user)
	return p, err
}

// PutCompanion serializes a confirmed edit with other edits and consent changes.
func (s *Store) PutCompanion(ctx context.Context, user uuid.UUID, grant *model.Consent, in model.CompanionPut) (model.CompanionPreference, error) {
	var out model.CompanionPreference
	if !in.Valid() {
		return out, errors.New("invalid preference")
	}
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		f, err := scanFlag(tx.QueryRow(ctx, `SELECT `+flagColumns+` FROM feature_flags WHERE key=$1 FOR SHARE`, model.FlagCompanion))
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !flags.On(f, user)) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if grant == nil {
			return ErrHealthKitConsentChanged
		}
		// The account lock covers the first write too, when there is no preference row yet.
		if err := lockGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		prev, id, err := readCompanion(ctx, tx, user)
		if err != nil {
			return err
		}
		out = model.CompanionPreference{Kind: *in.Kind, Mode: in.Mode, Motion: *in.Motion, Revision: *in.Revision + 1}
		if id == in.RequestID && prev == out {
			return nil
		}
		if id == in.RequestID || prev.Revision != *in.Revision {
			return ErrCompanionConflict
		}
		_, err = tx.Exec(ctx, `INSERT INTO companion_preferences (user_id,kind,mode,motion,revision,request_id)
   VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (user_id) DO UPDATE SET
   kind=EXCLUDED.kind,mode=EXCLUDED.mode,motion=EXCLUDED.motion,
   revision=EXCLUDED.revision,request_id=EXCLUDED.request_id`, user, out.Kind, out.Mode, out.Motion, out.Revision, in.RequestID)
		return err
	})
	return out, err
}
