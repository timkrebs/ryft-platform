#!/usr/bin/env bash
# The wrapper reaches the command from any directory, passes its arguments and exit code, and prints no account.
set -euo pipefail
here="$(cd "$(dirname "$0")/../.." && pwd)"
cd /
id=0f8fad5b-d9cb-469f-a165-70867728950e
fail() { echo "garmin_replay_test: $*" >&2; exit 1; }

set +e
out=$(env -u DATABASE_URL "$here/scripts/garmin_replay.sh" -user "$id" -check 2>&1)
code=$?
set -e
# go run reports a non-zero exit as 1 ("exit status 2" on stderr).
[[ $code != 0 ]] || fail "no DATABASE_URL: exit 0"
[[ $out == *"-user <uuid> and exactly one of -check, -apply, -effect"* ]] || fail "no usage line"
[[ $out != *"$id"* ]] || fail "printed the account"

set +e
out=$(DATABASE_URL=postgres://synthetic.invalid/x "$here/scripts/garmin_replay.sh" -user "$id" -check -apply 2>&1)
code=$?
set -e
[[ $code != 0 ]] || fail "two modes: exit 0"
[[ $out != *"$id"* && $out != *synthetic.invalid* ]] || fail "printed the account or the URL"
echo "garmin_replay_test: ok"
