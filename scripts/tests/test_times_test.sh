#!/usr/bin/env bash
# shellcheck disable=SC1091,SC2154
set -euo pipefail
. "$(dirname "$0")/lib.sh"

fixtures="$HERE/scripts/tests/fixtures/test_times"
run() {
  : >"$GITHUB_STEP_SUMMARY"
  python3 "$HERE/scripts/test_times.py" "$fixtures/$1.json" >"$tmp/out"
}
fail() { echo "✗ test_times_test: $*" >&2; exit 1; }
expect() {
  grep -Fq -- "$2" "$1" || fail "expected '$2' in ${1##*/}"
}

run truncated
for report in "$tmp/out" "$GITHUB_STEP_SUMMARY"; do
  expect "$report" '### go test: unfinished'
  grep -Fxq -- '#### internal/example' "$report" || fail "missing unfinished package in ${report##*/}"
  expect "$report" '#### internal/example TestStillRunning'
  expect "$report" 'package setup complete'
  expect "$report" 'waiting for the last result'
  if grep -Fq -- '#### internal/example TestFinished' "$report"; then
    fail "a passed test was reported as unfinished in ${report##*/}"
  fi
done

run failures
expect "$tmp/out" '| internal/example | 12.0 | fail | 1 | 0.02 |'
expect "$tmp/out" '===== FAIL internal/example TestFailure'
expect "$tmp/out" 'test assertion failed'
expect "$tmp/out" '===== FAIL internal/panic (package output, from the panic)'
expect "$tmp/out" 'panic: test timed out'
expect "$tmp/out" '===== BUILD FAILED internal/broken'
expect "$tmp/out" 'undefined: example'
expect "$GITHUB_STEP_SUMMARY" '### go test: failed'
if grep -Fq -- '### go test: unfinished' "$tmp/out" "$GITHUB_STEP_SUMMARY"; then
  fail "a terminal failure was reported as unfinished"
fi
run pipes
for report in "$tmp/out" "$GITHUB_STEP_SUMMARY"; do
  for row in '| TestTable/a\|b | pkg | 1.25 | pass |' '| TestTable/c\|\|d\|e | pkg | 0.50 | fail |'; do
    grep -Fxq -- "$row" "$report" || fail "expected the row '$row' in ${report##*/}"
  done
  grep -Fxq -- '#### pkg TestTable/still|running' "$report" || fail "expected the raw unfinished name in ${report##*/}"
done
grep -Fxq -- '===== FAIL pkg TestTable/c||d|e' "$tmp/out" || fail "expected the raw failed name in out"
expect "$tmp/out" 'repeated pipes assertion failed'
echo "✓ test_times_test"
