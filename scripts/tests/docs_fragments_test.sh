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

insert_heading() {
  INSERT_HEADING=$1 awk 'NR == 4 { print ""; print ENVIRON["INSERT_HEADING"]; print "" } { print }' docs/DECISIONS.md > "$tmp/amended"
  mv "$tmp/amended" docs/DECISIONS.md
}
# shellcheck disable=SC2016  # Markdown spans shown literally.
for heading in '##  D2 — Extra space' $'##\tD2 — Tab' ' ## D2 — Indent' '### D2 — Level three' $'D2 — Setext\n---' \
  '## **D2** — Bold duplicate (2026-12-08)' '## *D2* — Italic' '## `D2` — Code span' '## [D2](#d2) — Link' \
  '## <b>D2</b> — HTML bold' '## <span id="x">D2</span> — HTML span'; do
  insert_heading "$heading"
  run check; expect 1 'not a canonical decision heading: write ## D<n> — <title> (<yyyy-mm-dd>)'
  has 'docs/DECISIONS.md line 5'
  has 'D2 at'
  has 'a decision number is used once'
  git restore docs/DECISIONS.md
done
insert_heading $'```markdown\n## D2 — Code\n```\n\n~~~~\n## D2 — Code\n~~~\n## D2 — Still code\n~~~~'
run check; expect 0 '3 decisions'
git restore docs/DECISIONS.md
printf '## D2 — Canonical\n\n ###  D002 — Also a heading ###\n## D2_suffix\n' > "$tmp/headings"
run headings "$tmp/headings"; expect 0 "$tmp/headings"$'\t1\t2\t1\tCanonical'
has "$tmp/headings"$'\t3\t2\t0\tAlso a heading'
[ "$(awk 'END { print NR }' "$tmp/out")" = 2 ] || fail 'expected exactly two heading records'
run headings - < "$tmp/headings"; expect 0 $'-\t1\t2\t1\tCanonical'
run headings < "$tmp/headings"; expect 0 $'-\t3\t2\t0\tAlso a heading'
# shellcheck disable=SC2016  # Markdown spans shown literally.
printf '%s\n' \
  '## **D420** — Bold (2026-12-08)' \
  '## D2 — Canonical with `code` and [link](#link) (2026-12-08)' \
  '## ![D2](path(foo)) — Image' \
  '## [D2][ref] — Reference' \
  '## [D2][] — Collapsed reference' \
  '## <D2> — Angle brackets' \
  '## __D2__ — Underscores and \*literal\*' \
  '## ``D2`` — Double backticks' \
  '' '**\D2** — Setext' 'with continuation and [link](#link)' '---' \
  '## <b>D420</b> — HTML (2026-12-08)' \
  '## <https://x.de> D2' \
  '## <!-- hidden -->D2 — <https://x.de> <a@example.invalid> < 3 >' > "$tmp/headings"
run headings "$tmp/headings"; expect 0 "$tmp/headings"$'\t1\t420\t0\tBold (2026-12-08)'
has "$tmp/headings"$'\t2\t2\t1\tCanonical with `code` and [link](#link) (2026-12-08)'
has "$tmp/headings"$'\t3\t2\t0\tImage'
has "$tmp/headings"$'\t4\t2\t0\tReference'
has "$tmp/headings"$'\t5\t2\t0\tCollapsed reference'
hasnt "$tmp/headings"$'\t6\t'
has "$tmp/headings"$'\t7\t2\t0\tUnderscores and *literal*'
has "$tmp/headings"$'\t8\t2\t0\tDouble backticks'
has "$tmp/headings"$'\t10\t2\t0\tSetext with continuation and link'
has "$tmp/headings"$'\t13\t420\t0\tHTML (2026-12-08)'
hasnt "$tmp/headings"$'\t14\t'
has "$tmp/headings"$'\t15\t2\t0\thttps://x.de a@example.invalid < 3 >'

decision 2 >> docs/DECISIONS.md
commit "duplicate in a snapshot"
duplicate=$(git rev-parse HEAD)
git reset -q --hard "$base"
run check; expect 0 '3 decisions'
run check "$duplicate"; expect 1 'D2 at docs/DECISIONS.md'
run check "$base"; expect 0 '3 decisions'
run check "$base^{tree}"; expect 0 '3 decisions'
run check "$before"; expect 0 '2 decisions'
run check missing; expect 2 'not a commit or tree'
ln -s ../DECISIONS.md docs/decisions/D6-link.md
commit "symlink in a snapshot"
symlink=$(git rev-parse HEAD)
run check; expect 1 'docs/decisions/D6-link.md: expected a regular fragment file'
git reset -q --hard "$base"
run check "$symlink"; expect 1 'docs/decisions/D6-link.md: expected a regular fragment file'

mkdir "$tmp/shims"
real_git=$(command -v git)
real_awk=$(command -v awk)
cat > "$tmp/shims/git" <<'EOF'
#!/usr/bin/env bash
if [ "$1" = archive ] && [ "${FAIL_ARCHIVE:-}" = yes ]; then exit 70; fi
if [ "$1" = show ] && [ "$2" = "${FAIL_SHOW:-}" ]; then exit 70; fi
exec "$REAL_GIT" "$@"
EOF
cat > "$tmp/shims/awk" <<'EOF'
#!/usr/bin/env bash
if [ "${FAIL_FOLD:-}" = yes ] && [[ ${2-} == */base-status && ${3-} == */head-status ]]; then
  printf '1\n'
  exit 70
fi
exec "$REAL_AWK" "$@"
EOF
chmod +x "$tmp/shims/git" "$tmp/shims/awk"
PATH="$tmp/shims:$PATH" REAL_GIT=$real_git REAL_AWK=$real_awk FAIL_ARCHIVE=yes run check "$base"
expect 2 'cannot extract the documentation tree with git archive'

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
decision 3 > docs/decisions/D3-main.md
commit "main advanced"
reset_pr() { git checkout -q -B pr "$base"; }
guard() { run guard main HEAD; }
reset_pr
decision 3 > docs/decisions/D3-x.md
fragment Later 2026-12-08 > docs/status/2026-12-08-x.md
commit "add fragments"; guard; expect 0 'guard checked'
run check; expect 0 'status fragments, ok'
tree=$(git merge-tree --write-tree main HEAD)
run check "$tree"; expect 1 'a decision number is used once'
has 'docs/decisions/D3-main.md'
has 'docs/decisions/D3-x.md'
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
has 'D2 was removed from docs/DECISIONS.md'
reset_pr
sed '4,6d' docs/DECISIONS.md > "$tmp/amended"
mv "$tmp/amended" docs/DECISIONS.md
commit "delete a legacy decision"; guard; expect 1 'D2 was removed from docs/DECISIONS.md'
reset_pr
insert_heading '##  D2 — Duplicate with extra space'
commit "insert a duplicate in the middle"; guard; expect 1 'new decisions are files'
reset_pr
insert_heading '## **D2** — Bold duplicate (2026-12-08)'
commit "insert a bolded duplicate in the middle"; guard; expect 1 'new decisions are files'
reset_pr
insert_heading '## <b>D2</b> — HTML bold'
commit "insert an HTML-formatted duplicate in the middle"; guard; expect 1 'new decisions are files'
reset_pr
printf 'New status.\n' >> docs/STATUS.md
commit "edit status"; guard; expect 1 'docs/STATUS.md is not edited any more'
run guard main HEAD 345; expect 1 'docs/STATUS.md is not edited any more'
hasnt 'RFT-213 list'

reset_pr
rm docs/decisions/D5-x.md
commit "delete a decision file"; guard; expect 1 'docs/decisions/D5-x.md was deleted'
hasnt 'notice: fold'
reset_pr
git mv docs/decisions/D5-x.md docs/decisions/D5-new-slug.md
commit "rename a decision file"; guard; expect 0 'guard checked'
hasnt 'notice: fold'
reset_pr
rm docs/status/2026-12-07-x.md
commit "delete a status fragment"; guard; expect 1 'docs/status/2026-12-07-x.md was deleted'
hasnt 'notice: fold'
reset_pr
rm docs/status/2026-12-07-x.md
printf 'Unrelated status.\n' >> docs/STATUS.md
commit "delete a fragment and edit status"; guard; expect 1 'docs/STATUS.md is not edited any more'
has 'docs/status/2026-12-07-x.md was deleted'
hasnt 'notice: fold'
reset_pr
sed 's/^Body\.$/Different body./' docs/decisions/D5-x.md >> docs/DECISIONS.md
rm docs/decisions/D5-x.md
commit "fold a different decision body"; guard; expect 1 'new decisions are files'
has 'docs/decisions/D5-x.md was deleted'
hasnt 'notice: fold'

fold() {
  git show HEAD:docs/decisions/D5-x.md >> docs/DECISIONS.md
  git show HEAD:docs/status/2026-12-07-x.md >> docs/STATUS.md
  rm docs/decisions/D5-x.md docs/status/2026-12-07-x.md
}
reset_pr; fold
commit "fold fragments"; guard; expect 0 'notice: fold'
PATH="$tmp/shims:$PATH" REAL_GIT=$real_git REAL_AWK=$real_awk FAIL_SHOW="$base:docs/decisions/D5-x.md" guard
expect 2 'cannot read docs/decisions/D5-x.md at the merge base'
hasnt 'notice: fold'
PATH="$tmp/shims:$PATH" REAL_GIT=$real_git REAL_AWK=$real_awk FAIL_SHOW="$base:docs/DECISIONS.md" guard
expect 2 'cannot read docs/DECISIONS.md at the merge base'
hasnt 'notice: fold'
PATH="$tmp/shims:$PATH" REAL_GIT=$real_git REAL_AWK=$real_awk FAIL_SHOW="$base:docs/STATUS.md" guard
expect 2 'cannot read docs/STATUS.md at the merge base'
hasnt 'notice: fold'
PATH="$tmp/shims:$PATH" REAL_GIT=$real_git REAL_AWK=$real_awk FAIL_FOLD=yes guard
expect 2 'cannot verify transfers to docs/STATUS.md'
hasnt 'notice: fold'
reset_pr
git show HEAD:docs/decisions/D5-x.md | sed '/^$/d' >> docs/DECISIONS.md
printf '%s' "$(git show HEAD:docs/status/2026-12-07-x.md)" >> docs/STATUS.md
rm docs/decisions/D5-x.md docs/status/2026-12-07-x.md
commit "fold without retaining blank lines or the final newline"; guard; expect 0 'notice: fold'
reset_pr; fold
printf 'Unrelated.\n' > other
commit "fold and change another file"; guard; expect 1 'docs/STATUS.md is not edited any more'
has 'new decisions are files'
reset_pr; fold
decision 3 >> docs/DECISIONS.md
commit "fold with a new decision"; guard; expect 1 'new decisions are files'
hasnt 'notice: fold'
reset_pr; fold
printf 'Extra line.\n' >> docs/STATUS.md
commit "fold and add status text"; guard; expect 1 'docs/STATUS.md is not edited any more'
hasnt 'notice: fold'
reset_pr; fold
sed '/^Old entry\.$/d' docs/STATUS.md > "$tmp/amended"
mv "$tmp/amended" docs/STATUS.md
commit "fold and remove existing status text"; guard; expect 1 'docs/STATUS.md is not edited any more'
hasnt 'notice: fold'
reset_pr; fold
git add -A
git update-index --chmod=+x docs/STATUS.md
git restore --worktree docs/STATUS.md
git commit -qm "fold and change the archive mode"
guard; expect 1 'docs/STATUS.md is not edited any more'
hasnt 'notice: fold'

git checkout -q -B shared-heading-base "$base"
fragment Same 2026-12-07 > docs/status/2026-12-07-x.md
{
  git show "$base:docs/STATUS.md" | sed -n '1,2p'
  fragment Same 2026-12-07 | sed 's/Done\.$/Archived./'
  printf '\n'
  fragment Another 2026-12-06
} > docs/STATUS.md
commit "archive begins with a heading shared by a status fragment"
for placement in prepend middle; do
  git checkout -q -B shared-heading-fold shared-heading-base
  awk -v placement="$placement" '
    (placement == "prepend" && NR == 3) || (placement == "middle" && /^## Another /) {
      while (getline line < "docs/status/2026-12-07-x.md") print line
      print ""
    }
    { print }
  ' docs/STATUS.md > "$tmp/amended"
  mv "$tmp/amended" docs/STATUS.md
  rm docs/status/2026-12-07-x.md
  commit "fold a fragment with a shared heading ($placement)"
  run guard shared-heading-base HEAD; expect 0 'notice: fold'
done

git checkout -q -B repeated-fragment-base "$base"
{
  git show "$base:docs/STATUS.md" | sed -n '1,2p'
  git show "$base:docs/status/2026-12-07-x.md"
  printf '\n## Another entry\n\n1\n'
} > docs/STATUS.md
fragment Latest 2026-12-08 > docs/status/2026-12-08-y.md
commit "archive already contains a copy of the fragment"
git checkout -q -b repeated-fragment-fold
git show HEAD:docs/status/2026-12-08-y.md >> docs/STATUS.md
git show HEAD:docs/status/2026-12-07-x.md | awk '{ printf "%s\r\n", $0 }' >> docs/STATUS.md
rm docs/status/2026-12-07-x.md docs/status/2026-12-08-y.md
commit "fold two fragments, including a second occurrence with CRLF"
run guard repeated-fragment-base HEAD; expect 0 'notice: fold'
sed 's/^1$/01/' docs/STATUS.md > "$tmp/amended"
mv "$tmp/amended" docs/STATUS.md
commit "fold and change a numeric archive line"
run guard repeated-fragment-base HEAD; expect 1 'docs/STATUS.md is not edited any more'
hasnt 'notice: fold'

git checkout -q -B empty-fragment-base "$base"
printf ' \t\r\n' > docs/status/2026-12-07-x.md
commit "base with a blank status fragment"
empty_base=$(git rev-parse HEAD)
rm docs/status/2026-12-07-x.md
commit "delete a blank status fragment"
run guard "$empty_base" HEAD; expect 1 'docs/status/2026-12-07-x.md was deleted'
hasnt 'notice: fold'

git checkout -q -B old-pr "$before"
decision 3 >> docs/DECISIONS.md
commit "old PR appends a decision"
git checkout -q pr
GITHUB_ACTIONS=true run guard main old-pr 345; expect 0 '::warning title=docs fragments::new decisions are files'
has 'this PR is on the RFT-213 list of PRs open on 2026-12-08'
run guard main old-pr 999; expect 1 'new decisions are files'
hasnt 'RFT-213 list'
run guard main old-pr; expect 1 'new decisions are files'
hasnt 'RFT-213 list'
run guard main old-pr '34x'; expect 2 'PR number must contain only digits'
run guard missing HEAD; expect 2 'the base'

git checkout -q -B reverted "$base"
git rm -q scripts/docs_fragments.sh
commit "revert the script"
git checkout -q -B after-revert HEAD
decision 3 >> docs/DECISIONS.md
commit "append after the revert"
mkdir -p scripts
cp "$HERE/scripts/docs_fragments.sh" scripts/
run guard reverted HEAD 345; expect 1 'new decisions are files'
hasnt 'RFT-213 list'

rc=0; bash "$HERE/scripts/docs_fragments.sh" check > "$tmp/out" 2>&1 || rc=$?
expect 0 'status fragments, ok'
echo "✓ docs_fragments_test"
