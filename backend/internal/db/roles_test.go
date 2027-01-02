package db

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/timkrebs/ryft/internal/testsupport"
)

// Pinned against an independent computation (Python hashlib/hmac) of RFC 7677.
func TestScramVerifier(t *testing.T) {
	salt := make([]byte, 16)
	for i := range salt {
		salt[i] = byte(i)
	}
	got, err := scramVerifier("pencil", salt, 4096)
	if err != nil {
		t.Fatal(err)
	}
	want := "SCRAM-SHA-256$4096:AAECAwQFBgcICQoLDA0ODw==$zHCdol2044/ZyWzPLi7oxApCkamKw9Z+E4U/QApd/5Y=:dd5peBOitVnLNFu7VmwP+HiDaaw4OUCv396eVCWhYiE="
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	for _, bad := range []string{"with space", "tab\tx", "ümlaut", ""} {
		if bad == "" {
			continue // SetRolePassword rejects empty passwords before this
		}
		if _, err := scramVerifier(bad, salt, 4096); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
	a, _ := scramVerifier("pencil", nil, 4096)
	b, _ := scramVerifier("pencil", nil, 4096)
	if a == b {
		t.Fatal("a nil salt must be random")
	}
}

// grants is what each role may do (migrations 0009–0015); everything else is denied.
// Column grants (scoring's on workouts, notify's reads) are checked separately.
var crud = []string{"SELECT", "INSERT", "UPDATE", "DELETE"}

// journalTables are migration 0016's, betaTables 0017's onwards.
var (
	journalTables = []string{"behaviors", "user_behaviors", "journal_days", "journal_entries"}
	betaTables    = []string{"consents", "beta_invite_codes", "user_sources", "feedback", "admin_audit", "score_queue", "outbox", "admin_accounts", "beta_invite_uses",
		"app_attest_keys", "app_attest_challenges", "smoke_account",
		"connections", "connection_tokens", "connection_pending", "connection_states", "connection_deregistrations", "provider_inbox",
		"recovery_checkins", "workout_ratings", "athlete_status_periods", "ryft_age_weeks",
		"coach_decisions", "coach_decision_pending", "coach_decision_due", "coach_guardrail_periods"}
)

// trainTables are migration 0011's.
var trainTables = []string{"exercises", "plans", "plan_days", "plan_exercises", "plan_enrollments",
	"sessions", "session_exercises", "session_sets", "personal_records"}

var grants = map[string]map[string][]string{
	"ryft_ingest": {
		"users": {"SELECT"}, "devices": {"SELECT", "INSERT", "UPDATE"},
		"samples": {"SELECT", "INSERT", "UPDATE", "DELETE"}, "sleep_segments": {"SELECT", "INSERT", "UPDATE", "DELETE"}, // DELETE: 0029, the app's deletions
		"workouts": {"SELECT", "INSERT", "UPDATE", "DELETE"}, "schema_migrations": {"SELECT"}, "consents": {"SELECT"},
		"workout_deletions": {"SELECT", "INSERT"},
		"workout_folds":     {"SELECT", "INSERT"},                     // 0108
		"user_sources":      {"SELECT", "INSERT", "UPDATE", "DELETE"}, // DELETE: 0042, a deregistration notice's direct source (S2)
		"score_queue":       {"SELECT", "INSERT", "UPDATE"},
		"outbox":            {"SELECT", "INSERT", "DELETE"}, // and UPDATE of the relay's columns only (below)
		// deleted_users: only the id column (below), never the stored Apple token
		// 0042: the inbox is ingest's; connections only by column (below), never a token, pending grant or state.
		"provider_inbox": crud,
		// 0060: the operator writes smoke_account (scripts/sql/bind_smoke_account.sql); ingest only reads it.
		"smoke_account": {"SELECT"},
		// 0065 (D293): the same-source fold, run by ingest's sync, moves a dropped duplicate's rating to the
		// survivor: column grants only (below), no table-level privilege, no DELETE. recovery_checkins: none.
	},
	"ryft_scoring": {
		"users": {"SELECT"}, "devices": {"SELECT"}, "samples": {"SELECT"}, "sleep_segments": {"SELECT"},
		"workout_folds": {"SELECT"},
		"workouts":      {"SELECT", "DELETE"}, "daily_scores": {"SELECT", "INSERT", "UPDATE"}, "schema_migrations": {"SELECT"},
		"exercises": {"SELECT"}, "sessions": {"SELECT"}, "session_exercises": {"SELECT"}, "session_sets": {"SELECT"},
		"consents": {"SELECT"}, "score_queue": {"SELECT", "DELETE"}, "outbox": {"SELECT", "INSERT", "DELETE"},
		"feature_flags": {"SELECT"}, "coach_decision_pending": {"SELECT", "INSERT"}, "coach_decision_due": {"SELECT", "INSERT", "DELETE"},
	},
	"ryft_notify": {
		"push_tokens": {"SELECT", "DELETE"}, "notifications_sent": {"SELECT", "DELETE"},
		"feature_flags": {"SELECT"}, "coach_decisions": {"SELECT", "INSERT", "DELETE"}, "coach_decision_pending": {"SELECT", "DELETE"},
		"coach_guardrail_periods": {"SELECT", "INSERT", "DELETE"}, // 0101; UPDATE of seen_on only (column grant)
		"schema_migrations":       {"SELECT"},
		"outbox":                  {"SELECT", "INSERT", "DELETE"}, // 0034: its quiet-hours waits; UPDATE of the relay's columns only (below)
	},
	"ryft_api": {
		"users": {"SELECT", "INSERT", "UPDATE", "DELETE"}, "devices": {"SELECT", "DELETE"},
		"samples": {"SELECT", "DELETE"}, "sleep_segments": {"SELECT", "DELETE"}, "workouts": {"SELECT", "DELETE"},
		// and UPDATE (user_id) for merges (0108); DELETE on the folds is 0116's, for the erasure of health data on request
		"workout_folds": {"SELECT", "DELETE"}, "workout_deletions": {"SELECT", "DELETE"},
		"daily_scores": {"SELECT", "DELETE"}, "deleted_users": {"SELECT", "INSERT", "UPDATE"},
		"schema_migrations": {"SELECT"}, "apple_tokens": {"SELECT", "INSERT", "UPDATE", "DELETE"},
		"feature_flags": crud, "push_tokens": crud, "notifications_sent": {"SELECT", "DELETE"},
		"behaviors": crud, "user_behaviors": crud, "journal_days": crud, "journal_entries": crud,
		"consents": crud, "beta_invite_codes": crud, "user_sources": crud, "feedback": crud,
		"admin_audit": {"SELECT", "INSERT"}, "score_queue": {"SELECT", "DELETE"}, "outbox": {"SELECT", "INSERT", "DELETE"},
		"admin_accounts":   {"SELECT"}, // 0032: the owner writes it (the SQL editor), the api only reads
		"beta_invite_uses": crud,       // 0033: UPDATE because a merge moves rows
		// 0060: read only; the cascade from users removes the binding, no service writes it.
		"smoke_account": {"SELECT"},
		// 0037: the api alone; a key's counter and last use are updated, a challenge never is.
		"app_attest_keys": crud, "app_attest_challenges": {"SELECT", "INSERT", "DELETE"},
		// 0042: the api alone holds the OAuth side; a state is never updated; the inbox only by column (below).
		"connections": crud, "connection_tokens": crud, "connection_pending": crud, "connection_deregistrations": crud,
		"connection_states": {"SELECT", "INSERT", "DELETE"}, "provider_inbox": {"DELETE"},
		// 0064, 0065 (D291–D293): the api alone writes a check-in and a rating; no other service reads a check-in.
		// 0082 (D332): the api alone reads and writes the status periods.
		"recovery_checkins": crud, "workout_ratings": crud, "athlete_status_periods": crud, "ryft_age_weeks": crud,
		"coach_decisions": {"SELECT", "DELETE"}, "coach_decision_pending": {"SELECT", "DELETE"}, "coach_decision_due": {"SELECT", "DELETE"},
		"coach_guardrail_periods": {"SELECT", "DELETE"}, // 0101: erased on a withdrawal and a merge
		"exercises":               crud, "plans": crud, "plan_days": crud, "plan_exercises": crud, "plan_enrollments": crud,
		"sessions": crud, "session_exercises": crud, "session_sets": crud, "personal_records": crud,
	},
}

func TestNotifyColumns(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ table, priv, want string }{
		{"sessions", "SELECT", "ended_at,id,origin,started_at,status,user_id"},
		{"personal_records", "SELECT", "session_id,user_id"},
		{"exercises", "SELECT", ""},
		{"notifications_sent", "INSERT", "category,day,user_id"},
		{"notifications_sent", "UPDATE", "devices,sent_at"},
	} {
		got := scalar[string](t, pool, `SELECT coalesce(string_agg(attname,',' ORDER BY attname COLLATE "C"),'')
            FROM pg_attribute WHERE attrelid=$1::regclass AND attnum>0 AND NOT attisdropped
            AND has_column_privilege('ryft_notify',attrelid,attnum,$2)`, "public."+tc.table, tc.priv)
		if got != tc.want {
			t.Errorf("notify %s on %s: %q, want %q", tc.priv, tc.table, got, tc.want)
		}
	}
}

func TestServiceRoleGrants(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	tables := append([]string{"users", "devices", "samples", "sleep_segments", "workouts", "workout_folds", "workout_deletions", "daily_scores",
		"deleted_users", "schema_migrations", "apple_tokens", "feature_flags", "push_tokens", "notifications_sent"},
		append(append(trainTables, journalTables...), betaTables...)...)
	for role, allowed := range grants {
		for _, tbl := range tables {
			for _, priv := range []string{"SELECT", "INSERT", "UPDATE", "DELETE", "TRUNCATE", "REFERENCES", "TRIGGER"} {
				var has bool
				if err := pool.QueryRow(ctx, `SELECT has_table_privilege($1, $2, $3)`, role, "public."+tbl, priv).Scan(&has); err != nil {
					t.Fatal(err)
				}
				want := false
				for _, p := range allowed[tbl] {
					want = want || p == priv
				}
				if has != want {
					t.Errorf("%s %s on %s: %v, want %v", role, priv, tbl, has, want)
				}
			}
		}
		var create bool
		if err := pool.QueryRow(ctx, `SELECT has_schema_privilege($1, 'public', 'CREATE')`, role).Scan(&create); err != nil || create {
			t.Errorf("%s must not create objects in public (err %v)", role, err)
		}
	}
	// D469: only EnsureUser writes users as ingest. Include future columns by default.
	rows, err := pool.Query(ctx, `SELECT attname,
		has_column_privilege('ryft_ingest', attrelid, attnum, 'INSERT'),
		has_column_privilege('ryft_ingest', attrelid, attnum, 'UPDATE')
		FROM pg_attribute WHERE attrelid='public.users'::regclass AND attnum>0 AND NOT attisdropped`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var col string
		var insert, update bool
		if err := rows.Scan(&col, &insert, &update); err != nil {
			t.Fatal(err)
		}
		refresh := col == "name" || col == "email" || col == "provider" || col == "last_seen_at"
		if insert != (refresh || col == "id") || update != refresh {
			t.Errorf("ingest users.%s: INSERT=%t UPDATE=%t", col, insert, update)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// Only the API can move either kind of marker during an account merge (D425).
	for table, columns := range map[string][]string{
		"workout_folds":     {"user_id", "id", "kept_id", "folded_at"},
		"workout_deletions": {"user_id", "id", "deleted_at"},
	} {
		for role := range grants {
			for _, col := range columns {
				var has bool
				if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, $2, $3, 'UPDATE')`,
					role, "public."+table, col).Scan(&has); err != nil {
					t.Fatal(err)
				}
				if want := role == "ryft_api" && col == "user_id"; has != want {
					t.Errorf("%s UPDATE %s.%s: %v, want %v", role, table, col, has, want)
				}
			}
		}
	}
	// ingest sees whether an ID is tombstoned, not what the tombstone holds.
	for col, want := range map[string]bool{"id": true, "apple_token_enc": false, "deleted_at": false} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_ingest', 'public.deleted_users', $1, 'SELECT')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_ingest SELECT deleted_users.%s: %v, want %v", col, has, want)
		}
	}
	// scoring may write only the load columns of a workout, and of a session.
	for col, want := range map[string]bool{"strain": true, "trimp": true, "zone_minutes": true, "muscular_load": true,
		"session_id": true, "model_version": true, "avg_hr": false, "activity": false, "source": false, "user_id": false,
		// 0065: no grant on the times; a session's own workout follows its session through scoring_follow_session_times (D300)
		"start_at": false, "end_at": false} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_scoring', 'public.workouts', $1, 'UPDATE')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_scoring UPDATE workouts.%s: %v, want %v", col, has, want)
		}
	}
	// ...and the function that moves them is scoring's alone.
	for role, want := range map[string]bool{"ryft_scoring": true, "ryft_api": false, "ryft_ingest": false} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_function_privilege($1, 'public.scoring_follow_session_times(uuid, uuid)', 'EXECUTE')`, role).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("%s EXECUTE scoring_follow_session_times: %v, want %v", role, has, want)
		}
	}
	// api may move a merged account's raw data: the owner column only (0024, D90).
	for _, table := range []string{"samples", "sleep_segments", "workouts", "devices"} {
		// 0116: and, of devices, the summary of the last sync, which the erasure of health data on request clears.
		for col, want := range map[string]bool{"user_id": true, "start_at": false, "value": false, "last_sync_at": false, "last_sync_summary": true} {
			var exists, has bool
			if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM information_schema.columns WHERE table_name = $1 AND column_name = $2)`,
				table, col).Scan(&exists); err != nil || !exists {
				continue
			}
			if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_api', 'public.'||$1, $2, 'UPDATE')`, table, col).Scan(&has); err != nil {
				t.Fatal(err)
			}
			if has != want {
				t.Errorf("ryft_api UPDATE %s.%s: %v, want %v", table, col, has, want)
			}
		}
	}
	// scoring may only mark a queued day done (0025).
	// D101: each publisher's relay may mark its rows, and change nothing else of them (notify is one since 0034;
	// no relay moves a row's not-before time).
	for _, role := range []string{"ryft_ingest", "ryft_api", "ryft_scoring", "ryft_notify"} {
		for col, want := range map[string]bool{"published_at": true, "attempts": true, "last_error": true, "payload": false,
			"routing_key": false, "publisher": false, "available_at": false} {
			var has bool
			if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, 'public.outbox', $2, 'UPDATE')`, role, col).Scan(&has); err != nil {
				t.Fatal(err)
			}
			if has != want {
				t.Errorf("%s UPDATE outbox.%s: %v, want %v", role, col, has, want)
			}
		}
	}
	// 0067 (D301): scoring also writes why it closed a row without scoring it.
	for col, want := range map[string]bool{"scored_at": true, "closed_reason": true, "queued_at": false, "day": false, "user_id": false} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_scoring', 'public.score_queue', $1, 'UPDATE')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_scoring UPDATE score_queue.%s: %v, want %v", col, has, want)
		}
	}
	// 0097 (D379): scoring stamps when a due marker's work was admitted and queued, and changes nothing else of it
	// (the due moment is fixed once); no other service updates a marker.
	for _, c := range []struct {
		role, col string
		want      bool
	}{
		{"ryft_scoring", "emitted_at", true}, {"ryft_scoring", "due_at", false}, {"ryft_scoring", "trigger", false},
		{"ryft_scoring", "day", false}, {"ryft_scoring", "user_id", false},
		{"ryft_api", "emitted_at", false}, {"ryft_notify", "emitted_at", false}, {"ryft_ingest", "emitted_at", false},
	} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, 'public.coach_decision_due', $2, 'UPDATE')`, c.role, c.col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != c.want {
			t.Errorf("%s UPDATE coach_decision_due.%s: %v, want %v", c.role, c.col, has, c.want)
		}
	}
	// notify may only stamp a delivered push on its token (0023).
	for col, want := range map[string]bool{"last_success_at": true, "token": false, "env": false, "user_id": false, "auth_iat": false} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_notify', 'public.push_tokens', $1, 'UPDATE')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_notify UPDATE push_tokens.%s: %v, want %v", col, has, want)
		}
	}
	// Notify reads time zone, notification settings and brief inputs (0015, 0100).
	for col, want := range map[string]bool{"id": true, "tz": true, "notify_categories": true, "quiet_from": true,
		"quiet_to": true, "email": false, "name": false, "sleep_base_min": true} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_notify', 'public.users', $1, 'SELECT')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_notify SELECT users.%s: %v, want %v", col, has, want)
		}
	}
	// Scoring writes why a day calibrates (0027). API and notify read it for the brief.
	for _, col := range []string{"baseline_hrv_days", "baseline_rhr_days", "calibrating_reason"} {
		for _, c := range []struct {
			role, priv string
			want       bool
		}{
			{"ryft_scoring", "SELECT", true}, {"ryft_scoring", "INSERT", true}, {"ryft_scoring", "UPDATE", true},
			{"ryft_api", "SELECT", true}, {"ryft_api", "UPDATE", false}, {"ryft_api", "INSERT", false},
			{"ryft_notify", "SELECT", true}, {"ryft_ingest", "SELECT", false},
		} {
			var has bool
			if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, 'public.daily_scores', $2, $3)`, c.role, col, c.priv).Scan(&has); err != nil {
				t.Fatal(err)
			}
			if has != c.want {
				t.Errorf("%s %s daily_scores.%s: %v, want %v", c.role, c.priv, col, has, c.want)
			}
		}
	}
	// 0028: the api queues the days of an import, in full; notify reads the origin of a session
	// and nothing the import adds; only the api writes the new columns.
	for _, c := range []struct {
		role, table, col, priv string
		want                   bool
	}{
		{"ryft_api", "score_queue", "scored_at", "UPDATE", true}, {"ryft_api", "score_queue", "queued_at", "UPDATE", true},
		{"ryft_api", "score_queue", "user_id", "UPDATE", false}, {"ryft_api", "score_queue", "day", "UPDATE", false},
		{"ryft_api", "score_queue", "user_id", "INSERT", true}, {"ryft_api", "score_queue", "day", "INSERT", true},
		{"ryft_api", "sessions", "imported_at", "UPDATE", true}, {"ryft_api", "plans", "imported_at", "UPDATE", true},
		{"ryft_scoring", "sessions", "imported_at", "UPDATE", false}, {"ryft_notify", "sessions", "imported_at", "SELECT", false},
		{"ryft_notify", "sessions", "origin", "SELECT", true}, {"ryft_notify", "sessions", "import_source", "SELECT", false},
		{"ryft_notify", "sessions", "origin", "UPDATE", false}, {"ryft_notify", "session_sets", "assist_kg", "SELECT", false},
		{"ryft_scoring", "sessions", "origin", "SELECT", true}, {"ryft_scoring", "sessions", "origin", "UPDATE", false},
		{"ryft_scoring", "sessions", "import_source", "UPDATE", false}, {"ryft_scoring", "session_sets", "assist_kg", "SELECT", true},
		{"ryft_scoring", "session_sets", "assist_kg", "UPDATE", false},
		{"ryft_scoring", "users", "import_lease_until", "UPDATE", false}, {"ryft_scoring", "users", "import_lease_until", "SELECT", true},
		{"ryft_notify", "users", "import_lease_until", "SELECT", false}, {"ryft_ingest", "users", "import_lease_until", "UPDATE", false},
		{"ryft_api", "sessions", "origin", "INSERT", true}, {"ryft_api", "session_sets", "assist_kg", "UPDATE", true},
		{"ryft_api", "users", "import_lease_until", "UPDATE", true},
	} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, $2, $3, $4)`, c.role, "public."+c.table, c.col, c.priv).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != c.want {
			t.Errorf("%s %s %s.%s: %v, want %v", c.role, c.priv, c.table, c.col, has, c.want)
		}
	}
	// scoring writes the learned sleep baseline (0013) and the rescore's decision on it (0095), nothing else of a user.
	for col, want := range map[string]bool{"sleep_base_min": true, "sleep_base_source": true, "sleep_base_learned_min": true,
		"sleep_base_learned_at": true, "sleep_base_reconciled_model": true, "sleep_base_reconciled_outcome": true, "sleep_base_manual": false, "tz": false, "max_hr": false, "email": false} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege('ryft_scoring', 'public.users', $1, 'UPDATE')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_scoring UPDATE users.%s: %v, want %v", col, has, want)
		}
	}
	// 0042, 0119 (D257, D451): ingest reads and dates permissions, reads the provider-user lookup and marks status and last data,
	// never its consent version or times; the api reads the inbox's bookkeeping, never a payload; scoring
	// reads the new raw and score columns through its table grants and notify sees none of them. ingest's
	// UPDATE on provider_user_id stays granted; the trigger connections_ingest_puid_guard lets it only clear
	// the column (review P2-8, pinned in migrate_connections_test.go).
	for _, c := range []struct {
		role, table, col, priv string
		want                   bool
	}{
		{"ryft_ingest", "feature_flags", "key", "SELECT", true}, {"ryft_ingest", "feature_flags", "enabled", "SELECT", true},
		{"ryft_ingest", "feature_flags", "rollout_pct", "SELECT", true}, {"ryft_ingest", "feature_flags", "allow_user_ids", "SELECT", true},
		{"ryft_ingest", "feature_flags", "updated_at", "SELECT", false}, {"ryft_ingest", "feature_flags", "enabled", "UPDATE", false},
		{"ryft_ingest", "connections", "user_id", "SELECT", true}, {"ryft_ingest", "connections", "provider", "SELECT", true},
		{"ryft_ingest", "connections", "provider_user_id", "SELECT", true}, {"ryft_ingest", "connections", "status", "SELECT", true},
		{"ryft_ingest", "connections", "status_reason", "SELECT", true},
		{"ryft_ingest", "connections", "permissions_at", "SELECT", true}, {"ryft_ingest", "connections", "permissions_at", "UPDATE", true},
		{"ryft_ingest", "connections", "permissions", "SELECT", true}, {"ryft_ingest", "connections", "policy_version", "SELECT", false},
		{"ryft_ingest", "connections", "connected_at", "SELECT", false}, {"ryft_ingest", "connections", "last_data_at", "SELECT", false},
		{"ryft_ingest", "connections", "status", "UPDATE", true}, {"ryft_ingest", "connections", "status_reason", "UPDATE", true},
		{"ryft_ingest", "connections", "status_at", "UPDATE", true}, {"ryft_ingest", "connections", "last_data_at", "UPDATE", true},
		{"ryft_ingest", "connections", "provider_user_id", "UPDATE", true}, {"ryft_ingest", "connections", "permissions", "UPDATE", true},
		{"ryft_ingest", "connections", "user_id", "UPDATE", false}, {"ryft_ingest", "connections", "provider", "UPDATE", false},
		{"ryft_ingest", "connections", "policy_version", "UPDATE", false}, {"ryft_ingest", "connections", "connected_at", "UPDATE", false},
		{"ryft_ingest", "connections", "user_id", "INSERT", false},
		{"ryft_api", "provider_inbox", "id", "SELECT", true}, {"ryft_api", "provider_inbox", "user_id", "SELECT", true},
		{"ryft_api", "provider_inbox", "provider", "SELECT", true}, {"ryft_api", "provider_inbox", "state", "SELECT", true},
		{"ryft_api", "provider_inbox", "payload", "SELECT", false}, {"ryft_api", "provider_inbox", "record_id", "SELECT", false},
		{"ryft_api", "provider_inbox", "state", "UPDATE", false},
		// 0123 (D468 step 3b): the delivery state per (provider, kind) reads kind, attempts and processed_at, and
		// still no hash, error, version, revision or consent; it writes none of the three.
		{"ryft_api", "provider_inbox", "kind", "SELECT", true}, {"ryft_api", "provider_inbox", "attempts", "SELECT", true},
		{"ryft_api", "provider_inbox", "processed_at", "SELECT", true}, {"ryft_api", "provider_inbox", "payload_sha256", "SELECT", false},
		{"ryft_api", "provider_inbox", "error", "SELECT", false}, {"ryft_api", "provider_inbox", "version", "SELECT", false},
		{"ryft_api", "provider_inbox", "revision", "SELECT", false}, {"ryft_api", "provider_inbox", "consent_id", "SELECT", false},
		{"ryft_api", "provider_inbox", "kind", "UPDATE", false}, {"ryft_api", "provider_inbox", "attempts", "UPDATE", false},
		{"ryft_api", "provider_inbox", "processed_at", "UPDATE", false}, {"ryft_api", "provider_inbox", "kind", "INSERT", false},
		{"ryft_scoring", "provider_inbox", "kind", "SELECT", false}, {"ryft_notify", "provider_inbox", "processed_at", "SELECT", false},
		{"ryft_scoring", "samples", "origin", "SELECT", true}, {"ryft_scoring", "samples", "vendor", "SELECT", true},
		{"ryft_scoring", "sleep_segments", "record_state", "SELECT", true}, {"ryft_scoring", "samples", "origin", "UPDATE", false},
		{"ryft_scoring", "daily_scores", "hrv_metric", "UPDATE", true}, {"ryft_scoring", "daily_scores", "coverage", "INSERT", true},
		{"ryft_scoring", "daily_scores", "score_status", "UPDATE", true}, {"ryft_scoring", "connections", "status", "SELECT", false},
		{"ryft_api", "daily_scores", "hrv_metric", "SELECT", true}, {"ryft_api", "daily_scores", "coverage", "UPDATE", false},
		// 0085 (D336): the api strips the per-day heart-zone keys from details and changes no other column.
		{"ryft_api", "daily_scores", "details", "UPDATE", true}, {"ryft_api", "daily_scores", "readiness", "UPDATE", false},
		{"ryft_api", "daily_scores", "model_version", "UPDATE", false}, {"ryft_api", "daily_scores", "details", "INSERT", false},
		{"ryft_notify", "daily_scores", "details", "UPDATE", false}, {"ryft_ingest", "daily_scores", "details", "UPDATE", false},
		{"ryft_api", "samples", "origin", "UPDATE", false}, {"ryft_api", "samples", "vendor", "SELECT", true},
		{"ryft_notify", "samples", "origin", "SELECT", false}, {"ryft_notify", "samples", "vendor", "SELECT", false},
		{"ryft_notify", "daily_scores", "hrv_metric", "SELECT", true}, {"ryft_notify", "daily_scores", "coverage", "SELECT", false},
		{"ryft_notify", "connections", "status", "SELECT", false},
		{"ryft_ingest", "daily_scores", "hrv_metric", "SELECT", false},
		// 0132 (D468 step 3, F3): ingest writes and reads a ranked record's arrival on its rows; scoring and the api
		// may read it through their table-wide grants and write nothing; notify sees none of it.
		{"ryft_ingest", "sleep_segments", "record_version", "INSERT", true}, {"ryft_ingest", "sleep_segments", "record_version", "UPDATE", true},
		{"ryft_ingest", "sleep_segments", "record_received_at", "SELECT", true}, {"ryft_ingest", "samples", "record_version", "INSERT", true},
		{"ryft_ingest", "samples", "record_received_at", "UPDATE", true}, {"ryft_ingest", "samples", "record_version", "SELECT", true},
		{"ryft_scoring", "sleep_segments", "record_version", "UPDATE", false}, {"ryft_api", "samples", "record_version", "UPDATE", false},
		{"ryft_api", "sleep_segments", "record_received_at", "INSERT", false},
		{"ryft_notify", "sleep_segments", "record_version", "SELECT", false}, {"ryft_notify", "samples", "record_received_at", "SELECT", false},
	} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, $2, $3, $4)`, c.role, "public."+c.table, c.col, c.priv).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != c.want {
			t.Errorf("%s %s %s.%s: %v, want %v", c.role, c.priv, c.table, c.col, has, c.want)
		}
	}
	// 0067 (D297, D301): the api reads when an inbox row arrived and still never a payload or a record id, and
	// still writes nothing of the inbox; scoring writes the queue's closed_reason (and nothing of the key); the
	// api only reads it (it has no UPDATE of the column), ingest's table-wide UPDATE is unchanged and notify
	// sees neither table.
	for _, c := range []struct {
		role, table, col, priv string
		want                   bool
	}{
		{"ryft_api", "provider_inbox", "received_at", "SELECT", true}, {"ryft_api", "provider_inbox", "received_at", "UPDATE", false},
		{"ryft_api", "provider_inbox", "received_at", "INSERT", false}, {"ryft_api", "provider_inbox", "payload", "SELECT", false},
		{"ryft_api", "provider_inbox", "record_id", "SELECT", false}, {"ryft_api", "provider_inbox", "payload_sha256", "SELECT", false},
		{"ryft_api", "provider_inbox", "error", "SELECT", false},
		{"ryft_scoring", "provider_inbox", "received_at", "SELECT", false}, {"ryft_notify", "provider_inbox", "received_at", "SELECT", false},
		{"ryft_ingest", "provider_inbox", "received_at", "SELECT", true}, {"ryft_ingest", "provider_inbox", "received_at", "UPDATE", true},
		{"ryft_scoring", "score_queue", "closed_reason", "UPDATE", true}, {"ryft_scoring", "score_queue", "closed_reason", "SELECT", true},
		{"ryft_scoring", "score_queue", "closed_reason", "INSERT", false}, {"ryft_scoring", "score_queue", "scored_at", "UPDATE", true},
		{"ryft_scoring", "score_queue", "queued_at", "UPDATE", false}, {"ryft_scoring", "score_queue", "user_id", "UPDATE", false},
		{"ryft_api", "score_queue", "closed_reason", "SELECT", true}, {"ryft_api", "score_queue", "closed_reason", "UPDATE", false},
		{"ryft_api", "score_queue", "closed_reason", "INSERT", false},
		{"ryft_ingest", "score_queue", "closed_reason", "SELECT", true}, {"ryft_ingest", "score_queue", "closed_reason", "UPDATE", true},
		{"ryft_notify", "score_queue", "closed_reason", "SELECT", false}, {"ryft_notify", "score_queue", "closed_reason", "UPDATE", false},
	} {
		var has bool
		if err := pool.QueryRow(ctx, `SELECT has_column_privilege($1, $2, $3, $4)`, c.role, "public."+c.table, c.col, c.priv).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != c.want {
			t.Errorf("%s %s %s.%s: %v, want %v", c.role, c.priv, c.table, c.col, has, c.want)
		}
	}
	// 0065: ingest's fold may read the key columns and updated_at and repoint a rating (workout_id, updated_at); it
	// never reads or writes a value, creates one or deletes one (a dropped copy's rating goes with its workout).
	for _, c := range []struct {
		role, col, priv string
		want            bool
	}{
		{"ryft_ingest", "user_id", "SELECT", true}, {"ryft_ingest", "workout_id", "SELECT", true}, {"ryft_ingest", "updated_at", "SELECT", true},
		{"ryft_ingest", "session_rpe", "SELECT", false}, {"ryft_ingest", "created_at", "SELECT", false},
		{"ryft_ingest", "workout_id", "UPDATE", true}, {"ryft_ingest", "updated_at", "UPDATE", true},
		{"ryft_ingest", "session_rpe", "UPDATE", false}, {"ryft_ingest", "user_id", "UPDATE", false},
		{"ryft_ingest", "session_rpe", "INSERT", false}, {"ryft_ingest", "workout_id", "INSERT", false},
		{"ryft_api", "session_rpe", "UPDATE", true}, {"ryft_api", "session_rpe", "INSERT", true},
		{"ryft_scoring", "session_rpe", "SELECT", false}, {"ryft_notify", "session_rpe", "SELECT", true},
		// scoring's re-attach moves a rating off a workout it deletes: the key columns, never the value.
		{"ryft_scoring", "workout_id", "SELECT", true}, {"ryft_scoring", "user_id", "SELECT", true},
		{"ryft_scoring", "workout_id", "UPDATE", true}, {"ryft_scoring", "updated_at", "UPDATE", true},
		{"ryft_scoring", "session_rpe", "UPDATE", false}, {"ryft_scoring", "user_id", "UPDATE", false},
		{"ryft_scoring", "session_rpe", "INSERT", false}, {"ryft_scoring", "workout_id", "INSERT", false},
		{"ryft_notify", "workout_id", "SELECT", true},
	} {
		if has := scalar[bool](t, pool, `SELECT has_column_privilege($1, 'public.workout_ratings', $2, $3)`, c.role, c.col, c.priv); has != c.want {
			t.Errorf("%s %s workout_ratings.%s: %v, want %v", c.role, c.priv, c.col, has, c.want)
		}
	}
	// 0042: each queue's sequence belongs to its one writer.
	for _, c := range []struct {
		role, seq string
		want      bool
	}{
		{"ryft_api", "connection_deregistrations_id_seq", true}, {"ryft_ingest", "connection_deregistrations_id_seq", false},
		{"ryft_ingest", "provider_inbox_id_seq", true}, {"ryft_api", "provider_inbox_id_seq", false},
		{"ryft_scoring", "provider_inbox_id_seq", false}, {"ryft_notify", "connection_deregistrations_id_seq", false},
	} {
		if has := scalar[bool](t, pool, `SELECT has_sequence_privilege($1, $2, 'USAGE')`, c.role, "public."+c.seq); has != c.want {
			t.Errorf("%s USAGE %s: %v, want %v", c.role, c.seq, has, c.want)
		}
	}
}

// asRole connects to the pool's database as role with password.
func asRole(t *testing.T, poolURL, role, password string) *pgx.Conn {
	t.Helper()
	u, err := url.Parse(poolURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	c, err := pgx.Connect(context.Background(), u.String())
	if err != nil {
		t.Fatalf("connect as %s: %v", role, err)
	}
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	return c
}

// On the Supabase shape RLS is on; the roles must still see and write rows
// through their policy, and the password set as a SCRAM verifier must work.
func TestServiceRolesLogInAndPassRLS(t *testing.T) {
	pool := freshDB(t, true)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	for _, role := range []string{"ryft_ingest", "ryft_scoring", "ryft_api", "ryft_notify"} {
		if err := testsupport.WithRoleLock(ctx, func() error { return SetRolePassword(ctx, pool, role, testsupport.RolePassword(role)) }); err != nil {
			t.Fatal(err)
		}
	}
	if err := SetRolePassword(ctx, pool, "postgres", "x"); err == nil {
		t.Fatal("only service roles may be changed")
	}
	dsn := pool.Config().ConnString()
	id := "11111111-2222-3333-4444-555555555555"

	ingest := asRole(t, dsn, "ryft_ingest", testsupport.RolePassword("ryft_ingest"))
	var visible string
	if err := ingest.QueryRow(ctx, `SELECT string_agg(key, ',') FROM feature_flags`).Scan(&visible); err != nil || visible != "connect.garmin" {
		t.Fatal("ingest should see only the preview flag through RLS")
	}
	if _, err := ingest.Exec(ctx, `INSERT INTO users (id) VALUES ($1)`, id); err != nil {
		t.Fatalf("ingest insert through RLS: %v", err)
	}
	for _, stmt := range []string{
		`INSERT INTO users (id,blocked_at) VALUES (gen_random_uuid(),now())`,
		`UPDATE users SET blocked_at=now()`,
	} {
		_, err := ingest.Exec(ctx, stmt)
		var denied *pgconn.PgError
		if !errors.As(err, &denied) || denied.Code != "42501" {
			t.Fatalf("expected insufficient privilege for ingest: %v", err)
		}
	}
	if _, err := ingest.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source)
		VALUES ($1, 'steps', now(), now(), 1, 'count', 't')`, id); err != nil {
		t.Fatalf("ingest sample: %v", err)
	}
	// 0029: ingest applies the app's deletions of the three raw tables, through RLS, and cannot
	// delete a ryft-session workout (restrictive policy; the filtered row is not an error).
	if _, err := ingest.Exec(ctx, `UPDATE samples SET hk_id = gen_random_uuid() WHERE user_id=$1`, id); err != nil {
		t.Fatalf("ingest sets hk_id: %v", err)
	}
	if ct, err := ingest.Exec(ctx, `DELETE FROM samples WHERE user_id=$1 AND hk_id IS NOT NULL`, id); err != nil || ct.RowsAffected() != 1 {
		t.Fatalf("ingest deletes a sample by hk_id: %v %v", ct, err)
	}
	if _, err := ingest.Exec(ctx, `INSERT INTO sleep_segments (user_id, start_at, end_at, stage, source, hk_id)
		VALUES ($1, now(), now(), 'core', 't', gen_random_uuid())`, id); err != nil {
		t.Fatalf("ingest sleep segment: %v", err)
	}
	if ct, err := ingest.Exec(ctx, `DELETE FROM sleep_segments WHERE user_id=$1 AND hk_id IS NOT NULL`, id); err != nil || ct.RowsAffected() != 1 {
		t.Fatalf("ingest deletes a sleep segment by hk_id: %v %v", ct, err)
	}
	wPhone, wOwn := "aaaaaaaa-0000-0000-0000-0000000000f1", "aaaaaaaa-0000-0000-0000-0000000000f2"
	for _, w := range [][2]string{{wPhone, "Phone"}, {wOwn, "ryft-session"}} {
		if _, err := ingest.Exec(ctx, `INSERT INTO workouts (id, user_id, activity, start_at, end_at, source)
			VALUES ($1, $2, 'run', now(), now(), $3)`, w[0], id, w[1]); err != nil {
			t.Fatalf("ingest workout %s: %v", w[1], err)
		}
	}
	if ct, err := ingest.Exec(ctx, `DELETE FROM workouts WHERE user_id=$1 AND id = ANY($2)`, id, []string{wPhone, wOwn}); err != nil || ct.RowsAffected() != 1 {
		t.Fatalf("ingest deletes the phone workout only: %v %v", ct, err)
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM workouts WHERE id = $1`, wOwn); n != 1 {
		t.Fatal("the ryft-session workout must survive ingest's delete")
	}
	if _, err := ingest.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source)
		VALUES ($1, 'steps', now(), now(), 1, 'count', 't')`, id); err != nil {
		t.Fatalf("ingest sample again: %v", err)
	}
	if _, err := ingest.Exec(ctx, `DELETE FROM daily_scores`); err == nil || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("ingest must not delete scores: %v", err)
	}
	if _, err := ingest.Exec(ctx, `CREATE TABLE evil (x int)`); err == nil {
		t.Fatal("ingest must not create tables")
	}

	scoring := asRole(t, dsn, "ryft_scoring", testsupport.RolePassword("ryft_scoring"))
	var n int
	if err := scoring.QueryRow(ctx, `SELECT count(*) FROM samples WHERE user_id=$1`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("scoring must read the sample through RLS: n=%d err=%v", n, err)
	}
	if _, err := scoring.Exec(ctx, `INSERT INTO daily_scores (user_id, day) VALUES ($1, current_date)`, id); err != nil {
		t.Fatalf("scoring writes scores: %v", err)
	}
	if _, err := scoring.Exec(ctx, `UPDATE users SET tz='UTC'`); err == nil {
		t.Fatal("scoring must not change users")
	}
	if _, err := scoring.Exec(ctx, `UPDATE users SET sleep_base_learned_min=480, sleep_base_learned_at=now() WHERE id=$1`, id); err != nil {
		t.Fatalf("scoring stores the learned sleep baseline: %v", err)
	}
	if _, err := scoring.Exec(ctx, `UPDATE users SET sleep_base_manual=false WHERE id=$1`, id); err == nil {
		t.Fatal("only the user turns the manual baseline off")
	}

	notify := asRole(t, dsn, "ryft_notify", testsupport.RolePassword("ryft_notify"))
	var last *time.Time
	if err := notify.QueryRow(ctx, `SELECT max(start_at) FROM samples WHERE user_id=$1 AND type='steps'`, id).Scan(&last); err != nil || last == nil {
		t.Fatalf("notify reads when the last sample arrived, through RLS: %v %v", last, err)
	}
	var tz string
	if err := notify.QueryRow(ctx, `SELECT tz FROM users WHERE id=$1`, id).Scan(&tz); err != nil {
		t.Fatalf("notify reads the user's time zone: %v", err)
	}
	if _, err := notify.Exec(ctx, `INSERT INTO notifications_sent (user_id, day, category) VALUES ($1, current_date, 'MORNING_SCORE')`, id); err != nil {
		t.Fatalf("notify claims a send: %v", err)
	}
	for _, q := range []string{`SELECT title, strain FROM sessions`, `SELECT value FROM personal_records`, `SELECT name_de FROM exercises`,
		`UPDATE notifications_sent SET category=category WHERE false`, `INSERT INTO notifications_sent (devices) SELECT 0 WHERE false`,
		`SELECT email FROM users`, `SELECT source FROM samples`, `UPDATE users SET tz='UTC'`,
		`INSERT INTO push_tokens (user_id, device_id, token, env) VALUES ('` + id + `', gen_random_uuid(), repeat('a', 64), 'sandbox')`} {
		if _, err := notify.Exec(ctx, q); err == nil {
			t.Fatalf("notify must not: %s", q)
		}
	}

	api := asRole(t, dsn, "ryft_api", testsupport.RolePassword("ryft_api"))
	if !scalar[bool](t, pool, `SELECT relrowsecurity FROM pg_class WHERE oid='public.ryft_age_weeks'::regclass`) {
		t.Fatal("RYFT Age weeks must enable RLS")
	}
	for _, role := range []string{"anon", "authenticated", "service_role"} {
		if scalar[bool](t, pool, `SELECT has_table_privilege($1, 'public.ryft_age_weeks', 'SELECT,INSERT,UPDATE,DELETE')`, role) {
			t.Fatalf("%s has a Data API grant on RYFT Age weeks", role)
		}
	}
	const insertAge = `INSERT INTO ryft_age_weeks
		(user_id, week_end, window_from, status, chronological_age, age, delta, confidence, valid_weeks, components, model_version, inputs_digest)
		VALUES ($1, '2026-11-29', '2026-08-31', 'ok', $2, 25, 0, 'high', 5, '[]', '2026.11.3', decode('', 'hex'))`
	if _, err := api.Exec(ctx, insertAge, id, 17); err == nil {
		t.Fatal("RYFT Age weeks admitted an underage week")
	}
	if _, err := api.Exec(ctx, insertAge, id, 25); err != nil {
		t.Fatalf("api writes RYFT Age through RLS: %v", err)
	}
	if err := api.QueryRow(ctx, `SELECT count(*) FROM ryft_age_weeks WHERE user_id=$1`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("api reads RYFT Age through RLS: %v", err)
	}

	// 0085: the strip of the per-day keys is the api's one write to daily_scores, and it reaches details alone.
	if _, err := scoring.Exec(ctx, `UPDATE daily_scores SET details='{"heart_zone_minutes":4,"hr_minutes_awake":9,"hr_minutes":7}'
		WHERE user_id=$1 AND day=current_date`, id); err != nil {
		t.Fatalf("scoring stores details: %v", err)
	}
	if ct, err := api.Exec(ctx, `UPDATE daily_scores SET details = details - 'heart_zone_minutes' - 'hr_minutes_awake'
		WHERE user_id=$1`, id); err != nil || ct.RowsAffected() != 1 {
		t.Fatalf("api strips the day keys: %v %v", ct, err)
	}
	if n := scalar[int](t, pool, `SELECT count(*) FROM daily_scores WHERE user_id=$1 AND details = '{"hr_minutes":7}'::jsonb`, id); n != 1 {
		t.Fatal("the strip must leave every other key of details")
	}
	for _, q := range []string{`UPDATE daily_scores SET readiness=1 WHERE user_id=$1`,
		`UPDATE daily_scores SET details = '{}', model_version='x' WHERE user_id=$1`} {
		if _, err := api.Exec(ctx, q, id); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("api must change no other column of daily_scores (%s): %v", q, err)
		}
	}

	if _, err := api.Exec(ctx, `DELETE FROM samples WHERE user_id=$1`, id); err != nil {
		t.Fatalf("api deletes an account's rows: %v", err)
	}
	if _, err := api.Exec(ctx, `INSERT INTO samples (user_id, type, start_at, end_at, value, unit, source)
		VALUES ($1, 'steps', now(), now(), 1, 'count', 't')`, id); err == nil {
		t.Fatal("api must not write raw data")
	}
	// 0028: the api queues the days of an import and holds the user's import lease, through RLS;
	// scoring marks them scored but cannot queue them; notify reads a session's origin only.
	if _, err := api.Exec(ctx, `INSERT INTO score_queue (user_id, day, queued_at, scored_at)
		VALUES ($1, '2026-10-18', now(), NULL) ON CONFLICT (user_id, day) DO UPDATE SET queued_at = now(), scored_at = NULL`, id); err != nil {
		t.Fatalf("api queues days: %v", err)
	}
	if _, err := api.Exec(ctx, `UPDATE users SET import_lease_until = now() + interval '2 minutes' WHERE id=$1 AND import_lease_until IS NULL`, id); err != nil {
		t.Fatalf("api takes the import lease: %v", err)
	}
	if _, err := scoring.Exec(ctx, `INSERT INTO score_queue (user_id, day) VALUES ($1, '2026-10-19')`, id); err == nil {
		t.Fatal("scoring must not queue days")
	}
	// The api re-queues a day; it cannot move a queue row to another user or day.
	if _, err := api.Exec(ctx, `UPDATE score_queue SET user_id = user_id WHERE user_id = $1`, id); err == nil {
		t.Fatal("api must not update score_queue.user_id")
	}
	if _, err := api.Exec(ctx, `UPDATE score_queue SET day = day + 1 WHERE user_id = $1`, id); err == nil {
		t.Fatal("api must not update score_queue.day")
	}
	if _, err := api.Exec(ctx, `INSERT INTO sessions (user_id, id, started_at, status, origin, import_source)
		VALUES ($1, gen_random_uuid(), now(), 'completed', 'import', 'alpha_progression')`, id); err != nil {
		t.Fatalf("api stores an imported session: %v", err)
	}
	if err := notify.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE user_id=$1 AND origin = 'import'`, id).Scan(&n); err != nil || n != 1 {
		t.Fatalf("notify reads a session's origin through RLS: n=%d err=%v", n, err)
	}
	if _, err := notify.Exec(ctx, `SELECT import_source FROM sessions`); err == nil {
		t.Fatal("notify must not read import_source")
	}
	if _, err := asRoleErr(dsn, "ryft_api", "wrong-password"); err == nil {
		t.Fatal("a wrong password must fail")
	}
}

// D93: migrate rewrites a role's verifier only when its password changed; the
// same password again leaves it (and its salt, which the pooler caches) alone.
func TestEnsureRolePassword(t *testing.T) {
	pool := freshDB(t, false)
	ctx := context.Background()
	if err := Migrate(ctx, pool, quiet); err != nil {
		t.Fatal(err)
	}
	// ryft_api is rotated and restored below: hold the role lock for the whole test so no
	// other package's SetRolePassword runs in between (roles are cluster-wide).
	testsupport.LockRoles(t)
	const role, rotated = "ryft_api", "pw-ryft_api-rotated-0123"
	pw := testsupport.RolePassword(role)
	dsn := pool.Config().ConnString()
	verifier := func() string {
		t.Helper()
		var v string
		if err := pool.QueryRow(ctx, `SELECT rolpassword FROM pg_authid WHERE rolname = $1`, role).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	ensure := func(step, password string, want bool) {
		t.Helper()
		changed, err := EnsureRolePassword(ctx, pool, dsn, role, password)
		if err != nil || changed != want {
			t.Fatalf("%s: changed %v, err %v; want changed %v", step, changed, err, want)
		}
	}
	if _, err := pool.Exec(ctx, `ALTER ROLE ryft_api NOLOGIN`); err != nil {
		t.Fatal(err)
	}
	ensure("NOLOGIN, as migration 0009 creates it", pw, true)
	set := verifier()
	ensure("the same password", pw, false)
	if verifier() != set {
		t.Fatal("the same password must leave the verifier (and its salt) as it is")
	}
	ensure("a new password", rotated, true)
	if _, err := asRoleErr(dsn, role, pw); err == nil {
		t.Fatal("the old password must no longer log in")
	}
	_ = asRole(t, dsn, role, rotated)
	ensure("back", pw, true)
	if _, err := EnsureRolePassword(ctx, pool, dsn, "postgres", "x"); err == nil {
		t.Fatal("only service roles may be changed")
	}
	if _, err := EnsureRolePassword(ctx, pool, dsn, role, ""); err == nil {
		t.Fatal("an empty password is refused")
	}
}

func TestPoolerUser(t *testing.T) {
	for owner, want := range map[string]string{"postgres.ydgbemufggwnegbnjhkm": "ryft_api.ydgbemufggwnegbnjhkm", "postgres": "ryft_api"} {
		if got := poolerUser(owner, "ryft_api"); got != want {
			t.Errorf("%s: %s, want %s", owner, got, want)
		}
	}
}

func asRoleErr(poolURL, role, password string) (*pgx.Conn, error) {
	u, _ := url.Parse(poolURL)
	u.User = url.UserPassword(role, password)
	return pgx.Connect(context.Background(), u.String())
}

func TestScoringWritesOnlySessionLoad(t *testing.T) {
	pool := freshDB(t, false)
	if err := Migrate(context.Background(), pool, quiet); err != nil {
		t.Fatal(err)
	}
	for col, want := range map[string]bool{"muscular_trimp": true, "strain": true, "volume_kg": true, "workout_id": true,
		"status": false, "started_at": false, "title": false} {
		var has bool
		if err := pool.QueryRow(context.Background(), `SELECT has_column_privilege('ryft_scoring', 'public.sessions', $1, 'UPDATE')`, col).Scan(&has); err != nil {
			t.Fatal(err)
		}
		if has != want {
			t.Errorf("ryft_scoring UPDATE sessions.%s: %v, want %v", col, has, want)
		}
	}
}
