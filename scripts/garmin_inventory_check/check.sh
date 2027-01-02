#!/usr/bin/env bash
# The owner's read-only Garmin inventory of his pilot account, local wake days 2026-12-24 .. 2026-12-30 (approved
# 2026-12-31). Two psql sessions, each BEGIN TRANSACTION READ ONLY ... ROLLBACK: ingest.sql as ryft_ingest and
# api.sql as ryft_api. Prints counts, yes/no and closed labels only.
#
# The account UUID is read from the terminal without echo and reaches psql only on its stdin (as `\set uid`),
# never as an argument, so it is not in `ps` or a shell history. Each database password comes from Secret Manager
# (the version deploy/run pins) into PGPASSWORD for one psql call; never into an argument, a file or the output.
# Nothing is written, locally or in the database.
#
# From the repository root of an up-to-date main, with `gcloud auth login` done and psql installed:
#   scripts/garmin_inventory_check/check.sh
set +x
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
here=scripts/garmin_inventory_check
project=ryftlab-prod

for tool in psql gcloud sed; do
  command -v "$tool" >/dev/null || { echo "check: $tool is required" >&2; exit 2; }
done
ref=$(sed -n 's/^SUPABASE_PROJECT_REF=//p' deploy/run/config.env)
pooler=$(sed -n 's/^SUPABASE_POOLER_HOST=//p' deploy/run/config.env)
v_ingest=$(sed -n 's/.*name: db-password-ingest, key: "\([0-9]*\)".*/\1/p' deploy/run/ingest.yaml)
v_api=$(sed -n 's/.*name: db-password-api, key: "\([0-9]*\)".*/\1/p' deploy/run/api.yaml)
[[ -n $ref && -n $pooler && -n $v_ingest && -n $v_api ]] || { echo "check: config.env or the pins are unreadable" >&2; exit 2; }

read -r -s -p "Pilot account UUID (not shown): " pilot
echo
[[ $pilot =~ ^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$ ]] || { echo "check: not a lower-case UUID" >&2; exit 2; }

# session ROLE SECRET VERSION SQLFILE: the uid line and the file on stdin; psql's own messages are terse (no
# statement text, so no uid in an error).
session() {
  local pw
  pw=$(gcloud secrets versions access "$3" --secret="$2" --project="$project" 2>/dev/null) ||
    { echo "check: no password for $1" >&2; exit 3; }
  { printf '\\set uid %s\n' "$pilot"; cat "$4"; } |
    PGPASSWORD=$pw psql -X -q -w -v ON_ERROR_STOP=1 -A -F ' | ' \
      "host=$pooler port=6543 dbname=postgres user=$1.$ref sslmode=verify-full sslrootcert=backend/certs/supabase-ca.crt connect_timeout=10" \
      -f - || { echo "check: the $1 session failed (nothing written)" >&2; exit 3; }
}

echo "== ryft_ingest: night, HRV by method, respiration, SpO2, deliveries =="
session ryft_ingest db-password-ingest "$v_ingest" "$here/ingest.sql"
echo "== ryft_api: stored scores =="
session ryft_api db-password-api "$v_api" "$here/api.sql"
pilot=
