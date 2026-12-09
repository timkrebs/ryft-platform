#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Exercise the exact site release step with a local artifact and recording stubs for npx and curl.
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
if [[ $(yq --version 2>/dev/null) != *mikefarah* ]]; then
  if [[ -n ${CI:-} ]]; then echo "science_docs_deploy_test: missing yq in CI" >&2; exit 1; fi
  echo "science_docs_deploy_test: SKIPPED, yq (mikefarah v4) is missing"
  exit 0
fi

yq -er '.jobs.site.steps[] | select(.name == "firebase deploy --only hosting (ryftlab-site)") | .run' \
  "$HERE/.github/workflows/deploy.yml" > "$tmp/deploy"
export RUNNER_TEMP="$tmp/runner" GITHUB_WORKSPACE="$tmp/workspace" SITE_PROJECT=ryftlab-site GITHUB_SHA=fixture GITHUB_RUN_ID=123
site="$RUNNER_TEMP/site"
config=web/science-docs/firebase.docs.json
mkdir -p "$tmp/bin" "$GITHUB_WORKSPACE/web/science-docs" "$site/out/.well-known" "$site/out/science/docs"
mkdir -p "$GITHUB_WORKSPACE/scripts/lib"
cd "$GITHUB_WORKSPACE"
cp "$HERE/web/.firebase-tools-version" web/
v=$(cat web/.firebase-tools-version)
cp "$HERE/scripts/lib/docs_probe.sh" scripts/lib/
touch "$site/out/.well-known/apple-app-site-association"
cat > "$tmp/bin/npx" <<'STUB'
#!/usr/bin/env bash
printf '%s %s\n' "$GOOGLE_APPLICATION_CREDENTIALS" "$*" >> "$RUNNER_TEMP/calls"
STUB
cat > "$tmp/bin/curl" <<'STUB'
#!/usr/bin/env bash
set -eu
runner=$(dirname "$0")/../runner
if [[ -n ${GOOGLE_APPLICATION_CREDENTIALS+x} || -n ${ACTIONS_ID_TOKEN_REQUEST_TOKEN+x} || $PWD != "$(cd "$runner/../workspace" && pwd)" ]]; then
  echo "unexpected probe environment" >> "$runner/calls"
  exit 1
fi
case "${!#}" in
  https://docs.ryftlab.de/overview) path=overview; status=200 ;;
  *) [[ ${!#} =~ ^https://docs\.ryftlab\.de/missing-123-[0-9]+$ ]] || exit 1
     path=missing; status=404 ;;
esac
echo "$path" >> "$runner/calls"
policy=$(cat "$runner/policy")
case "$path:$(cat "$runner/mode")" in
  overview:bad-status) status=525 ;;
  missing:bad-status-404) status=200 ;;
  overview:network-error) exit 7 ;;
  missing:duplicate-header) jq -n --arg p "$policy" '{status:404,headers:{"content-security-policy":[$p,$p]}}'; exit ;;
  missing:different-csp) policy="$policy; media-src 'none'" ;;
esac
jq -n --argjson status "$status" --arg p "$policy" '{status:$status,headers:{"content-security-policy":[$p]}}'
STUB
chmod +x "$tmp/bin/"{npx,curl}
export PATH="$tmp/bin:$PATH"
prefix="$RUNNER_TEMP/gcp-wif.json --yes firebase-tools@$v deploy"
main="$prefix --only hosting --project ryftlab-site --non-interactive --message web fixture"
docs="$prefix --config firebase.docs.json --only hosting --project ryftlab-site --non-interactive --message science docs fixture"
url=https://docs.ryftlab.de/overview

ok="$docs"$'\n'overview$'\n'missing$'\n'"$main"
export ACTIONS_ID_TOKEN_REQUEST_TOKEN=fixture-token
reset_fixture() {
  unset SCIENCE_DOCS_DEPLOY
  printf '{"hosting":{"public":"out","ignore":["**/*.gz","science/docs/**"]}}\n' > "$site/firebase.json"
  rm -f "$site/firebase.docs.json"
  cp "$HERE/$config" "$config"
  jq -r '.hosting.headers[0].headers[0].value' "$config" > "$RUNNER_TEMP/policy"
  echo ok > "$RUNNER_TEMP/mode"
  echo "$url" > "$site/out/science/docs/overview.html"
  echo /science > "$site/out/science.html"
  echo /science > "$site/out/index.html"
  : > "$RUNNER_TEMP/calls"
}
enabled_fixture() {
  reset_fixture
  export SCIENCE_DOCS_DEPLOY=on
  echo "$url" > "$site/out/science.html"
}
check() {
  local name=$1 expected=$2 result=${3:-success} rc=0 output
  output=$(bash -eo pipefail "$tmp/deploy" 2>&1) || rc=$?
  if [[ -z $expected || $result == failure ]]; then
    [[ $rc != 0 && $output == *'::error title=site::'* ]] || { echo "$name: expected a workflow error" >&2; exit 1; }
    if [[ $result == failure && $output != "::error title=site::expected HTTP "*" and the required docs policy" ]]; then
      echo "$name: expected only the public probe error" >&2; exit 1
    fi
  elif [[ $rc != 0 ]]; then
    echo "$name: unexpected failure: $output" >&2; exit 1
  fi
  [[ $(cat "$RUNNER_TEMP/calls") == "$expected" ]] || { echo "$name: unexpected deploy calls" >&2; exit 1; }
}

for flag in unset off ON; do
  reset_fixture
  if [[ $flag != unset ]]; then export SCIENCE_DOCS_DEPLOY=$flag; fi
  check "$flag" "$main"
done
enabled_fixture
check enabled "$ok"
for mode in bad-status network-error bad-status-404 duplicate-header different-csp; do
  enabled_fixture
  echo "$mode" > "$RUNNER_TEMP/mode"
  expected="$docs"$'\n'overview
  case $mode in bad-status-404|duplicate-header|different-csp) expected+=$'\n'missing ;; esac
  check "$mode" "$expected" failure
done

# Even a perfectly delivered config must keep all required directives restrictive.
for weak in missing relaxed duplicate relaxed-img relaxed-style relaxed-connect missing-img; do
  case $weak in
    missing) edit="sub(\"; frame-ancestors 'none'\"; \"\")" ;;
    relaxed) edit="sub(\"script-src 'none'\"; \"script-src 'self'\")" ;;
    duplicate) edit=". + \"; SCRIPT-SRC 'none'\"" ;;
    relaxed-img) edit="sub(\"img-src 'self'\"; \"img-src *\")" ;;
    relaxed-style) edit="sub(\"style-src 'self'\"; \"style-src 'self' 'unsafe-inline'\")" ;;
    relaxed-connect) edit="sub(\"connect-src 'none'\"; \"connect-src https:\")" ;;
    missing-img) edit="sub(\"; img-src 'self'\"; \"\")" ;;
  esac
  enabled_fixture
  original_policy=$(cat "$RUNNER_TEMP/policy")
  jq ".hosting.headers[0].headers[0].value |= ($edit)" "$HERE/$config" > "$config"
  jq -r '.hosting.headers[0].headers[0].value' "$config" > "$RUNNER_TEMP/policy"
  [[ $(cat "$RUNNER_TEMP/policy") != "$original_policy" ]] || { echo "$weak: policy edit had no effect" >&2; exit 1; }
  check "$weak policy" "$docs"$'\n'overview failure
done

for flag in off on; do
  for edit in '.hosting.site = "ryftlab-docs"' '.hosting.site = "other"' '.hosting.target = "main"' \
    '.hosting.site = "ryftlab-site"'; do
    reset_fixture
    export SCIENCE_DOCS_DEPLOY=$flag
    jq "$edit" "$site/firebase.json" > "$tmp/main.json"
    mv "$tmp/main.json" "$site/firebase.json"
    expected=
    if [[ $flag == on ]]; then echo "$url" > "$site/out/science.html"; fi
    if [[ $edit == '.hosting.site = "ryftlab-site"' ]]; then
      expected=$main
      if [[ $flag == on ]]; then expected=$ok; fi
    fi
    check "$flag $edit" "$expected"
  done
done
reset_fixture
export SCIENCE_DOCS_DEPLOY=on
check stale-off ""
reset_fixture
echo "$url" > "$site/out/index.html"
check stale-on ""
reset_fixture
mkdir -p "$site/out/assets/docs"
printf '\0%s' "$url" > "$site/out/assets/docs/.cached"
check stale-nested-asset ""
rm "$site/out/assets/docs/.cached"
enabled_fixture
rm "$site/out/science/docs/overview.html"
check missing-overview ""

for edit in '.hosting.site = "other"' '.hosting.public = "out"' '.hosting.source = "."' \
  '.hosting.target = "docs"' '.hosting.frameworksBackend = {}' '.other.nested.predeploy = []' '.hosting.postdeploy = []' \
  '.hosting = [.hosting]'; do
  enabled_fixture
  jq "$edit" "$HERE/$config" > "$config"
  check "$edit" ""
done
reset_fixture
printf '{"hosting":{"public":"out","ignore":["**/*.gz"]}}\n' > "$site/firebase.json"
check missing-main-ignore ""
echo "science_docs_deploy_test: passed"
