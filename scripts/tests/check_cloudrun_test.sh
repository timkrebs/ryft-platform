#!/usr/bin/env bash
# scripts/check_cloudrun.py against copies of deploy/run (and of infra/gcp/gates.auto.tfvars, whose gate
# edge api's and ingest's ingress follows, D242): the committed templates pass, and each
# mutation of a copy fails with its own message (design §3's limits, ingress, accounts, the h2c port,
# probes, ticket-b.md's env and secret tables, the pins, P5, the key allowlist and the YAML shape).
# The fake values the check renders with are its own, built at run time.
set -euo pipefail
HERE=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
unset GITHUB_ACTIONS  # plain findings, no workflow commands, also in CI
fail() { echo "✗ check_cloudrun_test: $*" >&2; exit 1; }
# The interpreter itself, not a shim: the cases without yq run with a PATH of one empty directory.
py=$(python3 -I -c 'import sys; print(sys.executable)') || fail "python3 is missing"
check() { "$py" -I "$HERE/scripts/check_cloudrun.py" "$@"; }

# The renderer normally catches a missing cap first. The connection check must also
# report it when given an incomplete config, even with a cap in the rendered api.
"$py" -I - "$HERE/scripts/check_cloudrun.py" <<'PYTEST'
import runpy
import sys
check = runpy.run_path(sys.argv[1])
check["plains"]["api"] = {"CONNECT_PROVIDERS": "", "CONNECT_GARMIN_USER_CAP": "0"}
check["check_connect"]({"CONNECT_PROVIDERS": ""}, {})
assert any("CONNECT_GARMIN_USER_CAP is missing" in err for err in check["errs"])
PYTEST

# The renderer refuses a malformed minimum build first (D469). check_min_build must also refuse one in the
# rendered rows on its own, and judge hard against soft component by component as whole numbers.
"$py" -I - "$HERE/scripts/check_cloudrun.py" <<'PYTEST'
import runpy
import sys
check = runpy.run_path(sys.argv[1])
cases = [("", "", None), ("1.4", "", None), ("", "1.4", None), ("1.10", "1.9", None), ("1", "1.0.0", None),
         ("1" * 24, "1", None), ("1.4", "1.5", "is above"), ("1.9", "1.10", "is above"),
         ("1" * 25, "", "APP_MIN_BUILD_SOFT='" + "1" * 25 + "': empty, or a build"),
         ("", "1.2.3.4.5", "APP_MIN_BUILD_HARD='1.2.3.4.5': empty, or a build"),
         ("x", "1", "APP_MIN_BUILD_SOFT='x': empty, or a build")]
for soft, hard, want in cases:
    check["errs"].clear()
    check["plains"].clear()
    check["plains"]["api"] = {"APP_MIN_BUILD_SOFT": soft, "APP_MIN_BUILD_HARD": hard}
    check["check_min_build"]()
    got = check["errs"]
    if want is None:
        assert not got, (soft, hard, got)
    else:
        assert len(got) == 1 and want in got[0] and got[0].startswith("api.yaml:"), (soft, hard, got)
PYTEST

# Without a mikefarah yq the check refuses (exit 2), it never passes: no yq at all, and another yq.
mkdir "$tmp/bin"
rc=0; PATH="$tmp/bin" check >/dev/null 2>&1 || rc=$?
[ "$rc" = 2 ] || fail "without yq the check must exit 2 (got $rc)"
printf '#!/bin/sh\necho "yq 3.4.1"\n' > "$tmp/bin/yq"
chmod +x "$tmp/bin/yq"
rc=0; PATH="$tmp/bin" check >/dev/null 2>&1 || rc=$?
[ "$rc" = 2 ] || fail "with a yq that is not mikefarah's the check must exit 2 (got $rc)"

# yq is on ubuntu-latest and CI installs the pinned one. Locally a missing yq skips the rest with a
# notice; in CI it is a failure.
if ! command -v yq >/dev/null 2>&1 || ! yq --version 2>&1 | grep -q mikefarah; then
  if [ -n "${CI:-}" ]; then fail "yq (mikefarah v4) is missing in CI: check_cloudrun.py cannot run"; fi
  echo "- check_cloudrun_test: SKIPPED the checks against copies, yq (mikefarah v4) is not installed locally (brew install yq). CI does not skip."
  exit 0
fi

d=$tmp/run
g=$tmp/gates.auto.tfvars  # a copy of infra/gcp's gates: api's and ingest's ingress follows its edge (D242)
# fresh: new copies in one starting shape, whatever phase of runbook GCP 16 is committed: edge off, ingress
# all on api and ingest, one hop. So a PR that moves the gate or makes the deploy PR keeps this test green;
# the committed tree itself is checked as it is (below, before the first fresh).
# App Attest likewise starts at off, no exempt account and no ring pinned, whether the warn flip (D247) is
# committed or not; base is the PR base's config.env the next check reads (none: the order rule is skipped).
fresh() {
  local k f r
  rm -rf "$d"; cp -R "$HERE/deploy/run" "$d"; cp "$HERE/infra/gcp/gates.auto.tfvars" "$g"
  edge_is off
  baseline config.env '^XFF_TRUSTED_HOPS=' 'XFF_TRUSTED_HOPS=1'
  baseline api.yaml '^ *run[.]googleapis[.]com/ingress:' '    run.googleapis.com/ingress: all'
  baseline ingest.yaml '^ *run[.]googleapis[.]com/ingress:' '    run.googleapis.com/ingress: all'
  baseline config.env '^APP_ATTEST=' 'APP_ATTEST=off'
  baseline config.env '^APP_ATTEST_EXEMPT_USERS=' 'APP_ATTEST_EXEMPT_USERS='
  # The minimum build (D469) starts empty, whatever a later PR commits.
  baseline config.env '^APP_MIN_BUILD_SOFT=' 'APP_MIN_BUILD_SOFT='
  baseline config.env '^APP_MIN_BUILD_HARD=' 'APP_MIN_BUILD_HARD='
  baseline config.env '^PLUS_SANDBOX=' 'PLUS_SANDBOX=allowlist'
  baseline config.env '^PLUS_SANDBOX_CUTOVER=' 'PLUS_SANDBOX_CUTOVER='
  for f in api.yaml ingest.yaml; do
    if grep -qF -- "$RINGROW" "$d/$f"; then drop "$f" "$RINGROW"; fi
  done
  # Direct connections (D257) likewise start dark: no provider, cap 0, no Garmin id or secret row.
  baseline config.env '^CONNECT_PROVIDERS=' 'CONNECT_PROVIDERS='
  baseline config.env '^CONNECT_GARMIN_PREVIEW=' 'CONNECT_GARMIN_PREVIEW=off'
  baseline config.env '^CONNECT_GARMIN_USER_CAP=' 'CONNECT_GARMIN_USER_CAP=0'
  baseline config.env '^CONNECT_GARMIN_PUSH_TYPES=' 'CONNECT_GARMIN_PUSH_TYPES=sleeps,hrv,deregistrations,permissions'
  baseline config.env '^CONNECT_GARMIN_APPLY=' 'CONNECT_GARMIN_APPLY=off'
  baseline config.env '^CONNECT_GARMIN_SLEEP_RESPIRATION=' 'CONNECT_GARMIN_SLEEP_RESPIRATION=off'
  baseline config.env '^CONNECT_GARMIN_SLEEP_OXYGEN=' 'CONNECT_GARMIN_SLEEP_OXYGEN=off'
  baseline config.env '^CONNECT_MIN_POLICY_VERSION=' 'CONNECT_MIN_POLICY_VERSION='
  # The re-delivery starts unconfigured: no version pinned, whatever the owner's later PR commits.
  for k in SLEEP_URL HRV_URL MAX_DAYS MAX_AGE_DAYS SPACING; do
    baseline config.env "^CONNECT_GARMIN_BACKFILL_${k}_VERSION=" "CONNECT_GARMIN_BACKFILL_${k}_VERSION="
  done
  # The smoke identity (D286) starts at the bootstrap's placeholders, whether the real ids are committed or
  # not: the lint passes FILL_ME_IN (a render refuses it, cloudrun_render_test pins that).
  baseline config.env '^SMOKE_USER_ID=' 'SMOKE_USER_ID=FILL_ME_IN'
  baseline config.env '^SMOKE_SA_ID=' 'SMOKE_SA_ID=FILL_ME_IN'
  for r in "$GIDROW" "$GSECROW" '- { name: CONNECT_GARMIN_TOKEN_AUTH,' "- { name: CONNECT_GARMIN_"{AUTHORIZE,TOKEN,USER_ID,PERMISSIONS,REGISTRATION}"_URL,"; do
    if grep -qF -- "$r" "$d/api.yaml"; then drop api.yaml "$r"; fi
  done
  awk '!/^[[:space:]]*- \{ name: CONNECT_GARMIN_PUSH_(SEGMENT|CIDRS)/' "$d/ingest.yaml" > "$d/ingest.yaml.new"
  mv "$d/ingest.yaml.new" "$d/ingest.yaml"
  # D450: start with no waitlist rows even after the owner's activation PR.
  awk '!/^[[:space:]]*- \{ name: WAITLIST_(MODE|TENANT_ID|CLIENT_ID|CLIENT_SECRET|SENDER_OBJECT_ID|TESTFLIGHT_URL),/' \
    "$d/api.yaml" > "$d/api.yaml.new"
  mv "$d/api.yaml.new" "$d/api.yaml"
  base=
}
# The ring's env row (D245): the marker starts with the list item, so the templates' comment that shows
# the row is not it.
RINGROW='- { name: APP_ATTEST_TOKEN_KEYS,'
# Garmin's phase-2 rows in api.yaml (D257), list items like the ring's.
GIDROW='- { name: CONNECT_GARMIN_CLIENT_ID,'
GSECROW='- { name: CONNECT_GARMIN_CLIENT_SECRET,'
base=
# baseline <file> <regex> <line>: the copy's one line matching <regex> becomes <line>.
baseline() {
  awk -v re="$2" -v to="$3" '$0 ~ re { $0 = to; n++ } { print } END { exit n == 1 ? 0 : 3 }' "$d/$1" > "$d/$1.new" ||
    fail "fixture: deploy/run/$1 has no single line matching $2"
  mv "$d/$1.new" "$d/$1"
}
# edge_is <phase>: the gates copy's one edge line set to <phase> (any text, quoted).
edge_is() {
  awk -v to="$1" '/^edge *=/ { $0 = "edge = \"" to "\""; n++ } { print } END { exit n == 1 ? 0 : 3 }' "$g" > "$g.new" ||
    fail "fixture: infra/gcp/gates.auto.tfvars has no single edge line"
  mv "$g.new" "$g"
}
one_line() { # <file> <marker>: the marker is on exactly one line of the copy
  [ "$(grep -cF -- "$2" "$d/$1")" = 1 ] || fail "fixture: '$2' is not on exactly one line of deploy/run/$1"
}
# edit <file> <marker> <from> <to>: on the one line with <marker>, the first <from> becomes <to> (fixed strings).
edit() {
  one_line "$1" "$2"
  awk -v id="$2" -v from="$3" -v to="$4" '
    index($0, id) && (i = index($0, from)) { $0 = substr($0, 1, i - 1) to substr($0, i + length(from)); n++ }
    { print }
    END { exit n == 1 ? 0 : 3 }' "$d/$1" > "$d/$1.new" || fail "fixture: '$3' is not on the line of deploy/run/$1 with '$2'"
  mv "$d/$1.new" "$d/$1"
}
# add <file> <marker> <line>: <line> right after the one line with <marker>, with that line's indentation.
add() {
  one_line "$1" "$2"
  awk -v id="$2" -v add="$3" '{ print } index($0, id) { ind = $0; sub(/[^ ].*$/, "", ind); print ind add }' "$d/$1" > "$d/$1.new"
  mv "$d/$1.new" "$d/$1"
}
# edit_next <file> <marker> <from> <to>: like edit, on the line right after the one with <marker> (both
# probes read /health/live, so the probe's own key is the marker).
edit_next() {
  one_line "$1" "$2"
  awk -v id="$2" -v from="$3" -v to="$4" '
    after && (i = index($0, from)) { $0 = substr($0, 1, i - 1) to substr($0, i + length(from)); n++ }
    { was = after; after = 0 }
    !was && index($0, id) { after = 1 }
    { print }
    END { exit n == 1 ? 0 : 3 }' "$d/$1" > "$d/$1.new" || fail "fixture: '$3' is not on the line after '$2' in deploy/run/$1"
  mv "$d/$1.new" "$d/$1"
}
# drop <file> <marker>: the one line with <marker> removed.
drop() { one_line "$1" "$2"; grep -vF -- "$2" "$d/$1" > "$d/$1.new"; mv "$d/$1.new" "$d/$1"; }
# pinkey <file> <secret> <text>: that secret's `key: "<n>"` becomes <text>.
pinkey() {
  one_line "$1" "name: $2,"
  awk -v id="name: $2," -v to="$3" 'index($0, id) { n += sub(/key: "[^"]*"/, to) } { print } END { exit n == 1 ? 0 : 3 }' \
    "$d/$1" > "$d/$1.new" || fail "fixture: no key: \"<n>\" on the line of deploy/run/$1 with $2"
  mv "$d/$1.new" "$d/$1"
}
pin_of() { sed -nE "s/.*name: $2, key: \"([0-9]+)\".*/\1/p" "$d/$1"; }
# bad <what> <text> [<not>]: the check fails on the copy (exit 1), names <text> (and not <not>); then a
# fresh copy.
copy() { if [ -n "$base" ]; then check --dir "$d" --gates "$g" --base-config "$base"; else check --dir "$d" --gates "$g"; fi; }
bad() {
  local rc=0 out
  out=$(copy 2>&1) || rc=$?
  [ "$rc" = 1 ] || fail "$1: want exit 1, got $rc: $out"
  case $out in *"$2"*) ;; *) fail "$1: the findings do not say '$2': $out" ;; esac
  if [ -n "${3:-}" ]; then
    case $out in *"$3"*) fail "$1: the findings say '$3': $out" ;; esac
  fi
  fresh
}
ok() {
  local rc=0 out
  out=$(copy 2>&1) || rc=$?
  [ "$rc" = 0 ] || fail "$1: want exit 0, got $rc: $out"
  fresh
}

# D450: activation belongs to api.yaml alone. Use synthetic pins and a dummy public link.
waitlist_mode() { add api.yaml 'name: LOG_LEVEL,' "- { name: WAITLIST_MODE, value: \"$1\" }"; }
waitlist_url() { add api.yaml 'name: LOG_LEVEL,' "- { name: WAITLIST_TESTFLIGHT_URL, value: \"$1\" }"; }
waitlist_client='- { name: WAITLIST_CLIENT_SECRET, valueFrom: { secretKeyRef: { name: waitlist-client-secret, key: "13" } } }'
waitlist_sender='- { name: WAITLIST_SENDER_OBJECT_ID, valueFrom: { secretKeyRef: { name: waitlist-sender-object-id, key: "17" } } }'
waitlist_pins() {
  add api.yaml 'name: LOG_LEVEL,' '- { name: WAITLIST_TENANT_ID, valueFrom: { secretKeyRef: { name: waitlist-tenant-id, key: "7" } } }'
  add api.yaml 'name: LOG_LEVEL,' '- { name: WAITLIST_CLIENT_ID, valueFrom: { secretKeyRef: { name: waitlist-client-id, key: "9" } } }'
  add api.yaml 'name: LOG_LEVEL,' "$waitlist_client"
  add api.yaml 'name: LOG_LEVEL,' "$waitlist_sender"
}
fresh
for mode in off cleanup; do
  waitlist_mode "$mode"
  ok "waitlist $mode without credentials"
  waitlist_mode "$mode"
  waitlist_pins
  bad "waitlist $mode with credentials" "waitlist secret pins must be absent"
done
add api.yaml 'name: LOG_LEVEL,' "$waitlist_client"
bad "waitlist pin without mode" "waitlist secret pins must be absent"
add api.yaml 'name: LOG_LEVEL,' "$waitlist_sender"
bad "sender pin without mode" "waitlist secret pins must be absent"
add ingest.yaml 'name: LOG_LEVEL,' "$waitlist_sender"
bad "ingest with sender pin" "ingest reads waitlist-sender-object-id, which only api can access"
add api.yaml 'name: LOG_LEVEL,' '- { name: WAITLIST_SENDER_OBJECT_ID, value: "synthetic" }'
bad "inline sender" "WAITLIST_SENDER_OBJECT_ID is not in"
waitlist_mode collect
waitlist_pins
pinkey api.yaml waitlist-sender-object-id 'key: "latest"'
bad "floating sender pin" "a version number, never latest"
waitlist_mode enabled
bad "unknown waitlist mode" "WAITLIST_MODE must be"
waitlist_mode collect
waitlist_pins
ok "waitlist collect"
for key in WAITLIST_CLIENT_ID WAITLIST_TENANT_ID WAITLIST_CLIENT_SECRET WAITLIST_SENDER_OBJECT_ID; do
  waitlist_mode collect
  waitlist_pins
  drop api.yaml "name: $key,"
  bad "missing $key" "requires $key"
done
waitlist_mode collect
waitlist_pins
edit api.yaml 'name: WAITLIST_CLIENT_ID,' 'waitlist-client-id' 'waitlist-tenant-id'
bad "swapped waitlist pin" "want waitlist-client-id"
waitlist_mode collect
waitlist_pins
pinkey api.yaml waitlist-client-secret 'key: "latest"'
bad "floating waitlist pin" "a version number, never latest"
waitlist_mode collect
waitlist_pins
pinkey api.yaml waitlist-client-id "key: \"\${PUSH_SA_ID}\""
bad "waitlist pin from an unrelated placeholder" "literal"
add api.yaml 'name: LOG_LEVEL,' '- { name: WAITLIST_TENANT_ID, value: "synthetic" }'
bad "inline waitlist tenant" "WAITLIST_TENANT_ID is not in"
add ingest.yaml 'name: LOG_LEVEL,' "$waitlist_client"
bad "ingest with waitlist secret" "ingest reads waitlist-client-secret, which only api can access"
add migrate.yaml 'name: LOG_LEVEL,' '- { name: WAITLIST_MODE, value: "cleanup" }'
bad "migrate with waitlist mode" "WAITLIST_MODE is not in"
flight=https://testflight.apple.com/join/
waitlist_mode collect
waitlist_pins
waitlist_url "${flight}Demo42"
bad "premature launch link" "WAITLIST_TESTFLIGHT_URL must be absent"
waitlist_mode launch
waitlist_pins
bad "launch without link" "launch requires WAITLIST_TESTFLIGHT_URL"
waitlist_mode launch
waitlist_url "${flight}Demo42"
bad "launch without pins" "requires WAITLIST_TENANT_ID"
waitlist_mode launch
waitlist_pins
waitlist_url "${flight}Demo42"
drop api.yaml "name: WAITLIST_SENDER_OBJECT_ID,"
bad "launch without sender pin" "requires WAITLIST_SENDER_OBJECT_ID"
printf -v code '%064d' 0
for url in "https://testflight.apple.com.example.org/join/Demo42" "${flight}Demo42?x" "${flight}Demo-42" "${flight}${code}0"; do
  waitlist_mode launch
  waitlist_pins
  waitlist_url "$url"
  bad "invalid launch link" "launch requires WAITLIST_TESTFLIGHT_URL" "$url"
done
waitlist_mode launch
waitlist_pins
waitlist_url "${flight}${code}"
ok "waitlist launch with a 64-character join code"

# The committed state passes (the real directory and a copy), as does a config.env filled in after the
# bootstrap (values of the right shape, built here).
out=$(check 2>&1) || fail "the committed deploy/run fails: $out"
case $out in *"check_cloudrun: api, ingest, scoring, notify and migrate render"*) ;; *) fail "no summary line: $out" ;; esac
fresh
ok "a copy of deploy/run"
printf -v s '%20s' ''; ref=${s// /q}
printf -v s '%10s' ''; akey=${s// /A}; nkey=${s// /N}
{
  printf '%s\n' "PRIVACY_POLICY_VERSION=$(sed -n 's/^PRIVACY_POLICY_VERSION=//p' "$HERE/deploy/run/config.env")" LOG_LEVEL=info \
    BETA_GATE=on XFF_TRUSTED_HOPS=1 APP_ATTEST=off "APP_ATTEST_EXEMPT_USERS=$(printf '%08x-0000-4000-8000-%012x' 7 7)" \
    APP_MIN_BUILD_SOFT=1.4 APP_MIN_BUILD_HARD=1.2 \
    CONNECT_PROVIDERS= CONNECT_GARMIN_PREVIEW=off CONNECT_GARMIN_USER_CAP=0 CONNECT_GARMIN_PUSH_TYPES=sleeps,hrv,deregistrations,permissions CONNECT_GARMIN_APPLY=off CONNECT_GARMIN_SLEEP_RESPIRATION=off CONNECT_GARMIN_SLEEP_OXYGEN=off CONNECT_MIN_POLICY_VERSION= PLUS_SANDBOX=allowlist PLUS_SANDBOX_CUTOVER= PLUS_PRODUCT_IDS= PLUS_RETIRED_PRODUCT_IDS=
  printf '%s\n' CONNECT_GARMIN_BACKFILL_SLEEP_URL_VERSION= CONNECT_GARMIN_BACKFILL_HRV_URL_VERSION= \
    CONNECT_GARMIN_BACKFILL_MAX_DAYS_VERSION= CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS_VERSION= CONNECT_GARMIN_BACKFILL_SPACING_VERSION=
  printf '%s\n' MEAL_PHOTO_PROVIDER=anthropic MEAL_PHOTO_MODEL=claude-haiku-5-5 MEAL_PHOTO_MODEL_CALLS=off MEAL_PHOTO_MONTHLY_CEILING_USD=0 \
    MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK= MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK=
  printf 'GCP_PROJECT_NUMBER=7%011d\nPUSH_SA_ID=1%020d\n' 0 0
  printf '%s\n' SENTRY_ENABLED=off SENTRY_DSN_VERSION=1 SENTRY_ENVIRONMENT=production SENTRY_TEST_EVENT= SENTRY_TRACES_SAMPLE_RATE=0.1
  printf '%s\n' "SUPABASE_PROJECT_REF=$ref" SUPABASE_POOLER_HOST=aws-0-eu-central-1.pooler.supabase.com \
    "APPLE_KEY_ID=$akey" "APNS_KEY_ID=$nkey"
  printf 'SMOKE_USER_ID=%s\nSMOKE_SA_ID=2%020d\n' "$(printf '%08x-0000-4000-8000-%012x' 77 77)" 0
} > "$d/config.env"
ok "config.env filled in"

printf -v s '%32s' ''; sentry_dsn="https://${s// /a}@o123.ingest.de.sentry.io/456"
sentry_slot='${SENTRY_SECRET_ENV}'
sentry_pin='- { name: SENTRY_DSN, valueFrom: { secretKeyRef: { name: sentry-dsn-server, key: "7" } } }'
sentry_on() {
  baseline config.env '^PRIVACY_POLICY_VERSION=' 'PRIVACY_POLICY_VERSION=2026-12-08'
  baseline config.env '^SENTRY_ENABLED=' 'SENTRY_ENABLED=on'
  baseline config.env '^SENTRY_DSN_VERSION=' 'SENTRY_DSN_VERSION=7'
}
baseline config.env '^PRIVACY_POLICY_VERSION=' 'PRIVACY_POLICY_VERSION=2026-12-01'
baseline config.env '^SENTRY_ENABLED=' 'SENTRY_ENABLED=off'
ok "Sentry off with the earlier privacy policy"
sentry_on
baseline config.env '^PRIVACY_POLICY_VERSION=' 'PRIVACY_POLICY_VERSION=2026-12-01'
bad "Sentry on with the earlier privacy policy" "SENTRY_ENABLED=on requires PRIVACY_POLICY_VERSION=2026-12-08 or later"
sentry_on
ok "Sentry on with the configured secret pin and the first qualifying privacy policy"
baseline config.env '^SENTRY_ENABLED=' 'SENTRY_ENABLED=off'
edit scoring.yaml "$sentry_slot" "$sentry_slot" "- { name: SENTRY_DSN, value: \"$sentry_dsn\" }"
bad "a plain DSN hard-coded into a service" "SENTRY_DSN"
baseline config.env '^SENTRY_ENABLED=' 'SENTRY_ENABLED=off'
edit scoring.yaml "$sentry_slot" "$sentry_slot" "$sentry_pin"
bad "a secret pin while Sentry is off" "SENTRY_DSN must be absent with SENTRY_ENABLED=off"
sentry_on
drop scoring.yaml "$sentry_slot"
bad "a missing secret pin while Sentry is on" "SENTRY_DSN is missing with SENTRY_ENABLED=on"
sentry_on
edit scoring.yaml "$sentry_slot" "$sentry_slot" "${sentry_pin/sentry-dsn-server/db-password-scoring}"
bad "a wrong Sentry secret" "SENTRY_DSN reads secret db-password-scoring, want sentry-dsn-server"
sentry_on
edit scoring.yaml "$sentry_slot" "$sentry_slot" "${sentry_pin/7/8}"
bad "a wrong Sentry secret version" "SENTRY_DSN pins version '8', want SENTRY_DSN_VERSION='7'"
add migrate.yaml 'name: LOG_LEVEL,' "$sentry_pin"
bad "Sentry in the migrate job" "SENTRY_DSN from sentry-dsn-server is not in"

baseline config.env '^SENTRY_TEST_EVENT=' 'SENTRY_TEST_EVENT=on'
ok "Sentry test switch configured on all four services"
drop scoring.yaml 'name: SENTRY_TEST_EVENT,'
bad "missing Sentry test switch row" "SENTRY_TEST_EVENT is missing"
baseline config.env '^SENTRY_TEST_EVENT=' 'SENTRY_TEST_EVENT=on'
edit scoring.yaml 'name: SENTRY_TEST_EVENT,' '${SENTRY_TEST_EVENT}' ''
bad "a Sentry test switch bypasses config.env" "want 'on'"
add migrate.yaml 'name: LOG_LEVEL,' '- { name: SENTRY_TEST_EVENT, value: "" }'
bad "Sentry test switch in the migrate job" "SENTRY_TEST_EVENT is not in"

# design §3: limits, scaling, billing.
edit api.yaml 'limits: {' 'memory: 512Mi' 'memory: 1Gi'
bad "api with 1 GiB" "api.yaml: resources"
edit ingest.yaml 'limits: {' 'cpu: "1"' 'cpu: "2"'
bad "ingest with 2 vCPU" "ingest.yaml: resources"
edit api.yaml 'minScale' '"0"' '"1"'
bad "api with an instance always on" "minScale: '1', want '0'"
edit api.yaml 'maxScale' '"3"' '"10"'
bad "api with 10 instances" "maxScale: '10', want '3'"
edit scoring.yaml 'cpu-throttling' '"true"' '"false"'
bad "scoring billed per instance" "cpu-throttling: 'false', want 'true'"
drop notify.yaml 'startup-cpu-boost'
bad "notify without the startup boost" "missing: run.googleapis.com/startup-cpu-boost"
# D285: api's revision template carries ryft-meal-patch: d285 (deploy.yml's record step reads it from the serving
# revision); exactly that, and on api only.
edit api.yaml 'ryft-meal-patch: d285' 'd285' 'd284'
bad "api's meal label at another value" "api.yaml: template.metadata.labels must be exactly {'ryft-meal-patch': 'd285'}"
edit api.yaml 'ryft-meal-patch: d285' 'ryft-meal-patch' 'ryft-meal-patched'
bad "api's meal label under another name" "api.yaml: template.metadata.labels must be exactly"
add api.yaml 'ryft-meal-patch: d285' 'extra-label: x'
bad "api with a second template label" "api.yaml: template.metadata.labels must be exactly"
drop api.yaml 'ryft-meal-patch: d285'
drop api.yaml '      labels:'
bad "api without the meal label" "api.yaml template.metadata: missing: labels"
edit ingest.yaml '    metadata:' 'metadata:' 'metadata:\n      labels: { ryft-meal-patch: d285 }'
bad "ingest with the meal label" "ingest.yaml template.metadata: keys not allowed here: labels"
edit ingest.yaml 'containerConcurrency' ' 4' ' 80'
bad "ingest with 80 requests" "concurrency 80, want 4"
edit scoring.yaml 'timeoutSeconds: 300' '300' '900'
bad "scoring with a 900 s timeout" "request timeout 900, want 300"

# Ingress, accounts, port, probes, traffic, image.
edit scoring.yaml 'run.googleapis.com/ingress' 'internal' 'all'
bad "scoring public" "ingress 'all', want 'internal'"
edit api.yaml 'run.googleapis.com/ingress' 'all' 'internal'
bad "api internal" "ingress 'internal', want 'all'"
add scoring.yaml 'run.googleapis.com/ingress' 'run.googleapis.com/default-url-disabled: "true"'
bad "scoring without its run.app URL" "keys not allowed here: run.googleapis.com/default-url-disabled"
add api.yaml 'startup-cpu-boost' 'run.googleapis.com/invoker-iam-disabled: "true"'
bad "api without the invoker check" "keys not allowed here: run.googleapis.com/invoker-iam-disabled"
edit api.yaml 'serviceAccountName' 'ryft-api@' 'ryft-ingest@'
bad "api as ingest" "api.yaml: runs as 'ryft-ingest@ryftlab-prod.iam.gserviceaccount.com'"
edit notify.yaml 'containerPort' 'name: h2c' 'name: http1'
bad "notify on HTTP/1" "ports must be exactly"
add ingest.yaml 'containerPort' '- { name: metrics, containerPort: 9090 }'
bad "ingest with two ports" "ports must be exactly"
# The startup probe waits for the port (/health/live), not the database: an instance starts during a
# database outage and its tick logs result error. /health/ready is the uptime checks' target.
edit_next api.yaml 'startupProbe:' '/health/live' '/health/ready'
bad "api's startup probe on /health/ready" "api.yaml startupProbe: httpGet must be {path: /health/live, port: 8080}"
edit_next ingest.yaml 'startupProbe:' '/health/live' '/health/ready'
bad "ingest's startup probe on /health/ready" "ingest.yaml startupProbe: httpGet must be {path: /health/live, port: 8080}"
edit_next notify.yaml 'livenessProbe:' '/health/live' '/health/ready'
bad "notify's liveness probe on /health/ready" "notify.yaml livenessProbe: httpGet must be"
edit scoring.yaml 'failureThreshold: 20' '20' '120'
bad "a startup budget of 120 s (each failed start billed that long)" "must stay <= 30"
edit api.yaml 'failureThreshold: 20' '20' '241'
bad "a startup probe past Cloud Run's 240 s" "must stay <= 30"
edit notify.yaml 'failureThreshold: 20' '20' '30'
ok "a startup budget of exactly 30 s"
edit ingest.yaml 'timeoutSeconds: 2' '2' '60'
bad "a liveness timeout over its period" "1 <= timeoutSeconds <= periodSeconds"
edit api.yaml 'latestRevision' 'true' 'false'
bad "traffic pinned to a revision" "traffic must be"
edit api.yaml 'image:' '${IMAGE}' 'europe-west1-docker.pkg.dev/ryftlab-prod/ryft/api:latest'
bad "api by tag" "api.yaml: image"
add api.yaml 'image:' 'command: ["/bin/sh"]'
bad "a command override" "keys not allowed here: command"

# ticket-b.md's env: exact names and values.
edit api.yaml 'PRIVACY_POLICY_URL' 'https://ryftlab.de/privacy' 'https://ryftlab.de/privacy-old'
bad "a wrong plain value" "PRIVACY_POLICY_URL='https://ryftlab.de/privacy-old', want"
add api.yaml 'name: LOG_LEVEL,' '- { name: EXTRA_FLAG, value: "on" }'
bad "an env outside the table" "EXTRA_FLAG is not in ticket-b.md's env table for api"
drop notify.yaml 'name: PRIVACY_POLICY_VERSION,'
bad "notify without PRIVACY_POLICY_VERSION" "PRIVACY_POLICY_VERSION is missing"
edit notify.yaml 'memory:' '512Mi' '256Mi'
bad "notify below 512Mi" "memory"
drop notify.yaml 'name: PUSH_SA_ID,'
bad "notify without PUSH_SA_ID" "PUSH_SA_ID is missing"
add notify.yaml 'name: LOG_LEVEL,' '- { name: LOG_LEVEL, value: debug }'
bad "an env twice" "LOG_LEVEL is set twice"
# The beta gate (D238): config.env's mode in api and ingest, nowhere else, never written into a template.
gate=$(sed -n 's/^BETA_GATE=//p' "$HERE/deploy/run/config.env")
[ -n "$gate" ] || fail "fixture: deploy/run/config.env has no BETA_GATE line"
other=on; [ "$gate" != on ] || other=off
drop api.yaml 'name: BETA_GATE,'
bad "api without the beta gate" "api.yaml env: BETA_GATE is missing"
drop ingest.yaml 'name: BETA_GATE,'
bad "ingest without the beta gate" "ingest.yaml env: BETA_GATE is missing"
edit ingest.yaml 'name: BETA_GATE,' '${BETA_GATE}' "$other"
bad "a gate mode written into the template" "BETA_GATE='$other', want '$gate'"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: BETA_GATE, value: "${BETA_GATE}" }'
bad "scoring with the beta gate" "BETA_GATE is not in ticket-b.md's env table for scoring"
add notify.yaml 'name: LOG_LEVEL,' '- { name: BETA_GATE, value: "${BETA_GATE}" }'
bad "notify with the beta gate" "BETA_GATE is not in ticket-b.md's env table for notify"
edit config.env 'BETA_GATE=' "$gate" 'enforce'
bad "a gate mode outside off|warn|on" "BETA_GATE='enforce' does not have the shape off, warn or on"
drop config.env 'BETA_GATE='
bad "config.env without the gate mode" "BETA_GATE is missing"
# The minimum app build (D469): config.env's pair in api and ingest, nowhere else, never written into a
# template; each empty or a build (digits and up to three dots, 24 characters at most); hard never above soft.
min() { baseline config.env "^APP_MIN_BUILD_$1=" "APP_MIN_BUILD_$1=$2"; }
# (svc, not f: fresh's own loop sets f)
for svc in api ingest; do
  for k in SOFT HARD; do
    drop "$svc.yaml" "name: APP_MIN_BUILD_$k,"
    bad "$svc without APP_MIN_BUILD_$k" "$svc.yaml env: APP_MIN_BUILD_$k is missing"
  done
done
edit api.yaml 'name: APP_MIN_BUILD_HARD,' '${APP_MIN_BUILD_HARD}' 9
bad "a hard minimum written into api's template" "APP_MIN_BUILD_HARD='9', want ''"
min SOFT 2.0
edit ingest.yaml 'name: APP_MIN_BUILD_SOFT,' '${APP_MIN_BUILD_SOFT}' 3.0
bad "a soft minimum written into ingest's template" "APP_MIN_BUILD_SOFT='3.0', want '2.0'"
for svc in scoring notify migrate; do
  add "$svc.yaml" 'name: LOG_LEVEL,' '- { name: APP_MIN_BUILD_SOFT, value: "${APP_MIN_BUILD_SOFT}" }'
  bad "$svc with the soft minimum" "APP_MIN_BUILD_SOFT is not in ticket-b.md's env table for $svc"
  add "$svc.yaml" 'name: LOG_LEVEL,' '- { name: APP_MIN_BUILD_HARD, value: "${APP_MIN_BUILD_HARD}" }'
  bad "$svc with the hard minimum" "APP_MIN_BUILD_HARD is not in ticket-b.md's env table for $svc"
done
drop config.env 'APP_MIN_BUILD_SOFT='
bad "config.env without the soft minimum" "APP_MIN_BUILD_SOFT is missing"
drop config.env 'APP_MIN_BUILD_HARD='
bad "config.env without the hard minimum" "APP_MIN_BUILD_HARD is missing"
printf -v b24 '%024d' 1; b25=1$b24
for v in 1.2.3.4.5 v1 1..2 .1 1. '1 2' -1 "$b25"; do
  min SOFT "$v"
  bad "a soft minimum $v" "APP_MIN_BUILD_SOFT='$v' does not have the shape empty, or a build"
  min HARD "$v"
  bad "a hard minimum $v" "APP_MIN_BUILD_HARD='$v' does not have the shape empty, or a build"
done
min SOFT "$b24"; ok "a soft minimum of 24 characters"
min HARD 1.2.3.4; ok "a hard minimum of four components"
min SOFT 12; ok "a soft minimum alone"
min HARD 12; ok "a hard minimum alone"
min SOFT 1.2; min HARD 1.2; ok "hard equal to soft"
min SOFT 1; min HARD 1.0.0; ok "hard equal to soft, written longer"
min SOFT 1.10; min HARD 1.9; ok "hard below soft by number, above it as text"
min SOFT 007; min HARD 7; ok "leading zeros compare as numbers"
min SOFT 1.4; min HARD 1.5
bad "hard above soft" "api.yaml: APP_MIN_BUILD_HARD=1.5 is above APP_MIN_BUILD_SOFT=1.4"
min SOFT 1.9; min HARD 1.10
bad "hard above soft by number, below it as text" "ingest.yaml: APP_MIN_BUILD_HARD=1.10 is above APP_MIN_BUILD_SOFT=1.9"
min SOFT 1; min HARD 1.0.1
bad "hard above soft by a further component" "APP_MIN_BUILD_HARD=1.0.1 is above APP_MIN_BUILD_SOFT=1"
# The edge limit's hop count (D240): config.env's in api and ingest, nowhere else, never written into a
# template, and above 1 only behind the load balancer (ingress internal-and-cloud-load-balancing).
hops=1  # every copy's (fresh): the committed count may be 2 once the edge's deploy PR is in (runbook GCP 16.6)
drop api.yaml 'name: XFF_TRUSTED_HOPS,'
bad "api without the hop count" "api.yaml env: XFF_TRUSTED_HOPS is missing"
drop ingest.yaml 'name: XFF_TRUSTED_HOPS,'
bad "ingest without the hop count" "ingest.yaml env: XFF_TRUSTED_HOPS is missing"
edit api.yaml 'name: XFF_TRUSTED_HOPS,' '${XFF_TRUSTED_HOPS}' 3
bad "a hop count written into the template" "XFF_TRUSTED_HOPS='3', want '1'"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: XFF_TRUSTED_HOPS, value: "${XFF_TRUSTED_HOPS}" }'
bad "scoring with the hop count" "XFF_TRUSTED_HOPS is not in ticket-b.md's env table for scoring"
add notify.yaml 'name: LOG_LEVEL,' '- { name: XFF_TRUSTED_HOPS, value: "${XFF_TRUSTED_HOPS}" }'
bad "notify with the hop count" "XFF_TRUSTED_HOPS is not in ticket-b.md's env table for notify"
edit config.env 'XFF_TRUSTED_HOPS=' "$hops" 9
bad "a hop count outside 1-8" "XFF_TRUSTED_HOPS='9' does not have the shape 1 to 8"
drop config.env 'XFF_TRUSTED_HOPS='
bad "config.env without the hop count" "XFF_TRUSTED_HOPS is missing"
edit config.env 'XFF_TRUSTED_HOPS=' "$hops" 2
bad "two hops with ingress all on api" "api.yaml: XFF_TRUSTED_HOPS=2 with ingress 'all'"
edit config.env 'XFF_TRUSTED_HOPS=' "$hops" 2
bad "two hops with ingress all on ingest" "ingest.yaml: XFF_TRUSTED_HOPS=2 with ingress 'all'"
edit config.env 'XFF_TRUSTED_HOPS=' "$hops" 2
edge_is live
bad "two hops with ingress all, edge live" "api.yaml: XFF_TRUSTED_HOPS=2 with ingress 'all'"

# The edge (D242): api's and ingest's ingress against the gate in infra/gcp/gates.auto.tfvars.
# lb <hops>: the deploy PR of runbook GCP 16.6 on the copy (both services behind the load balancer).
lb() {
  edit config.env 'XFF_TRUSTED_HOPS=' "$hops" "$1"
  edit api.yaml 'run.googleapis.com/ingress' 'all' 'internal-and-cloud-load-balancing'
  edit ingest.yaml 'run.googleapis.com/ingress' 'all' 'internal-and-cloud-load-balancing'
}
for phase in off built live locked; do
  # Every phase allows today's shape but locked, where the mappings are gone.
  edge_is "$phase"
  if [ "$phase" = locked ]; then
    bad "ingress all with edge locked" "api.yaml: ingress 'all' with edge = 'locked'"
  else
    ok "ingress all, one hop, edge $phase"
  fi
done
for phase in off built; do
  edge_is "$phase"; lb 2
  bad "the load balancer's ingress with edge $phase" \
    "api.yaml: ingress 'internal-and-cloud-load-balancing' with edge = '$phase'" "XFF_TRUSTED_HOPS=2 with"
done
for phase in live locked; do
  edge_is "$phase"; lb 2
  ok "the load balancer's ingress and two hops, edge $phase"
done
edge_is live; lb 3
ok "the load balancer's ingress and three hops, edge live (built's XFF check decides the count)"
edge_is live; lb 1
bad "the load balancer's ingress with one hop" "api.yaml: ingress 'internal-and-cloud-load-balancing' with XFF_TRUSTED_HOPS=1"
edge_is locked; lb 2
edit ingest.yaml 'run.googleapis.com/ingress' 'internal-and-cloud-load-balancing' 'all'
bad "edge locked with ingest still on ingress all" "ingest.yaml: ingress 'all' with edge = 'locked'" "api.yaml: ingress"
edge_is live
edit api.yaml 'run.googleapis.com/ingress' 'all' 'internal'
bad "api internal, edge live" "api.yaml: ingress 'internal', want 'all' or"
edge_is live
edit scoring.yaml 'run.googleapis.com/ingress' 'internal' 'internal-and-cloud-load-balancing'
bad "scoring behind the load balancer" "scoring.yaml: ingress 'internal-and-cloud-load-balancing', want 'internal'"
edge_is on
bad "a gate value outside the four" "edge must be one of off, built, live, locked"
printf 'edge = "live"\n' >> "$g"
bad "the gate set twice" "edge is set on lines"
grep -v '^edge' "$g" > "$g.new"; mv "$g.new" "$g"
ok "no edge line (variables.tf's default, off)"
grep -v '^edge' "$g" > "$g.new"; mv "$g.new" "$g"
lb 2
bad "the load balancer's ingress with no edge line" "api.yaml: ingress 'internal-and-cloud-load-balancing' with edge = 'off'"
rm "$g"
bad "the gates missing" "cannot read it"

# P5 (design §5.1): never on Cloud Run, in a template or in config.env.
add ingest.yaml 'name: LOG_LEVEL,' '- { name: PORT, value: "8080" }'
bad "PORT set" "PORT is never set on Cloud Run"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: ALLOW_INSECURE_PUSH, value: "true" }'
bad "ALLOW_INSECURE_PUSH set" "ALLOW_INSECURE_PUSH is never set on Cloud Run"
add api.yaml 'name: LOG_LEVEL,' '- { name: API_KEY, valueFrom: { secretKeyRef: { name: admin-api-key, key: "1" } } }'
bad "API_KEY set" "API_KEY is never set on Cloud Run"
edit api.yaml 'name: AUTH_MODE,' 'supabase' 'apikey'
bad "AUTH_MODE apikey" "AUTH_MODE=apikey: on Cloud Run only supabase"
printf 'AUTH_MODE=apikey\n' >> "$d/config.env"
bad "AUTH_MODE in config.env" "AUTH_MODE is never set on Cloud Run"
printf 'USER_ID=1\n' >> "$d/config.env"
bad "USER_ID in config.env" "USER_ID is never set on Cloud Run"

# Secrets: by number, from the table, only where the accessor table allows.
pinkey api.yaml supabase-secret-key 'key: "latest"'
bad "a secret at latest" "pins supabase-secret-key at 'latest'"
pinkey api.yaml data-key 'key: "0"'
bad "a secret at version 0" "pins data-key at '0'"
pinkey notify.yaml apns-key-p8 'key: 1'
bad "a version as a number, not a string" "pins apns-key-p8 at 1"
edit scoring.yaml 'name: db-password-scoring,' 'db-password-scoring' 'db-password-api'
bad "scoring with api's password" "PGPASSWORD reads secret db-password-api, want db-password-scoring"
add migrate.yaml 'name: LOG_LEVEL,' '- { name: OTLP_TOKEN, valueFrom: { secretKeyRef: { name: otlp-token, key: "1" } } }'
bad "migrate with the OTLP token" "migrate reads otlp-token, which only api, ingest, notify, scoring can access"
# The OTLP pins went with Grafana Cloud (D236): the token is in no service's table any more, and the
# plain pair in no env table (otlp-token itself stays until its own PR, runbook GCP step 11.6).
add scoring.yaml 'name: LOG_LEVEL,' '- { name: OTLP_TOKEN, valueFrom: { secretKeyRef: { name: otlp-token, key: "1" } } }'
bad "scoring with the OTLP token again" "OTLP_TOKEN from otlp-token is not in ticket-b.md's secret table for scoring"
add api.yaml 'name: LOG_LEVEL,' '- { name: OTLP_ENDPOINT, value: "" }'
bad "api with OTLP_ENDPOINT again" "OTLP_ENDPOINT is not in ticket-b.md's env table for api"
add ingest.yaml 'name: LOG_LEVEL,' '- { name: DATA_ENCRYPTION_KEY, valueFrom: { secretKeyRef: { name: data-key, key: "1" } } }'
bad "ingest with the data key" "ingest reads data-key, which only api can access"
add api.yaml 'name: LOG_LEVEL,' '- { name: OWNER_PASSWORD, valueFrom: { secretKeyRef: { name: db-password-owner, key: "1" } } }'
bad "api with the owner's password" "api reads db-password-owner, which only migrate can access"
# D231: api's PostHog key is optional (its pin follows the secret's first version), checked like the rest.
# Each case starts from a copy without the pin, so they hold before and after the pin PR.
nopin() { if grep -qF 'name: POSTHOG_PROJECT_KEY,' "$d/api.yaml"; then drop api.yaml 'name: POSTHOG_PROJECT_KEY,'; fi; }
nopin
ok "api without the PostHog key's pin"
nopin
add api.yaml 'name: PUSH_SA_ID,' '- { name: POSTHOG_PROJECT_KEY, valueFrom: { secretKeyRef: { name: posthog-project-key, key: "1" } } }'
ok "api with the PostHog key pinned at 1"
nopin
add api.yaml 'name: PUSH_SA_ID,' '- { name: POSTHOG_PROJECT_KEY, valueFrom: { secretKeyRef: { name: posthog-project-key, key: "latest" } } }'
bad "the PostHog key at latest" "pins posthog-project-key at 'latest'"
nopin
add api.yaml 'name: PUSH_SA_ID,' '- { name: POSTHOG_PROJECT_KEY, valueFrom: { secretKeyRef: { name: admin-api-key, key: "1" } } }'
bad "the PostHog key from another secret" "POSTHOG_PROJECT_KEY reads secret admin-api-key, want posthog-project-key"
nopin
add api.yaml 'name: PUSH_SA_ID,' '- { name: POSTHOG_PROJECT_KEY, value: "phc_inline" }'
bad "the PostHog key as a plain value" "POSTHOG_PROJECT_KEY is not in ticket-b.md's env table for api"
add ingest.yaml 'name: PUSH_SA_ID,' '- { name: POSTHOG_PROJECT_KEY, valueFrom: { secretKeyRef: { name: posthog-project-key, key: "1" } } }'
bad "ingest with the PostHog key" "ingest reads posthog-project-key, which only api can access"

# App Attest (D245, D247): the mode and the exempt accounts from config.env in api and ingest only, never
# written into a template; the ring (APP_ATTEST_TOKEN_KEYS from app-attest-token-key) may be pinned under
# off, must be pinned in both under warn and on, only api and ingest read it; and against the PR's base
# never off -> on. Every case starts from fresh's off without a ring, so they hold after the flips too.
uid() { printf '%08x-0000-4000-8000-%012x' "$1" "$1"; }  # a test account's id, built here
mode() { baseline config.env '^APP_ATTEST=' "APP_ATTEST=$1"; }
# ring <file> [<secret> [<version>]]: the ring's row in <file> (after PUSH_SA_ID).
ring() {
  add "$1" 'name: PUSH_SA_ID,' "- { name: APP_ATTEST_TOKEN_KEYS, valueFrom: { secretKeyRef: { name: ${2:-app-attest-token-key}, key: \"${3:-1}\" } } }"
}
# base_is <mode|->: the base's config.env (as CI writes it from git show) with APP_ATTEST=<mode>, or without
# the line (every base before this PR).
base_is() {
  base=$tmp/base.env
  grep -v '^APP_ATTEST=' "$HERE/deploy/run/config.env" > "$base" || true
  if [ "$1" != - ]; then printf 'APP_ATTEST=%s\n' "$1" >> "$base"; fi
}
drop api.yaml 'name: APP_ATTEST,'
bad "api without App Attest's mode" "api.yaml env: APP_ATTEST is missing"
drop ingest.yaml 'name: APP_ATTEST_EXEMPT_USERS,'
bad "ingest without the exempt accounts" "ingest.yaml env: APP_ATTEST_EXEMPT_USERS is missing"
edit api.yaml 'name: APP_ATTEST,' '${APP_ATTEST}' warn
bad "a mode written into the template" "APP_ATTEST='warn', want 'off'"
edit ingest.yaml 'name: APP_ATTEST_EXEMPT_USERS,' '${APP_ATTEST_EXEMPT_USERS}' "$(uid 1)"
bad "an exempt account written into the template" "APP_ATTEST_EXEMPT_USERS='$(uid 1)', want ''"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: APP_ATTEST, value: "${APP_ATTEST}" }'
bad "scoring with App Attest's mode" "APP_ATTEST is not in ticket-b.md's env table for scoring"
add notify.yaml 'name: LOG_LEVEL,' '- { name: APP_ATTEST_EXEMPT_USERS, value: "${APP_ATTEST_EXEMPT_USERS}" }'
bad "notify with the exempt accounts" "APP_ATTEST_EXEMPT_USERS is not in ticket-b.md's env table for notify"
mode Warn
bad "a mode in another case" "APP_ATTEST='Warn' does not have the shape off, warn or on"
drop config.env 'APP_ATTEST='
bad "config.env without App Attest's mode" "APP_ATTEST is missing"
drop config.env 'APP_ATTEST_EXEMPT_USERS='
bad "config.env without the exempt line" "APP_ATTEST_EXEMPT_USERS is missing"
baseline config.env '^APP_ATTEST_EXEMPT_USERS=' "APP_ATTEST_EXEMPT_USERS=$(uid 1),$(uid 2),$(uid 3),$(uid 4),$(uid 5),$(uid 6)"
bad "six exempt accounts" "does not have the shape empty, or 1 to 5 lower-case UUIDs"
baseline config.env '^APP_ATTEST_EXEMPT_USERS=' "APP_ATTEST_EXEMPT_USERS=$(uid 10 | tr a-f A-F)"
bad "an upper-case exempt id" "does not have the shape empty, or 1 to 5 lower-case UUIDs"
baseline config.env '^APP_ATTEST_EXEMPT_USERS=' "APP_ATTEST_EXEMPT_USERS=$(uid 2),$(uid 2)"
bad "an exempt account twice" "APP_ATTEST_EXEMPT_USERS names an account twice"
# The ring under off: allowed, absent or pinned in both (an operator may pin it before warn, plan
# decision 1), but never in one service only, and at one version in both (api signs, ingest verifies).
ok "off without the ring"
ring api.yaml; ring ingest.yaml
ok "off with the ring pinned in api and ingest"
ring api.yaml
bad "off with the ring pinned in api only" "APP_ATTEST_TOKEN_KEYS is pinned in api.yaml only"
mode warn; ring api.yaml app-attest-token-key 2; ring ingest.yaml app-attest-token-key 1
bad "the ring at two versions" "app-attest-token-key is pinned at 2 in api.yaml and at 1 in ingest.yaml"
# warn and on without the ring in both: the services would refuse to start (D245).
mode warn
bad "warn without the ring" "api.yaml: APP_ATTEST=warn without APP_ATTEST_TOKEN_KEYS pinned"
mode warn; ring api.yaml
bad "warn with the ring in api only" "ingest.yaml: APP_ATTEST=warn without APP_ATTEST_TOKEN_KEYS pinned" "api.yaml: APP_ATTEST=warn"
mode on; ring ingest.yaml
bad "on with the ring in ingest only" "api.yaml: APP_ATTEST=on without APP_ATTEST_TOKEN_KEYS pinned" "ingest.yaml: APP_ATTEST=on"
mode warn; ring api.yaml; ring ingest.yaml
ok "warn with the ring in api and ingest"
mode warn; ring api.yaml; ring ingest.yaml
baseline config.env '^APP_ATTEST_EXEMPT_USERS=' "APP_ATTEST_EXEMPT_USERS=$(uid 1),$(uid 2)"
ok "warn with the ring and two exempt accounts"
mode on; ring api.yaml; ring ingest.yaml
out=$(copy 2>&1) || fail "on with the ring in both and no base: $out"
case $out in *"the APP_ATTEST order against a base (off -> warn -> on, D245) is skipped"*) ;; *) fail "no base, no note: $out" ;; esac
fresh
# The ring: by number, from its secret, only in api and ingest, never a plain value.
mode warn; ring api.yaml app-attest-token-key latest; ring ingest.yaml
bad "the ring at latest" "pins app-attest-token-key at 'latest'"
ring ingest.yaml data-key
bad "the ring from another secret" "APP_ATTEST_TOKEN_KEYS reads secret data-key, want app-attest-token-key"
ring scoring.yaml
bad "scoring with the ring" "scoring reads app-attest-token-key, which only api, ingest can access"
ring notify.yaml
bad "notify with the ring" "notify reads app-attest-token-key, which only api, ingest can access"
add api.yaml 'name: PUSH_SA_ID,' '- { name: APP_ATTEST_TOKEN_KEYS, value: "inline" }'
bad "the ring as a plain value" "APP_ATTEST_TOKEN_KEYS is not in ticket-b.md's env table for api"
# The order against the base (D238's, a rule since D245): off -> warn -> on, the way back is free.
mode on; ring api.yaml; ring ingest.yaml; base_is off
bad "off -> on" "config.env: APP_ATTEST=on with the base at 'off': off -> warn -> on"
mode on; ring api.yaml; ring ingest.yaml; base_is -
bad "a base without the line (off) -> on" "APP_ATTEST=on with the base at 'off'"
mode on; base_is off
bad "off -> on without the ring" "off -> warn -> on"
mode warn; ring api.yaml; ring ingest.yaml; base_is off
out=$(copy 2>&1) || fail "off -> warn: $out"
case $out in *"APP_ATTEST's order against the base hold"*) ;; *) fail "off -> warn: the summary does not name the order: $out" ;; esac
case $out in *"is skipped"*) fail "off -> warn with a base: the note says skipped: $out" ;; esac
fresh
mode warn; ring api.yaml; ring ingest.yaml; base_is -
ok "a base without the line -> warn"
mode on; ring api.yaml; ring ingest.yaml; base_is warn
ok "warn -> on"
mode on; ring api.yaml; ring ingest.yaml; base_is on
ok "on stays on"
mode warn; ring api.yaml; ring ingest.yaml; base_is on
ok "on -> warn (the rollback)"
base_is on
ok "on -> off"
base_is off
ok "off stays off"
base=$tmp/nope.env
bad "a base that cannot be read" "cannot read it"

# Direct connections (D257, design §9): CONNECT_PROVIDERS from config.env's one line in api and ingest
# (equal, never fake), Garmin's cap from config.env and the callback base in api only; the fake provider's
# env never on Cloud Run; garmin served only with seven api-only pins (D456)
# and a cap from 1 to 1000. Every case starts from fresh's dark state, so they hold after phase 2.
providers() { baseline config.env '^CONNECT_PROVIDERS=' "CONNECT_PROVIDERS=$1"; }
cap() { baseline config.env '^CONNECT_GARMIN_USER_CAP=' "CONNECT_GARMIN_USER_CAP=$1"; }
# gsecret and gid [<file> [<secret> [<version>]]]: Garmin's phase-2 rows (after the callback base in api).
gsecret() {
  local f=${1:-api.yaml} at='name: CONNECT_CALLBACK_BASE,'
  [ "$f" = api.yaml ] || at='name: CONNECT_PROVIDERS,'
  add "$f" "$at" "- { name: CONNECT_GARMIN_CLIENT_SECRET, valueFrom: { secretKeyRef: { name: ${2:-connect-garmin-client-secret}, key: \"${3:-1}\" } } }"
}
gid() {
  local f=${1:-api.yaml} at='name: CONNECT_CALLBACK_BASE,'
  [ "$f" = api.yaml ] || at='name: CONNECT_PROVIDERS,'
  add "$f" "$at" "- { name: CONNECT_GARMIN_CLIENT_ID, valueFrom: { secretKeyRef: { name: ${2:-connect-garmin-client-id}, key: \"${3:-7}\" } } }"
}
drop api.yaml 'name: CONNECT_PROVIDERS,'
bad "api without the providers" "api.yaml env: CONNECT_PROVIDERS is missing"
drop ingest.yaml 'name: CONNECT_PROVIDERS,'
bad "ingest without the providers" "ingest.yaml env: CONNECT_PROVIDERS is missing"
drop api.yaml 'name: CONNECT_GARMIN_USER_CAP,'
bad "api without Garmin's cap" "api.yaml env: CONNECT_GARMIN_USER_CAP is missing"
drop api.yaml 'name: CONNECT_CALLBACK_BASE,'
bad "api without the callback base" "api.yaml env: CONNECT_CALLBACK_BASE is missing"
edit api.yaml 'name: CONNECT_CALLBACK_BASE,' 'https://api.ryftlab.de' 'http://api.ryftlab.de'
bad "a callback base over http" "CONNECT_CALLBACK_BASE='http://api.ryftlab.de', want 'https://api.ryftlab.de'"
edit api.yaml 'name: CONNECT_CALLBACK_BASE,' 'https://api.ryftlab.de' 'https://api-123.europe-west1.run.app'
bad "a callback base on run.app" "CONNECT_CALLBACK_BASE='https://api-123.europe-west1.run.app', want"
edit ingest.yaml 'name: CONNECT_PROVIDERS,' '${CONNECT_PROVIDERS}' garmin
bad "ingest serving another provider than api" "CONNECT_PROVIDERS is '' in api.yaml and 'garmin' in ingest.yaml: equal in both"
edit api.yaml 'name: CONNECT_PROVIDERS,' '${CONNECT_PROVIDERS}' fake
bad "the fake written into api's template" "api.yaml: CONNECT_PROVIDERS names fake"
edit api.yaml 'name: CONNECT_GARMIN_USER_CAP,' '${CONNECT_GARMIN_USER_CAP}' 100
bad "a cap written into the template" "CONNECT_GARMIN_USER_CAP='100', want '0'"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: CONNECT_PROVIDERS, value: "${CONNECT_PROVIDERS}" }'
bad "scoring with the providers" "CONNECT_PROVIDERS is not in ticket-b.md's env table for scoring"
add ingest.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_GARMIN_USER_CAP, value: "${CONNECT_GARMIN_USER_CAP}" }'
bad "ingest with Garmin's cap" "CONNECT_GARMIN_USER_CAP is not in ticket-b.md's env table for ingest"
add ingest.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_CALLBACK_BASE, value: "https://api.ryftlab.de" }'
bad "ingest with the callback base" "CONNECT_CALLBACK_BASE is not in ticket-b.md's env table for ingest"
# The fake provider is compose only: by name in every template and in config.env.
add api.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_FAKE, value: "on" }'
bad "CONNECT_FAKE in api" "api.yaml env: CONNECT_FAKE is never set on Cloud Run: the fake provider is compose only" \
  "CONNECT_FAKE is not in"
add ingest.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_FAKE_PUSH_SECRET, valueFrom: { secretKeyRef: { name: data-key, key: "1" } } }'
bad "the fake's push secret in ingest" "ingest.yaml env: CONNECT_FAKE_PUSH_SECRET is never set on Cloud Run"
add notify.yaml 'name: LOG_LEVEL,' '- { name: CONNECT_FAKE_USER_CAP, value: "5" }'
bad "the fake's cap in notify" "notify.yaml env: CONNECT_FAKE_USER_CAP is never set on Cloud Run"
printf 'CONNECT_FAKE=on\n' >> "$d/config.env"
bad "CONNECT_FAKE in config.env" "CONNECT_FAKE is never set on Cloud Run: the fake provider is compose only"
providers fake
bad "the fake in config.env's providers" "CONNECT_PROVIDERS names fake: the fake provider is compose only"
providers whoop
bad "a provider Cloud Run does not serve" "CONNECT_PROVIDERS names whoop: Cloud Run serves only garmin"
providers garmin,garmin
bad "a provider twice" "CONNECT_PROVIDERS names a provider twice"
providers 'garmin, fake'
bad "a provider list with a space" "does not have the shape empty, or a comma list of provider ids"
providers FILL_ME_IN
bad "the providers left FILL_ME_IN" "CONNECT_PROVIDERS is FILL_ME_IN: leave it empty or set it"
drop config.env 'CONNECT_PROVIDERS='
bad "config.env without the providers line" "CONNECT_PROVIDERS is missing"
drop config.env 'CONNECT_GARMIN_USER_CAP='
bad "config.env without Garmin's cap" "CONNECT_GARMIN_USER_CAP is missing"
cap ''
bad "an empty cap" "CONNECT_GARMIN_USER_CAP is empty"
for c in -1 01 1.5 10000000 ten; do
  cap "$c"
  bad "a cap of '$c'" "CONNECT_GARMIN_USER_CAP='$c' does not have the shape 0 or a whole number"
done
gurls() {
  local field name
  for field in AUTHORIZE TOKEN USER_ID PERMISSIONS REGISTRATION; do
    name=$(printf '%s' "$field" | tr 'A-Z_' 'a-z-')
    add api.yaml 'name: CONNECT_CALLBACK_BASE,' "- { name: CONNECT_GARMIN_${field}_URL, valueFrom: { secretKeyRef: { name: connect-garmin-$name-url, key: \"1\" } } }"
  done
}
gauth() {
  add "${2:-api.yaml}" 'name: CONNECT_PROVIDERS,' "- { name: CONNECT_GARMIN_TOKEN_AUTH, value: \"$1\" }"
}
preview() { baseline config.env '^CONNECT_GARMIN_PREVIEW=' "CONNECT_GARMIN_PREVIEW=$1"; }
preview on; providers garmin; gsecret; gid; cap 2; gurls
bad "preview with two places" "CONNECT_GARMIN_PREVIEW=on requires CONNECT_GARMIN_USER_CAP=1"
preview on; providers garmin; gsecret; gid; cap 1; gurls
baseline config.env '^PRIVACY_POLICY_VERSION=' 'PRIVACY_POLICY_VERSION=2026-12-08'
bad "preview after publication" "publication PR must set CONNECT_GARMIN_PREVIEW=off"
preview on
bad "preview without Garmin" "CONNECT_GARMIN_PREVIEW=on requires garmin in CONNECT_PROVIDERS"
drop ingest.yaml 'name: CONNECT_GARMIN_PREVIEW,'
bad "preview missing from ingest" "ingest.yaml env: CONNECT_GARMIN_PREVIEW is missing"
edit api.yaml 'name: CONNECT_GARMIN_PREVIEW,' '${CONNECT_GARMIN_PREVIEW}' off
bad "literal preview matching config" "CONNECT_GARMIN_PREVIEW must read config.env"
preview yes
bad "invalid preview switch" "CONNECT_GARMIN_PREVIEW='yes' does not have the shape on or off"
edit ingest.yaml 'name: CONNECT_GARMIN_PREVIEW,' '${CONNECT_GARMIN_PREVIEW}' on
bad "different preview switches" "CONNECT_GARMIN_PREVIEW='on', want 'off'"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: CONNECT_GARMIN_PREVIEW, value: "${CONNECT_GARMIN_PREVIEW}" }'
bad "preview in scoring" "CONNECT_GARMIN_PREVIEW is not in ticket-b.md's env table for scoring"
# D468 step 3: CONNECT_GARMIN_APPLY, ingest only, on or off, read from config.env.
apply() { baseline config.env '^CONNECT_GARMIN_APPLY=' "CONNECT_GARMIN_APPLY=$1"; }
apply on
ok "apply switch on"
apply yes
bad "invalid apply switch" "CONNECT_GARMIN_APPLY='yes' does not have the shape on or off"
drop ingest.yaml 'name: CONNECT_GARMIN_APPLY,'
bad "apply switch missing from ingest" "ingest.yaml env: CONNECT_GARMIN_APPLY is missing"
edit ingest.yaml 'name: CONNECT_GARMIN_APPLY,' '${CONNECT_GARMIN_APPLY}' off
bad "literal apply switch matching config" "CONNECT_GARMIN_APPLY must read config.env"
add api.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_GARMIN_APPLY, value: "${CONNECT_GARMIN_APPLY}" }'
bad "apply switch in api" "CONNECT_GARMIN_APPLY is not in ticket-b.md's env table for api"
# D471/D472: the sleep sample switches, ingest only, on or off, read from config.env, on only with apply on.
for k in CONNECT_GARMIN_SLEEP_RESPIRATION CONNECT_GARMIN_SLEEP_OXYGEN; do
  baseline config.env "^$k=" "$k=on"
  bad "$k on while apply is off" "$k=on requires CONNECT_GARMIN_APPLY=on (D471, D472)"
  apply on
  baseline config.env "^$k=" "$k=on"
  bad "$k on without release" "$k=on needs a released series policy"
  baseline config.env "^$k=" "$k=yes"
  bad "invalid $k" "$k='yes' does not have the shape on or off"
  baseline config.env "^$k=" "$k="
  bad "empty $k" "$k is empty"
  drop config.env "$k="
  bad "config.env without $k" "$k is missing"
  drop ingest.yaml "name: $k,"
  bad "$k missing from ingest" "ingest.yaml env: $k is missing"
  edit ingest.yaml "name: $k," "\${$k}" off
  bad "literal $k matching config" "$k must read config.env"
  for svc in api scoring notify migrate; do
    add "$svc.yaml" 'name: LOG_LEVEL,' "- { name: $k, value: \"\${$k}\" }"
    bad "$k in $svc" "$k is not in ticket-b.md's env table for $svc"
  done
done
gauth basic
bad "token authentication while dark" "CONNECT_GARMIN_TOKEN_AUTH must be absent"
gid
bad "client id while dark" "CONNECT_GARMIN_CLIENT_ID must be absent"
gsecret
bad "secret while dark" "CONNECT_GARMIN_CLIENT_SECRET must be absent"
gurls
bad "URLs while dark" "CONNECT_GARMIN_TOKEN_URL must be absent"
cap 1
bad "positive cap while dark" "CONNECT_GARMIN_USER_CAP must be 0"
for field in AUTHORIZE TOKEN USER_ID PERMISSIONS REGISTRATION; do
  providers garmin; gsecret; gid; cap 1; gurls
  drop api.yaml "name: CONNECT_GARMIN_${field}_URL,"
  bad "missing $field URL" "without CONNECT_GARMIN_${field}_URL"
done
providers garmin; gsecret; gid; cap 1; gurls
drop api.yaml 'name: CONNECT_GARMIN_TOKEN_URL,'
add api.yaml 'name: CONNECT_CALLBACK_BASE,' '- { name: CONNECT_GARMIN_TOKEN_URL, value: "https://provider.invalid/private" }'
bad "plain endpoint" "CONNECT_GARMIN_TOKEN_URL is not in ticket-b.md's env table for api" "provider.invalid"
providers garmin; gsecret; gid; cap 1; gurls
edit api.yaml 'name: CONNECT_GARMIN_TOKEN_URL,' 'key: "1"' 'key: "latest"'
bad "endpoint at latest" "CONNECT_GARMIN_TOKEN_URL pins connect-garmin-token-url at 'latest'"
providers garmin; gsecret; gid; cap 1; gurls
edit api.yaml 'name: CONNECT_GARMIN_TOKEN_URL,' connect-garmin-token-url connect-garmin-authorize-url
bad "wrong endpoint secret" "CONNECT_GARMIN_TOKEN_URL reads secret connect-garmin-authorize-url, want connect-garmin-token-url"
providers garmin; gsecret; gid; cap 1; gurls
add ingest.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_GARMIN_TOKEN_URL, valueFrom: { secretKeyRef: { name: connect-garmin-token-url, key: "1" } } }'
bad "ingest with an endpoint" "ingest reads connect-garmin-token-url"
providers garmin; gsecret; gid; cap 1; gurls; gauth form ingest.yaml
bad "ingest selects token authentication" "CONNECT_GARMIN_TOKEN_AUTH is not in ticket-b.md's env table for ingest"
providers garmin; gsecret; gid; cap 1; gurls; gauth invalid
bad "unknown authentication" "CONNECT_GARMIN_TOKEN_AUTH must be basic or form"
providers garmin; gsecret; gid; cap 1; gurls; gauth ''
bad "empty authentication row" "CONNECT_GARMIN_TOKEN_AUTH is empty"
providers garmin; gsecret; gid; cap 1001; gurls
bad "cap above licence" "at most 1000"
for mode in basic form; do
  providers garmin; gsecret; gid; cap 1000; gurls; gauth "$mode"
  ok "full cap and $mode authentication"
done
providers garmin
bad "garmin without its pins or cap" "api.yaml: garmin in CONNECT_PROVIDERS without CONNECT_GARMIN_CLIENT_SECRET pinned"
providers garmin; gid; cap 500; gurls
bad "garmin without the client secret" "garmin in CONNECT_PROVIDERS without CONNECT_GARMIN_CLIENT_SECRET pinned" \
  "without CONNECT_GARMIN_CLIENT_ID"
providers garmin; gsecret; cap 500; gurls
bad "garmin without the client id" "api.yaml: garmin in CONNECT_PROVIDERS without CONNECT_GARMIN_CLIENT_ID" \
  "CONNECT_GARMIN_CLIENT_SECRET pinned"
providers garmin; gsecret; gid
bad "garmin at cap 0" "config.env: garmin in CONNECT_PROVIDERS with CONNECT_GARMIN_USER_CAP=0: a cap above 0" \
  "CLIENT_SECRET pinned"
providers garmin; gsecret; gid; cap 500; gurls
ok "garmin with all seven pins by number and cap"
# D453: previous is present only while changing URLs. Both versions use one secret.
pushpin() {
  add "${4:-ingest.yaml}" 'name: CONNECT_PROVIDERS,' "- { name: CONNECT_GARMIN_PUSH_$1, valueFrom: { secretKeyRef: { name: connect-garmin-push-$2, key: \"$3\" } } }"
}
receiver() { providers garmin; gsecret; gid; cap 1; gurls; pushpin SEGMENT segment 3; pushpin CIDRS cidrs 1; }
push_types() { baseline config.env '^CONNECT_GARMIN_PUSH_TYPES=' "CONNECT_GARMIN_PUSH_TYPES=$1"; }
drop ingest.yaml 'name: CONNECT_GARMIN_PUSH_TYPES,'
bad "missing delivery types" "ingest.yaml env: CONNECT_GARMIN_PUSH_TYPES is missing"
add api.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_GARMIN_PUSH_TYPES, value: "${CONNECT_GARMIN_PUSH_TYPES}" }'
bad "api reads delivery types" "CONNECT_GARMIN_PUSH_TYPES is not in ticket-b.md's env table for api"
push_types unknown,deregistrations,permissions
bad "unknown delivery type" "CONNECT_GARMIN_PUSH_TYPES names an unknown route"
push_types hrv,hrv,deregistrations,permissions
bad "duplicate delivery type" "CONNECT_GARMIN_PUSH_TYPES names a route twice"
for types in sleeps,permissions hrv,deregistrations; do
  push_types "$types"
  bad "data missing a link notice" "CONNECT_GARMIN_PUSH_TYPES requires both link notices"
done
receiver; push_types ''
bad "active receiver without delivery types" "requires CONNECT_GARMIN_PUSH_TYPES"
for kind in dailies activities; do
  baseline config.env '^PRIVACY_POLICY_VERSION=' 'PRIVACY_POLICY_VERSION=2026-12-17'
  push_types "$kind,deregistrations,permissions"
  bad "$kind before privacy publication" "CONNECT_GARMIN_PUSH_TYPES requires PRIVACY_POLICY_VERSION=2026-12-23 or later"
done
for version in 2026-12-23 2026-12-24; do
  receiver
  baseline config.env '^PRIVACY_POLICY_VERSION=' "PRIVACY_POLICY_VERSION=$version"
  push_types sleeps,hrv,deregistrations,permissions,dailies,activities
  ok "all six delivery types at $version"
done
receiver
ok "Garmin receiver, steady state"
receiver; pushpin SEGMENT_PREVIOUS segment 2
ok "Garmin receiver during rotation"
for v in 3 4; do
  receiver; pushpin SEGMENT_PREVIOUS segment "$v"
  bad "invalid previous version" "SEGMENT_PREVIOUS must be lower"
done
receiver; pushpin SEGMENT_PREVIOUS cidrs 1
bad "wrong previous secret" "SEGMENT_PREVIOUS reads secret"
receiver; pushpin SEGMENT_PREVIOUS segment latest
bad "previous at latest" "a version number, never latest"
receiver; drop ingest.yaml 'name: CONNECT_GARMIN_PUSH_CIDRS,'
bad "missing delivery ranges" "requires CONNECT_GARMIN_PUSH_CIDRS"
pushpin CIDRS cidrs 1
bad "ranges without segment" "requires CONNECT_GARMIN_PUSH_SEGMENT"
pushpin SEGMENT segment 3; pushpin CIDRS cidrs 1
bad "receiver without provider" "receiver requires garmin"
pushpin SEGMENT segment 1 api.yaml
bad "api reads segment" "api reads connect-garmin-push-segment"
add ingest.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_GARMIN_PUSH_SEGMENT, value: "invalid" }'
bad "plain segment" "CONNECT_GARMIN_PUSH_SEGMENT is not in"
# P2-9: the templates' lists compare as config reads them (items stripped, empties dropped, sorted), so
# a spaced fake is still the fake, spacing alone is no difference, and a spaced garmin is still garmin.
edit api.yaml 'name: CONNECT_PROVIDERS,' '${CONNECT_PROVIDERS}' 'garmin, fake'
edit ingest.yaml 'name: CONNECT_PROVIDERS,' '${CONNECT_PROVIDERS}' 'garmin, fake'
bad "a spaced fake in the templates' providers" "api.yaml: CONNECT_PROVIDERS names fake" "equal in both"
providers garmin; gsecret; gid; cap 500; gurls
edit api.yaml 'name: CONNECT_PROVIDERS,' '${CONNECT_PROVIDERS}' ' garmin , '
ok "api's providers differing from ingest's by spacing only"
providers garmin
edit api.yaml 'name: CONNECT_PROVIDERS,' '${CONNECT_PROVIDERS}' ' garmin '
bad "a spaced garmin without its pin" "api.yaml: garmin in CONNECT_PROVIDERS without CONNECT_GARMIN_CLIENT_SECRET pinned" \
  "equal in both"
# The consent cutoff (D259): config.env's line, rendered into ingest only; empty (the policy in force) or a
# calendar date not after PRIVACY_POLICY_VERSION; never in api (start and confirm keep the policy in force).
cutoff() { baseline config.env '^CONNECT_MIN_POLICY_VERSION=' "CONNECT_MIN_POLICY_VERSION=$1"; }
policy=$(sed -n 's/^PRIVACY_POLICY_VERSION=//p' "$HERE/deploy/run/config.env")
cutoff ''
ok "an empty cutoff (the policy in force)"
cutoff 2000-01-01
ok "a cutoff before the policy version"
cutoff "$policy"
ok "a cutoff at the policy version"
cutoff 2999-12-31
bad "a cutoff after the policy version" "CONNECT_MIN_POLICY_VERSION=2999-12-31 is after PRIVACY_POLICY_VERSION=$policy"
for v in 2026-1-05 20260105 "$policy " yesterday; do
  cutoff "$v"
  bad "a cutoff of '$v'" "CONNECT_MIN_POLICY_VERSION='$v' does not have the shape empty, or a YYYY-MM-DD date"
done
cutoff 2026-02-30
bad "a cutoff that is no calendar date" "CONNECT_MIN_POLICY_VERSION=2026-02-30 is not a calendar date"
cutoff FILL_ME_IN
bad "the cutoff left FILL_ME_IN" "CONNECT_MIN_POLICY_VERSION is FILL_ME_IN: leave it empty or set it"
drop config.env 'CONNECT_MIN_POLICY_VERSION='
bad "config.env without the cutoff line" "CONNECT_MIN_POLICY_VERSION is missing"
drop ingest.yaml 'name: CONNECT_MIN_POLICY_VERSION,'
bad "ingest without the cutoff" "ingest.yaml env: CONNECT_MIN_POLICY_VERSION is missing"
add api.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_MIN_POLICY_VERSION, value: "${CONNECT_MIN_POLICY_VERSION}" }'
bad "api with the cutoff" "api.yaml: CONNECT_MIN_POLICY_VERSION is set: ingest only (D259)"
add scoring.yaml 'name: LOG_LEVEL,' '- { name: CONNECT_MIN_POLICY_VERSION, value: "${CONNECT_MIN_POLICY_VERSION}" }'
bad "scoring with the cutoff" "CONNECT_MIN_POLICY_VERSION is not in ticket-b.md's env table for scoring"
edit ingest.yaml 'name: CONNECT_MIN_POLICY_VERSION,' '${CONNECT_MIN_POLICY_VERSION}' 2999-12-31
bad "a later cutoff written into ingest's template" "ingest.yaml: CONNECT_MIN_POLICY_VERSION=2999-12-31 is after"
edit ingest.yaml 'name: CONNECT_MIN_POLICY_VERSION,' '${CONNECT_MIN_POLICY_VERSION}' 2026-02-30
bad "a malformed cutoff written into ingest's template" "ingest.yaml: CONNECT_MIN_POLICY_VERSION='2026-02-30': empty, or a YYYY-MM-DD calendar date"
# D456: change only the client id in an otherwise valid activation. Never echo the rejected value.
providers garmin; gsecret; cap 500; gurls
add api.yaml 'name: CONNECT_CALLBACK_BASE,' '- { name: CONNECT_GARMIN_CLIENT_ID, value: "synthetic-inline-id" }'
bad "the client id as a plain value" "CONNECT_GARMIN_CLIENT_ID is not in ticket-b.md's env table for api" "synthetic-inline-id"
providers garmin; gsecret; cap 500; gurls; gid api.yaml connect-garmin-client-id latest
bad "the client id at latest" "CONNECT_GARMIN_CLIENT_ID pins connect-garmin-client-id at 'latest'"
providers garmin; gsecret; cap 500; gurls; gid api.yaml connect-garmin-client-secret
bad "the client id from another secret" "CONNECT_GARMIN_CLIENT_ID reads secret connect-garmin-client-secret, want connect-garmin-client-id"
gid ingest.yaml
bad "ingest with the client id pin" "CONNECT_GARMIN_CLIENT_ID from connect-garmin-client-id is not in ticket-b.md's secret table for ingest"
# The client secret: by number, from its secret, read by api alone.
gsecret api.yaml connect-garmin-client-secret latest
bad "the client secret at latest" "pins connect-garmin-client-secret at 'latest'"
gsecret api.yaml data-key
bad "the client secret from another secret" "CONNECT_GARMIN_CLIENT_SECRET reads secret data-key, want connect-garmin-client-secret"
gsecret ingest.yaml
bad "ingest with the client secret" "CONNECT_GARMIN_CLIENT_SECRET from connect-garmin-client-secret is not in ticket-b.md's secret table for ingest"
add ingest.yaml 'name: CONNECT_PROVIDERS,' '- { name: CONNECT_GARMIN_CLIENT_ID, value: "client-id-0" }'
bad "ingest with the client id" "CONNECT_GARMIN_CLIENT_ID is not in ticket-b.md's env table for ingest"
add api.yaml 'name: CONNECT_CALLBACK_BASE,' '- { name: CONNECT_GARMIN_CLIENT_SECRET, value: "inline" }'
bad "the client secret as a plain value" "CONNECT_GARMIN_CLIENT_SECRET is not in ticket-b.md's env table for api"
base_is warn; printf 'APP_ATTEST=on\n' >> "$base"
bad "a base with the mode twice" "APP_ATTEST is set more than once there"
# design §4: migrate's pin of a role equals the service's own.
pinkey migrate.yaml db-password-api "key: \"$(( $(pin_of api.yaml db-password-api) + 1 ))\""
bad "migrate's pin ahead of api's" "db-password-api is pinned at"
pinkey ingest.yaml db-password-ingest "key: \"$(( $(pin_of migrate.yaml db-password-ingest) + 1 ))\""
bad "ingest's pin ahead of migrate's" "move both in one commit (scripts/rotate_db_password.sh ingest <version>)"

# migrate: the job's own limits and account.
edit migrate.yaml 'serviceAccountName' 'ryft-migrate@' 'ryft-api@'
bad "migrate as api" "runs as 'ryft-api@ryftlab-prod.iam.gserviceaccount.com', want ryft-migrate@"
edit migrate.yaml 'taskCount' '1' '2'
bad "migrate in two tasks" "one task, parallelism 1"
edit migrate.yaml 'timeoutSeconds' '600' '3600'
bad "migrate for an hour" "task timeout 3600, want 600"
edit migrate.yaml 'limits: {' 'memory: 512Mi' 'memory: 2Gi'
bad "migrate with 2 GiB" "migrate.yaml: resources"
# design §4: no retry, a second failed owner login feeds the pooler's circuit breaker.
edit migrate.yaml 'maxRetries:' '0' '1'
bad "migrate retried once" "maxRetries 1, want 0"
edit migrate.yaml 'maxRetries:' '0' 'false'
bad "maxRetries as a boolean" "maxRetries False, want 0"

# The files and the YAML itself.
printf 'apiVersion: v1\n' > "$d/web.yaml"
bad "an extra file" "web.yaml: not a file deploy/run may hold"
rm "$d/notify.yaml"
bad "a missing template" "notify.yaml: missing"
edit api.yaml 'limits: {' 'limits: {' 'limits: &l {'
bad "an anchor" "anchors and aliases are not allowed"
# Anchors and aliases as the parser sees them: the two probes sharing one httpGet through &probe and
# *probe (the same values once resolved), and an alias without its anchor (which does not parse).
edit_next api.yaml 'startupProbe:' 'httpGet: {' 'httpGet: &probe {'
edit_next api.yaml 'livenessProbe:' 'httpGet: { path: /health/live, port: 8080 }' 'httpGet: *probe'
bad "an anchor and its alias" "anchors and aliases are not allowed"
edit_next api.yaml 'livenessProbe:' 'httpGet: { path: /health/live, port: 8080 }' 'httpGet: *probe'
bad "an alias without its anchor" "api.yaml: yq cannot parse it"
# `&` and `*` inside a comment or a quoted value are text (so is the rendered DATABASE_URL's query
# string, `...&sslrootcert=...&default_query_exec_mode=exec`, with which every copy above passes).
add api.yaml 'name: LOG_LEVEL,' '# &a and *a here are a comment, as is https://*.run.app/?a=1&b=2'
edit api.yaml 'name: AUTH_MODE,' 'value: supabase }' 'value: supabase }  # *.run.app, &a, *a'
ok "& and * in comments"
edit api.yaml 'PRIVACY_POLICY_URL' '"https://ryftlab.de/privacy"' '"&a *a https://*.run.app/?a=1&b=2"'
bad "& and * in a quoted value (a wrong value, no anchor)" "PRIVACY_POLICY_URL='&a *a https://*.run.app/?a=1&b=2', want" \
  "anchors and aliases"
edit api.yaml 'timeoutSeconds: 60' '60' '!!float 60'
bad "a float tag" "YAML tags not allowed: !!float"
edit api.yaml 'limits: {' '{ cpu: "1",' '{ <<: { cpu: "1" },'
bad "a merge key" "api.yaml"
printf -- '---\n{}\n' >> "$d/scoring.yaml"
bad "two documents" "2 YAML documents: exactly one"
add notify.yaml 'run.googleapis.com/ingress' 'run.googleapis.com/ingress: all'
bad "a key twice" "notify.yaml"

# The smoke identity (D286): ryft-smoke's Google token is the smoke account's, in api and ingest only. All four
# rows in both, equal: the email and the audience fixed, the two ids from config.env (SMOKE_USER_ID, and
# SMOKE_SA_ID as SMOKE_OIDC_SA_ID), no other template with any of them, no secret behind them.
# (fresh, run by every bad, uses f as its own loop variable: these loops take sf and sn.)
for sn in SMOKE_OIDC_SA_EMAIL SMOKE_OIDC_SA_ID SMOKE_OIDC_AUDIENCE SMOKE_USER_ID; do
  for sf in api ingest; do
    drop "$sf.yaml" "name: $sn,"
    bad "$sf without $sn" "$sf.yaml env: $sn is missing"
  done
done
edit api.yaml 'name: SMOKE_OIDC_SA_EMAIL,' 'ryft-smoke@' 'ryft-push@'
bad "api mapping ryft-push's token to the smoke account" "SMOKE_OIDC_SA_EMAIL='ryft-push@ryftlab-prod.iam.gserviceaccount.com', want 'ryft-smoke@ryftlab-prod.iam.gserviceaccount.com'"
edit ingest.yaml 'name: SMOKE_OIDC_SA_EMAIL,' 'ryft-smoke@' 'ryft-smoke2@'
bad "ingest with another smoke account" "SMOKE_OIDC_SA_EMAIL='ryft-smoke2@ryftlab-prod.iam.gserviceaccount.com', want"
edit ingest.yaml 'name: SMOKE_OIDC_SA_EMAIL,' 'ryft-smoke@' 'ryft-smoke2@'
bad "api and ingest with different smoke accounts" "SMOKE_OIDC_SA_EMAIL is 'ryft-smoke@ryftlab-prod.iam.gserviceaccount.com' in api.yaml and 'ryft-smoke2@ryftlab-prod.iam.gserviceaccount.com' in ingest.yaml: equal in both"
edit api.yaml 'name: SMOKE_OIDC_AUDIENCE,' 'ryft-smoke' 'https://api.ryftlab.de'
bad "api with another audience" "SMOKE_OIDC_AUDIENCE='https://api.ryftlab.de', want 'ryft-smoke'"
edit ingest.yaml 'name: SMOKE_OIDC_AUDIENCE,' 'ryft-smoke' 'ryft-api'
bad "ingest with another audience" "SMOKE_OIDC_AUDIENCE='ryft-api', want 'ryft-smoke'"
edit api.yaml 'name: SMOKE_OIDC_SA_ID,' '${SMOKE_SA_ID}' '${PUSH_SA_ID}'
bad "api trusting ryft-push's ID as the smoke account's" "SMOKE_OIDC_SA_ID='"
edit ingest.yaml 'name: SMOKE_OIDC_SA_ID,' '${SMOKE_SA_ID}' '123456789012'
bad "a smoke account ID written into the template" "SMOKE_OIDC_SA_ID='123456789012', want"
edit api.yaml 'name: SMOKE_USER_ID,' '${SMOKE_USER_ID}' '00000000-0000-4000-8000-000000000001'
bad "a smoke user written into api's template" "SMOKE_USER_ID='00000000-0000-4000-8000-000000000001', want"
edit ingest.yaml 'name: SMOKE_USER_ID,' '${SMOKE_USER_ID}' '${APP_ATTEST_EXEMPT_USERS}'
bad "ingest with another smoke user than config.env's" "SMOKE_USER_ID='', want"
drop api.yaml 'name: SMOKE_OIDC_SA_ID,'
bad "api without the smoke account's ID names the identity as a whole" "the smoke identity is all four of"
for sf in scoring notify migrate; do
  for sn in SMOKE_OIDC_SA_EMAIL SMOKE_OIDC_SA_ID SMOKE_OIDC_AUDIENCE SMOKE_USER_ID; do
    add "$sf.yaml" 'name: LOG_LEVEL,' "- { name: $sn, value: \"x\" }"
    bad "$sf with $sn" "$sf.yaml: $sn is set: the smoke identity belongs to api and ingest only"
  done
done
add api.yaml 'name: SMOKE_USER_ID,' '- { name: SMOKE_TOKEN, valueFrom: { secretKeyRef: { name: smoke-token, key: "1" } } }'
bad "a smoke token secret in api" "SMOKE_TOKEN from smoke-token is not in ticket-b.md's secret table for api"
add api.yaml 'name: SMOKE_USER_ID,' '- { name: SMOKE_OIDC_SA_ID, value: "1" }'
bad "the smoke account's ID twice" "SMOKE_OIDC_SA_ID is set twice"
drop config.env 'SMOKE_USER_ID='
bad "config.env without the smoke user" "SMOKE_USER_ID is missing"
drop config.env 'SMOKE_SA_ID='
bad "config.env without the smoke account's ID" "SMOKE_SA_ID is missing"
edit config.env 'SMOKE_USER_ID=' 'FILL_ME_IN' 'not-a-uuid'
bad "a smoke user that is no UUID" "SMOKE_USER_ID='not-a-uuid' does not have the shape"
edit config.env 'SMOKE_SA_ID=' 'FILL_ME_IN' 'ryft-smoke@ryftlab-prod.iam.gserviceaccount.com'
bad "the smoke account's email where its ID goes" "SMOKE_SA_ID='ryft-smoke@ryftlab-prod.iam.gserviceaccount.com' does not have the shape"
# A placeholder passes the check (every fresh copy has the two, see fresh: the lint lets them; a deploy
# refuses them, the renderer's test pins that), and so do ids of the right shape.
edit config.env 'SMOKE_USER_ID=' 'FILL_ME_IN' '00000000-0000-4000-8000-000000000077'
edit config.env 'SMOKE_SA_ID=' 'FILL_ME_IN' '200000000000000000000'
ok "the smoke ids set"

# RYFT Plus runs with the tester list or beta policy on Cloud Run, and only the API can pin the key.
edit config.env 'PLUS_SANDBOX=' 'allowlist' 'beta'
ok "Plus sandbox beta"
edit config.env 'PLUS_SANDBOX=' 'allowlist' 'beta'
baseline config.env '^PLUS_SANDBOX_CUTOVER=' 'PLUS_SANDBOX_CUTOVER=2026-12-20'
bad "Plus sandbox beta after cutover" "PLUS_SANDBOX_CUTOVER requires PLUS_SANDBOX=allowlist"
baseline config.env '^PLUS_SANDBOX_CUTOVER=' 'PLUS_SANDBOX_CUTOVER=2026-12-20'
ok "Plus sandbox allowlist after cutover"
baseline config.env '^PLUS_SANDBOX_CUTOVER=' 'PLUS_SANDBOX_CUTOVER=2026-02-30'
bad "Plus sandbox cutover date is invalid" "PLUS_SANDBOX_CUTOVER=2026-02-30 is not a calendar date"
edit config.env 'PLUS_SANDBOX=' 'allowlist' 'beta'
edit api.yaml 'name: PLUS_SANDBOX,' '${PLUS_SANDBOX}' 'allowlist'
bad "Plus sandbox disagrees with config" "want 'beta'"
edit config.env 'PLUS_SANDBOX=' 'allowlist' 'accept'
bad "Plus sandbox accept" "PLUS_SANDBOX='accept'"
edit api.yaml 'name: PLUS_SANDBOX,' '${PLUS_SANDBOX}' 'refuse'
bad "Plus sandbox refuse" "want 'allowlist'"
ASTORE_ROW='- { name: APPSTORE_KEY_P8, valueFrom: { secretKeyRef: { name: appstore-key-p8, key: "2" } } }'
ASTORE_LATEST_ROW='- { name: APPSTORE_KEY_P8, valueFrom: { secretKeyRef: { name: appstore-key-p8, key: "latest" } } }'
add api.yaml 'name: PLUS_SANDBOX,' "$ASTORE_ROW"
bad "Plus key without IDs" "the App Store key pin and both App Store IDs must be set together"
add ingest.yaml 'name: LOG_LEVEL,' "$ASTORE_ROW"
bad "Plus key on ingest" "ingest reads appstore-key-p8, which only api can access"
add api.yaml 'name: PLUS_SANDBOX,' '- { name: APPSTORE_ISSUER_ID, value: "issuer" }'
add api.yaml 'name: PLUS_SANDBOX,' '- { name: APPSTORE_KEY_ID, value: "key" }'
add api.yaml 'name: PLUS_SANDBOX,' "$ASTORE_LATEST_ROW"
bad "Plus key latest" "a version number, never latest"
add api.yaml 'name: PLUS_SANDBOX,' '- { name: APPSTORE_ISSUER_ID, value: "issuer" }'
add api.yaml 'name: PLUS_SANDBOX,' '- { name: APPSTORE_KEY_ID, value: "key" }'
add api.yaml 'name: PLUS_SANDBOX,' "$ASTORE_ROW"
ok "the optional App Store key pinned on api"

# Meal-photo recognition (D384): only api reads the key, pinned by number, and the gates come from config.env.
drop api.yaml 'name: ANTHROPIC_API_KEY,'
bad "api without the Anthropic key" "ANTHROPIC_API_KEY (secret anthropic-api-key) is missing"
pinkey api.yaml anthropic-api-key 'key: "latest"'
bad "Anthropic key latest" "ANTHROPIC_API_KEY pins anthropic-api-key at 'latest': a version number, never latest"
add ingest.yaml 'name: LOG_LEVEL,' '- { name: ANTHROPIC_API_KEY, valueFrom: { secretKeyRef: { name: anthropic-api-key, key: "1" } } }'
bad "Anthropic key on ingest" "ingest reads anthropic-api-key, which only api can access"
baseline config.env '^MEAL_PHOTO_MODEL_CALLS=' 'MEAL_PHOTO_MODEL_CALLS=on'
edit api.yaml 'name: MEAL_PHOTO_MODEL_CALLS,' '${MEAL_PHOTO_MODEL_CALLS}' 'off'
bad "meal-photo call switch set in the template" "MEAL_PHOTO_MODEL_CALLS='off', want 'on'"
pinkey api.yaml anthropic-api-key 'key: "2"'
ok "the rotated Anthropic key pinned on api"

# The re-delivery of older nights: api only, pilot only (garmin served, cap 1); five pins (two URL templates, three
# limits), each exactly while config.env names its version, at that number, from its one slot; the limits all or
# none; a template only with all three limits and its push route in ingest. The values are secrets the check never
# sees; the version numbers here are synthetic.
BF_ALL="SLEEP_URL HRV_URL MAX_DAYS MAX_AGE_DAYS SPACING"
bf() { baseline config.env "^CONNECT_GARMIN_BACKFILL_$1_VERSION=" "CONNECT_GARMIN_BACKFILL_$1_VERSION=$2"; }
bf_limits() { bf MAX_DAYS 5; bf MAX_AGE_DAYS 6; bf SPACING 7; }
bf_row() { printf -- '- { name: CONNECT_GARMIN_BACKFILL_%s, valueFrom: { secretKeyRef: { name: connect-garmin-backfill-%s, key: "%s" } } }' \
  "$1" "$(printf '%s' "$1" | tr 'A-Z_' 'a-z-')" "$2"; }
bf_slot() { printf '${CONNECT_GARMIN_BACKFILL_%s_ENV}' "$1"; }
pilot() { providers garmin; gsecret; gid; cap 1; gurls; }
pilot
ok "the pilot without a re-delivery version (no pin rendered)"
pilot; bf_limits; bf SLEEP_URL 3; bf HRV_URL 4
ok "all five re-delivery pins for the pilot"
pilot; bf_limits
ok "the three limit pins alone"
pilot; bf_limits; bf HRV_URL 4
ok "one type's template with the limits"
# The limits all or none.
for k in MAX_DAYS MAX_AGE_DAYS SPACING; do
  pilot; bf "$k" 5
  bad "only the $k limit pinned" "the re-delivery limits are pinned in part (CONNECT_GARMIN_BACKFILL_$k): all three or none"
done
pilot; bf MAX_DAYS 5; bf MAX_AGE_DAYS 6
bad "two limits of three" "pinned in part (CONNECT_GARMIN_BACKFILL_MAX_DAYS, CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS)"
# A template only with all three limits.
pilot; bf SLEEP_URL 3
bad "a template without limits" "CONNECT_GARMIN_BACKFILL_SLEEP_URL is pinned without all three limit pins"
pilot; bf MAX_DAYS 5; bf MAX_AGE_DAYS 6; bf HRV_URL 4
bad "a template with two limits" "CONNECT_GARMIN_BACKFILL_HRV_URL is pinned without all three limit pins"
# Pilot only: garmin served with a user cap of 1, for the limit pins as for the templates.
pilot; cap 2; bf_limits
bad "limit pins beyond the pilot" "the re-delivery is pilot only, CONNECT_GARMIN_USER_CAP=1"
pilot; cap 2; bf_limits; bf SLEEP_URL 3
bad "a template beyond the pilot" "the re-delivery is pilot only, CONNECT_GARMIN_USER_CAP=1"
bf_limits
bad "limit pins while garmin is off" "pinned while garmin is not in CONNECT_PROVIDERS"
# A template only with its push route.
pilot; bf_limits; push_types hrv,deregistrations,permissions; bf SLEEP_URL 3
bad "sleep pin without the sleeps route" "without sleeps in ingest's CONNECT_GARMIN_PUSH_TYPES"
pilot; bf_limits; push_types sleeps,deregistrations,permissions; bf HRV_URL 4
bad "hrv pin without the hrv route" "without hrv in ingest's CONNECT_GARMIN_PUSH_TYPES"
# Each pin exactly while its version is set, at that number, from its one slot.
for k in $BF_ALL; do
  pilot; bf_limits; bf SLEEP_URL 3; bf HRV_URL 4
  edit api.yaml "$(bf_slot "$k")" "$(bf_slot "$k")" "$(bf_row "$k" 9)"
  bad "the $k pin at another version than config.env's" "CONNECT_GARMIN_BACKFILL_$k pins version '9', want CONNECT_GARMIN_BACKFILL_${k}_VERSION="
  pilot; bf_limits; bf SLEEP_URL 3; bf HRV_URL 4
  drop api.yaml "$(bf_slot "$k")"
  bad "the $k version without its slot" "CONNECT_GARMIN_BACKFILL_$k is missing with CONNECT_GARMIN_BACKFILL_${k}_VERSION="
  pilot
  edit api.yaml "$(bf_slot "$k")" "$(bf_slot "$k")" "$(bf_row "$k" 1)"
  bad "a literal $k pin with no version" "CONNECT_GARMIN_BACKFILL_$k must be absent while CONNECT_GARMIN_BACKFILL_${k}_VERSION is empty"
  for v in 0 07 x; do
    bf "$k" "$v"
    bad "the $k version '$v'" "CONNECT_GARMIN_BACKFILL_${k}_VERSION='$v' does not have the shape empty, or a positive Secret Manager version number"
  done
done
pilot
edit api.yaml "$(bf_slot SPACING)" "$(bf_slot SPACING)" "$(bf_row SPACING latest)"
bad "a re-delivery pin at latest" "pins connect-garmin-backfill-spacing at 'latest': a version number, never latest"
pilot; bf_limits
add api.yaml 'name: CONNECT_CALLBACK_BASE,' "$(bf_slot MAX_DAYS)"
bad "a slot twice" "CONNECT_GARMIN_BACKFILL_MAX_DAYS must come from one line"
add api.yaml 'name: CONNECT_CALLBACK_BASE,' '- { name: CONNECT_GARMIN_BACKFILL_SPACING, value: "synthetic-plain" }'
bad "a limit as a plain value" "CONNECT_GARMIN_BACKFILL_SPACING is a plain value" "synthetic-plain"
# api alone.
add ingest.yaml 'name: CONNECT_PROVIDERS,' "$(bf_row HRV_URL 1)"
bad "ingest with a template pin" "ingest.yaml: CONNECT_GARMIN_BACKFILL_HRV_URL is set: the re-delivery runs in the api alone"
add ingest.yaml 'name: LOG_LEVEL,' "$(bf_slot MAX_AGE_DAYS)"
bad "a limit slot in ingest" "CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS_ENV} is api's alone"
add notify.yaml 'name: LOG_LEVEL,' "$(bf_row SLEEP_URL 1)"
bad "notify with a template pin" "notify.yaml: CONNECT_GARMIN_BACKFILL_SLEEP_URL is set: the re-delivery runs in the api alone"
add scoring.yaml 'name: LOG_LEVEL,' "$(bf_row SPACING 1)"
bad "scoring with a limit pin" "scoring.yaml: CONNECT_GARMIN_BACKFILL_SPACING is set: the re-delivery runs in the api alone"
add ingest.yaml 'name: LOG_LEVEL,' '- { name: CONNECT_GARMIN_BACKFILL_MAX_DAYS, value: "1" }'
bad "ingest with a plain limit" "ingest.yaml: CONNECT_GARMIN_BACKFILL_MAX_DAYS is set: the re-delivery runs in the api alone"

# What the renderer refuses fails the check too.
edit config.env 'LOG_LEVEL=' 'info' 'verbose'
bad "a config value of the wrong shape" "LOG_LEVEL='verbose' does not have the shape"
edit api.yaml 'name: LOG_LEVEL,' '${LOG_LEVEL}' '${HOME}'
bad "a placeholder outside the list" "placeholder(s) outside the fixed list: HOME"
add migrate.yaml 'name: LOG_LEVEL,' '- { name: PUSH_AUDIENCE, value: "${PUSH_AUDIENCE}" }'
bad "migrate with an audience" "migrate is no push target"

echo "✓ check_cloudrun_test: the committed deploy/run passes; limits, scaling, ingress, accounts, port, probes (startup on /health/live within 30 s), traffic, image, env (BETA_GATE, XFF_TRUSTED_HOPS, APP_ATTEST and APP_ATTEST_EXEMPT_USERS from config.env in api and ingest only, the minimum build's pair likewise, each empty or a build of up to four components and 24 characters, hard never above soft by number,two hops only behind the load balancer), App Attest's ring pinned in api and ingest under warn and on and readable by them only, CONNECT_PROVIDERS equal in api and ingest (items stripped) and never fake (also spaced), api's template label ryft-meal-patch: d285 (D285, api only), the smoke identity (SMOKE_OIDC_SA_EMAIL, SMOKE_OIDC_SA_ID, SMOKE_OIDC_AUDIENCE, SMOKE_USER_ID: all four, fixed email and audience, ids from config.env, equal in api and ingest, nowhere else, D286), CONNECT_MIN_POLICY_VERSION in ingest only, empty or a date not after the policy version, Garmin's cap and the callback base in api only, CONNECT_FAKE* nowhere, garmin only with seven pins (api alone) and a cap from 1 to 1000, off -> on against a base refused (off -> warn, warn -> on and back pass), the load balancer's ingress only at edge live or locked and with more than one hop, locked only behind it, P5, secret pins and accessors, migrate's pins and no-retry, files and YAML shape (anchors and aliases as parsed; & and * in comments and values pass) each fail"
