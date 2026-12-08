#!/usr/bin/env bash
# Check fragment formats, merge-base guards and the combined status view in a throwaway repository.
set -euo pipefail
HERE=$(cd "$(dirname "$0")/../.." && pwd)
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
unset GITHUB_ACTIONS
fail() { echo "✗ docs_fragments_test: $*" >&2; exit 1; }

mkdir -p "$tmp/repo"
cd "$tmp/repo"
git init -q -b main
git config user.email test@example.com
git config user.name test
git config core.hooksPath /dev/null
mkdir -p docs/decisions docs/status scripts

decision() { printf '## D%s — A decision (2026-12-08)\n\nBody.\n' "$1"; }
fragment() {
  printf '## %s (%s)\n\n- **PR.** docs/example\n- **Done.** Done.\n- **Open.** Nothing.\n- **Deploy.** Nothing.\n' "$1" "$2"
}
commit() { git add -A && git commit -qm "$1"; }
run() { rc=0; bash scripts/docs_fragments.sh "$@" > "$tmp/out" 2>&1 || rc=$?; }
has() { grep -Fq -- "$1" "$tmp/out" || fail "missing '$1' in: $(cat "$tmp/out")"; }
hasnt() { ! grep -Fq -- "$1" "$tmp/out" || fail "unexpected '$1' in: $(cat "$tmp/out")"; }
expect() {
  [ "$rc" = "$1" ] || fail "expected exit $1, got $rc: $(cat "$tmp/out")"
  has "$2"
}

decision 1 > docs/DECISIONS.md
decision 2 >> docs/DECISIONS.md
printf '# Legacy status\n\nOld entry.\n' > docs/STATUS.md
commit "before RFT-213"
before=$(git rev-parse HEAD)

cp "$HERE/scripts/docs_fragments.sh" scripts/
run check; expect 0 '2 decisions (2 in DECISIONS.md, 0 files), 0 status fragments, ok'
run status; expect 0 '# Legacy status'
printf '# Decisions README\n' > docs/decisions/README.md
printf '# Status README\n' > docs/status/README.md
decision 5 > docs/decisions/D5-x.md
fragment Earlier 2026-12-07 > docs/status/2026-12-07-x.md
{
  # shellcheck disable=SC2016  # Markdown command shown literally.
  printf '> New entries are files in [status/](status/) (`<yyyy-mm-dd>-<slug>.md`, RFT-213); `make status` prints them newest first, then this file.\n\n'
  git show "$before:docs/STATUS.md"
} > docs/STATUS.md
commit "RFT-213 base"
base=$(git rev-parse HEAD)

run check; expect 0 '3 decisions (2 in DECISIONS.md, 1 files), 1 status fragments, ok'
decision 5 > docs/decisions/D5-y.md
run check; expect 1 'a decision number is used once; ask the head architect for a new number'
has 'docs/decisions/D5-x.md'
has 'docs/decisions/D5-y.md'
rm docs/decisions/D5-y.md
decision 1 > docs/decisions/D1-x.md
run check; expect 1 'a decision number is used once; ask the head architect for a new number'
has 'docs/DECISIONS.md line 1'
has 'docs/decisions/D1-x.md'
rm docs/decisions/D1-x.md
decision 1 >> docs/DECISIONS.md
run check; expect 1 'a decision number is used once; ask the head architect for a new number'
has 'docs/DECISIONS.md line 1'
has 'docs/DECISIONS.md line 7'
git restore docs/DECISIONS.md

bad_name=$'docs/decisions/Bad::name\n::error::extra.md'
decision 3 > "$bad_name"
GITHUB_ACTIONS=true run check; expect 1 '::error title=docs fragments::'
has 'expected D<n>-<slug>.md'
hasnt '::error::extra'
rm "$bad_name"
decision 4 > docs/decisions/D3-x.md
run check; expect 1 'heading number D4 does not match file name D3'
decision 3 >> docs/decisions/D3-x.md
run check; expect 1 'more than one decision heading'
printf 'No heading here.\n' > docs/decisions/D3-x.md
run check; expect 1 'no decision heading'
rm docs/decisions/D3-x.md

fragment Bad 2026-12-07 > docs/status/bad.md
run check; expect 1 'expected <yyyy-mm-dd>-<slug>.md'
rm docs/status/bad.md
fragment Bad 2026-02-29 > docs/status/2026-02-29-x.md
run check; expect 1 'expected a real yyyy-mm-dd date'
rm docs/status/2026-02-29-x.md
fragment Later 2026-12-08 | sed '/Deploy/d' > docs/status/2026-12-08-x.md
run check; expect 1 'missing - **Deploy.**'
decision 4 > docs/decisions/D3-x.md
run check; expect 1 'missing - **Deploy.**'
has 'heading number D4 does not match file name D3'
rm docs/decisions/D3-x.md

fragment Later 2026-12-08 > docs/status/2026-12-08-x.md
fragment 'Later first' 2026-12-08 > docs/status/2026-12-08-a.md
run status; expect 0 '# Legacy status'
hasnt 'New entries are files'
headings=$(grep '^#' "$tmp/out")
[ "$headings" = '## Later first (2026-12-08)
## Later (2026-12-08)
## Earlier (2026-12-07)
# Legacy status' ] || fail "status order: $headings"
rm docs/status/2026-12-08-a.md docs/status/2026-12-08-x.md

# Give main a legacy status edit so comparing directly against its tip would flag a clean PR.
printf 'Main advanced.\n' >> docs/STATUS.md
commit "main advanced"
reset_pr() { git checkout -q -B pr "$base"; }
guard() { run guard main HEAD; }
reset_pr
decision 3 > docs/decisions/D3-x.md
fragment Later 2026-12-08 > docs/status/2026-12-08-x.md
commit "add fragments"; guard; expect 0 'guard checked'
reset_pr
decision 3 >> docs/DECISIONS.md
commit "append a decision"; guard; expect 1 'new decisions are files'
reset_pr
{ decision 3; git show HEAD:docs/DECISIONS.md; } > docs/DECISIONS.md
commit "insert a decision at the top"; guard; expect 1 'new decisions are files'
reset_pr
printf '\nTrailing text.\n' >> docs/DECISIONS.md
commit "append without a heading"; guard; expect 1 'new decisions are files'
reset_pr
awk 'NR == 3 { $0 = "Amended body." } { print }' docs/DECISIONS.md > "$tmp/amended"
mv "$tmp/amended" docs/DECISIONS.md
commit "amend an old entry"; guard; expect 0 'guard checked'
reset_pr
awk 'NR == 6 { $0 = "Amended last body." } { print }' docs/DECISIONS.md > "$tmp/amended"
mv "$tmp/amended" docs/DECISIONS.md
commit "amend the last line"; guard; expect 0 'guard checked'
hasnt 'new decisions are files'
reset_pr
awk 'NR == 4 { $0 = "## D2 — A decision, amended by D3 (2026-12-08)" } { print }' docs/DECISIONS.md > "$tmp/amended"
mv "$tmp/amended" docs/DECISIONS.md
commit "reword an old heading"; guard; expect 0 'guard checked'
hasnt 'new decisions are files'
reset_pr
awk 'NR == 4 { $0 = "## D7 — A decision (2026-12-08)" } { print }' docs/DECISIONS.md > "$tmp/amended"
mv "$tmp/amended" docs/DECISIONS.md
commit "renumber an old heading"; guard; expect 1 'new decisions are files'
reset_pr
printf 'New status.\n' >> docs/STATUS.md
commit "edit status"; guard; expect 1 'docs/STATUS.md is not edited any more'

fold() {
  decision "$1" >> docs/DECISIONS.md
  rm docs/decisions/D5-x.md docs/status/2026-12-07-x.md
  printf 'Folded status.\n' >> docs/STATUS.md
}
reset_pr; fold 5
commit "fold fragments"; guard; expect 0 'notice: fold'
reset_pr; fold 5
printf 'Unrelated.\n' > other
commit "fold and change another file"; guard; expect 1 'docs/STATUS.md is not edited any more'
has 'new decisions are files'
reset_pr; fold 3
commit "fold with a new decision"; guard; expect 1 'new decisions are files'

git checkout -q -B old-pr "$before"
decision 3 >> docs/DECISIONS.md
commit "old PR appends a decision"
git checkout -q pr
GITHUB_ACTIONS=true run guard main old-pr; expect 0 '::warning title=docs fragments::new decisions are files'
has 'this branch predates RFT-213: move the entries before you next merge main, or this check fails then'
run guard missing HEAD; expect 2 'the base'

rc=0; bash "$HERE/scripts/docs_fragments.sh" check > "$tmp/out" 2>&1 || rc=$?
expect 0 'status fragments, ok'
echo "✓ docs_fragments_test"
