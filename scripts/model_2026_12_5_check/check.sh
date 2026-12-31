#!/usr/bin/env bash
# The owner's every-account check after model 2026.12.5's 455-day recompute (D479, docs/OPERATIONS.md → Rescoring →
# Checking 2026.12.5). Read only. It reads the checked execution's own log lines (Cloud Logging, ryft-logs keeps
# 14 days) through run.jq, so each account is judged by the decision the job made when it reached it and, on
# success, by the first day it logged. The mapping goes to psql on stdin, as ryft_api, in one READ ONLY transaction
# (check.sql); account IDs are never an argument, a file or output. It prints counts and closed labels only.
#
# From the repository root, with `gcloud auth login` (Logs Viewer and Secret Manager read on ryftlab-prod), psql and
# jq:
#   scripts/model_2026_12_5_check/check.sh <EXECUTION>
# <EXECUTION> is the job execution's name (gcloud run jobs executions list --job=rescore ...), not an account.
set +x
set -euo pipefail
umask 077
cd "$(dirname "$0")/../.."
here=scripts/model_2026_12_5_check
project=ryftlab-prod

[[ $# -eq 1 && $1 =~ ^rescore-[a-z0-9]{1,20}$ ]] || { echo "check: one argument, the execution name (rescore-...)" >&2; exit 2; }
execution=$1
for tool in psql gcloud jq sed; do
  command -v "$tool" >/dev/null || { echo "check: $tool is required" >&2; exit 2; }
done
ref=$(sed -n 's/^SUPABASE_PROJECT_REF=//p' deploy/run/config.env)
pooler=$(sed -n 's/^SUPABASE_POOLER_HOST=//p' deploy/run/config.env)
v_api=$(sed -n 's/.*name: db-password-api, key: "\([0-9]*\)".*/\1/p' deploy/run/api.yaml)
[[ -n $ref && -n $pooler && -n $v_api ]] || { echo "check: config.env or the pins are unreadable" >&2; exit 2; }

filter="resource.type=\"cloud_run_job\" AND resource.labels.job_name=\"rescore\" AND labels.\"run.googleapis.com/execution_name\"=\"$execution\""
run=$(gcloud logging read "$filter" --project="$project" --freshness=14d --format=json 2>/dev/null | jq -c -f "$here/run.jq") ||
  { echo "check: the execution's log lines are unreadable" >&2; exit 3; }
[[ $run != *"'"* && $run != *'\'* ]] || { echo "check: unexpected characters in the run reference" >&2; exit 3; }

pw=$(gcloud secrets versions access "$v_api" --secret=db-password-api --project="$project" 2>/dev/null) ||
  { echo "check: no password for ryft_api" >&2; exit 3; }
{ printf "\\\\set run '%s'\n" "$run"; cat "$here/check.sql"; } |
  PGPASSWORD=$pw psql -X -q -w -v ON_ERROR_STOP=1 -A -F ' | ' \
    "host=$pooler port=6543 dbname=postgres user=ryft_api.$ref sslmode=verify-full sslrootcert=backend/certs/supabase-ca.crt connect_timeout=10" \
    -f - || { echo "check: the ryft_api session failed (nothing written)" >&2; exit 3; }
run= pw=
