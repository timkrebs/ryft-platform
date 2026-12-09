#!/usr/bin/env bash
# shellcheck source-path=SCRIPTDIR
# Exercise the exact site release step with a local artifact and a recording npx.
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
export RUNNER_TEMP="$tmp/runner" GITHUB_WORKSPACE="$tmp/workspace" SITE_PROJECT=ryftlab-site GITHUB_SHA=fixture
site="$RUNNER_TEMP/site"
config=web/science-docs/firebase.docs.json
mkdir -p "$tmp/bin" "$GITHUB_WORKSPACE/web/science-docs" "$site/out/.well-known" "$site/out/science/docs"
cd "$GITHUB_WORKSPACE"
cp "$HERE/web/.firebase-tools-version" web/
v=$(cat web/.firebase-tools-version)
printf '{"hosting":{"public":"out","ignore":["**/*.gz","science/docs/**"]}}\n' > "$site/firebase.json"
touch "$site/out/.well-known/apple-app-site-association"
cat > "$tmp/bin/npx" <<'STUB'
#!/usr/bin/env bash
printf '%s %s\n' "$GOOGLE_APPLICATION_CREDENTIALS" "$*" >> "$RUNNER_TEMP/calls"
STUB
chmod +x "$tmp/bin/npx"
export PATH="$tmp/bin:$PATH"
prefix="$RUNNER_TEMP/gcp-wif.json --yes firebase-tools@$v deploy"
main="$prefix --only hosting --project ryftlab-site --non-interactive --message web fixture"
docs="$prefix --config firebase.docs.json --only hosting --project ryftlab-site --non-interactive --message science docs fixture"
url=https://docs.ryftlab.de/overview

reset_fixture() {
  unset SCIENCE_DOCS_DEPLOY
  rm -f "$site/firebase.docs.json"
  cp "$HERE/$config" "$config"
  echo "$url" > "$site/out/science/docs/overview.html"
  echo /science > "$site/out/science.html"
  echo /science > "$site/out/index.html"
  : > "$RUNNER_TEMP/calls"
}
check() {
  local name=$1 expected=$2 rc=0 output
  output=$(bash -eo pipefail "$tmp/deploy" 2>&1) || rc=$?
  if [[ -z $expected ]]; then
    [[ $rc != 0 && $output == *'::error title=site::'* ]] || { echo "$name: expected a workflow error" >&2; exit 1; }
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
reset_fixture
export SCIENCE_DOCS_DEPLOY=on
echo "$url" > "$site/out/science.html"
check enabled "$docs"$'\n'"$main"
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
reset_fixture
export SCIENCE_DOCS_DEPLOY=on
echo "$url" > "$site/out/science.html"
rm "$site/out/science/docs/overview.html"
check missing-overview ""

for edit in '.hosting.site = "other"' '.hosting.public = "out"' '.hosting.source = "."' \
  '.hosting.frameworksBackend = {}' '.other.nested.predeploy = []' '.hosting.postdeploy = []' \
  '.hosting = [.hosting]'; do
  reset_fixture
  export SCIENCE_DOCS_DEPLOY=on
  echo "$url" > "$site/out/science.html"
  jq "$edit" "$HERE/$config" > "$config"
  check "$edit" ""
done
reset_fixture
printf '{"hosting":{"public":"out","ignore":["**/*.gz"]}}\n' > "$site/firebase.json"
check missing-main-ignore ""
echo "science_docs_deploy_test: passed"
