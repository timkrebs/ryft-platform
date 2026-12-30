package db

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
)

// 0132 (D468 step 3, F3) over a database at 0131 with direct rows applied before it: a Garmin row whose record's
// inbox row is still there, processed and without an error takes that row's version and receipt (also a sleep
// record's breathing sample); a row whose inbox row is gone, has a newer revision pending, or whose latest revision
// was dropped stale (the rows on disk are an earlier revision's), another provider's rows and every HealthKit row
// stay NULL (the store ranks them as the lowest version of their rank, received at -infinity); a rerun of the file
// changes nothing. The file's statement_timeout holds inside the runner's one-query transaction.
func TestMigrateDirectRecordRank(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := migrateTo(ctx, pool, quiet, 131); err != nil {
		t.Fatal(err)
	}
	user := uuid.New()
	received := time.Date(2026, 11, 20, 6, 0, 0, 0, time.UTC)
	sum := `decode('` + strings.Repeat("a", 64) + `','hex')`
	for _, q := range []string{
		`INSERT INTO users (id) VALUES ($1)`,
		`INSERT INTO provider_inbox (provider, kind, record_id, user_id, version, payload, payload_sha256, state, error, received_at, processed_at) VALUES
		 ('garmin','sleep','kept',$1,2199023355552,NULL,` + sum + `,'processed',NULL,'2026-11-20T06:00:00Z',now()),
		 ('garmin','hrv','kept',$1,1700000300,NULL,` + sum + `,'processed',NULL,'2026-11-20T06:00:00Z',now()),
		 ('garmin','sleep','pending',$1,2199023355999,'{}',` + sum + `,'pending',NULL,'2026-11-21T06:00:00Z',NULL),
		 ('garmin','sleep','stale',$1,2199023355000,NULL,` + sum + `,'dropped','stale','2026-11-22T06:00:00Z',now()),
		 ('fake','sleep','other',$1,7,NULL,` + sum + `,'processed',NULL,'2026-11-20T06:00:00Z',now())`,
		`INSERT INTO sleep_segments (user_id,start_at,end_at,stage,source,origin,vendor,record_id,record_state) VALUES
		 ($1,'2026-11-19T22:00:00Z','2026-11-20T01:00:00Z','core','Garmin','direct','garmin','sleep:kept','final'),
		 ($1,'2026-11-18T22:00:00Z','2026-11-19T01:00:00Z','core','Garmin','direct','garmin','sleep:gone','final'),
		 ($1,'2026-11-17T22:00:00Z','2026-11-18T01:00:00Z','core','Garmin','direct','garmin','sleep:pending','final'),
		 ($1,'2026-11-16T22:00:00Z','2026-11-17T01:00:00Z','core','Garmin','direct','garmin','sleep:stale','final'),
		 ($1,'2026-11-15T22:00:00Z','2026-11-16T01:00:00Z','core','Fake','direct','fake','sleep:other','final'),
		 ($1,'2026-11-14T22:00:00Z','2026-11-15T01:00:00Z','core','Health','healthkit',NULL,NULL,NULL)`,
		`INSERT INTO samples (user_id,type,start_at,end_at,value,unit,source,origin,vendor,record_id) VALUES
		 ($1,'hrv_rmssd','2026-11-19T22:00:00Z','2026-11-20T05:00:00Z',41,'ms','Garmin','direct','garmin','hrv:kept'),
		 ($1,'respiratory_rate','2026-11-19T23:00:00Z','2026-11-19T23:00:00Z',14,'breaths/min','Garmin','direct','garmin','sleep:kept'),
		 ($1,'hrv_rmssd','2026-11-18T22:00:00Z','2026-11-19T05:00:00Z',39,'ms','Garmin','direct','garmin','hrv:gone')`,
	} {
		if _, err := pool.Exec(ctx, q, user); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		for _, tc := range []struct {
			table, record, typ string
			version            *int64
		}{
			{"sleep_segments", "sleep:kept", "", ptr(int64(2199023355552))},
			{"samples", "sleep:kept", "respiratory_rate", ptr(int64(2199023355552))},
			{"sleep_segments", "sleep:gone", "", nil},
			{"sleep_segments", "sleep:pending", "", nil},
			{"sleep_segments", "sleep:stale", "", nil},
			{"sleep_segments", "sleep:other", "", nil},
			{"samples", "hrv:kept", "hrv_rmssd", ptr(int64(1700000300))},
			{"samples", "hrv:gone", "hrv_rmssd", nil},
		} {
			q := `SELECT record_version, record_received_at FROM ` + tc.table + ` WHERE user_id=$1 AND record_id=$2`
			args := []any{user, tc.record}
			if tc.typ != "" {
				q += ` AND type=$3`
				args = append(args, tc.typ)
			}
			var v *int64
			var at *time.Time
			if err := pool.QueryRow(ctx, q, args...).Scan(&v, &at); err != nil {
				t.Fatal(err)
			}
			if (v == nil) != (tc.version == nil) || (v != nil && (*v != *tc.version || at == nil || !at.Equal(received))) || (v == nil && at != nil) {
				t.Errorf("%s %s: version %v at %v, want %v", tc.table, tc.record, v, at, tc.version)
			}
		}
		var n int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM sleep_segments WHERE user_id=$1 AND origin='healthkit' AND (record_version IS NOT NULL OR record_received_at IS NOT NULL)`,
			user).Scan(&n); err != nil || n != 0 {
			t.Errorf("a HealthKit row got an arrival (%d, %v)", n, err)
		}
	}
	check()
	body, err := migrations.ReadFile("migrations/0132_direct_record_rank.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "\nSET LOCAL statement_timeout = '10s';\nSET LOCAL lock_timeout = '2s';\n") {
		t.Error("0132 sets its statement_timeout and lock_timeout before any change (D116)")
	}
	rerun := func(sql string) error {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		if _, err := tx.Exec(ctx, sql); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	if err := rerun(string(body)); err != nil {
		t.Fatalf("rerun: %v", err)
	}
	check()
	// The runner sends a file as one query in one transaction: a SET LOCAL statement_timeout at its head bounds the
	// statements after it, and the whole file rolls back.
	err = rerun(`SET LOCAL statement_timeout = '100ms'; UPDATE users SET tz = tz WHERE id = '` + user.String() + `'; SELECT pg_sleep(2);`)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "57014" {
		t.Fatalf("a slow statement after SET LOCAL statement_timeout: %v, want 57014", err)
	}
}

func ptr[T any](v T) *T { return &v }
