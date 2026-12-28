#!/usr/bin/env bash
# The owner-run replay of one account's two Garmin rows that failed with parse (D468 step 3):
# -check, -apply or -effect with -user <uuid>; DATABASE_URL for ryft_ingest. Prints counts only
# (docs/OPERATIONS.md). -inventory -from YYYY-MM-DD -to YYYY-MM-DD lists the account's Garmin
# inventory, read only.
set -euo pipefail
cd "$(dirname "$0")/../backend"
exec go run ./cmd/garmin-replay "$@"
