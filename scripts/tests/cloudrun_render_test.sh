#!/usr/bin/env bash
# scripts/cloudrun_render.py, the renderer deploy.yml applies Cloud Run with: a config of the right
# shape renders the derived values (DATABASE_URL, PUSH_AUDIENCE, IMAGE by digest) into every template
# and nothing else changes; the environment changes nothing; FILL_ME_IN fails a render and passes
# --lint; every wrong shape, key, digest, placeholder and stray `$` fails closed (exit 1, nothing
# written); a wrong invocation is exit 2. The fake values are built here at run time (none is a
# credential), the templates are copies of deploy/run.
set -euo pipefail
HERE=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
unset GITHUB_ACTIONS
fail() { echo "✗ cloudrun_render_test: $*" >&2; exit 1; }
py=$(python3 -I -c 'import sys; print(sys.executable)') || fail "python3 is missing"
render() { "$py" -I "$HERE/scripts/cloudrun_render.py" "$@"; }

pn=$(printf '7%011d' 0)
said=$(printf '1%020d' 0)
smokesa=$(printf '2%020d' 0)  # ryft-smoke's unique ID (D286), apart from ryft-push's
printf -v s '%20s' ''; ref=${s// /q}
printf -v s '%10s' ''; akey=${s// /A}; nkey=${s// /N}
host=aws-0-eu-central-1.pooler.supabase.com
policy=2026-10-26
gate=warn
hops=1
attest=warn
# uid <n>: a lower-case UUID built from <n> (test accounts, no secrets).
uid() { printf '%08x-0000-4000-8000-%012x' "$1" "$1"; }
smokeuser=$(uid 77)  # the smoke account (D286)
exempt="$(uid 1),$(uid 2)"
minsoft=1.4.2  # the minimum build (D469), api and ingest only
minhard=1.3
providers=garmin
gcap=250
push_types=sleeps,hrv,deregistrations,permissions
garmin_apply=off  # D468 step 3
cutoff=2026-10-01  # the consent cutoff (D259), before $policy
printf -v s '%32s' ''; sentry_key=${s// /a}
sentry_dsn="https://$sentry_key@o123.ingest.de.sentry.io/456"
meal_provider=anthropic
meal_model=claude-haiku-5-5
meal_calls=on
meal_ceiling=12.50
dg() { local s; printf -v s '%64s' ''; printf 'sha256:%s' "${s// /$1}"; }  # 64 times one hex digit
D=(--digest "api=$(dg a)" --digest "ingest=$(dg b)" --digest "scoring=$(dg c)" --digest "notify=$(dg d)" --digest "migrate=$(dg e)")
cfg=$tmp/config.env
tpl=$tmp/tpl
out=$tmp/out
fresh() {
  printf '%s\n' "# a fake, of the right shape" "PRIVACY_POLICY_VERSION=$policy" LOG_LEVEL=info "BETA_GATE=$gate" "XFF_TRUSTED_HOPS=$hops" \
    "APP_ATTEST=$attest" "APP_ATTEST_EXEMPT_USERS=$exempt" "APP_MIN_BUILD_SOFT=$minsoft" "APP_MIN_BUILD_HARD=$minhard" "CONNECT_PROVIDERS=$providers" "CONNECT_GARMIN_PREVIEW=off" "CONNECT_GARMIN_USER_CAP=$gcap" "CONNECT_GARMIN_PUSH_TYPES=$push_types" "CONNECT_GARMIN_APPLY=$garmin_apply" "CONNECT_GARMIN_SLEEP_RESPIRATION=off" "CONNECT_GARMIN_SLEEP_OXYGEN=off" "CONNECT_GARMIN_BACKFILL_SLEEP_URL_VERSION=" "CONNECT_GARMIN_BACKFILL_HRV_URL_VERSION=" "CONNECT_GARMIN_BACKFILL_MAX_DAYS_VERSION=" "CONNECT_GARMIN_BACKFILL_MAX_AGE_DAYS_VERSION=" "CONNECT_GARMIN_BACKFILL_SPACING_VERSION=" "CONNECT_MIN_POLICY_VERSION=$cutoff" "PLUS_SANDBOX=allowlist" "PLUS_SANDBOX_CUTOVER=" "PLUS_PRODUCT_IDS=" "PLUS_RETIRED_PRODUCT_IDS=" "GCP_PROJECT_NUMBER=$pn" "PUSH_SA_ID=$said" "SUPABASE_PROJECT_REF=$ref" "SUPABASE_POOLER_HOST=$host" "APPLE_KEY_ID=$akey" \
    "APNS_KEY_ID=$nkey" "SMOKE_USER_ID=$smokeuser" "SMOKE_SA_ID=$smokesa" \
    "SENTRY_ENABLED=off" "SENTRY_DSN_VERSION=1" "SENTRY_ENVIRONMENT=production" "SENTRY_TEST_EVENT=" "SENTRY_TRACES_SAMPLE_RATE=0.1" \
    "MEAL_PHOTO_PROVIDER=$meal_provider" "MEAL_PHOTO_MODEL=$meal_model" "MEAL_PHOTO_MODEL_CALLS=$meal_calls" \
    "MEAL_PHOTO_MONTHLY_CEILING_USD=$meal_ceiling" "MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK=" \
    "MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK=0.50" > "$cfg"
  rm -rf "$tpl" "$out"
  mkdir "$tpl"
  cp "$HERE"/deploy/run/{api,ingest,scoring,notify,migrate}.yaml "$tpl/"
}
# setcfg <key> <value|->: the key's line set to <value>, or removed with -.
setcfg() {
  awk -v k="$1" -v v="$2" 'index($0, k "=") == 1 { if (v != "-") print k "=" v; next } { print }' "$cfg" > "$cfg.new"
  mv "$cfg.new" "$cfg"
}
R=(--config "$cfg" --templates "$tpl")
has() { grep -qF -- "$2" "$out/$1" || fail "rendered $1 has no '$2'"; }
# bad <what> <text> <args>...: exit 1, the message names <text>, and nothing is written; then fresh fixtures.
bad() {
  local what=$1 want=$2 rc=0 o
  shift 2
  o=$(render "$@" 2>&1) || rc=$?
  [ "$rc" = 1 ] || fail "$what: want exit 1, got $rc: $o"
  case $o in *"$want"*) ;; *) fail "$what: the message does not say '$want': $o" ;; esac
  [ ! -e "$out" ] || fail "$what: something was written to $out"
  fresh
}
usage() {
  local rc=0
  render "$@" >/dev/null 2>&1 || rc=$?
  [ "$rc" = 2 ] || fail "render $*: a wrong invocation must exit 2, got $rc"
}

# The committed config.env and templates lint clean (FILL_ME_IN may be left before the bootstrap).
o=$(render --lint 2>&1) || fail "the committed deploy/run does not lint: $o"
o=$(render --lint --config "$HERE/deploy/run/config.env" --templates "$HERE/deploy/run" 2>&1) || fail "lint with explicit paths: $o"

fresh
setcfg PLUS_SANDBOX beta
setcfg PLUS_SANDBOX_CUTOVER 2026-12-20
bad "Plus sandbox beta after cutover" "PLUS_SANDBOX_CUTOVER requires PLUS_SANDBOX=allowlist" "${R[@]}" --out "$out" "${D[@]}"
sed 's/PLUS_SANDBOX_SCHEMA, value: "testers"/PLUS_SANDBOX_SCHEMA, value: "purchase_flag"/' "$tpl/api.yaml" > "$tmp/api.yaml"
mv "$tmp/api.yaml" "$tpl/api.yaml"
bad "Plus sandbox uses the tester table" "literal PLUS_SANDBOX_SCHEMA=testers" "${R[@]}" --out "$out" "${D[@]}"

# A clean render: the derived values, by digest, every placeholder filled, nothing else changed.
fresh
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "a clean render failed: $o"
letter() { case $1 in api) echo a ;; ingest) echo b ;; scoring) echo c ;; notify) echo d ;; migrate) echo e ;; esac; }
for f in api ingest scoring notify migrate; do
  [ -f "$out/$f.yaml" ] || fail "no $f.yaml rendered"
  if grep -n '\$' "$out/$f.yaml"; then fail "$f.yaml: a \$ is left after rendering"; fi
  [ "$(wc -l < "$tpl/$f.yaml")" = "$(wc -l < "$out/$f.yaml")" ] || fail "$f.yaml: the line count changed"
  # Every line without a placeholder is the template's, in order: the diff only adds (the filled lines).
  gone=$( { diff <(grep -v '\${' "$tpl/$f.yaml") "$out/$f.yaml" || true; } | grep -c '^<' || true)
  [ "$gone" = 0 ] || fail "$f.yaml: $gone line(s) without a placeholder changed"
  has "$f.yaml" "image: \"europe-west1-docker.pkg.dev/ryftlab-prod/ryft/$f@$(dg "$(letter "$f")")\""
  has "$f.yaml" "name: LOG_LEVEL, value: \"info\" }"
done
for s in api ingest scoring notify; do
  has "$s.yaml" "name: DATABASE_URL, value: \"postgresql://ryft_$s.$ref@$host:6543/postgres?sslmode=verify-full&sslrootcert=/etc/ryft/supabase-ca.crt&default_query_exec_mode=exec\" }"
  has "$s.yaml" "name: PUSH_AUDIENCE, value: \"https://$s-$pn.europe-west1.run.app\" }"
  has "$s.yaml" "name: PUSH_SA_ID, value: \"$said\" }"
  if grep -q SENTRY_DSN "$out/$s.yaml"; then fail "$s.yaml has a DSN while Sentry is off"; fi
  has "$s.yaml" 'name: SENTRY_ENVIRONMENT, value: "production" }'
  has "$s.yaml" 'name: SENTRY_TEST_EVENT, value: "" }'
  has "$s.yaml" 'name: SENTRY_TRACES_SAMPLE_RATE, value: "0.1" }'
  if grep -q 'OTLP_' "$out/$s.yaml"; then fail "$s.yaml still has an OTLP_ variable (gone with Grafana Cloud, D236)"; fi
done
has migrate.yaml "name: DATABASE_URL, value: \"postgresql://postgres.$ref@$host:5432/postgres?sslmode=verify-full&sslrootcert=/etc/ryft/supabase-ca.crt\" }"
if grep -q 'PUSH_AUDIENCE' "$out/migrate.yaml"; then fail "migrate.yaml has a PUSH_AUDIENCE"; fi
if grep -q 'SENTRY_' "$out/migrate.yaml"; then fail "migrate.yaml has Sentry settings"; fi
for s in api ingest; do
  has "$s.yaml" "name: PRIVACY_POLICY_VERSION, value: \"$policy\" }"
  has "$s.yaml" "name: SUPABASE_PROJECT_REF, value: \"$ref\" }"
  has "$s.yaml" "name: BETA_GATE, value: \"$gate\" }"
  has "$s.yaml" "name: XFF_TRUSTED_HOPS, value: \"$hops\" }"
  has "$s.yaml" "name: APP_ATTEST, value: \"$attest\" }"
  has "$s.yaml" "name: APP_ATTEST_EXEMPT_USERS, value: \"$exempt\" }"
  has "$s.yaml" "name: APP_MIN_BUILD_SOFT, value: \"$minsoft\" }"
  has "$s.yaml" "name: APP_MIN_BUILD_HARD, value: \"$minhard\" }"
  # Direct connections (D257): one config.env line, so api and ingest serve the same providers.
  has "$s.yaml" 'name: CONNECT_GARMIN_PREVIEW, value: "off" }'
  has "$s.yaml" "name: CONNECT_PROVIDERS, value: \"$providers\" }"
  # The smoke identity (D286): config.env's two ids under the names the services read, the fixed email and audience.
  has "$s.yaml" "name: SMOKE_OIDC_SA_ID, value: \"$smokesa\" }"
  has "$s.yaml" "name: SMOKE_USER_ID, value: \"$smokeuser\" }"
  has "$s.yaml" 'name: SMOKE_OIDC_SA_EMAIL, value: ryft-smoke@ryftlab-prod.iam.gserviceaccount.com }'
  has "$s.yaml" 'name: SMOKE_OIDC_AUDIENCE, value: ryft-smoke }'
  # The ring's pin comes with the warn flip PR (D247), never from the renderer: no placeholder makes it.
  if grep -q '^ *- { name: APP_ATTEST_TOKEN_KEYS,.*\${' "$tpl/$s.yaml"; then fail "$s.yaml: the ring's pin from a placeholder"; fi
done
has notify.yaml "name: PRIVACY_POLICY_VERSION, value: \"$policy\" }"
has notify.yaml 'memory: 512Mi'
has api.yaml "name: MEAL_PHOTO_PROVIDER, value: \"$meal_provider\" }"
has api.yaml "name: MEAL_PHOTO_MODEL, value: \"$meal_model\" }"
has api.yaml "name: MEAL_PHOTO_MODEL_CALLS, value: \"$meal_calls\" }"
has api.yaml "name: MEAL_PHOTO_MONTHLY_CEILING_USD, value: \"$meal_ceiling\" }"
has api.yaml 'name: MEAL_PHOTO_PRICE_INPUT_USD_PER_MTOK, value: "" }'
has api.yaml 'name: MEAL_PHOTO_PRICE_OUTPUT_USD_PER_MTOK, value: "0.50" }'
for f in ingest scoring notify migrate; do
  if grep -q 'name: MEAL_PHOTO_' "$out/$f.yaml"; then fail "$f.yaml has api's meal-photo env"; fi
done
# The beta gate only where it is read (D238): scoring reads the consent mode alone, notify and migrate neither.
for f in scoring notify migrate; do
  if grep -q 'BETA_GATE' "$out/$f.yaml"; then fail "$f.yaml has BETA_GATE: only api and ingest run the beta gate"; fi
  # The hop count likewise (D240): only the two public services run the edge limit.
  if grep -q 'XFF_TRUSTED_HOPS' "$out/$f.yaml"; then fail "$f.yaml has XFF_TRUSTED_HOPS: only api and ingest run the edge limit"; fi
  # App Attest likewise (D245): only the app's requests to api and ingest carry a token.
  if grep -q 'APP_ATTEST' "$out/$f.yaml"; then fail "$f.yaml has APP_ATTEST: only api and ingest check App Attest"; fi
  # The minimum build likewise (D469): only api and ingest read X-RYFT-App-Build.
  if grep -q 'APP_MIN_BUILD' "$out/$f.yaml"; then fail "$f.yaml has APP_MIN_BUILD_*: only api and ingest hold a minimum build"; fi
  # Direct connections likewise (D257, design §9): scoring, notify and migrate have no connection env.
  if grep -q 'CONNECT_' "$out/$f.yaml"; then fail "$f.yaml has a CONNECT_ variable: only api and ingest serve connections"; fi
  # The smoke identity likewise (D286): only the two services that verify the smoke's token carry it.
  if grep -q 'SMOKE_' "$out/$f.yaml"; then fail "$f.yaml has a SMOKE_ variable: only api and ingest map the smoke token"; fi
done
# D285: api's revision template label survives the render untouched (deploy.yml reads it from the serving revision).
has api.yaml 'ryft-meal-patch: d285'
if grep -q 'ryft-meal-patch' "$out/ingest.yaml" "$out/scoring.yaml" "$out/notify.yaml" "$out/migrate.yaml"; then fail "only api's template carries the meal label (D285)"; fi
# Garmin's cap and the callback base in api only; the fake provider's env in no template (compose only).
has api.yaml "name: CONNECT_GARMIN_USER_CAP, value: \"$gcap\" }"
has api.yaml 'name: CONNECT_CALLBACK_BASE, value: "https://api.ryftlab.de" }'
if grep -q 'CONNECT_GARMIN_USER_CAP\|CONNECT_CALLBACK_BASE' "$out/ingest.yaml"; then fail "ingest.yaml has api's connection env"; fi
# The consent cutoff (D259) in ingest only: api's start and confirm keep requiring the policy in force.
has ingest.yaml "name: CONNECT_GARMIN_PUSH_TYPES, value: \"$push_types\" }"
if grep -q 'CONNECT_GARMIN_PUSH_TYPES' "$out/api.yaml"; then fail "api.yaml has ingest's delivery types"; fi
# D468 step 3: the apply switch in ingest only.
has ingest.yaml "name: CONNECT_GARMIN_APPLY, value: \"$garmin_apply\" }"
if grep -q 'CONNECT_GARMIN_APPLY' "$out/api.yaml" "$out/scoring.yaml" "$out/notify.yaml" "$out/migrate.yaml"; then fail "only ingest reads CONNECT_GARMIN_APPLY"; fi
# D471/D472: the sleep sample switches render off, in ingest only.
for k in CONNECT_GARMIN_SLEEP_RESPIRATION CONNECT_GARMIN_SLEEP_OXYGEN; do
  has ingest.yaml "name: $k, value: \"off\" }"
  if grep -q "$k" "$out/api.yaml" "$out/scoring.yaml" "$out/notify.yaml" "$out/migrate.yaml"; then fail "only ingest reads $k"; fi
done
has ingest.yaml "name: CONNECT_MIN_POLICY_VERSION, value: \"$cutoff\" }"
if grep -q 'CONNECT_MIN_POLICY_VERSION' "$out/api.yaml"; then fail "api.yaml has the consent cutoff: ingest only (D259)"; fi
for f in api ingest scoring notify migrate; do
  if grep -q '^ *- { name: CONNECT_FAKE' "$tpl/$f.yaml"; then fail "$f.yaml sets the fake provider's env (compose only)"; fi
done
has api.yaml "name: APPLE_KEY_ID, value: \"$akey\" }"
has notify.yaml "name: APNS_KEY_ID, value: \"$nkey\" }"

# No environment variable reaches the output: the same render with the placeholders' names set.
IMAGE=x DATABASE_URL=y PUSH_AUDIENCE=z LOG_LEVEL=debug PRIVACY_POLICY_VERSION=1999-01-01 BETA_GATE=off XFF_TRUSTED_HOPS=7 \
  SENTRY_DSN="$sentry_dsn" SENTRY_ENABLED=on SENTRY_DSN_VERSION=9 SENTRY_ENVIRONMENT=local SENTRY_TEST_EVENT=from-shell SENTRY_TRACES_SAMPLE_RATE=1 \
  APP_ATTEST=on APP_ATTEST_EXEMPT_USERS="$(uid 9)" CONNECT_PROVIDERS=fake CONNECT_GARMIN_USER_CAP=9 CONNECT_MIN_POLICY_VERSION=1999-01-01 CONNECT_FAKE=on SMOKE_USER_ID="$(uid 9)" SMOKE_SA_ID=999999999999 render "${R[@]}" --out "$tmp/again" "${D[@]}" >/dev/null 2>&1 || fail "the second render failed"
diff -r "$out" "$tmp/again" >/dev/null || fail "the environment changed the output: $(diff -r "$out" "$tmp/again")"

# D388: the enable flag requires the first privacy policy naming Sentry.
fresh
setcfg PRIVACY_POLICY_VERSION 2026-12-01
render "${R[@]}" --out "$out" "${D[@]}" >/dev/null || fail "Sentry off with the earlier policy failed"
if grep -q SENTRY_DSN "$out/api.yaml"; then fail "api.yaml has a DSN while Sentry is off"; fi
has api.yaml 'name: PRIVACY_POLICY_VERSION, value: "2026-12-01" }'
fresh
setcfg PRIVACY_POLICY_VERSION 2026-12-01
setcfg SENTRY_ENABLED on
bad "Sentry on with the earlier privacy policy" "SENTRY_ENABLED=on requires PRIVACY_POLICY_VERSION=2026-12-08 or later" "${R[@]}" --out "$out" "${D[@]}"
setcfg PRIVACY_POLICY_VERSION 2026-12-01
setcfg SENTRY_ENABLED on
bad "Sentry on with the earlier privacy policy, linted" "SENTRY_ENABLED=on requires PRIVACY_POLICY_VERSION=2026-12-08 or later" "${R[@]}" --lint

# D388: every service pins the configured secret version; the sampling endpoints still render.
for rate in 0 1 1.0; do
  fresh
  setcfg PRIVACY_POLICY_VERSION 2026-12-08
  setcfg SENTRY_ENABLED on
  setcfg SENTRY_DSN_VERSION 7
  setcfg SENTRY_ENVIRONMENT staging-eu2
  setcfg SENTRY_TEST_EVENT on
  setcfg SENTRY_TRACES_SAMPLE_RATE "$rate"
  render "${R[@]}" --out "$out" "${D[@]}" >/dev/null || fail "Sentry on with sample rate $rate failed"
  for svc in api ingest scoring notify; do
    has "$svc.yaml" 'name: SENTRY_DSN, valueFrom: { secretKeyRef: { name: sentry-dsn-server, key: "7" } } }'
    has "$svc.yaml" 'name: SENTRY_ENVIRONMENT, value: "staging-eu2" }'
    has "$svc.yaml" 'name: SENTRY_TEST_EVENT, value: "on" }'
    has "$svc.yaml" "name: SENTRY_TRACES_SAMPLE_RATE, value: \"$rate\" }"
  done
  if grep -q 'SENTRY_' "$out/migrate.yaml"; then fail "migrate.yaml has Sentry settings"; fi
done
fresh
printf 'SENTRY_DSN=%s\n' "$sentry_dsn" >> "$cfg"
bad "a plain DSN in config.env" "SENTRY_DSN is not a key" "${R[@]}" --out "$out" "${D[@]}"
for mode in yes On ""; do
  setcfg SENTRY_ENABLED "$mode"
  bad "invalid Sentry activation mode" "SENTRY_ENABLED" "${R[@]}" --out "$out" "${D[@]}"
done
for mode in off ON 12345678-1234-4321-8765-123456789abc; do
  setcfg SENTRY_TEST_EVENT "$mode"
  rc=0
  o=$(render "${R[@]}" --lint 2>&1) || rc=$?
  [ "$rc" = 1 ] || fail "invalid Sentry test switch was accepted"
  case $o in *"SENTRY_TEST_EVENT does not have the shape on or empty"*) ;; *) fail "missing Sentry test switch diagnostic" ;; esac
  # mktemp can put ON or off in the config path. Check the full diagnostic
  # after removing only the known filename, including any echoed value.
  case ${o//"$cfg"/} in *"$mode"*) fail "Sentry test switch diagnostic echoed its value" ;; esac
done
setcfg SENTRY_TEST_EVENT ""
setcfg SENTRY_ENABLED -
bad "missing Sentry activation flag" "SENTRY_ENABLED is missing" "${R[@]}" --lint
for version in latest 0 -1 01 1.5 ""; do
  setcfg SENTRY_DSN_VERSION "$version"
  bad "invalid Sentry secret version" "SENTRY_DSN_VERSION" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg SENTRY_DSN_VERSION -
bad "missing Sentry secret version" "SENTRY_DSN_VERSION is missing" "${R[@]}" --lint
for environment in Production 1local local_eu ""; do
  setcfg SENTRY_ENVIRONMENT "$environment"
  bad "invalid Sentry environment" "SENTRY_ENVIRONMENT" "${R[@]}" --out "$out" "${D[@]}"
done
for rate in -0.1 1.01 2 NaN 0.1e0 ""; do
  setcfg SENTRY_TRACES_SAMPLE_RATE "$rate"
  bad "invalid Sentry sample rate" "SENTRY_TRACES_SAMPLE_RATE" "${R[@]}" --out "$out" "${D[@]}"
done

# The OTLP pair went with Grafana Cloud (D236): its keys are unknown in config.env, its placeholders
# outside the list.
fresh
printf 'OTLP_ENDPOINT=\n' >> "$cfg"
bad "a retired OTLP key" "OTLP_ENDPOINT is not a key of deploy/run/config.env" "${R[@]}" --out "$out" "${D[@]}"
printf '# ${OTLP_USER}\n' >> "$tpl/ingest.yaml"
bad "a retired OTLP placeholder" "placeholder(s) outside the fixed list: OTLP_USER" "${R[@]}" --out "$out" "${D[@]}"

# FILL_ME_IN: --lint passes and names it, a render fails.
setcfg PUSH_SA_ID FILL_ME_IN
setcfg APNS_KEY_ID FILL_ME_IN
o=$(render "${R[@]}" --lint 2>&1) || fail "--lint fails on FILL_ME_IN: $o"
case $o in *"FILL_ME_IN left (fill before the first deploy): PUSH_SA_ID, APNS_KEY_ID"*) ;; *) fail "--lint does not name what is left: $o" ;; esac
bad "a render with FILL_ME_IN" "PUSH_SA_ID is FILL_ME_IN: set it to \`terraform -chdir=infra/gcp output -raw push_sa_unique_id\`" "${R[@]}" --out "$out" "${D[@]}"
# A key without a hint of its own gets the generic line, which still names the key and where to look.
fresh
setcfg XFF_TRUSTED_HOPS FILL_ME_IN
bad "FILL_ME_IN with no hint of its own" "XFF_TRUSTED_HOPS is FILL_ME_IN: fill it in (a config PR) before a deploy; the comment above the key in deploy/run/config.env says where its value comes from" "${R[@]}" --out "$out" "${D[@]}"
fresh


# config.env: shapes, keys.
setcfg LOG_LEVEL verbose
bad "a wrong shape" "LOG_LEVEL='verbose' does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
setcfg LOG_LEVEL verbose
bad "a wrong shape, linted" "LOG_LEVEL='verbose' does not have the shape" "${R[@]}" --lint
setcfg LOG_LEVEL '"info"'
bad "a quoted value" "does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
setcfg LOG_LEVEL 'info # the default'
bad "an inline comment" "does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
printf 'LOG_LEVEL = info\n' >> "$cfg"
bad "spaces around =" "not KEY=value" "${R[@]}" --out "$out" "${D[@]}"
# BETA_GATE (D238): off, warn or on as committed, never left to the services' default.
for m in off on; do
  setcfg BETA_GATE "$m"
  o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "BETA_GATE=$m does not render: $o"
  has api.yaml "name: BETA_GATE, value: \"$m\" }"
  has ingest.yaml "name: BETA_GATE, value: \"$m\" }"
  rm -rf "$out"
  fresh
done
setcfg BETA_GATE enforce
bad "a gate mode outside off|warn|on" "BETA_GATE='enforce' does not have the shape off, warn or on" "${R[@]}" --out "$out" "${D[@]}"
setcfg BETA_GATE Warn
bad "a gate mode in another case" "BETA_GATE='Warn' does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
setcfg BETA_GATE ''
bad "an empty gate mode" "BETA_GATE is empty" "${R[@]}" --out "$out" "${D[@]}"
setcfg BETA_GATE -
bad "no gate mode" "BETA_GATE is missing" "${R[@]}" --out "$out" "${D[@]}"
# CONNECT_GARMIN_APPLY (D468 step 3): on or off as committed, required.
setcfg CONNECT_GARMIN_APPLY on
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "CONNECT_GARMIN_APPLY=on does not render: $o"
has ingest.yaml 'name: CONNECT_GARMIN_APPLY, value: "on" }'
rm -rf "$out"
fresh
setcfg CONNECT_GARMIN_APPLY yes
bad "an apply switch outside on|off" "CONNECT_GARMIN_APPLY='yes' does not have the shape on or off" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_GARMIN_APPLY ''
bad "an empty apply switch" "CONNECT_GARMIN_APPLY is empty" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_GARMIN_APPLY -
bad "no apply switch" "CONNECT_GARMIN_APPLY is missing" "${R[@]}" --out "$out" "${D[@]}"
# D471/D472: the sleep sample switches, on or off, required, on only with CONNECT_GARMIN_APPLY=on.
for k in CONNECT_GARMIN_SLEEP_RESPIRATION CONNECT_GARMIN_SLEEP_OXYGEN; do
  setcfg CONNECT_GARMIN_APPLY on
  setcfg "$k" on
  bad "$k on without release" "$k=on needs a released series policy" "${R[@]}" --out "$out" "${D[@]}"
  setcfg "$k" on
  bad "$k on while apply is off" "$k=on requires CONNECT_GARMIN_APPLY=on (D471, D472)" "${R[@]}" --out "$out" "${D[@]}"
  setcfg "$k" yes
  bad "$k outside on|off" "$k='yes' does not have the shape on or off" "${R[@]}" --out "$out" "${D[@]}"
  setcfg "$k" ''
  bad "an empty $k" "$k is empty" "${R[@]}" --out "$out" "${D[@]}"
  setcfg "$k" -
  bad "no $k" "$k is missing" "${R[@]}" --out "$out" "${D[@]}"
done
# Simulate a future approval for one signal in a disposable copy. The real release lists remain empty.
mkdir -p "$tmp/release/scripts" "$tmp/release/backend/internal/config"
cp "$HERE/scripts/cloudrun_render.py" "$tmp/release/scripts/"
for signal in respiration oxygen; do
  fresh
  k=CONNECT_GARMIN_SLEEP_RESPIRATION
  other=CONNECT_GARMIN_SLEEP_OXYGEN
  if [ "$signal" = oxygen ]; then k=CONNECT_GARMIN_SLEEP_OXYGEN; other=CONNECT_GARMIN_SLEEP_RESPIRATION; fi
  printf '  %sPolicies = "%s"\n' "$signal" "$policy" > "$tmp/release/backend/internal/config/connect.go"
  setcfg CONNECT_GARMIN_APPLY on
  setcfg CONNECT_MIN_POLICY_VERSION ""
  setcfg CONNECT_GARMIN_USER_CAP 1
  setcfg "$k" on
  future() { "$py" -I "$tmp/release/scripts/cloudrun_render.py" "${R[@]}" --out "$out" "${D[@]}"; }
  o=$(future 2>&1) || fail "approved synthetic $signal: $o"
  has ingest.yaml "name: $k, value: \"on\" }"
  has ingest.yaml "name: $other, value: \"off\" }"
  rm -rf "$out"
  for setting in "$other=on" "CONNECT_GARMIN_USER_CAP=2" "CONNECT_GARMIN_PREVIEW=on" "CONNECT_MIN_POLICY_VERSION=$cutoff" "CONNECT_GARMIN_PUSH_TYPES=hrv"; do
    cp "$cfg" "$cfg.approved"
    setcfg "${setting%%=*}" "${setting#*=}"
    if future >/dev/null 2>&1 || [ -e "$out" ]; then fail "rendered unsafe synthetic release with $setting"; fi
    mv "$cfg.approved" "$cfg"
  done
done
fresh
# The re-delivery (api only): five pins (two URL templates, three limits), each rendered from its config.env
# version; an empty version renders no row naming the setting or its secret, a version the pin at that number in
# api alone, never a plain value. The version numbers are synthetic.
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "the re-delivery unconfigured does not render: $o"
if grep -q 'connect-garmin-backfill\|CONNECT_GARMIN_BACKFILL' "$out"/*.yaml; then fail "an empty version rendered a re-delivery row"; fi
rm -rf "$out"
fresh
n=2
for k in SLEEP_URL HRV_URL MAX_DAYS MAX_AGE_DAYS SPACING; do setcfg "CONNECT_GARMIN_BACKFILL_${k}_VERSION" "$((n += 1))"; done
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "the re-delivery with every version does not render: $o"
n=2
for k in SLEEP_URL HRV_URL MAX_DAYS MAX_AGE_DAYS SPACING; do
  s=$(printf '%s' "$k" | tr 'A-Z_' 'a-z-')
  has api.yaml "- { name: CONNECT_GARMIN_BACKFILL_$k, valueFrom: { secretKeyRef: { name: connect-garmin-backfill-$s, key: \"$((n += 1))\" } } }"
done
if grep -q 'name: CONNECT_GARMIN_BACKFILL_[A-Z_]*, value:' "$out/api.yaml"; then fail "a re-delivery setting rendered as a plain value"; fi
if grep -q 'CONNECT_GARMIN_BACKFILL\|connect-garmin-backfill' "$out/ingest.yaml" "$out/scoring.yaml" "$out/notify.yaml" "$out/migrate.yaml"; then
  fail "only api reads the re-delivery's env"
fi
rm -rf "$out"
fresh
setcfg CONNECT_GARMIN_BACKFILL_SPACING_VERSION 4
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "one version alone does not render: $o"
has api.yaml '- { name: CONNECT_GARMIN_BACKFILL_SPACING, valueFrom: { secretKeyRef: { name: connect-garmin-backfill-spacing, key: "4" } } }'
if grep -q 'connect-garmin-backfill-max-\|connect-garmin-backfill-[a-z]*-url' "$out/api.yaml"; then fail "a pin rendered without its version"; fi
rm -rf "$out"
fresh
for k in SLEEP_URL HRV_URL MAX_DAYS MAX_AGE_DAYS SPACING; do
  for v in 0 07 1.5 x; do
    setcfg "CONNECT_GARMIN_BACKFILL_${k}_VERSION" "$v"
    bad "CONNECT_GARMIN_BACKFILL_${k}_VERSION=$v" "CONNECT_GARMIN_BACKFILL_${k}_VERSION='$v' does not have the shape empty, or a positive" "${R[@]}" --out "$out" "${D[@]}"
  done
  setcfg "CONNECT_GARMIN_BACKFILL_${k}_VERSION" -
  bad "no CONNECT_GARMIN_BACKFILL_${k}_VERSION line" "CONNECT_GARMIN_BACKFILL_${k}_VERSION is missing" "${R[@]}" --lint
done
# The limits' values are no longer config.env keys (they are the owner's, in Secret Manager).
for k in MAX_DAYS MAX_AGE_DAYS SPACING; do
  printf 'CONNECT_GARMIN_BACKFILL_%s=1\n' "$k" >> "$cfg"
  bad "a plain $k in config.env" "CONNECT_GARMIN_BACKFILL_$k is not a key" "${R[@]}" --lint
done
for k in SLEEP_URL HRV_URL MAX_DAYS MAX_AGE_DAYS SPACING; do
  printf '            ${CONNECT_GARMIN_BACKFILL_%s_ENV}\n' "$k" >> "$tpl/notify.yaml"
  bad "the $k slot outside api" "CONNECT_GARMIN_BACKFILL_${k}_ENV} is api's alone" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg BETA_GATE -
bad "no gate mode, linted" "BETA_GATE is missing" "${R[@]}" --lint
# The minimum build (D469): each line required, its value empty or a build (digits and up to three dots,
# 24 characters at most), as committed; check_cloudrun.py holds hard <= soft.
printf -v b24 '%024d' 1
for k in SOFT HARD; do
  for v in '' 7 1.2.3.4 "$b24"; do
    setcfg "APP_MIN_BUILD_$k" "$v"
    o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "APP_MIN_BUILD_$k='$v' does not render: $o"
    has api.yaml "name: APP_MIN_BUILD_$k, value: \"$v\" }"
    has ingest.yaml "name: APP_MIN_BUILD_$k, value: \"$v\" }"
    rm -rf "$out"
    fresh
  done
  for v in 1.2.3.4.5 v1 1..2 .1 1. ' 1' -1 1,2 "1$b24" FILL_ME_IN; do
    setcfg "APP_MIN_BUILD_$k" "$v"
    if [ "$v" = FILL_ME_IN ]; then want="APP_MIN_BUILD_$k is FILL_ME_IN"; else want="APP_MIN_BUILD_$k='$v' does not have the shape empty, or a build"; fi
    bad "a minimum build of '$v'" "$want" "${R[@]}" --out "$out" "${D[@]}"
  done
  setcfg "APP_MIN_BUILD_$k" -
  bad "no APP_MIN_BUILD_$k" "APP_MIN_BUILD_$k is missing" "${R[@]}" --out "$out" "${D[@]}"
  setcfg "APP_MIN_BUILD_$k" -
  bad "no APP_MIN_BUILD_$k, linted" "APP_MIN_BUILD_$k is missing" "${R[@]}" --lint
done
# XFF_TRUSTED_HOPS (D240): 1 to 8 as committed, one digit, never left to the services' default.
for n in 2 8; do
  setcfg XFF_TRUSTED_HOPS "$n"
  o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "XFF_TRUSTED_HOPS=$n does not render: $o"
  has api.yaml "name: XFF_TRUSTED_HOPS, value: \"$n\" }"
  has ingest.yaml "name: XFF_TRUSTED_HOPS, value: \"$n\" }"
  rm -rf "$out"
  fresh
done
for n in 0 9 02 10 -1 ' 1' one; do
  setcfg XFF_TRUSTED_HOPS "$n"
  bad "a hop count of '$n'" "XFF_TRUSTED_HOPS='$n' does not have the shape 1 to 8" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg XFF_TRUSTED_HOPS 9
bad "a hop count of 9, linted" "XFF_TRUSTED_HOPS='9' does not have the shape" "${R[@]}" --lint
setcfg XFF_TRUSTED_HOPS ''
bad "an empty hop count" "XFF_TRUSTED_HOPS is empty" "${R[@]}" --out "$out" "${D[@]}"
setcfg XFF_TRUSTED_HOPS -
bad "no hop count" "XFF_TRUSTED_HOPS is missing" "${R[@]}" --out "$out" "${D[@]}"
setcfg XFF_TRUSTED_HOPS -
bad "no hop count, linted" "XFF_TRUSTED_HOPS is missing" "${R[@]}" --lint
# The smoke identity (D286): SMOKE_USER_ID a lower-case UUID, SMOKE_SA_ID digits; both required, so a
# placeholder fails a render and passes --lint (which names it), and a wrong shape, an empty or a missing
# line fails both. api and ingest carry them; the two ids come from nowhere else.
setcfg SMOKE_USER_ID FILL_ME_IN
setcfg SMOKE_SA_ID FILL_ME_IN
o=$(render "${R[@]}" --lint 2>&1) || fail "--lint fails on the smoke ids' FILL_ME_IN: $o"
case $o in *"FILL_ME_IN left (fill before the first deploy): SMOKE_USER_ID, SMOKE_SA_ID"*) ;; *) fail "--lint does not name the smoke ids: $o" ;; esac
bad "a render with the smoke user left" "SMOKE_USER_ID is FILL_ME_IN: set it to the dedicated smoke account's Supabase UUID, the one bound by scripts/sql/bind_smoke_account.sql" "${R[@]}" --out "$out" "${D[@]}"
setcfg SMOKE_SA_ID FILL_ME_IN
bad "a render with the smoke account's ID left" "SMOKE_SA_ID is FILL_ME_IN: set it to \`terraform -chdir=infra/gcp output -raw smoke_sa_unique_id\`" "${R[@]}" --out "$out" "${D[@]}"
# Each message leads with the file and the key.
setcfg SMOKE_SA_ID FILL_ME_IN
bad "the smoke account's ID left, the message names the file" "config.env: SMOKE_SA_ID is FILL_ME_IN" "${R[@]}" --out "$out" "${D[@]}"
for v in "$(uid 77 | tr a-f A-F)" "${smokeuser//-/}" "${smokeuser}0" "x$smokeuser" "$(uid 77),$(uid 78)" ' '"$smokeuser"; do
  setcfg SMOKE_USER_ID "$v"
  bad "a smoke user of '$v'" "SMOKE_USER_ID='$v' does not have the shape the smoke account's Supabase user id, a lower-case UUID" "${R[@]}" --out "$out" "${D[@]}"
done
for v in 0 123 01234567890123 12345678901x ryft-smoke@ryftlab-prod.iam.gserviceaccount.com '1234567890123456789012345678'; do
  setcfg SMOKE_SA_ID "$v"
  bad "a smoke SA ID of '$v'" "SMOKE_SA_ID='$v' does not have the shape ryft-smoke's unique ID, digits only" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg SMOKE_USER_ID ''
bad "an empty smoke user" "SMOKE_USER_ID is empty" "${R[@]}" --out "$out" "${D[@]}"
setcfg SMOKE_SA_ID ''
bad "an empty smoke SA ID, linted" "SMOKE_SA_ID is empty" "${R[@]}" --lint
setcfg SMOKE_USER_ID -
bad "no smoke user" "SMOKE_USER_ID is missing" "${R[@]}" --out "$out" "${D[@]}"
setcfg SMOKE_SA_ID -
bad "no smoke SA ID, linted" "SMOKE_SA_ID is missing" "${R[@]}" --lint
printf 'SMOKE_USER_ID=%s\n' "$smokeuser" >> "$cfg"
bad "the smoke user twice" "SMOKE_USER_ID is set twice" "${R[@]}" --out "$out" "${D[@]}"
printf 'SMOKE_EMAIL=x\n' >> "$cfg"
bad "a retired smoke key" "SMOKE_EMAIL is not a key of deploy/run/config.env" "${R[@]}" --out "$out" "${D[@]}"
# APP_ATTEST (D245, D247): off, warn or on as committed, like the beta gate.
for m in off on; do
  setcfg APP_ATTEST "$m"
  o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "APP_ATTEST=$m does not render: $o"
  has api.yaml "name: APP_ATTEST, value: \"$m\" }"
  has ingest.yaml "name: APP_ATTEST, value: \"$m\" }"
  rm -rf "$out"
  fresh
done
for m in enforce On WARN 1 ' off'; do
  setcfg APP_ATTEST "$m"
  bad "an App Attest mode of '$m'" "APP_ATTEST='$m' does not have the shape off, warn or on" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg APP_ATTEST ''
bad "an empty App Attest mode" "APP_ATTEST is empty" "${R[@]}" --out "$out" "${D[@]}"
setcfg APP_ATTEST FILL_ME_IN
bad "App Attest's mode left FILL_ME_IN" "APP_ATTEST is FILL_ME_IN: fill it in (a config PR) before a deploy" "${R[@]}" --out "$out" "${D[@]}"
setcfg APP_ATTEST -
bad "no App Attest mode" "APP_ATTEST is missing" "${R[@]}" --out "$out" "${D[@]}"
setcfg APP_ATTEST -
bad "no App Attest mode, linted" "APP_ATTEST is missing" "${R[@]}" --lint
# APP_ATTEST_EXEMPT_USERS: the line is required, its value empty or 1 to 5 lower-case UUIDs, each once.
setcfg APP_ATTEST_EXEMPT_USERS ''
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "an empty exempt list does not render: $o"
has api.yaml 'name: APP_ATTEST_EXEMPT_USERS, value: "" }'
has ingest.yaml 'name: APP_ATTEST_EXEMPT_USERS, value: "" }'
rm -rf "$out"; fresh
five="$(uid 1),$(uid 2),$(uid 3),$(uid 4),$(uid 5)"
setcfg APP_ATTEST_EXEMPT_USERS "$five"
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "five exempt accounts do not render: $o"
has ingest.yaml "name: APP_ATTEST_EXEMPT_USERS, value: \"$five\" }"
rm -rf "$out"; fresh
upper=$(uid 10 | tr a-f A-F)
for v in "$five,$(uid 6)" "$upper" "$(uid 1)," ",$(uid 1)" "$(uid 1), $(uid 2)" "$(uid 1);$(uid 2)" "{$(uid 1)}" \
    "$(uid 1 | tr -d -)" "${five:0:35}" all; do
  setcfg APP_ATTEST_EXEMPT_USERS "$v"
  bad "an exempt list '$v'" "APP_ATTEST_EXEMPT_USERS='$v' does not have the shape empty, or 1 to 5 lower-case UUIDs" \
    "${R[@]}" --out "$out" "${D[@]}"
done
setcfg APP_ATTEST_EXEMPT_USERS "$(uid 3),$(uid 4),$(uid 3)"
bad "an exempt account twice" "APP_ATTEST_EXEMPT_USERS names an account twice" "${R[@]}" --out "$out" "${D[@]}"
setcfg APP_ATTEST_EXEMPT_USERS "$(uid 3),$(uid 3)"
bad "an exempt account twice, linted" "APP_ATTEST_EXEMPT_USERS names an account twice" "${R[@]}" --lint
setcfg APP_ATTEST_EXEMPT_USERS FILL_ME_IN
bad "the exempt list left FILL_ME_IN" "APP_ATTEST_EXEMPT_USERS is FILL_ME_IN: leave it empty or set it" "${R[@]}" --lint
setcfg APP_ATTEST_EXEMPT_USERS -
bad "no exempt line" "APP_ATTEST_EXEMPT_USERS is missing" "${R[@]}" --out "$out" "${D[@]}"
# CONNECT_PROVIDERS (D257): the line required, its value empty (phase 1) or garmin, each once, never fake.
setcfg CONNECT_PROVIDERS ''
o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "no provider does not render: $o"
has api.yaml 'name: CONNECT_PROVIDERS, value: "" }'
has ingest.yaml 'name: CONNECT_PROVIDERS, value: "" }'
rm -rf "$out"; fresh
setcfg CONNECT_PROVIDERS fake
bad "the fake provider" "CONNECT_PROVIDERS names fake: the fake provider is compose only" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_PROVIDERS garmin,fake
bad "the fake provider, linted" "CONNECT_PROVIDERS names fake" "${R[@]}" --lint
setcfg CONNECT_PROVIDERS oura
bad "a provider Cloud Run does not serve" "CONNECT_PROVIDERS names oura: Cloud Run serves only garmin" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_PROVIDERS garmin,garmin
bad "a provider twice" "CONNECT_PROVIDERS names a provider twice" "${R[@]}" --out "$out" "${D[@]}"
for v in Garmin 'garmin, garmin' garmin, ,garmin 'garmin;x' '"garmin"' all-of-them; do
  setcfg CONNECT_PROVIDERS "$v"
  bad "a provider list '$v'" "CONNECT_PROVIDERS='$v' does not have the shape empty, or a comma list of provider ids" \
    "${R[@]}" --out "$out" "${D[@]}"
done
setcfg CONNECT_PROVIDERS FILL_ME_IN
bad "the providers left FILL_ME_IN" "CONNECT_PROVIDERS is FILL_ME_IN: leave it empty or set it" "${R[@]}" --lint
setcfg CONNECT_PROVIDERS -
bad "no providers line" "CONNECT_PROVIDERS is missing" "${R[@]}" --out "$out" "${D[@]}"
# CONNECT_GARMIN_USER_CAP (design §6.1): required, 0 or a whole number without a leading zero.
for c in 0 1 9999999; do
  setcfg CONNECT_GARMIN_USER_CAP "$c"
  o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "CONNECT_GARMIN_USER_CAP=$c does not render: $o"
  has api.yaml "name: CONNECT_GARMIN_USER_CAP, value: \"$c\" }"
  rm -rf "$out"; fresh
done
for c in -1 01 1.5 10000000 ' 5' ten; do
  setcfg CONNECT_GARMIN_USER_CAP "$c"
  bad "a cap of '$c'" "CONNECT_GARMIN_USER_CAP='$c' does not have the shape 0 or a whole number" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg CONNECT_GARMIN_USER_CAP ''
bad "an empty cap" "CONNECT_GARMIN_USER_CAP is empty" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_GARMIN_USER_CAP FILL_ME_IN
bad "the cap left FILL_ME_IN" "CONNECT_GARMIN_USER_CAP is FILL_ME_IN: fill it in (a config PR) before a deploy" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_GARMIN_USER_CAP -
bad "no cap" "CONNECT_GARMIN_USER_CAP is missing" "${R[@]}" --lint
# CONNECT_MIN_POLICY_VERSION (D259): the line required, its value empty or a calendar date not after the policy.
for v in '' "$policy"; do
  setcfg CONNECT_MIN_POLICY_VERSION "$v"
  o=$(render "${R[@]}" --out "$out" "${D[@]}" 2>&1) || fail "a cutoff of '$v' does not render: $o"
  has ingest.yaml "name: CONNECT_MIN_POLICY_VERSION, value: \"$v\" }"
  rm -rf "$out"; fresh
done
setcfg CONNECT_MIN_POLICY_VERSION 2026-10-27
bad "a cutoff after the policy" "CONNECT_MIN_POLICY_VERSION=2026-10-27 is after PRIVACY_POLICY_VERSION=$policy" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_MIN_POLICY_VERSION 2027-01-01
bad "a cutoff after the policy, linted" "is after PRIVACY_POLICY_VERSION" "${R[@]}" --lint
for v in 2026-1-01 20261001 ' 2026-10-01' 2026-10-01T00:00 latest; do
  setcfg CONNECT_MIN_POLICY_VERSION "$v"
  bad "a cutoff '$v'" "CONNECT_MIN_POLICY_VERSION='$v' does not have the shape empty, or a YYYY-MM-DD date" "${R[@]}" --out "$out" "${D[@]}"
done
setcfg CONNECT_MIN_POLICY_VERSION 2026-02-30
bad "a cutoff that is no calendar date" "CONNECT_MIN_POLICY_VERSION=2026-02-30 is not a calendar date" "${R[@]}" --out "$out" "${D[@]}"
setcfg CONNECT_MIN_POLICY_VERSION FILL_ME_IN
bad "the cutoff left FILL_ME_IN" "CONNECT_MIN_POLICY_VERSION is FILL_ME_IN: leave it empty or set it" "${R[@]}" --lint
setcfg CONNECT_MIN_POLICY_VERSION -
bad "no cutoff line" "CONNECT_MIN_POLICY_VERSION is missing" "${R[@]}" --out "$out" "${D[@]}"
setcfg MEAL_PHOTO_MODEL_CALLS recorded
bad "recorded meal-photo calls on Cloud Run" "MEAL_PHOTO_MODEL_CALLS='recorded' does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
setcfg MEAL_PHOTO_MONTHLY_CEILING_USD -1
bad "negative meal-photo ceiling" "MEAL_PHOTO_MONTHLY_CEILING_USD='-1' does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
printf 'CONNECT_FAKE=on\n' >> "$cfg"
bad "the fake's switch in config.env" "CONNECT_FAKE is not a key of deploy/run/config.env" "${R[@]}" --out "$out" "${D[@]}"
printf '# ${CONNECT_FAKE_USER_CAP}\n' >> "$tpl/api.yaml"
bad "a fake placeholder" "placeholder(s) outside the fixed list: CONNECT_FAKE_USER_CAP" "${R[@]}" --out "$out" "${D[@]}"
setcfg PRIVACY_POLICY_VERSION 2026-02-30
bad "no calendar date" "PRIVACY_POLICY_VERSION=2026-02-30 is not a calendar date" "${R[@]}" --out "$out" "${D[@]}"
setcfg GCP_PROJECT_NUMBER "0$pn"
bad "a project number with a leading zero" "GCP_PROJECT_NUMBER=" "${R[@]}" --out "$out" "${D[@]}"
setcfg SUPABASE_POOLER_HOST db.example.com
bad "another database host" "SUPABASE_POOLER_HOST='db.example.com' does not have the shape" "${R[@]}" --out "$out" "${D[@]}"
printf 'PORT=8080\n' >> "$cfg"
bad "an unknown key" "PORT is not a key of deploy/run/config.env" "${R[@]}" --out "$out" "${D[@]}"
printf 'LOG_LEVEL=info\n' >> "$cfg"
bad "a key twice" "LOG_LEVEL is set twice" "${R[@]}" --out "$out" "${D[@]}"
setcfg APNS_KEY_ID -
bad "a missing key" "APNS_KEY_ID is missing" "${R[@]}" --out "$out" "${D[@]}"
setcfg APPLE_KEY_ID ''
bad "an empty required key" "APPLE_KEY_ID is empty" "${R[@]}" --out "$out" "${D[@]}"
bad "no config.env" "cannot read $tmp/nope" --config "$tmp/nope" --templates "$tpl" --out "$out" "${D[@]}"

# Digests: all five, each once, sha256 and 64 lower-case hex.
bad "a missing digest" "no --digest for migrate" "${R[@]}" --out "$out" "${D[@]:0:8}"
bad "a digest twice" "--digest api given twice" "${R[@]}" --out "$out" "${D[@]}" --digest "api=$(dg f)"
bad "an image that is not deployed" "want <api|ingest|scoring|notify|migrate>=sha256:<64 hex>" "${R[@]}" --out "$out" "${D[@]}" --digest "web=$(dg a)"
bad "upper-case hex" "is not sha256:<64 lower-case hex>" "${R[@]}" --out "$out" "${D[@]:2}" --digest "api=$(dg A)"
bad "a short digest" "is not sha256:<64 lower-case hex>" "${R[@]}" --out "$out" "${D[@]:2}" --digest "api=sha256:abc"
bad "a tag for a digest" "is not sha256:<64 lower-case hex>" "${R[@]}" --out "$out" "${D[@]:2}" --digest "api=latest"

# Templates: only the fixed placeholders, no other `$`, migrate without an audience, all five present.
printf '# costs $5 a month\n' >> "$tpl/api.yaml"
bad "a stray \$" "a '\$' that is not a \${NAME} placeholder" "${R[@]}" --out "$out" "${D[@]}"
printf '# $HOME\n' >> "$tpl/notify.yaml"
bad "a stray \$, linted" "a '\$' that is not a \${NAME} placeholder" "${R[@]}" --lint
printf '# ${PORT}\n' >> "$tpl/scoring.yaml"
bad "a placeholder outside the list" "placeholder(s) outside the fixed list: PORT" "${R[@]}" --out "$out" "${D[@]}"
printf '# ${PUSH_AUDIENCE}\n' >> "$tpl/migrate.yaml"
bad "migrate with an audience" "migrate is no push target" "${R[@]}" --out "$out" "${D[@]}"
rm "$tpl/ingest.yaml"
bad "a missing template" "cannot read $tpl/ingest.yaml" "${R[@]}" --out "$out" "${D[@]}"

# Usage: exactly one of --lint and --out, no digest with --lint, no unknown option.
usage
usage "${R[@]}" "${D[@]}"
usage "${R[@]}" --lint --out "$out"
usage "${R[@]}" --lint "${D[@]}"
usage "${R[@]}" --out "$out" "${D[@]}" --force
[ ! -e "$out" ] || fail "a usage error wrote $out"

echo "✓ cloudrun_render_test: the derived values render by digest, BETA_GATE, XFF_TRUSTED_HOPS, APP_ATTEST, APP_ATTEST_EXEMPT_USERS, APP_MIN_BUILD_SOFT and APP_MIN_BUILD_HARD (empty or a build) and CONNECT_PROVIDERS only into api and ingest,CONNECT_GARMIN_USER_CAP and the callback base into api only, CONNECT_MIN_POLICY_VERSION into ingest only (empty or a date not after the policy), no fake provider anywhere, SMOKE_USER_ID (a lower-case UUID) and SMOKE_SA_ID (digits) into api and ingest only, the environment changes nothing, FILL_ME_IN passes --lint and fails a render, and every wrong shape, key, digest, placeholder and \$ fails closed"
