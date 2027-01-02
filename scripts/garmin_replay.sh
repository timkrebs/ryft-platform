#!/usr/bin/env bash
# The owner-run replay of one account's two Garmin rows that failed with parse (D468 step 3):
# -check, -apply or -effect with -user <uuid>; DATABASE_URL for ryft_ingest. Prints counts only
# (docs/OPERATIONS.md). -inventory -from YYYY-MM-DD -to YYYY-MM-DD lists the account's Garmin
# inventory, read only: per wake day the HRV night summary (summary, sum_win) and, with the optional
# SCORES_DATABASE_URL for ryft_api, the stored score per day (row, model, hrv_ms presence, label,
# coverage), never a value. Unset, the stored scores are not read (exit 0).
set -euo pipefail
cd "$(dirname "$0")/../backend"
exec go run ./cmd/garmin-replay "$@"
