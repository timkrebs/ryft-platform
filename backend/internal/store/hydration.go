package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/hydration"
	"github.com/timkrebs/ryft/internal/model"
	"github.com/timkrebs/ryft/internal/nutrition"
)

// Hydration validation and write conflicts.
var (
	ErrHydrationInvalid    = errors.New("invalid hydration input")
	ErrHydrationRevision   = errors.New("hydration revision conflict")
	ErrHydrationConflict   = errors.New("hydration log conflicts with a saved record")
	ErrHydrationTagLimit   = errors.New("hydration tag limit reached")
	ErrHydrationTagDeleted = errors.New("hydration tag was deleted")
	ErrHydrationSyncReset  = errors.New("hydration sync reset required")

	errHydrationUnchanged = errors.New("hydration write made no change")
)

const (
	hydrationTagFields = `tag_id,name,volume_ml,drink_type,default_mode,caffeine_mg,revision,created_at,updated_at,deleted_at,change_seq`
	hydrationLogFields = `client_log_id,tag_id,volume_ml,drink_type,caffeine_mg,effective_hydration_ml,factor_version,
		logged_at,logged_at_offset_minutes,timezone,local_date::text,source,healthkit_sample_uuid,revision,
		created_at,updated_at,deleted_at,change_seq,create_fingerprint`
)

type hydrationTagRow struct {
	model.HydrationTag
	seq int64
}

func scanHydrationTag(row pgx.Row) (hydrationTagRow, error) {
	var t hydrationTagRow
	err := row.Scan(&t.TagID, &t.Name, &t.VolumeML, &t.DrinkType, &t.DefaultMode, &t.CaffeineMG,
		&t.Revision, &t.CreatedAt, &t.UpdatedAt, &t.DeletedAt, &t.seq)
	return t, err
}

type hydrationLogRow struct {
	model.HydrationLog
	seq         int64
	fingerprint []byte
}

func scanHydrationLog(row pgx.Row) (hydrationLogRow, error) {
	var l hydrationLogRow
	var offset *int16
	err := row.Scan(&l.ClientLogID, &l.TagID, &l.VolumeML, &l.DrinkType, &l.CaffeineMG,
		&l.EffectiveHydrationML, &l.FactorVersion, &l.LoggedAt, &offset, &l.Timezone, &l.LocalDate,
		&l.Source, &l.HealthKitSampleUUID, &l.Revision, &l.CreatedAt, &l.UpdatedAt, &l.DeletedAt, &l.seq, &l.fingerprint)
	if err == nil && l.LoggedAt != nil && offset != nil {
		l.LoggedAt = new(l.LoggedAt.In(time.FixedZone("", int(*offset)*60)))
	}
	return l, err
}

// hydrationWrite reserves the next sequence as the transaction's first write (D390, D395).
// A replay or a refused write rolls the reservation back. The account row lock
// orders this transaction with account erasure before any foreign key checks.
// Read Committed sees any withdrawal that commits while we wait for the consent lock.
// A gated write (tag put and restore, log create and patch) re-reads hydration.enabled after the grant (D478);
// deletes never read it, so erasure works with the flag off.
func (s *Store) hydrationWrite(ctx context.Context, user uuid.UUID, grant *model.Consent, gated bool, write func(pgx.Tx, int64) error) error {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if err := lockGrant(ctx, tx, user, grant); err != nil {
			return err
		}
		var exists bool
		err := tx.QueryRow(ctx, `SELECT true FROM users WHERE id=$1 FOR KEY SHARE`, user).Scan(&exists)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		// After the users row: account erasure locks that row before it edits the flags' allow-lists.
		if gated {
			if err := requireHydrationFlag(ctx, tx, user); err != nil {
				return err
			}
		}
		var seq int64
		// D396: record eligibility only when a gated write commits, even in consent mode off.
		err = tx.QueryRow(ctx, `INSERT INTO hydration_sync_state AS state (user_id,last_seq,eligible_at)
			VALUES ($1,1,CASE WHEN $2 THEN statement_timestamp() END)
			ON CONFLICT (user_id) DO UPDATE SET last_seq=state.last_seq+1,
				eligible_at=coalesce(excluded.eligible_at,state.eligible_at) RETURNING last_seq`, user, gated).Scan(&seq)
		if err != nil {
			return err
		}
		return write(tx, seq)
	})
	if errors.Is(err, errHydrationUnchanged) {
		return nil
	}
	return err
}

func hydrationCaffeineValid(value *float64) bool {
	return value == nil || *value >= 0 && *value <= 1000
}

// PutHydrationTag creates or updates a live sticker preset under the account sequence lock.
func (s *Store) PutHydrationTag(ctx context.Context, user uuid.UUID, grant *model.Consent, id uuid.UUID, in model.HydrationTagInput) (model.HydrationTag, bool, error) {
	return s.saveHydrationTag(ctx, user, grant, id, in, false)
}

// RestoreHydrationTag restores the preset at a known tombstone revision.
func (s *Store) RestoreHydrationTag(ctx context.Context, user uuid.UUID, grant *model.Consent, id uuid.UUID, in model.HydrationTagInput) (model.HydrationTag, error) {
	tag, _, err := s.saveHydrationTag(ctx, user, grant, id, in, true)
	return tag, err
}

func (s *Store) saveHydrationTag(ctx context.Context, user uuid.UUID, grant *model.Consent, id uuid.UUID, in model.HydrationTagInput, restore bool) (model.HydrationTag, bool, error) {
	in.Name = strings.TrimSpace(in.Name)
	if id == uuid.Nil || in.Revision == nil || *in.Revision < 0 || !utf8.ValidString(in.Name) || strings.ContainsRune(in.Name, 0) ||
		in.Name == "" || utf8.RuneCountInString(in.Name) > 60 || in.VolumeML < 50 || in.VolumeML > 3000 ||
		!hydration.KnownDrink(in.DrinkType) || in.DefaultMode != model.HydrationInstant && in.DefaultMode != model.HydrationAskHalf ||
		!hydrationCaffeineValid(in.CaffeineMG) {
		return model.HydrationTag{}, false, ErrHydrationInvalid
	}
	var out hydrationTagRow
	var created bool
	err := s.hydrationWrite(ctx, user, grant, true, func(tx pgx.Tx, seq int64) error {
		var err error
		out, err = scanHydrationTag(tx.QueryRow(ctx, `SELECT `+hydrationTagFields+`
			FROM hydration_tags WHERE user_id=$1 AND tag_id=$2`, user, id))
		created = errors.Is(err, pgx.ErrNoRows)
		revision := *in.Revision
		switch {
		case err != nil && !created:
			return err
		case created && restore:
			return ErrNotFound
		case created && revision != 0:
			return ErrHydrationRevision
		case created:
		case out.DeletedAt != nil:
			switch {
			case restore && revision == out.Revision:
			case !restore && revision == 0:
				return ErrHydrationTagDeleted
			default:
				return ErrHydrationRevision
			}
		case restore:
			if revision > 0 && revision == out.Revision-1 && sameHydrationTag(in, out.HydrationTag) {
				return errHydrationUnchanged
			}
			return ErrHydrationRevision
		case revision == 0:
			if sameHydrationTag(in, out.HydrationTag) {
				return errHydrationUnchanged
			}
			return ErrHydrationRevision
		case revision != out.Revision:
			return ErrHydrationRevision
		}
		if created || restore {
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM hydration_tags WHERE user_id=$1 AND deleted_at IS NULL`, user).Scan(&count); err != nil {
				return err
			}
			if count >= 100 {
				return ErrHydrationTagLimit
			}
		}
		out, err = scanHydrationTag(tx.QueryRow(ctx, `INSERT INTO hydration_tags AS tag
			(user_id,tag_id,name,volume_ml,drink_type,default_mode,caffeine_mg,revision,created_at,updated_at,change_seq)
			VALUES ($1,$2,$3,$4,$5,$6,$7,(SELECT revision_floor+1 FROM hydration_sync_state WHERE user_id=$1),statement_timestamp(),statement_timestamp(),$8)
			ON CONFLICT (user_id,tag_id) DO UPDATE SET name=excluded.name,volume_ml=excluded.volume_ml,
				drink_type=excluded.drink_type,default_mode=excluded.default_mode,caffeine_mg=excluded.caffeine_mg,
				revision=tag.revision+1,created_at=coalesce(tag.created_at,excluded.created_at),updated_at=excluded.updated_at,
				change_seq=excluded.change_seq,deleted_at=NULL
			RETURNING `+hydrationTagFields, user, id, in.Name, in.VolumeML, in.DrinkType, in.DefaultMode, in.CaffeineMG, seq))
		return err
	})
	return out.HydrationTag, created && err == nil, err
}

func sameHydrationTag(in model.HydrationTagInput, saved model.HydrationTag) bool {
	return in.Name == *saved.Name && in.VolumeML == *saved.VolumeML && in.DrinkType == *saved.DrinkType &&
		in.DefaultMode == *saved.DefaultMode && equalHydrationCaffeine(in.CaffeineMG, saved.CaffeineMG)
}

func equalHydrationCaffeine(a, b *float64) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// HydrationTag looks up one live sticker preset owned by the account.
func (s *Store) HydrationTag(ctx context.Context, user, id uuid.UUID) (model.HydrationTag, error) {
	out, err := scanHydrationTag(s.pool.QueryRow(ctx, `SELECT `+hydrationTagFields+`
		FROM hydration_tags WHERE user_id=$1 AND tag_id=$2 AND deleted_at IS NULL`, user, id))
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return out.HydrationTag, err
}

func hydrationTags(ctx context.Context, db querier, user uuid.UUID) ([]model.HydrationTag, error) {
	rows, err := db.Query(ctx, `SELECT `+hydrationTagFields+`
		FROM hydration_tags WHERE user_id=$1 AND deleted_at IS NULL ORDER BY created_at DESC, change_seq DESC`, user)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]model.HydrationTag{}, rows, func(row pgx.CollectableRow) (model.HydrationTag, error) {
		value, err := scanHydrationTag(row)
		return value.HydrationTag, err
	})
}

// HydrationTags lists the account’s live sticker presets, newest first.
func (s *Store) HydrationTags(ctx context.Context, user uuid.UUID) (model.HydrationTagList, error) {
	tags, err := hydrationTags(ctx, s.pool, user)
	return model.HydrationTagList{Tags: tags}, err
}

// DeleteHydrationTag erases the preset values and retains a tombstone if the tag existed.
func (s *Store) DeleteHydrationTag(ctx context.Context, user, id uuid.UUID, revision int) error {
	if revision < 1 || revision > math.MaxInt32 {
		return ErrHydrationInvalid
	}
	return s.hydrationWrite(ctx, user, nil, false, func(tx pgx.Tx, seq int64) error {
		var liveRevision int
		err := tx.QueryRow(ctx, `SELECT revision FROM hydration_tags
			WHERE user_id=$1 AND tag_id=$2 AND deleted_at IS NULL`, user, id).Scan(&liveRevision)
		if errors.Is(err, pgx.ErrNoRows) {
			return errHydrationUnchanged
		}
		if err != nil {
			return err
		}
		if liveRevision != revision {
			return ErrHydrationRevision
		}
		_, err = tx.Exec(ctx, `UPDATE hydration_tags SET name=NULL,volume_ml=NULL,drink_type=NULL,default_mode=NULL,
			caffeine_mg=NULL,created_at=NULL,updated_at=NULL,deleted_at=statement_timestamp(),
			erased_at=statement_timestamp(),erased_revision=revision+1,revision=revision+1,change_seq=$3
			WHERE user_id=$1 AND tag_id=$2`, user, id, seq)
		return err
	})
}

// CreateHydrationLog saves a drink once per account and client log ID.
func (s *Store) CreateHydrationLog(ctx context.Context, user uuid.UUID, grant *model.Consent, in model.HydrationLogInput) (model.HydrationLog, bool, error) {
	day, err := nutrition.LocalDate(in.LoggedAt, in.Timezone)
	_, offset := in.LoggedAt.Zone()
	if err != nil || offset%60 != 0 || offset/60 < -1439 || offset/60 > 1439 ||
		in.ClientLogID == uuid.Nil || in.TagID != nil && *in.TagID == uuid.Nil ||
		in.VolumeML < 1 || in.VolumeML > 5000 || !hydration.KnownDrink(in.DrinkType) || !hydrationCaffeineValid(in.CaffeineMG) ||
		!slices.Contains([]string{model.HydrationNFC, model.HydrationQuickAdd, model.HydrationManual}, in.Source) {
		return model.HydrationLog{}, false, ErrHydrationInvalid
	}
	// Hash the normalized create fields, including the numeric device offset.
	// Keep the fingerprint through a patch so replays return the current row.
	in.LoggedAt = in.LoggedAt.In(time.FixedZone("", offset))
	if in.CaffeineMG != nil && *in.CaffeineMG == 0 {
		in.CaffeineMG = new(0.0) // Both JSON spellings of zero are the same value.
	}
	data, err := json.Marshal(in)
	if err != nil {
		return model.HydrationLog{}, false, ErrHydrationInvalid
	}
	fingerprint := sha256.Sum256(data)
	var out hydrationLogRow
	var created bool
	err = s.hydrationWrite(ctx, user, grant, true, func(tx pgx.Tx, seq int64) error {
		var err error
		out, err = readHydrationLog(ctx, tx, user, in.ClientLogID)
		if err == nil {
			if out.DeletedAt != nil || !bytes.Equal(out.fingerprint, fingerprint[:]) {
				return ErrHydrationConflict
			}
			return errHydrationUnchanged
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		created = true
		out, err = scanHydrationLog(tx.QueryRow(ctx, `INSERT INTO hydration_logs
			(user_id,client_log_id,tag_id,volume_ml,drink_type,caffeine_mg,effective_hydration_ml,factor_version,
			logged_at,logged_at_offset_minutes,timezone,local_date,source,create_fingerprint,revision,created_at,updated_at,change_seq)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12::text::date,$13,$14,
				(SELECT revision_floor+1 FROM hydration_sync_state WHERE user_id=$1),statement_timestamp(),statement_timestamp(),$15)
			RETURNING `+hydrationLogFields, user, in.ClientLogID, in.TagID, in.VolumeML, in.DrinkType, in.CaffeineMG,
			hydration.EffectiveML(in.VolumeML, in.DrinkType), hydration.FormulaVersion, in.LoggedAt, offset/60,
			in.Timezone, day, in.Source, fingerprint[:], seq))
		return err
	})
	return out.HydrationLog, created && err == nil, err
}

func readHydrationLog(ctx context.Context, tx pgx.Tx, user, id uuid.UUID) (hydrationLogRow, error) {
	return scanHydrationLog(tx.QueryRow(ctx, `SELECT `+hydrationLogFields+`
		FROM hydration_logs WHERE user_id=$1 AND client_log_id=$2`, user, id))
}

// PatchHydrationLog edits the mutable fields of a drink at the supplied revision.
func (s *Store) PatchHydrationLog(ctx context.Context, user uuid.UUID, grant *model.Consent, id uuid.UUID, in model.HydrationLogPatch) (model.HydrationLog, error) {
	if in.Revision == nil || *in.Revision < 0 || in.VolumeML.Set && (in.VolumeML.Value == nil || *in.VolumeML.Value < 1 || *in.VolumeML.Value > 5000) ||
		!hydrationCaffeineValid(in.CaffeineMG.Value) || in.HealthKitSampleUUID.Value != nil && *in.HealthKitSampleUUID.Value == uuid.Nil {
		return model.HydrationLog{}, ErrHydrationInvalid
	}
	var out hydrationLogRow
	err := s.hydrationWrite(ctx, user, grant, true, func(tx pgx.Tx, seq int64) error {
		var err error
		out, err = readHydrationLog(ctx, tx, user, id)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			return ErrNotFound
		case err != nil:
			return err
		case out.DeletedAt != nil:
			return ErrHydrationConflict
		case out.Revision != *in.Revision:
			return ErrHydrationRevision
		}
		if in.VolumeML.Set {
			out.VolumeML = in.VolumeML.Value
		}
		if in.CaffeineMG.Set {
			out.CaffeineMG = in.CaffeineMG.Value
		}
		if in.HealthKitSampleUUID.Set {
			out.HealthKitSampleUUID = in.HealthKitSampleUUID.Value
		}
		out, err = scanHydrationLog(tx.QueryRow(ctx, `UPDATE hydration_logs SET volume_ml=$3,caffeine_mg=$4,
			healthkit_sample_uuid=$5,effective_hydration_ml=$6,factor_version=$7,revision=revision+1,
			updated_at=statement_timestamp(),change_seq=$8 WHERE user_id=$1 AND client_log_id=$2 RETURNING `+hydrationLogFields,
			user, id, out.VolumeML, out.CaffeineMG, out.HealthKitSampleUUID, hydration.EffectiveML(*out.VolumeML, *out.DrinkType),
			hydration.FormulaVersion, seq))
		return err
	})
	return out.HydrationLog, err
}

// DeleteHydrationLog always erases saved drinks. Eligibility and the cap apply only to
// tombstones for unknown IDs, checked under the account's sequence lock (D396).
func (s *Store) DeleteHydrationLog(ctx context.Context, user, id uuid.UUID, eligible bool) error {
	return s.hydrationWrite(ctx, user, nil, false, func(tx pgx.Tx, seq int64) error {
		result, err := tx.Exec(ctx, `UPDATE hydration_logs SET tag_id=NULL,volume_ml=NULL,drink_type=NULL,
			caffeine_mg=NULL,effective_hydration_ml=NULL,factor_version=NULL,logged_at=NULL,logged_at_offset_minutes=NULL,
			timezone=NULL,local_date=NULL,source=NULL,healthkit_sample_uuid=NULL,create_fingerprint=NULL,
			created_at=NULL,updated_at=NULL,deleted_at=statement_timestamp(),revision=revision+1,change_seq=$3
			WHERE user_id=$1 AND client_log_id=$2 AND deleted_at IS NULL`, user, id, seq)
		if err != nil || result.RowsAffected() != 0 {
			return err
		}
		result, err = tx.Exec(ctx, `INSERT INTO hydration_logs
			(user_id,client_log_id,revision,deleted_at,change_seq,unknown_delete)
			SELECT $1,$2,revision_floor+1,statement_timestamp(),$3,true
			FROM hydration_sync_state WHERE user_id=$1 AND ($4 OR eligible_at IS NOT NULL)
				AND (SELECT count(*) FROM hydration_logs WHERE user_id=$1 AND unknown_delete) < 1000
			ON CONFLICT (user_id,client_log_id) DO NOTHING`, user, id, seq, eligible)
		if err == nil && result.RowsAffected() == 0 {
			return errHydrationUnchanged
		}
		return err
	})
}

// PruneHydration runs one bounded, atomic retention batch (D396).
func (s *Store) PruneHydration(ctx context.Context, now time.Time) error {
	_, err := s.pool.Exec(ctx, `SELECT public.prune_hydration($1)`, now)
	return err
}

const (
	hydrationCursorVersion         byte = 1 // export and legacy changes
	hydrationChangeCursorVersion   byte = 2
	hydrationSnapshotCursorVersion byte = 3
)

var hydrationCursorEncoding = base64.RawURLEncoding.Strict()

// D396: a full snapshot can page through retained rows older than the prune watermark.
type hydrationCursor struct {
	generation uuid.UUID
	seq        int64
	watermark  int64 // nonzero while paging a full snapshot below the watermark
}

func (c hydrationCursor) encode() string {
	data := [33]byte{hydrationChangeCursorVersion}
	copy(data[1:17], c.generation[:])
	binary.BigEndian.PutUint64(data[17:25], uint64(c.seq))
	if c.watermark == 0 {
		return hydrationCursorEncoding.EncodeToString(data[:25])
	}
	data[0] = hydrationSnapshotCursorVersion
	binary.BigEndian.PutUint64(data[25:], uint64(c.watermark))
	return hydrationCursorEncoding.EncodeToString(data[:])
}

func parseHydrationChangeCursor(raw string) (hydrationCursor, error) {
	if len(raw) == hydrationCursorEncoding.EncodedLen(9) {
		data, err := parseHydrationCursor(raw, 9)
		if err == nil && binary.BigEndian.Uint64(data[1:]) <= math.MaxInt64 {
			return hydrationCursor{}, ErrHydrationSyncReset
		}
	}
	if len(raw) != hydrationCursorEncoding.EncodedLen(25) && len(raw) != hydrationCursorEncoding.EncodedLen(33) {
		return hydrationCursor{}, ErrHydrationInvalid
	}
	data, err := hydrationCursorEncoding.DecodeString(raw)
	if err != nil {
		return hydrationCursor{}, ErrHydrationInvalid
	}
	seq := binary.BigEndian.Uint64(data[17:25])
	if seq > math.MaxInt64 {
		return hydrationCursor{}, ErrHydrationInvalid
	}
	c := hydrationCursor{generation: uuid.UUID(data[1:17]), seq: int64(seq)}
	switch {
	case len(data) == 25 && data[0] == hydrationChangeCursorVersion:
		return c, nil
	case len(data) == 33 && data[0] == hydrationSnapshotCursorVersion:
		watermark := binary.BigEndian.Uint64(data[25:])
		if seq > 0 && seq < watermark && watermark <= math.MaxInt64 {
			c.watermark = int64(watermark)
			return c, nil
		}
	}
	return hydrationCursor{}, ErrHydrationInvalid
}

func parseHydrationCursor(raw string, size int) ([]byte, error) {
	if len(raw) != hydrationCursorEncoding.EncodedLen(size) {
		return nil, ErrHydrationInvalid
	}
	data, err := hydrationCursorEncoding.DecodeString(raw)
	if err != nil || len(data) != size || data[0] != hydrationCursorVersion {
		return nil, ErrHydrationInvalid
	}
	return data, nil
}

// HydrationChanges pages through the current rows of both kinds after the cursor.
func (s *Store) HydrationChanges(ctx context.Context, user uuid.UUID, since string, limit int) (model.HydrationChanges, error) {
	if limit < 1 || limit > 500 {
		return model.HydrationChanges{}, ErrHydrationInvalid
	}
	var cursor hydrationCursor
	if since != "" {
		var err error
		cursor, err = parseHydrationChangeCursor(since)
		if err != nil {
			return model.HydrationChanges{}, err
		}
	}
	out := model.HydrationChanges{Tags: []model.HydrationTag{}, Logs: []model.HydrationLog{}}
	// Read the generation, head, watermark and both kinds of rows in one snapshot.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		var generation uuid.UUID
		var head, pruned int64
		if err := tx.QueryRow(ctx, `SELECT generation, coalesce(last_seq,0), coalesce(pruned_seq,0)
			FROM hydration_sync_generation LEFT JOIN hydration_sync_state ON user_id=$1
			WHERE singleton`, user).Scan(&generation, &head, &pruned); err != nil {
			return err
		}
		if since != "" && (cursor.generation != generation || max(cursor.seq, cursor.watermark) > head ||
			max(cursor.seq, cursor.watermark) < pruned) {
			return ErrHydrationSyncReset
		}
		cursor.generation = generation
		seq := cursor.seq
		tagRows, err := tx.Query(ctx, `SELECT `+hydrationTagFields+`
			FROM hydration_tags WHERE user_id=$1 AND change_seq>$2 ORDER BY change_seq LIMIT $3`, user, seq, limit+1)
		if err != nil {
			return err
		}
		tags, err := pgx.CollectRows(tagRows, func(row pgx.CollectableRow) (hydrationTagRow, error) { return scanHydrationTag(row) })
		if err != nil {
			return err
		}
		logRows, err := tx.Query(ctx, `SELECT `+hydrationLogFields+`
			FROM hydration_logs WHERE user_id=$1 AND change_seq>$2 ORDER BY change_seq LIMIT $3`, user, seq, limit+1)
		if err != nil {
			return err
		}
		logs, err := pgx.CollectRows(logRows, func(row pgx.CollectableRow) (hydrationLogRow, error) { return scanHydrationLog(row) })
		if err != nil {
			return err
		}
		out.HasMore = len(tags)+len(logs) > limit
		for i := 0; i < limit && len(tags)+len(logs) > 0; i++ {
			if len(logs) == 0 || len(tags) > 0 && tags[0].seq < logs[0].seq {
				seq = tags[0].seq
				out.Tags = append(out.Tags, tags[0].HydrationTag)
				tags = tags[1:]
			} else {
				seq = logs[0].seq
				out.Logs = append(out.Logs, logs[0].HydrationLog)
				logs = logs[1:]
			}
		}
		cursor.seq, cursor.watermark = max(seq, pruned), 0
		if out.HasMore && seq < pruned {
			cursor.seq, cursor.watermark = seq, pruned
		}
		return nil
	})
	if err == nil {
		out.NextCursor = cursor.encode()
	}
	return out, err
}

// HydrationDays aggregates live drinks by their saved local dates, including empty days.
func (s *Store) HydrationDays(ctx context.Context, user uuid.UUID, from, to string) ([]model.HydrationDay, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.day::date::text,coalesce(t.total,0),coalesce(t.volume,0),coalesce(t.logs,0),coalesce(t.caffeine,0)
		FROM generate_series($2::text::date::timestamp,$3::text::date::timestamp,interval '1 day') AS d(day)
		LEFT JOIN (
			SELECT local_date,sum(effective_hydration_ml) AS total,sum(volume_ml) AS volume,count(*) AS logs,sum(caffeine_mg) AS caffeine
			FROM hydration_logs WHERE user_id=$1 AND local_date BETWEEN $2::text::date AND $3::text::date AND deleted_at IS NULL
			GROUP BY local_date
		) t ON t.local_date=d.day::date ORDER BY d.day`, user, from, to)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (model.HydrationDay, error) {
		var d model.HydrationDay
		err := row.Scan(&d.LocalDate, &d.TotalML, &d.VolumeML, &d.LogCount, &d.CaffeineMG)
		return d, err
	})
}

// HydrationSweat reuses the daily diary's N2R budget, including its local-day
// boundaries, workout reconciliation and as-of cutoff. It skips diary totals,
// diary scoring and guidance and reads the grant before any N2R input.
func (s *Store) HydrationSweat(ctx context.Context, user uuid.UUID, days []model.HydrationDay, policy string, now time.Time) ([]int, error) {
	if len(days) == 0 || policy == "" {
		return nil, nil
	}
	var loss []int
	err := s.nutritionSnapshot(ctx, user, pgx.ReadWrite, func(tx pgx.Tx) error {
		loss = nil
		consented, err := coachingConsent(ctx, tx, user, policy)
		if err != nil || !consented {
			return err
		}
		profile, err := readN2RProfile(ctx, tx, user, false)
		if err != nil || profile == nil {
			return err
		}
		budgets := make([]model.NutritionDaily, len(days))
		for i := range days {
			budgets[i].LocalDate = days[i].LocalDate
		}
		if err := addN2RDaysForProfile(ctx, tx, user, *profile, budgets, now, policy); err != nil {
			return err
		}
		loss = make([]int, len(budgets))
		for i, day := range budgets {
			loss[i] = hydration.SweatML(profile.SweatRateLPH, day.N2R.Budget.WorkoutMinutes)
		}
		return nil
	})
	return loss, err
}

// ExportHydration pages live drinks by timestamp and UUID and includes stickers on the first page.
func (s *Store) ExportHydration(ctx context.Context, user uuid.UUID, after string, limit int) (model.HydrationExportPage, error) {
	var out model.HydrationExportPage
	var at *time.Time
	var id uuid.UUID
	if after != "" {
		data, err := parseHydrationCursor(after, 25)
		if err != nil {
			return out, err
		}
		at = new(time.UnixMicro(int64(binary.BigEndian.Uint64(data[1:9]))).UTC())
		id = uuid.UUID(data[9:])
		if id == uuid.Nil || at.Year() < 1899 || at.Year() > 2201 {
			return out, ErrHydrationInvalid
		}
	}
	if limit < 1 || limit > 25 {
		return out, ErrHydrationInvalid
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if at == nil {
			tags, err := hydrationTags(ctx, tx, user)
			if err != nil {
				return err
			}
			out.Tags = &tags
		}
		where := ""
		args := []any{user, limit + 1}
		if at != nil {
			where = " AND (logged_at,client_log_id)>($3,$4)"
			args = append(args, at, id)
		}
		rows, err := tx.Query(ctx, `SELECT `+hydrationLogFields+`
			FROM hydration_logs WHERE user_id=$1 AND deleted_at IS NULL`+where+`
			ORDER BY logged_at,client_log_id LIMIT $2`, args...)
		if err != nil {
			return err
		}
		out.Logs, err = pgx.AppendRows([]model.HydrationLog{}, rows, func(row pgx.CollectableRow) (model.HydrationLog, error) {
			value, err := scanHydrationLog(row)
			return value.HydrationLog, err
		})
		if err == nil && len(out.Logs) > limit {
			out.Logs = out.Logs[:limit]
			last := out.Logs[limit-1]
			data := [25]byte{hydrationCursorVersion}
			binary.BigEndian.PutUint64(data[1:9], uint64(last.LoggedAt.UnixMicro()))
			copy(data[9:], last.ClientLogID[:])
			out.NextAfter = new(hydrationCursorEncoding.EncodeToString(data[:]))
		}
		return err
	})
	return out, err
}
