#!/usr/bin/env bash
set -euo pipefail
HERE=$(cd "$(dirname "$0")/../.." && pwd)
state() { python3 -I "$HERE/scripts/plus_cutover_state.py" "$@"; }
fail() { echo "plus_cutover_state_test: $*" >&2; exit 1; }
bad() {
  local out rc=0
  out=$(state "$@" 2>&1) || rc=$?
  [ "$rc" = 1 ] && [[ $out == *::error*plus-sandbox-cutover*OPERATIONS.md* ]] ||
    fail "expected an actionable cutover error (exit 1), got exit $rc: $out"
}
bad 2026-12-20 beta ""
bad 2026-12-20 allowlist ""
bad 2026-02-30 allowlist 2026-12-21
[ "$(state "" beta "")" = "" ] || fail "expected no cutover for pre-release beta"
[ "$(state "" allowlist 2026-12-21)" = 2026-12-21 ] || fail "expected committed date before persisting"
[ "$(state 2026-12-20 allowlist 2026-12-21)" = 2026-12-20 ] || fail "expected persisted date"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export PATH="$tmp:$PATH"
cat > "$tmp/gcloud" <<'SH'
#!/usr/bin/env bash
set -euo pipefail
case "$*" in
  'secrets versions list plus-sandbox-cutover --project=ryftlab-prod --filter=state=ENABLED --format=json --quiet')
    case "$CUTOVER_CASE" in
      absent) printf '[]\n' ;;
      unreadable) exit 69 ;;
      unreadable_output) printf 'invalid JSON\n' ;;
      *) printf '[{"state":"ENABLED"}]\n' ;;
    esac
    ;;
  'secrets versions access latest --secret=plus-sandbox-cutover --project=ryftlab-prod --out-file='*' --quiet')
    case "$CUTOVER_CASE" in
      good) printf '2026-12-20' > "${7#--out-file=}" ;;
      malformed) printf '2026-12-20\n' > "${7#--out-file=}" ;;
      empty) : > "${7#--out-file=}" ;;
      *) exit 69 ;;
    esac
    ;;
  *) exit 70 ;;
esac
SH
chmod +x "$tmp/gcloud"
[ "$(CUTOVER_CASE=absent state --read-persisted)" = "" ] || fail "expected an empty secret state"
[ "$(CUTOVER_CASE=good state --read-persisted)" = 2026-12-20 ] || fail "expected the latest version's date"
for CUTOVER_CASE in unreadable unreadable_output malformed empty access_denied; do
  export CUTOVER_CASE
  bad --read-persisted
done
echo "plus_cutover_state_test: passed"
