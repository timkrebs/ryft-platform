#!/usr/bin/env bash
# shellcheck disable=SC1091,SC2154 # HERE and tmp come from lib.sh.
# RFT-215: exercise the check with Git refs, read-only CLI stubs and the real smoke helper.
set -euo pipefail

# shellcheck source=scripts/tests/lib.sh
source "$(dirname "$0")/lib.sh"
server=
trap 'if [ -n "$server" ]; then kill "$server" 2>/dev/null || true; wait "$server" 2>/dev/null || true; fi; rm -rf "$tmp"' EXIT
fail() { echo "✗ premerge_check_test: $*" >&2; cat "$tmp/out" >&2; exit 1; }
: > "$tmp/out"

export FIXTURE=$tmp
export PREMERGE_REPO=fixture/platform PREMERGE_GCP_PROJECT=fixture-prod PREMERGE_SMOKE_TOKEN=fixture-smoke-bearer
unset PREMERGE_GCP_PROJECT_NUMBER
# The generic names a smoke against another stack leaves in a shell are ignored (review, RFT-215): were they
# read, the probes below would go to a dead port, another project and another token, and fail.
export API_URL=http://127.0.0.1:9 INGEST_URL=http://127.0.0.1:9 GCP_PROJECT=other-project SMOKE_TOKEN=other-token
export SMOKE_USER_ID=00000000-0000-4000-8000-000000000000
export CLOUDSDK_API_ENDPOINT_OVERRIDES_SECRETMANAGER=https://secretmanager.test.invalid/
export CLOUDSDK_CORE_PROJECT=other-project CLOUDSDK_CORE_UNIVERSE_DOMAIN=test.invalid
export CLOUDSDK_AUTH_ACCESS_TOKEN=fixture-other-token
export CLOUDSDK_CONFIG="$tmp/gcloud-config" CLOUDSDK_ACTIVE_CONFIG_NAME=fixture-login
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_ALLOW_PROTOCOL=file
mkdir "$tmp/bin"
export PATH="$tmp/bin:$PATH"

cat > "$tmp/bin/gh" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
echo "$*" >> "$FIXTURE/gh.log"
case "$*" in
  'pr view 8 -R fixture/platform --json number,state,baseRefName,headRefOid,body') cat "$FIXTURE/pr.json" ;;
  'pr list -R fixture/platform --state open --limit 200 --json number,headRefOid,baseRefName')
    advances="$FIXTURE/main-advances"
    if [ -s "$advances" ]; then
      read -r next < "$advances"
      git -C "$FIXTURE/source" push -q origin "$next:refs/heads/main"
      sed '1d' "$advances" > "$advances.next"
      mv "$advances.next" "$advances"
    fi
    cat "$FIXTURE/list.json" ;;
  'variable get RELEASE_MODE -R fixture/platform') cat "$FIXTURE/variable" ;;
  'pr view 7 -R fixture/dependency --json state') cat "$FIXTURE/merged" ;;
  *) exit 99 ;;
esac
STUB
cat > "$tmp/bin/gcloud" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
[[ ${CLOUDSDK_API_ENDPOINT_OVERRIDES_SECRETMANAGER:-} = https://secretmanager.googleapis.com/ &&
   ${CLOUDSDK_CORE_UNIVERSE_DOMAIN:-} = googleapis.com && ${CLOUDSDK_CORE_PROJECT:-} = fixture-prod &&
   ${CLOUDSDK_AUTH_ACCESS_TOKEN+x} != x &&
   ${CLOUDSDK_CONFIG:-} = "$FIXTURE/gcloud-config" && ${CLOUDSDK_ACTIVE_CONFIG_NAME:-} = fixture-login ]] || exit 99
echo "$*" >> "$FIXTURE/gcloud.log"
case "$*" in
  'secrets versions describe '*)
    [[ $# = 7 && $6 = --project=fixture-prod && $7 = '--format=value(name,state)' ]] || exit 99
    file="$FIXTURE/${5#--secret=}.$4.version"
    if [ -f "$file" ]; then cat "$file"; else
      echo 'WARNING: the active account owner@example.com is not the default' >&2
      echo 'ERROR: version missing: 68e9d178-1731-4a05-aa3d-2efe7ef66b5a 123456789012 fixture-smoke-bearer for owner@example.com' >&2
      exit 1
    fi ;;
  'secrets describe new-secret --project=fixture-prod --format=value(name)') cat "$FIXTURE/container" ;;
  *) exit 99 ;;
esac
STUB
chmod +x "$tmp/bin/gh" "$tmp/bin/gcloud"

python3 -I - "$tmp" <<'PY' > "$tmp/server.log" 2>&1 &
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
from pathlib import Path
import sys

root = Path(sys.argv[1])

class API(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/v1/me" or self.headers.get("Authorization") != "Bearer fixture-smoke-bearer":
            self.send_error(401)
            return
        queue = root / "consent-queue"
        entries = queue.read_text().splitlines(keepends=True) if queue.exists() else []
        if entries:
            subject, version = entries[0].split()
            queue.write_text("".join(entries[1:]))
        else:
            subject = "68e9d178-1731-4a05-aa3d-2efe7ef66b5a"
            version = (root / "consent").read_text().strip()
        with (root / "consent-reads").open("a") as calls:
            calls.write("read\n")
        body = {"id": subject,
                "consent": None if version == "withdrawn" else {"policy_version": version},
                "tz": "UTC", "beta_access": True}
        if version == "error":
            body["message"] = "68e9d178-1731-4a05-aa3d-2efe7ef66b5a 123456789012 fixture-smoke-bearer"
        self.send_response(500 if version == "error" else 200)
        self.end_headers()
        self.wfile.write(json.dumps(body).encode())

with HTTPServer(("127.0.0.1", 0), API) as server:
    (root / "port").write_text(str(server.server_port))
    server.serve_forever()
PY
server=$!
for _ in $(seq 1 50); do
  [ ! -s "$tmp/port" ] || break
  kill -0 "$server" 2>/dev/null || break
  sleep 0.1
done
if [ ! -s "$tmp/port" ]; then cat "$tmp/server.log" >&2; fail "loopback API did not start"; fi
PREMERGE_API_URL="http://127.0.0.1:$(cat "$tmp/port")"
export PREMERGE_API_URL PREMERGE_INGEST_URL="$PREMERGE_API_URL"

git init -q --bare -b main "$tmp/origin"
git init -q -b main "$tmp/source"
cd "$tmp/source"
git config user.email test@example.com
git config user.name test
git remote add origin "file://$tmp/origin"
mkdir -p scripts/lib deploy/run infra/gcp backend/internal/db/migrations docs
cp "$HERE/scripts/lib/smoke_auth.py" scripts/lib/
cat > deploy/run/config.env <<'CONFIG'
PRIVACY_POLICY_VERSION=2026-12-01
SENTRY_ENABLED=on
SENTRY_DSN_VERSION=1
CONFIG
echo 'valueFrom: { secretKeyRef: { name: admin-api-key, key: "1" } }' > deploy/run/api.yaml
cat > infra/gcp/secrets.tf <<'TF'
locals {
  secret_accessors = {
    "admin-api-key" = ["ryft-api"]
  }
  retired_secret_accessors = {
    "old-secret" = []
  }
}
TF
touch docs/DECISIONS.md
git add .
git commit -qm 'base before migration and decision'
before_numbers=$(git rev-parse HEAD)
touch backend/internal/db/migrations/0001_x.sql
printf '## D1 — existing\n' > docs/DECISIONS.md
git add .
git commit -qm base
base=$(git rev-parse HEAD)
# Main moves ahead after the shared base. The tested PRs below are cut from that base.
sed 's/2026-12-01/2026-12-08/' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
echo GCP_PROJECT_NUMBER=111111111111 >> deploy/run/config.env
git commit -qam 'main policy'
cp "$HERE/scripts/premerge-check.sh" scripts/
git add scripts/premerge-check.sh
git commit -qm 'trusted premerge entry point'
git push -q origin main
main=$(git rev-parse HEAD)
git clone -q "file://$tmp/origin" "$tmp/clone"

start_pr() { cd "$tmp/source"; git checkout -q --detach "${1:-$base}"; }
publish() {
  git add .
  git commit -q --allow-empty -m "fixture PR #$1"
  git --git-dir="$tmp/origin" update-ref -d "refs/pull/$1/head"
  git push -q origin "HEAD:refs/pull/$1/head"
  git rev-parse HEAD
}
facts() {
  python3 -I - "$tmp" "$head" "$other" "${state:-OPEN}" "${target:-main}" "${listed_head:-$head}" \
    "${listed_target:-${target:-main}}" "${other_listed_head:-$other}" <<'PY'
import json
from pathlib import Path
import sys

directory, head, other, state, target, listed, listed_target, other_listed = sys.argv[1:]
root = Path(directory)
pr = dict(number=8, state=state, baseRefName=target, headRefOid=head, body=(root / "body").read_text())
(root / "pr.json").write_text(json.dumps(pr))
entries = [dict(number=8, baseRefName=listed_target, headRefOid=listed)]
if other:
    entries.append(dict(number=9, baseRefName="main", headRefOid=other_listed))
(root / "list.json").write_text(json.dumps(entries))
PY
}
body() { printf '%s\n' "$@" > "$tmp/body"; }
declared() { body '```premerge' "$@" '```'; }
expect() {
  local expected=$1 line=$2 rc=0
  shift 2
  facts
  (cd "$tmp/clone"; pr=$1 sha=${2-$head} "$sysbash" "$tmp/premerge-launcher.sh") > "$tmp/out" 2>&1 || rc=$?
  [ "$rc" = "$expected" ] || fail "expected exit $expected, got $rc for $line"
  check_line "$line"
  if [ "$rc" != 0 ] && grep -qE 'all [0-9]+ steps done$' "$tmp/out"; then fail 'reported success on failure'; fi
}
check_line() { grep -qF -- "$1" "$tmp/out" || fail "missing output: $1"; }
sysbash=/bin/bash
# Run the runbook's exact launcher with system Bash (3.2 on macOS).
awk '
  $0 == "# premerge-launcher:begin" { begins++; inside = 1; next }
  $0 == "# premerge-launcher:end" { ends++; inside = 0; next }
  inside { print }
  END { if (begins != 1 || ends != 1) exit 1 }
' "$HERE/docs/OPERATIONS.md" > "$tmp/premerge-launcher.sh" || fail 'could not extract the OPERATIONS launcher'
[ -s "$tmp/premerge-launcher.sh" ] || fail 'the OPERATIONS launcher is empty'

other=
declared none
start_pr
sed 's/2026-12-01/2026-12-08/' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
# Neither the PR tree nor the checked-out helper may run.
printf 'raise SystemExit("untrusted PR helper ran")\n' > scripts/lib/smoke_auth.py
head=$(publish 8)
printf 'raise SystemExit("checked-out helper ran")\n' > "$tmp/clone/scripts/lib/smoke_auth.py"
echo 2026-12-01 > "$tmp/consent"
expect 1 '✗ smoke consent 2026-12-08' 8 "$head"
check_line 'consent_smoke_account.sql'
echo 2026-12-08 > "$tmp/consent"
expect 0 'premerge #8: all 5 steps done' 8 "$head"
check_line "premerge #8 $head (api 127.0.0.1:"
check_line 'project fixture-prod)'
echo withdrawn > "$tmp/consent"
expect 1 'the smoke account has no consent for 2026-12-08' 8
echo 2026-12-08 > "$tmp/consent"
# The PR template as it is reads as "none".
cp "$HERE/.github/pull_request_template.md" "$tmp/body"
expect 0 'premerge #8: all 5 steps done' 8 "$head"
declared none

# The PR's version wins when the PR moves it, also when main is elsewhere (main is at 2026-12-08 here).
start_pr
sed 's/2026-12-01/2026-12-17/' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
head=$(publish 8)
expect 1 '✗ smoke consent 2026-12-17' 8
check_line 'consent is for 2026-12-08'
echo 2026-12-17 > "$tmp/consent"
expect 0 '✓ smoke consent 2026-12-17' 8
echo 2026-12-08 > "$tmp/consent"

start_pr
head=$(publish 8)
echo 2026-12-17 > "$tmp/consent"
expect 1 '✗ smoke consent 2026-12-08' 8
check_line 'consent is for 2026-12-17'
echo 2026-12-08 > "$tmp/consent"

start_pr
echo 'valueFrom: { secretKeyRef: { name: admin-api-key, key: "2" } }' > deploy/run/api.yaml
sed 's/SENTRY_DSN_VERSION=1/SENTRY_DSN_VERSION=2/' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
head=$(publish 8)
printf 'projects/111111111111/secrets/admin-api-key/versions/2\tDISABLED\n' > "$tmp/admin-api-key.2.version"
expect 1 'admin-api-key version 2' 8
check_line 'DISABLED'
check_line 'sentry-dsn-server version 2'
check_line 'ERROR: version missing: <account-id> <number> <token> for <email>'
printf 'projects/222222222222/secrets/admin-api-key/versions/2\tENABLED\n' > "$tmp/admin-api-key.2.version"
printf 'projects/111111111111/secrets/sentry-dsn-server/versions/2\tENABLED\n' > "$tmp/sentry-dsn-server.2.version"
expect 1 'admin-api-key version 2: Secret Manager version name has the wrong identity (not the production project' 8
printf 'projects/111111111111/secrets/admin-api-key/versions/2\tENABLED\n' > "$tmp/admin-api-key.2.version"
expect 0 '✓ secret pins: done' 8

start_pr
sed '/^    "admin-api-key"/a\
    "new-secret" = ["ryft-api"]
' infra/gcp/secrets.tf > "$tmp/secrets"
mv "$tmp/secrets" infra/gcp/secrets.tf
head=$(publish 8)
expect 1 '✗ secret containers: not done' 8
check_line 'new-secret'
echo projects/222222222222/secrets/new-secret > "$tmp/container"
expect 1 'new-secret: Secret Manager container name has the wrong identity (not the production project' 8
if grep -qE '111111111111|222222222222' "$tmp/out"; then fail 'unredacted project number'; fi
PREMERGE_GCP_PROJECT_NUMBER=222222222222 expect 0 '✓ secret containers: done' 8
PREMERGE_GCP_PROJECT_NUMBER='' expect 1 'PREMERGE_GCP_PROJECT_NUMBER is invalid' 8
PREMERGE_GCP_PROJECT_NUMBER=0123456789 expect 1 'PREMERGE_GCP_PROJECT_NUMBER is invalid' 8
echo projects/111111111111/secrets/new-secret > "$tmp/container"
expect 0 '✓ secret containers: done' 8

# A container outside the map, as infra/gcp/nutrition.tf has one: a literal secret_id is probed, another is refused.
start_pr
printf 'resource "google_secret_manager_secret" "extra" {\n  secret_id = "new-secret"\n}\n' > infra/gcp/extra.tf
head=$(publish 8)
expect 0 '✓ secret containers: done' 8
printf 'resource "google_secret_manager_secret" "extra" {\n  secret_id = local.name\n}\n' > infra/gcp/extra.tf
head=$(publish 8)
expect 1 '<resource extra>: its secret_id is not a literal string' 8

# A pin in another YAML layout is refused, never skipped.
start_pr
printf 'valueFrom:\n  secretKeyRef: { key: "3", name: admin-api-key }\n' > deploy/run/api.yaml
head=$(publish 8)
expect 1 'a secretKeyRef not written as' 8

# Main has taken 0001 and D1 since this PR's base.
start_pr "$before_numbers"
mkdir -p backend/internal/db/migrations
touch backend/internal/db/migrations/0001_x.sql
printf '## D1 — this PR\n' > docs/DECISIONS.md
head=$(publish 8)
expect 1 '0001 is already on origin/main' 8
check_line 'D1 is already on origin/main'

start_pr
touch backend/internal/db/migrations/0001_duplicate.sql
printf '## D1 — duplicate\n' >> docs/DECISIONS.md
head=$(publish 8)
expect 1 '0001 is already on origin/main' 8
check_line 'D1 is already on origin/main'
check_line '0001 appears more than once'
check_line 'D1 appears more than once'

start_pr
touch backend/internal/db/migrations/0002_other.sql
printf '## D2 — other\n' >> docs/DECISIONS.md
mkdir -p docs/decisions
printf '## D4 — other\n' > docs/decisions/D4-other.md
other=$(publish 9)
start_pr
touch backend/internal/db/migrations/0002_x.sql
printf '## D2 — this PR\n' >> docs/DECISIONS.md
head=$(publish 8)
expect 1 '0002 is held by open PR #9' 8
check_line 'D2 is held by open PR #9'
# Stacked: #9 cut from this PR does not hold this PR's own numbers (D0005 reads as D5).
printf '## D0005 — this PR\n' >> docs/DECISIONS.md
touch backend/internal/db/migrations/0005_x.sql
git rm -q backend/internal/db/migrations/0002_x.sql
sed '/D2 — this PR/d' docs/DECISIONS.md > "$tmp/dec"
mv "$tmp/dec" docs/DECISIONS.md
head=$(publish 8)
saved_other=$other
git checkout -q --detach "$head"
touch backend/internal/db/migrations/0006_y.sql
other=$(publish 9)
expect 0 '✓ migrations: done' 8
check_line '✓ decisions: done'
other=$saved_other
git --git-dir="$tmp/origin" update-ref refs/pull/9/head "$other"

start_pr
touch backend/internal/db/migrations/0003_x.sql
printf '## D1 — edited heading\n## D3 — free\n' > docs/DECISIONS.md
head=$(publish 8)
expect 0 '✓ migrations: done' 8
check_line '✓ decisions: done'
other_listed_head=$base
expect 1 'open PR #9' 8
check_line '✗ migrations: not done'
check_line '✗ decisions: not done'
unset other_listed_head
git push -q origin :refs/pull/9/head
expect 1 'open PR #9' 8
check_line '✗ migrations: not done'
check_line '✗ decisions: not done'
# A PR that adds no number does not depend on the other open PRs being readable.
start_pr
head=$(publish 8)
expect 0 '✓ migrations: done' 8
check_line '✓ decisions: done'
git push -q origin "$other:refs/pull/9/head"

start_pr
mkdir -p docs/decisions
printf '# A decision named by its file\n' > docs/decisions/D4-x.md
head=$(publish 8)
expect 1 'D4 is held by open PR #9' 8
other=
expect 0 '✓ decisions: done' 8

start_pr
head=$(publish 8)
body 'No block'
expect 1 '✗ declared steps: not done' 8
declared '- unknown anything' '  run: do something'
expect 1 'unknown kind' 8
declared '- [ ] confirm manual step' '  run: ask the owner'
expect 1 '✗ confirm manual step: not done' 8
check_line "the PR body's command (not checked by this script): ask the owner"
if grep -qF 'run: ask the owner' "$tmp/out"; then fail "the PR body's command printed as run:"; fi
# A body written with CRLF line endings parses the same.
# shellcheck disable=SC2016 # the backticks are the fence, literal
printf '```premerge\r\n- [x] confirm manual step\r\n  run: ask the owner\r\n```\r\n' > "$tmp/body"
expect 0 '✓ confirm manual step: done' 8
# At most 20 steps, none twice.
steps=()
for i in $(seq 1 21); do steps+=("- [x] confirm step $i" '  run: x'); done
declared "${steps[@]}"
expect 1 '21 steps, at most 20' 8
declared '- secret new-secret' '  run: x' '- secret new-secret' '  run: x'
expect 1 'a step is declared twice' 8
declared '- [x] confirm manual step' '  run: ask the owner'
expect 0 '✓ confirm manual step: done' 8
echo ready > "$tmp/variable"
echo '{"state":"MERGED"}' > "$tmp/merged"
declared '- secret-version admin-api-key 2' '  run: add the version' '' \
  '- repo-variable RELEASE_MODE ready' '  run: set the variable' \
  '- secret new-secret' '  run: create the container' \
  '- merged fixture/dependency#7' '  run: merge it' \
  '- smoke-consent 2026-12-08' '  run: record consent'
expect 0 'premerge #8: all 10 steps done' 8
declared '- repo-variable RELEASE_MODE stale' '  run: set the variable'
expect 1 '✗ repo-variable RELEASE_MODE stale: not done' 8
declared '- confirm missing command'
expect 1 'expected one indented run:' 8
declared '- [x] confirm separated command' '' '  run: ask the owner'
expect 1 'expected one indented run:' 8
declared ''
expect 1 '✗ declared steps: not done' 8
body '```premerge' none '```' '```premerge' none '```'
expect 1 '✗ declared steps: not done' 8

declared none
expect 1 'does not match the pinned head' 8 "$base"
state=CLOSED expect 1 'is CLOSED' 8
target=release expect 1 'base is release' 8
listed_head=$base expect 1 'open PR #8' 8
listed_target=release expect 1 'changed head or base; rerun the check' 8
# View and list agree on the pinned head, but origin serves a different commit for this number-free PR.
pinned=$head
publish 8 > /dev/null
expect 1 'the fetched ref is unavailable or has a different head; rerun the check' 8 "$pinned"
git --git-dir="$tmp/origin" update-ref -d refs/pull/8/head
expect 1 'could not verify open PR #8' 8 "$pinned"
check_line 'rerun the check'
expect 2 'usage:' abc
expect 2 'usage:' 8 ABC
# The launcher always supplies two arguments. Exercise the checker's extra-argument guard directly.
rc=0
(cd "$tmp/clone"; "$sysbash" "$HERE/scripts/premerge-check.sh" 8 "$head" extra) > "$tmp/out" 2>&1 || rc=$?
[ "$rc" = 2 ] || fail "expected exit 2 with an extra argument, got $rc"
check_line 'usage:'

# A tree from before Sentry (#339) has no SENTRY_* settings: no Sentry pin there, not an error. A PR cut from
# such a merge base that turns Sentry on adds the pin.
start_pr "$before_numbers"
sed '/^SENTRY_/d' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
git commit -qam 'a merge base from before Sentry'
pre_sentry=$(git rev-parse HEAD)
head=$(publish 8)
expect 0 '✓ secret pins: none new: done' 8
git checkout -q --detach "$pre_sentry"
printf 'SENTRY_ENABLED=on\nSENTRY_DSN_VERSION=3\n' >> deploy/run/config.env
head=$(publish 8)
printf 'projects/111111111111/secrets/sentry-dsn-server/versions/3\tENABLED\n' > "$tmp/sentry-dsn-server.3.version"
expect 0 '✓ secret pins: done' 8
rm "$tmp/sentry-dsn-server.3.version"
expect 1 'sentry-dsn-server version 3' 8
printf 'SENTRY_ENABLED=maybe\n' > "$tmp/sentry"
sed '/^SENTRY_ENABLED=/d' deploy/run/config.env >> "$tmp/sentry"
mv "$tmp/sentry" deploy/run/config.env
head=$(publish 8)
expect 1 'SENTRY_ENABLED is invalid' 8

start_pr
head=$(publish 8)
declared '- confirm 68e9d178-1731-4a05-aa3d-2efe7ef66b5a 123456789012' \
  '  run: printf "never executed" > ran-pr-text' \
  '- secret-version absent 3' '  run: add it'
echo error > "$tmp/consent"
expect 1 'GET /v1/me returned HTTP 500' 8
check_line 'confirm <account-id> <number>'
check_line 'ERROR: version missing: <account-id> <number> <token> for <email>'
if grep -qE '68e9d178-1731-4a05-aa3d-2efe7ef66b5a|123456789012|fixture-smoke-bearer|owner@example.com|WARNING' "$tmp/out"; then
  fail 'unredacted output'
fi
echo 123456789012 > "$tmp/consent"
expect 1 'consent is for <number>' 8
# A commit SHA is never mangled by the redaction, even with a long run of digits in it.
declared '- [ ] confirm deploy a1234567890123456789012345678901234567bc first' '  run: wait'
expect 1 'confirm deploy a1234567890123456789012345678901234567bc first' 8
check_line "premerge #8 $head"
echo 2026-12-08 > "$tmp/consent"

# Advance main after the initial fetch, just before listing the PRs still open.
declared none
start_pr "$main"
touch backend/internal/db/migrations/0108_merged.sql
printf '## D108 — just merged\n' >> docs/DECISIONS.md
git add .
git commit -qm 'fixture competing PR merged'
just_merged=$(git rev-parse HEAD)
git commit -qm 'fixture harmless advance' --allow-empty
advance_once=$(git rev-parse HEAD)
rotated_smoke_id=00000000-0000-4000-8000-000000000001
printf 'SMOKE_USER_ID=%s\n' "$rotated_smoke_id" >> deploy/run/config.env
git commit -qam 'fixture smoke identity change'
changed_identity=$(git rev-parse HEAD)
sed '/^GCP_PROJECT_NUMBER=/d' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
git commit -qam 'fixture project number removed'
removed_project_number=$(git rev-parse HEAD)
git checkout -q "$advance_once" -- deploy/run/config.env
git commit -qm 'fixture first repeat advance'
advance_first=$(git rev-parse HEAD)
git commit -qm 'fixture second repeat advance' --allow-empty
advance_second=$(git rev-parse HEAD)

start_pr
touch backend/internal/db/migrations/0108_proposed.sql
printf '## D108 — proposed\n' >> docs/DECISIONS.md
head=$(publish 8)
printf '%s\n' "$just_merged" > "$tmp/main-advances"
expect 1 '0108 is already on origin/main' 8
check_line 'D108 is already on origin/main'
check_line 'main moved during the check; rerunning every check against origin/main'

start_pr
head=$(publish 8)
printf '%s\n' "$advance_once" > "$tmp/main-advances"
: > "$tmp/consent-reads"
expect 0 'premerge #8: all 5 steps done' 8
check_line 'main moved during the check; rerunning every check against origin/main'
[ "$(grep -cx read "$tmp/consent-reads")" = 2 ] || fail 'expected two consent reads after a harmless advance'

# Main rotates the smoke identity at the same policy version. The declared and derived checks share each read.
declared '- smoke-consent 2026-12-08' '  run: record consent'
printf '%s\n' "$changed_identity" > "$tmp/main-advances"
printf '%s %s\n' 68e9d178-1731-4a05-aa3d-2efe7ef66b5a 2026-12-08 \
  "$rotated_smoke_id" withdrawn > "$tmp/consent-queue"
: > "$tmp/consent-reads"
expect 1 '✗ smoke consent 2026-12-08' 8
check_line 'main moved during the check; rerunning every check against origin/main'
check_line '✗ smoke-consent 2026-12-08'
check_line 'the smoke account has no consent for 2026-12-08'
[ "$(grep -cx read "$tmp/consent-reads")" = 2 ] || fail 'expected one shared consent read per main snapshot'
echo 2026-12-08 > "$tmp/consent"
: > "$tmp/consent-queue"

# Main loses the project number used to verify a declared secret container.
declared '- secret new-secret' '  run: create the container'
unset PREMERGE_GCP_PROJECT_NUMBER
echo projects/111111111111/secrets/new-secret > "$tmp/container"
printf '%s\n' "$removed_project_number" > "$tmp/main-advances"
expect 1 '✗ secret new-secret' 8
check_line 'main moved during the check; rerunning every check against origin/main'
check_line 'GCP_PROJECT_NUMBER is missing or invalid in deploy/run/config.env'
echo 2026-12-08 > "$tmp/consent"
: > "$tmp/consent-queue"

declared none
printf '%s\n' "$advance_first" "$advance_second" > "$tmp/main-advances"
expect 1 'main moved again during the check; rerun the check' 8
check_line 'main moved during the check; rerunning every check against origin/main'

# Make every real pin new relative to the fixture base and compare the describe requests
# to the pins in the real renderer's output (including the generated Sentry pin).
declared none
start_pr "$advance_second"
rm deploy/run/api.yaml
printf 'name: api\n' > deploy/run/api.yaml
printf 'PRIVACY_POLICY_VERSION=2026-12-08\nSENTRY_ENABLED=off\nSENTRY_DSN_VERSION=1\nGCP_PROJECT_NUMBER=111111111111\n' \
  > deploy/run/config.env
git add deploy/run
git commit -qm 'renderer fixture with no base pins'
git push -q origin HEAD:main
cp "$HERE"/deploy/run/*.yaml "$HERE/deploy/run/config.env" deploy/run/
head=$(publish 8)
digest=sha256:0000000000000000000000000000000000000000000000000000000000000000
python3 -I "$HERE/scripts/cloudrun_render.py" --out "$tmp/rendered" --digest "api=$digest" \
  --digest "ingest=$digest" --digest "notify=$digest" --digest "scoring=$digest" --digest "migrate=$digest"
mv "$tmp/gcloud.log" "$tmp/probes.log"
expect 1 '✗ secret pins: not done' 8
sed -nE 's/.*secretKeyRef: \{ name: ([^,]+), key: "([0-9]+)" \}.*/\1 \2/p' "$tmp"/rendered/*.yaml |
  sort -u > "$tmp/rendered-pins"
sed -nE 's/^secrets versions describe ([0-9]+) --secret=([^ ]+) .*/\2 \1/p' "$tmp/gcloud.log" |
  sort > "$tmp/checked-pins"
diff -u "$tmp/rendered-pins" "$tmp/checked-pins"

start_pr "$(git rev-parse origin/main)"
sed '/^GCP_PROJECT_NUMBER=/d' deploy/run/config.env > "$tmp/config"
mv "$tmp/config" deploy/run/config.env
git commit -qam 'fixture main without a project number'
git push -q origin HEAD:main
declared '- secret new-secret' '  run: create the container' '- secret-version admin-api-key 2' '  run: add the version'
expect 1 'GCP_PROJECT_NUMBER is missing or invalid in deploy/run/config.env' 8
check_line '✗ secret new-secret'
check_line '✗ secret-version admin-api-key 2'

start_pr "$(git rev-parse origin/main)"
git rm -q scripts/lib/smoke_auth.py
git commit -qm 'fixture main without the trusted helper'
git push -q origin HEAD:main
declared none
expect 1 'could not extract the smoke helper and config from origin/main' 8

git rm -q scripts/premerge-check.sh
git commit -qm 'fixture main without the checker'
git push -q origin HEAD:main
expect 2 'checker is missing from origin/main' 8
mkdir -p scripts
: > scripts/premerge-check.sh
git add scripts/premerge-check.sh
git commit -qm 'fixture main with an empty checker'
git push -q origin HEAD:main
expect 2 'checker on origin/main is empty' 8
git -C "$tmp/clone" remote set-url origin "file://$tmp/unreachable"
expect 2 'could not fetch origin main' 8

# The reader never executes PR text, changes the checkout or asks a CLI to write.
cd "$tmp/clone"
[ "$(git rev-parse HEAD)" = "$main" ] || fail 'HEAD changed'
[ "$(git status --porcelain --untracked-files=all)" = ' M scripts/lib/smoke_auth.py' ] || fail 'working tree changed'
grep -qxF 'raise SystemExit("checked-out helper ran")' scripts/lib/smoke_auth.py
if grep -vE '^(secrets describe |secrets versions describe )' "$tmp/probes.log" "$tmp/gcloud.log" ||
   grep -vE '^(pr view |pr list |variable get )' "$tmp/gh.log"; then fail 'unexpected CLI verb'; fi
echo '✓ premerge_check_test: runbook launcher, stale refs, main reruns, production identity and read-only probes'
