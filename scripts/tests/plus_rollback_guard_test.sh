#!/usr/bin/env bash
# A serving API revision must prove its sandbox mode after the release cutover.
set -euo pipefail
HERE=$(cd "$(dirname "$0")/../.." && pwd)
unset GITHUB_ACTIONS
guard() { python3 -I "$HERE/scripts/plus_rollback_guard.py" "$1"; }
fail() { echo "plus_rollback_guard_test: $*" >&2; exit 1; }
revision() {
  printf '{"kind":"Revision","spec":{"containers":[{"env":[{"name":"PLUS_SANDBOX","value":"%s"}]}]}}\n' "$1"
}
bad() {
  local out rc=0
  out=$(guard 2026-12-20 2>&1) || rc=$?
  [ "$rc" = 1 ] && [[ $out == *"$1"* ]] || fail "expected '$1' (exit 1), got exit $rc: $out"
}
revision beta | guard "" || fail "beta must be a rollback target before cutover"
revision allowlist | guard 2026-12-20 || fail "allowlist must be a rollback target after cutover"
revision beta | bad "PLUS_SANDBOX=beta"
revision ' beta ' | bad "PLUS_SANDBOX=beta"
printf '{"spec":{"containers":[{"env":[]} ]}}\n' | bad "cannot verify"
printf '{"spec":{"containers":[{"env":[{"name":"PLUS_SANDBOX","valueFrom":{}}]}]}}\n' | bad "cannot verify"
printf '{"spec":{"containers":[{"env":[{"name":"PLUS_SANDBOX","value":"beta"},{"name":"PLUS_SANDBOX","value":"allowlist"}]}]}}\n' | bad "cannot verify"
printf 'not a revision\n' | bad "cannot verify"

# Run the workflow's record step and its failed-smoke rollback with fake Cloud Run calls.
if command -v yq >/dev/null 2>&1 && yq --version 2>&1 | grep mikefarah >/dev/null; then
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' EXIT
  wf=$HERE/.github/workflows/deploy.yml
  yq -r '.jobs.deploy.steps[] | select(.name == "Render deploy/run with the digests") | .run' "$wf" > "$tmp/render"
  yq -r '.jobs.deploy.steps[] | select(.id == "record") | .run' "$wf" > "$tmp/record"
  yq -r '.jobs.deploy.steps[] | select(.name == "The services, then make smoke-prod, and roll back when either fails") | .run' "$wf" > "$tmp/rollout"
  mkdir -p "$tmp/deploy/run"
  printf 'PLUS_SANDBOX_CUTOVER=2026-12-20\n' > "$tmp/deploy/run/config.env"
  ln -s "$HERE/scripts" "$tmp/scripts"
  cd "$tmp"
  export RUNNER_TEMP=$tmp GITHUB_ENV=$tmp/env GITHUB_OUTPUT=$tmp/outputs GITHUB_STEP_SUMMARY=$tmp/summary
  : > "$tmp/digests"
  (
    # The render runs on Linux. macOS ships a Bash without mapfile.
    if ! type mapfile >/dev/null 2>&1; then
      mapfile() { args=(); }
      export -f mapfile
    fi
    python3() { [ "$2" = scripts/cloudrun_render.py ]; }
    export -f python3
    bash -e -o pipefail "$tmp/render"
  ) || fail "render step failed to export the release marker"
  [ "$(cat "$GITHUB_ENV")" = PLUS_SANDBOX_CUTOVER=2026-12-20 ] || fail "missing validated cutover date"
  export "$(cat "$GITHUB_ENV")"
  export REGION=example-reg PROJECT=example-project
  export D285_COMMIT=0123456789abcdef0123456789abcdef01234567 MODE=beta
  timeout() { shift 3; "$@"; }
  make() { [ "$1" = smoke-prod ] && return 23; return 90; }
  gcloud() {
    case "$1 $2 $3" in
      "run services describe")
        if [[ $* == *--format=json* ]]; then
          printf '{"status":{"traffic":[{"percent":100,"revisionName":"%s-00001-abc"}]}}\n' "$4"
        else
          printf '%s-00002-abc\n' "$4"
        fi
        ;;
      "run revisions describe") revision "$MODE" ;;
      "run services replace") printf 'replace %s\n' "$4" >> "$RUNNER_TEMP/changes" ;;
      "run services update-traffic") printf 'restore %s\n' "$4" >> "$RUNNER_TEMP/changes" ;;
      *) return 91 ;;
    esac
  }
  export -f timeout make gcloud revision
  rc=0
  bash -e -o pipefail "$tmp/record" > "$tmp/log" 2>&1 || rc=$?
  [ "$rc" = 1 ] && grep -F '::error title=Plus cutover::' "$tmp/log" >/dev/null &&
    [ ! -e "$tmp/changes" ] || fail "record must refuse beta before rollout"
  date +%s > "$tmp/deploy-started"
  for MODE in beta allowlist; do
    rc=0
    : > "$tmp/changes"
    bash -e -o pipefail "$tmp/rollout" > "$tmp/log" 2>&1 || rc=$?
    [ "$rc" = 23 ] || fail "rollout must preserve the failed smoke's exit status"
    [ "$(grep -c '^replace ' "$tmp/changes")" = 4 ] || fail "expected each service to roll out before smoke"
    [ "$(grep -Ec '^restore (ingest|notify|scoring)$' "$tmp/changes")" = 3 ] ||
      fail "the other services must roll back"
    if [ "$MODE" = beta ]; then
      if grep -F 'restore api' "$tmp/changes" >/dev/null; then fail "rollback routed traffic to beta"; fi
      grep -F 'Current API traffic stays in place' "$tmp/log" >/dev/null &&
        grep -F '$SAFE_API_REV=100' "$tmp/log" >/dev/null || fail "missing manual rollback instructions"
    else
      grep -Fx 'restore api' "$tmp/changes" >/dev/null || fail "rollback did not restore the allowlist revision"
    fi
  done
fi
echo "plus_rollback_guard_test: passed"
