package store

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/timkrebs/ryft/internal/model"
)

// The connection export (D466; docs/API.md → GET /v1/me/connections/{provider}/export): every row the account's
// connection to a provider delivered. Its predicate is deleteDirectData's (direct.go): user_id, origin 'direct' and
// the provider as vendor, on samples and sleep_segments. So the export holds exactly what a disconnect would delete.
// No direct workout is stored (workouts has no origin), so that list is always empty.

// ErrConnectionExportInvalid is a malformed cursor, a cursor of another account or provider, or a limit outside
// 1–5000: the caller's 400.
var ErrConnectionExportInvalid = errors.New("connection export: invalid cursor or limit")

// ConnectionExport is one page as the store reads it; cmd/api turns Connection into the wire entry.
type ConnectionExport struct {
	Connection *ConnectionRow // nil: the account has no entry for the provider
	Sleep      []model.ConnectionExportSleepSegment
	Samples    []model.ConnectionExportSample
	NextAfter  *string
}

// The records form one stream ordered by (start, kind, id): sleep segments (0) before samples (1) at the same start,
// the row's id as the tie-break. The cursor is the last record's key and a tag of (account, provider):
// version (1) | tag (8) | start in Unix microseconds (8) | kind (1) | id (8).
const (
	exportCursorVersion = 1
	exportCursorSize    = 26
	exportKindSleep     = 0
	exportKindSample    = 1
)

var exportCursorEncoding = base64.RawURLEncoding.Strict()

type exportCursor struct {
	start time.Time
	kind  byte
	id    int64
}

// exportTag binds a cursor to its account and provider. It is not a secret: every query is scoped to the caller's
// account anyway; the tag only makes another account's or provider's cursor a 400, as API.md says.
func exportTag(user uuid.UUID, provider string) [8]byte {
	sum := sha256.Sum256([]byte("ryft-connection-export\x00" + user.String() + "\x00" + provider))
	var tag [8]byte
	copy(tag[:], sum[:8])
	return tag
}

func (c exportCursor) encode(user uuid.UUID, provider string) string {
	var data [exportCursorSize]byte
	data[0] = exportCursorVersion
	tag := exportTag(user, provider)
	copy(data[1:9], tag[:])
	binary.BigEndian.PutUint64(data[9:17], uint64(c.start.UnixMicro()))
	data[17] = c.kind
	binary.BigEndian.PutUint64(data[18:26], uint64(c.id))
	return exportCursorEncoding.EncodeToString(data[:])
}

func parseExportCursor(raw string, user uuid.UUID, provider string) (exportCursor, error) {
	if len(raw) != exportCursorEncoding.EncodedLen(exportCursorSize) {
		return exportCursor{}, ErrConnectionExportInvalid
	}
	data, err := exportCursorEncoding.DecodeString(raw)
	if err != nil || len(data) != exportCursorSize || data[0] != exportCursorVersion {
		return exportCursor{}, ErrConnectionExportInvalid
	}
	tag := exportTag(user, provider)
	if string(data[1:9]) != string(tag[:]) {
		return exportCursor{}, ErrConnectionExportInvalid
	}
	c := exportCursor{
		start: time.UnixMicro(int64(binary.BigEndian.Uint64(data[9:17]))).UTC(),
		kind:  data[17],
		id:    int64(binary.BigEndian.Uint64(data[18:26])),
	}
	if c.kind > exportKindSample || c.id < 1 {
		return exportCursor{}, ErrConnectionExportInvalid
	}
	return c, nil
}

// exportRowsSQL reads the next records of both tables after the cursor ($3 start, $4 kind, $5 id; $6 true on the
// first page), each branch already ordered and bounded, then merged. Both branches carry the account and the
// provider, as deleteDirectData does.
const exportRowsSQL = `SELECT k, id, start_at, end_at, label, record_state, value, unit, record_id FROM (
	(SELECT 0 AS k, id, start_at, end_at, stage AS label, record_state, NULL::double precision AS value, NULL::text AS unit, record_id
		FROM sleep_segments
		WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND ($6::boolean OR (start_at, 0, id) > ($3::timestamptz, $4::int, $5::bigint))
		ORDER BY start_at, id LIMIT $7)
	UNION ALL
	(SELECT 1 AS k, id, start_at, end_at, type AS label, NULL::text, value, unit, record_id
		FROM samples
		WHERE user_id=$1 AND origin='direct' AND vendor=$2 AND ($6::boolean OR (start_at, 1, id) > ($3::timestamptz, $4::int, $5::bigint))
		ORDER BY start_at, id LIMIT $7)
) x ORDER BY start_at, k, id LIMIT $7`

// ExportConnection reads one page of what the account's connection to provider delivered, and the account's entry
// for the provider, in one read-only repeatable-read transaction (each page is a consistent read). after is the
// previous page's NextAfter ("" for the first page); limit counts records across the lists, 1–5000.
func (s *Store) ExportConnection(ctx context.Context, user uuid.UUID, provider, after string, limit int) (ConnectionExport, error) {
	out := ConnectionExport{Sleep: []model.ConnectionExportSleepSegment{}, Samples: []model.ConnectionExportSample{}}
	if limit < 1 || limit > model.ConnectionExportMaxLimit {
		return out, ErrConnectionExportInvalid
	}
	var cur exportCursor
	first := after == ""
	if !first {
		var err error
		if cur, err = parseExportCursor(after, user, provider); err != nil {
			return out, err
		}
	}
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		out = ConnectionExport{Sleep: []model.ConnectionExportSleepSegment{}, Samples: []model.ConnectionExportSample{}}
		row, err := scanConnection(tx.QueryRow(ctx, `SELECT `+connectionColumns+` FROM connections WHERE user_id=$1 AND provider=$2`, user, provider))
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return err
		default:
			out.Connection = &row
		}
		rows, err := tx.Query(ctx, exportRowsSQL, user, provider, cur.start, int(cur.kind), cur.id, first, limit+1)
		if err != nil {
			return err
		}
		defer rows.Close()
		n := 0
		var last exportCursor
		for rows.Next() {
			var (
				k                int
				id               int64
				start, end       time.Time
				label            string
				state, unit, rid *string
				value            *float64
			)
			if err := rows.Scan(&k, &id, &start, &end, &label, &state, &value, &unit, &rid); err != nil {
				return err
			}
			if n == limit {
				out.NextAfter = new(last.encode(user, provider))
				break
			}
			n++
			last = exportCursor{start: start, kind: byte(k), id: id}
			kind, record := splitRecordKey(rid)
			if k == exportKindSleep {
				out.Sleep = append(out.Sleep, model.ConnectionExportSleepSegment{Start: start.UTC(), End: end.UTC(), Stage: label,
					RecordState: state, RecordKind: kind, RecordID: record})
				continue
			}
			sm := model.ConnectionExportSample{Type: label, Start: start.UTC(), End: end.UTC(), RecordKind: kind, RecordID: record}
			if value != nil {
				sm.Value = *value
			}
			if unit != nil {
				sm.Unit = *unit
			}
			out.Samples = append(out.Samples, sm)
		}
		rows.Close()
		return rows.Err()
	})
	if err != nil {
		return ConnectionExport{}, err
	}
	return out, nil
}

// splitRecordKey splits a direct row's record_id, "<kind>:<provider record id>" (connect.RecordKey), into the two
// export fields. A key without the colon is exported as the record id with no kind; an empty part is null.
func splitRecordKey(key *string) (kind, record *string) {
	if key == nil || *key == "" {
		return nil, nil
	}
	k, r, ok := strings.Cut(*key, ":")
	if !ok {
		return nil, new(*key)
	}
	if k != "" {
		kind = &k
	}
	if r != "" {
		record = &r
	}
	return kind, record
}
