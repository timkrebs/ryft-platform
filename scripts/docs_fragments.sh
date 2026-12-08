#!/usr/bin/env bash
# RFT-213 puts each new decision and each session's status in its own file.
#   scripts/docs_fragments.sh check               check the working tree's formats and decision numbers
#   scripts/docs_fragments.sh guard <base> <head> check a PR's changes against its merge base
#   scripts/docs_fragments.sh status              print the status fragments, then the legacy log
# The guard warns on branches cut before RFT-213 and allows a docs-only fold of deleted fragments.
# Exit 0: ok. Exit 1: a finding. Exit 2: cannot check. Paths in findings are filtered for Actions.
set -euo pipefail
cd "$(dirname "$0")/.."
export LC_ALL=C
# No dotglob: a hidden file (Finder's .DS_Store, an editor's swap file) is not a fragment.
shopt -s nullglob

prefix() {
  if [ "${GITHUB_ACTIONS:-}" = true ]; then
    printf '::%s title=docs fragments::' "$1"
  else
    printf 'docs_fragments: '
  fi
}
die() { printf '%s%s\n' "$(prefix error)" "$*" >&2; exit 2; }
usage() { die 'usage: scripts/docs_fragments.sh check | guard <base> <head> | status'; }

check() {
  local bad_paths=$1
  shift
  awk -v error="$(prefix error)" -v bad="$bad_paths" '
    function finding(message) { print error message; bad = 1 }
    function safe_path(path) {
      gsub(/[^a-zA-Z0-9._\/#() -]/, "", path)
      return path
    }
    function number_key(n) { sub(/^0+/, "", n); return "D" n }
    function unique(n, place,    key) {
      key = number_key(n)
      if (key in seen)
        finding("D" n " at " place " and " seen[key] ": a decision number is used once; ask the head architect for a new number")
      else
        seen[key] = place
    }
    function real_date(date,    y, m, d, days) {
      y = substr(date, 1, 4) + 0
      m = substr(date, 6, 2) + 0
      d = substr(date, 9, 2) + 0
      if (y < 1 || m < 1 || m > 12 || d < 1) return 0
      if (m == 2) days = 28 + (y % 4 == 0 && (y % 100 != 0 || y % 400 == 0))
      else days = (m == 4 || m == 6 || m == 9 || m == 11) ? 30 : 31
      return d <= days
    }
    function decisions(path, name, legacy,    shown, expected, first, line, rc, row, count, n) {
      shown = safe_path(path)
      if (!legacy) {
        files++
        if (name ~ /^D[0-9]+-[a-z0-9]+(-[a-z0-9]+)*\.md$/) {
          match(name, /^D[0-9]+/)
          expected = substr(name, 2, RLENGTH - 1)
        } else finding(shown ": expected D<n>-<slug>.md")
      }
      while ((rc = (getline line < path)) > 0) {
        if (++row == 1) first = line
        if (match(line, /^## D[0-9]+/)) {
          n = substr(line, 5, RLENGTH - 4)
          unique(n, shown " line " row)
          count++
        }
      }
      if (rc < 0) { print error shown ": cannot read decision file"; exit 2 }
      close(path)
      if (legacy) { legacy_count = count + 0; return }
      if (!count) finding(shown ": no decision heading")
      else if (count > 1) finding(shown ": more than one decision heading")
      # No {n} intervals: older mawk (some ubuntu runners) does not read them.
      if (count && first !~ /^## D[0-9]+ — [^[:space:]].*\(.*[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9].*\)$/)
        finding(shown ": first line must be ## D<n> — <title> (<yyyy-mm-dd>)")
      if (count == 1 && expected != "" && number_key(n) != number_key(expected))
        finding(shown ": heading number D" n " does not match file name D" expected)
    }
    function status(path, name,    shown, date, line, rc, row, i, required, found) {
      fragments++
      shown = safe_path(path)
      date = substr(name, 1, 10)
      if (name !~ /^[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]-[a-z0-9]+(-[a-z0-9]+)*\.md$/) {
        finding(shown ": expected <yyyy-mm-dd>-<slug>.md")
        date = ""
      } else if (!real_date(date)) finding(shown ": expected a real yyyy-mm-dd date")

      split("PR Done Open Deploy", required)
      while ((rc = (getline line < path)) > 0) {
        if (++row == 1 && (line !~ /^## / || !index(line, date)))
          finding(shown ": first line must be a ## heading with the file name date")
        for (i = 1; i <= 4; i++)
          if (index(line, "- **" required[i] ".**") == 1) found[i] = 1
      }
      if (rc < 0) { print error shown ": cannot read status fragment"; exit 2 }
      close(path)
      if (!row) finding(shown ": first line must be a ## heading with the file name date")
      for (i = 1; i <= 4; i++)
        if (!found[i]) finding(shown ": missing - **" required[i] ".**")
    }
    BEGIN {
      decisions("docs/DECISIONS.md", "", 1)
      for (i = 1; i < ARGC; i++) {
        path = ARGV[i]
        name = path
        sub(/^.*\//, "", name)
        if (path ~ /^docs\/decisions\//) decisions(path, name, 0)
        else status(path, name)
      }
      if (bad) exit 1
      printf "docs_fragments: %d decisions (%d in DECISIONS.md, %d files), %d status fragments, ok\n",
        legacy_count + files, legacy_count, files, fragments
    }
  ' "$@"
}

# Read the full path list for a fold. The output contains only flags and decision numbers.
changed_paths() {
  local change path status_changed=0 fold=1 deleted=0 numbers=''
  local decision='^docs/decisions/D([0-9]+)-[a-z0-9]+(-[a-z0-9]+)*\.md$'
  while IFS= read -r -d '' change && IFS= read -r -d '' path; do
    case "$path" in
      docs/STATUS.md) status_changed=1 ;;
      docs/DECISIONS.md) ;;
      docs/decisions/*|docs/status/*)
        if [ "$change" = D ]; then
          deleted=1
          if [[ $path =~ $decision ]]; then numbers="$numbers ${BASH_REMATCH[1]}"; fi
        else
          fold=0
        fi ;;
      *) fold=0 ;;
    esac
  done
  printf '%s %s%s\n' "$status_changed" "$((fold && deleted))" "$numbers"
}

guard() {
  local base head mb lines paths changes status_changed fold deleted appended heading unmatched
  local level=error suffix='' bad=0
  base=$(git rev-parse --verify --quiet --end-of-options "$1^{commit}") || die 'the base is not a commit in this checkout (fetch-depth: 0)'
  head=$(git rev-parse --verify --quiet --end-of-options "$2^{commit}") || die 'the head is not a commit in this checkout (fetch-depth: 0)'
  mb=$(git merge-base "$base" "$head") || die 'no merge base (fetch-depth: 0)'
  if ! git cat-file -e "$mb:scripts/docs_fragments.sh" 2>/dev/null; then
    level=warning
    suffix='; this branch predates RFT-213: move the entries before you next merge main, or this check fails then'
  fi

  paths=$(git diff --no-renames --name-status -z "$mb" "$head" -- | changed_paths) || die 'cannot read changed paths'
  read -r status_changed fold deleted <<< "$paths"
  lines=$(git show "$mb:docs/DECISIONS.md" 2>/dev/null | awk 'END { print NR }') ||
    die 'cannot read docs/DECISIONS.md at the merge base'

  # For a zero-length old range Git gives the line before the insertion. An append is a hunk at the end that
  # adds more lines than it removes (rewording the last line is an amendment). A heading that is removed and
  # added with the same number is a reworded old heading ("amended by D<n>"), not a new decision.
  changes=$(git diff --no-renames --no-ext-diff --no-textconv --no-color --text -U0 "$mb" "$head" -- docs/DECISIONS.md |
    awk -v lines="$lines" -v deleted="$deleted" '
      function key(n) { sub(/^0+/, "", n); return "D" n }
      BEGIN {
        count = split(deleted, numbers)
        for (i = 1; i <= count; i++) folded[key(numbers[i])] = 1
      }
      /^@@ / {
        old_n = split(substr($2, 2), old, ",")
        new_n = split(substr($3, 2), added_range, ",")
        old_count = (old_n > 1) ? old[2] + 0 : 1
        new_count = (new_n > 1) ? added_range[2] + 0 : 1
        old_end = old[1] + 0
        if (old_count > 0) old_end += old_count - 1
        if (old_end >= lines && new_count > old_count) appended = 1
        in_hunk = 1
        next
      }
      in_hunk && /^-## D[0-9]/ { match($0, /^-## D[0-9]+/); removed[key(substr($0, 6, RLENGTH - 5))] = 1; next }
      in_hunk && /^\+## D[0-9]/ { match($0, /^\+## D[0-9]+/); added[key(substr($0, 6, RLENGTH - 5))] = 1 }
      END {
        for (k in added) {
          if (k in removed) continue
          heading = 1
          if (!(k in folded)) unmatched = 1
        }
        print appended + 0, heading + 0, unmatched + 0
      }
    ') || die 'cannot read changes to docs/DECISIONS.md'
  read -r appended heading unmatched <<< "$changes"

  if [ "$fold" = 1 ] && [ "$unmatched" = 0 ]; then
    printf 'docs_fragments: notice: fold of deleted fragments into the legacy logs\n'
  else
    if [ "$status_changed" = 1 ]; then
      # shellcheck disable=SC2016  # Markdown command shown literally.
      printf '%s%s%s\n' "$(prefix "$level")" 'docs/STATUS.md is not edited any more (RFT-213): write docs/status/<yyyy-mm-dd>-<slug>.md instead (form in docs/status/README.md); `make status` prints the view' "$suffix"
      bad=1
    fi
    if [ "$heading" = 1 ] || [ "$appended" = 1 ]; then
      printf '%s%s%s\n' "$(prefix "$level")" 'new decisions are files: docs/decisions/D<n>-<slug>.md with the number from the head architect (docs/decisions/README.md); an in-place amendment of an old entry is fine' "$suffix"
      bad=1
    fi
  fi
  printf 'docs_fragments: guard checked docs/STATUS.md and docs/DECISIONS.md against the merge base\n'
  if [ "$level" = error ]; then return "$bad"; fi
}

status() {
  [ -f docs/STATUS.md ] || die 'docs/STATUS.md is missing'
  # The glob sorts by file name. Visit date groups backwards and each group forwards.
  local files=(docs/status/*.md) start end i date
  for ((end = ${#files[@]} - 1; end >= 0; end = start - 1)); do
    date=${files[end]:12:10}
    start=$end
    while ((start > 0)) && [ "${files[start-1]:12:10}" = "$date" ]; do
      start=$((start - 1))
    done
    for ((i = start; i <= end; i++)); do
      [ "${files[i]}" != docs/status/README.md ] || continue
      awk '{ print } END { print "" }' "${files[i]}"
    done
  done
  awk '
    NR == 1 && /^> New entries are files in \[status\/\]/ { pointer = 1; next }
    NR == 2 && pointer && /^$/ { next }
    { print }
  ' docs/STATUS.md
}

case "${1:-}" in
  check|status) [ "$#" = 1 ] || usage ;;
  guard) [ "$#" = 3 ] || usage ;;
  *) usage ;;
esac
[ "$(git rev-parse --is-inside-work-tree 2>/dev/null)" = true ] || die 'not a git checkout'
[ -f docs/DECISIONS.md ] || die 'docs/DECISIONS.md is missing'

case "$1" in
  check)
    # Keep one argument for bash 3.2 and nounset, even when both directories are empty.
    fragments=(docs/DECISIONS.md)
    bad=0
    for path in docs/decisions/* docs/status/*; do
      case "$path" in docs/decisions/README.md|docs/status/README.md) continue ;; esac
      if [ -f "$path" ] && [ ! -L "$path" ]; then
        fragments+=("$path")
      else
        printf '%s%s: expected a regular fragment file\n' "$(prefix error)" "${path//[^a-zA-Z0-9._\/#() -]/}"
        bad=1
      fi
    done
    check "$bad" "${fragments[@]:1}"
    ;;
  guard) guard "$2" "$3" ;;
  status) status ;;
esac
