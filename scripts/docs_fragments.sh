#!/usr/bin/env bash
# RFT-213 puts each new decision and each session's status in its own file.
#   scripts/docs_fragments.sh check [<commit>]              check formats and numbers in the working tree or a tree
#   scripts/docs_fragments.sh headings [<file>...]          print decision headings as TSV; - or no file reads stdin
#   scripts/docs_fragments.sh guard <base> <head> [<pr-number>]  check a PR against its merge base
#   scripts/docs_fragments.sh status                        print status fragments, then the legacy log
# Exit 0: ok. Exit 1: a finding. Exit 2: cannot check. Paths in findings are filtered for Actions.
set -euo pipefail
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
usage() { die 'usage: scripts/docs_fragments.sh check [<commit>] | headings [<file>...] | guard <base> <head> [<pr-number>] | status'; }

# Both callers use the same Markdown scan. A setext heading is reported at its first text line.
heading_parser='
  function number(n) {
    sub(/^0+/, "", n)
    return n == "" ? "0" : n
  }
  function run_width(text, start, marker,    width) {
    width = 1
    while (substr(text, start + width, 1) == marker) width++
    return width
  }
  function closing_backticks(text, start, width,    tail) {
    tail = substr(text, start)
    while (match(tail, /`+/)) {
      if (RLENGTH == width) return start + RSTART - 1
      start += RSTART + RLENGTH - 1
      tail = substr(text, start)
    }
    return 0
  }
  function closing_delimiter(text, start, open, close_char,    depth, i, c, width, end) {
    depth = 1
    for (i = start + 1; i <= length(text); i++) {
      c = substr(text, i, 1)
      if (c == "\\") i++
      else if (c == "`" && open == "[") {
        width = run_width(text, i, c)
        end = closing_backticks(text, i + width, width)
        i = (end ? end : i) + width - 1
      } else if (c == open) depth++
      else if (c == close_char && --depth == 0) return i
    }
    return 0
  }
  function inline_text(text,    out, i, c, width, end, angle, label, label_end, dest) {
    for (i = 1; i <= length(text); i++) {
      c = substr(text, i, 1)
      if (c == "\\" && i < length(text)) {
        out = out substr(text, ++i, 1)
      } else if (c == "`") {
        width = run_width(text, i, c)
        end = closing_backticks(text, i + width, width)
        if (end) out = out substr(text, i + width, end - i - width)
        else out = out substr(text, i, width)
        i = (end ? end : i) + width - 1
      } else if (c == "*" || c == "_") {
        width = run_width(text, i, c)
        if (c == "_" && i > 1 && substr(text, i - 1, 1) ~ /[A-Za-z0-9]/ &&
            substr(text, i + width, 1) ~ /[A-Za-z0-9]/)
          out = out substr(text, i, width)
        i += width - 1
      } else if (c == "<" && (end = index(substr(text, i + 1), ">"))) {
        angle = substr(text, i + 1, end - 1)
        if (angle ~ /[:@]/ && angle !~ /[[:space:]]/) {
          out = out angle
          i += end
        } else if (angle ~ /^[A-Za-z\/!?]/) i += end
        else out = out c
      } else if (c == "[" || (c == "!" && substr(text, i + 1, 1) == "[")) {
        label = i + (c == "!")
        label_end = closing_delimiter(text, label, "[", "]")
        dest = label_end ? substr(text, label_end + 1, 1) : ""
        if (dest == "(") end = closing_delimiter(text, label_end + 1, "(", ")")
        else if (dest == "[") end = closing_delimiter(text, label_end + 1, "[", "]")
        else end = 0
        if (end) {
          out = out inline_text(substr(text, label + 1, label_end - label - 1))
          i = end
        } else out = out c
      } else out = out c
    }
    return out
  }
  function visible_text(text) {
    text = inline_text(text)
    sub(/^[[:space:]]+/, "", text)
    sub(/[[:space:]]+$/, "", text)
    return text
  }
  function decision_digits(text) {
    if (!match(text, /^D[0-9]+/) || substr(text, RLENGTH + 1, 1) ~ /[A-Za-z0-9_]/) return ""
    return substr(text, 2, RLENGTH - 1)
  }
  function heading(text, raw, row,    visible, digits, rest, source_prefix, source_title) {
    visible = visible_text(text)
    digits = decision_digits(visible)
    if (digits == "") return 0
    rest = substr(visible, length(digits) + 2)
    sub(/^[ \t]*(—|–|-|:)?[ \t]*/, "", rest)
    sub(/[ \t]+$/, "", rest)
    heading_number = number(digits)
    heading_title = rest
    heading_line = row
    source_prefix = "D" heading_number " — "
    source_title = substr(text, length(source_prefix) + 1)
    heading_canonical = (source_title ~ /^[^[:space:]]/ && source_title ~ /[^[:space:]]$/ &&
                         raw == "## " source_prefix source_title)
    if (heading_canonical) heading_title = source_title
    return 1
  }
  function reset_headings() {
    fence_length = 0
    paragraph_line = 0
  }
  function parse_heading(raw, row,    text, marker, width, tail, has_heading) {
    text = raw
    sub(/\r$/, "", text)
    sub(/^ ? ? ?/, "", text)
    if (match(text, /^(```+|~~~+)/)) {
      marker = substr(text, 1, 1)
      width = RLENGTH
      tail = substr(text, width + 1)
      if (fence_length) {
        if (marker == fence_marker && width >= fence_length && tail ~ /^[ \t]*$/)
          fence_length = 0
        return 0
      }
      if (marker == "~" || tail !~ /`/) {
        fence_marker = marker
        fence_length = width
        paragraph_line = 0
        return 0
      }
    }
    if (fence_length) return 0
    if (match(text, /^#+/)) {
      width = RLENGTH
      tail = substr(text, width + 1)
      if (width <= 6 && tail ~ /^([ \t]|$)/) {
        paragraph_line = 0
        sub(/^[ \t]+/, "", tail)
        sub(/[ \t]+#+[ \t]*$/, "", tail)
        return heading(tail, raw, row)
      }
    }
    if (paragraph_line && text ~ /^(=+|-+)[ \t]*$/) {
      has_heading = heading(paragraph, "", paragraph_line)
      paragraph_line = 0
      return has_heading
    }
    if (text ~ /^[ \t]*$/ || text ~ /^(>|[-+*]([ \t]|$)|[0-9]+[.)]([ \t]|$))/ ||
        text ~ /^(-[ \t]*-[ \t]*[- \t]*-|_[ \t]*_[ \t]*[_ \t]*_|\*[ \t]*\*[ \t]*[* \t]*\*)[ \t]*$/) {
      paragraph_line = 0
      return 0
    }
    if (!paragraph_line && text !~ /^[ \t]/) {
      paragraph = text
      paragraph_line = row
    } else if (paragraph_line && decision_digits(visible_text(paragraph)) != "") {
      sub(/^[ \t]+/, "", text)
      paragraph = paragraph " " text
    }
    return 0
  }
'

read_headings() {
  awk "$heading_parser"'
    BEGIN { path = ENVIRON["HEADING_PATH"]; gsub(/[\t\r\n]/, " ", path) }
    parse_heading($0, NR) {
      gsub(/\t/, " ", heading_title)
      printf "%s\t%d\t%s\t%d\t%s\n", path, heading_line, heading_number, heading_canonical, heading_title
    }
  '
}

headings() {
  local path
  if [ "$#" = 0 ]; then set -- -; fi
  for path; do
    if [ "$path" = - ]; then
      HEADING_PATH=- read_headings || die 'cannot read headings from stdin'
    elif [ ! -f "$path" ] || ! { HEADING_PATH=$path read_headings < "$path"; } 2>/dev/null; then
      die "cannot read headings from ${path//[^a-zA-Z0-9._\/#() -]/}"
    fi
  done
}

check_fragments() {
  local bad_paths=$1
  shift
  local rc=0
  awk -v error="$(prefix error)" -v bad="$bad_paths" "$heading_parser"'
    function finding(message) { print error message; bad = 1 }
    function safe_path(path) {
      gsub(/[^a-zA-Z0-9._\/#() -]/, "", path)
      return path
    }
    function unique(n, place,    key) {
      key = "D" n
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
    function decisions(path, name, legacy,    shown, expected, first_ok, line, rc, row, count, n, place) {
      shown = safe_path(path)
      reset_headings()
      if (!legacy) {
        files++
        if (name ~ /^D[0-9]+-[a-z0-9]+(-[a-z0-9]+)*\.md$/) {
          match(name, /^D[0-9]+/)
          expected = substr(name, 2, RLENGTH - 1)
        } else finding(shown ": expected D<n>-<slug>.md")
      }
      while ((rc = (getline line < path)) > 0) {
        if (parse_heading(line, ++row)) {
          place = shown " line " heading_line
          if (!heading_canonical)
            finding(place ": not a canonical decision heading: write ## D<n> — <title> (<yyyy-mm-dd>)")
          # No {n} intervals: older mawk (some ubuntu runners) does not read them.
          if (heading_line == 1 && heading_canonical &&
              heading_title ~ /^[^[:space:]].*\(.*[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9].*\)$/)
            first_ok = 1
          n = heading_number
          unique(n, place)
          count++
        }
      }
      if (rc < 0) { print error shown ": cannot read decision file"; exit 2 }
      close(path)
      if (legacy) { legacy_count = count + 0; return }
      if (!count) finding(shown ": no decision heading")
      else if (count > 1) finding(shown ": more than one decision heading")
      if (count && !first_ok)
        finding(shown ": first line must be ## D<n> — <title> (<yyyy-mm-dd>)")
      if (count == 1 && expected != "" && "D" n != "D" number(expected))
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
  ' "$@" || rc=$?
  if [ "$rc" -gt 1 ]; then die 'cannot check fragment files'; fi
  return "$rc"
}

make_scratch() {
  scratch=$(mktemp -d) || die 'cannot create a temporary directory'
  trap 'rm -rf "$scratch"' EXIT
}

archive_diff() {
  git diff --no-renames --no-ext-diff --no-textconv --no-color --text -U0 "$1" "$2" -- "$3" ||
    die "cannot read changes to $3"
}

# Match the head archive in order, either transferring a whole fragment or keeping the next base line.
# Try each placement because identical text can belong to the base archive or to a fragment.
fold_archive() {
  awk '
    function recovers_base(head_pos, base_pos, remaining,    i, file, size, offset) {
      for (; head_pos <= head_count; head_pos++) {
        for (i = 4; remaining && i < ARGC; i++) {
          file = ARGV[i]
          size = lengths[file]
          if (used[file] || head_pos + size - 1 > head_count) continue
          for (offset = 0; offset < size; offset++)
            if (head_lines[head_pos + offset] != fragment[file, offset + 1]) break
          if (offset != size) continue
          used[file] = 1
          if (recovers_base(head_pos + size, base_pos, remaining - 1)) return 1
          used[file] = 0
        }
        if (base_pos > base_count || head_lines[head_pos] != base_lines[base_pos]) return 0
        base_pos++
      }
      return base_pos > base_count && !remaining
    }
    FILENAME == ARGV[3] {
      if (/^(old mode|new mode|deleted file mode|new file mode) /) changed = 1
      next
    }
    {
      sub(/\r$/, "")
      if ($0 ~ /^[[:space:]]*$/) next
      # Force string comparisons, including for lines such as 01 and 1.
      line = " " $0
      if (FILENAME == ARGV[1]) base_lines[++base_count] = line
      else if (FILENAME == ARGV[2]) head_lines[++head_count] = line
      else fragment[FILENAME, ++lengths[FILENAME]] = line
    }
    END {
      for (i = 4; i < ARGC; i++) {
        if (!lengths[ARGV[i]]) changed = 1
        total += lengths[ARGV[i]]
      }
      print (!changed && head_count - total == base_count + 0 &&
             recovers_base(1, 1, ARGC - 4)) ? 1 : 0
    }
  ' "$@"
}

guard_finding() {
  printf '%s%s%s\n' "$(prefix "$level")" "$1" "$suffix"
  bad=1
}

guard() {
  local base head mb pr=${3-} rollout change path status_changed=0 fold=1 appended increases n
  local level=error suffix='' bad=0 decision_fold status_fold defined
  local decision_path='^docs/decisions/D([0-9]+)-[a-z0-9]+(-[a-z0-9]+)*\.md$'
  local status_path='^docs/status/[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]-[a-z0-9]+(-[a-z0-9]+)*\.md$'
  local deleted=('') decisions_deleted=0
  if [ "$#" = 3 ] && [[ ! $pr =~ ^[0-9]+$ ]]; then die 'PR number must contain only digits'; fi
  base=$(git rev-parse --verify --quiet --end-of-options "$1^{commit}") || die 'the base is not a commit in this checkout (fetch-depth: 0)'
  head=$(git rev-parse --verify --quiet --end-of-options "$2^{commit}") || die 'the head is not a commit in this checkout (fetch-depth: 0)'
  mb=$(git merge-base "$base" "$head") || die 'no merge base (fetch-depth: 0)'
  case "$pr" in
    228|231|232|233|234|235|243|310|345|347|348)
      # A later revert of the script cannot restore the exemption.
      rollout=$(git log -1 --full-history --format=%H "$mb" -- scripts/docs_fragments.sh) ||
        die 'cannot check the RFT-213 rollout'
      if [ -z "$rollout" ]; then
        level=warning
        suffix='; this PR is on the RFT-213 list of PRs open on 2026-12-08: move the entries before you next merge main, or this check fails then'
      fi ;;
  esac

  make_scratch
  git diff --no-renames --name-status -z "$mb" "$head" -- > "$scratch/paths" || die 'cannot read changed paths'
  while IFS= read -r -d '' change && IFS= read -r -d '' path; do
    if [ "$path" = docs/STATUS.md ]; then
      status_changed=1
    elif [ "$path" = docs/DECISIONS.md ]; then
      continue
    elif [ "$change" = D ] && [[ $path =~ $decision_path || $path =~ $status_path ]]; then
      deleted+=("$path")
      if [[ $path =~ $decision_path ]]; then decisions_deleted=1; fi
    else
      fold=0
    fi
  done < "$scratch/paths"
  if [ "${#deleted[@]}" = 1 ]; then fold=0; fi

  git show "$mb:docs/DECISIONS.md" 2>/dev/null > "$scratch/base-decisions" ||
    die 'cannot read docs/DECISIONS.md at the merge base'
  git show "$head:docs/DECISIONS.md" 2>/dev/null > "$scratch/head-decisions" ||
    die 'cannot read docs/DECISIONS.md at the head'
  headings "$scratch/base-decisions" > "$scratch/base-headings"
  headings "$scratch/head-decisions" > "$scratch/head-headings"
  archive_diff "$mb" "$head" docs/DECISIONS.md > "$scratch/decision-diff"

  # For a zero-length old range Git gives the line before the insertion.
  appended=$(awk '
      FILENAME == ARGV[1] { lines = FNR; next }
      /^@@ / {
        old_n = split(substr($2, 2), old, ",")
        new_n = split(substr($3, 2), added_range, ",")
        old_count = (old_n > 1) ? old[2] + 0 : 1
        new_count = (new_n > 1) ? added_range[2] + 0 : 1
        old_end = old[1] + 0
        if (old_count > 0) old_end += old_count - 1
        if (old_end >= lines && new_count > old_count) appended = 1
      }
      END { print appended + 0 }
    ' "$scratch/base-decisions" "$scratch/decision-diff") || die 'cannot check for an append to docs/DECISIONS.md'
  awk -F '\t' '
    FILENAME == ARGV[1] {
      n = "D" $3
      if (!before[n]++) order[++count] = n
      next
    }
    { after["D" $3]++ }
    END {
      for (n in after) if (after[n] > before[n]) increases = 1
      print increases + 0
      for (i = 1; i <= count; i++) {
        n = order[i]
        if (before[n] > after[n]) print n
      }
    }
  ' "$scratch/base-headings" "$scratch/head-headings" > "$scratch/legacy-changes" ||
    die 'cannot compare legacy decision headings'
  {
    read -r increases
    while IFS= read -r n; do
      guard_finding "$n was removed from docs/DECISIONS.md; a decision number stays (amend the entry in place)"
    done
  } < "$scratch/legacy-changes"

  if [ "$fold" = 1 ]; then
    local decision_transfers=("$scratch/base-decisions" "$scratch/head-decisions" "$scratch/decision-diff")
    local status_transfers=("$scratch/base-status" "$scratch/head-status" "$scratch/status-diff")
    local i
    git show "$mb:docs/STATUS.md" 2>/dev/null > "$scratch/base-status" ||
      die 'cannot read docs/STATUS.md at the merge base'
    git show "$head:docs/STATUS.md" 2>/dev/null > "$scratch/head-status" ||
      die 'cannot read docs/STATUS.md at the head'
    archive_diff "$mb" "$head" docs/STATUS.md > "$scratch/status-diff"
    for ((i = 1; i < ${#deleted[@]}; i++)); do
      path=${deleted[i]}
      git show "$mb:$path" 2>/dev/null > "$scratch/transfer-$i" ||
        die "cannot read $path at the merge base"
      case "$path" in
        docs/decisions/*) decision_transfers+=("$scratch/transfer-$i") ;;
        docs/status/*) status_transfers+=("$scratch/transfer-$i") ;;
      esac
    done
    decision_fold=$(fold_archive "${decision_transfers[@]}") || die 'cannot verify transfers to docs/DECISIONS.md'
    status_fold=$(fold_archive "${status_transfers[@]}") || die 'cannot verify transfers to docs/STATUS.md'
    fold=$((decision_fold && status_fold))
  fi

  if [ "$fold" = 1 ]; then
    printf 'docs_fragments: notice: fold of deleted fragments into the legacy logs\n'
  else
    if [ "$status_changed" = 1 ]; then
      # shellcheck disable=SC2016  # Markdown command shown literally.
      guard_finding 'docs/STATUS.md is not edited any more (RFT-213): write docs/status/<yyyy-mm-dd>-<slug>.md instead (form in docs/status/README.md); `make status` prints the view'
    fi
    if [ "$increases" = 1 ] || [ "$appended" = 1 ]; then
      guard_finding 'new decisions are files: docs/decisions/D<n>-<slug>.md with the number from the head architect (docs/decisions/README.md); an in-place amendment of an old entry is fine'
    fi
  fi
  : > "$scratch/remaining-headings"
  if [ "$decisions_deleted" = 1 ]; then
    if [ "$fold" = 1 ]; then
      awk '{ print }' "$scratch/head-headings" > "$scratch/remaining-headings"
    fi
    git ls-tree -rz "$head" -- docs/decisions/ > "$scratch/head-files" || die 'cannot list decision files at the head'
    local entry
    while IFS= read -r -d '' entry; do
      path=${entry#*$'\t'}
      if [[ $entry == 100644\ blob\ * || $entry == 100755\ blob\ * ]] && [[ $path =~ $decision_path ]]; then
        git show "$head:$path" 2>/dev/null | headings - >> "$scratch/remaining-headings" ||
          die "cannot read $path at the head"
      fi
    done < "$scratch/head-files"
  fi
  for path in "${deleted[@]:1}"; do
    if [[ $path =~ $decision_path ]]; then
      n=${BASH_REMATCH[1]}
      defined=$(awk -F '\t' -v n="$n" '
        BEGIN { sub(/^0+/, "", n); if (n == "") n = "0" }
        "D" $3 == "D" n { seen = 1 }
        END { print seen + 0 }
      ' "$scratch/remaining-headings") || die 'cannot check remaining decision numbers'
      if [ "$defined" = 0 ]; then
        guard_finding "$path was deleted; keep D$n in a decision file or transfer it to docs/DECISIONS.md in a fold"
      fi
    elif [ "$fold" = 0 ]; then
      guard_finding "$path was deleted; keep the status fragment or transfer it to docs/STATUS.md in a fold"
    fi
  done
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

check() {
  local tree paths path bad=0
  # Keep one argument for Bash 3.2 and nounset, even when both directories are empty.
  local fragments=(docs/DECISIONS.md)
  if [ "$#" = 1 ]; then
    tree=$(git rev-parse --verify --quiet --end-of-options "$1^{tree}") ||
      die 'the argument is not a commit or tree in this checkout'
    paths=$(git ls-tree --name-only "$tree" -- docs/DECISIONS.md docs/decisions docs/status) ||
      die 'cannot list the documentation tree'
    [ -n "$paths" ] || die 'docs/DECISIONS.md is missing'
    local archive_paths=()
    while IFS= read -r path; do archive_paths+=("$path"); done <<< "$paths"
    make_scratch
    git archive --format=tar "$tree" -- "${archive_paths[@]}" 2>/dev/null | tar -xf - -C "$scratch" 2>/dev/null ||
      die 'cannot extract the documentation tree with git archive'
    git ls-tree -rtz --name-only "$tree" -- "${archive_paths[@]}" > "$scratch/paths" ||
      die 'cannot list the documentation tree'
    cd "$scratch" || die 'cannot enter the documentation tree'
    # git archive can omit paths marked export-ignore. An incomplete snapshot cannot pass.
    while IFS= read -r -d '' path; do
      if [ ! -e "$path" ] && [ ! -L "$path" ]; then die 'git archive omitted part of the documentation tree'; fi
    done < "$scratch/paths"
  fi

  if [ -L docs/DECISIONS.md ]; then
    printf '%sdocs/DECISIONS.md: expected a regular decision log\n' "$(prefix error)"
    return 1
  fi
  [ -f docs/DECISIONS.md ] || die 'docs/DECISIONS.md is missing'
  for path in docs/decisions docs/status; do
    if [ -L "$path" ] || { [ -e "$path" ] && [ ! -d "$path" ]; }; then
      printf '%s%s: expected a fragment directory\n' "$(prefix error)" "$path"
      bad=1
      continue
    fi
    local file
    for file in "$path"/*; do
      if [ -f "$file" ] && [ ! -L "$file" ]; then
        if [ "${file##*/}" != README.md ]; then fragments+=("$file"); fi
      else
        printf '%s%s: expected a regular fragment file\n' "$(prefix error)" "${file//[^a-zA-Z0-9._\/#() -]/}"
        bad=1
      fi
    done
  done
  check_fragments "$bad" "${fragments[@]:1}"
}

case "${1:-}" in
  headings) shift; headings "$@"; exit ;;
  check) [ "$#" -le 2 ] || usage ;;
  guard) [ "$#" = 3 ] || [ "$#" = 4 ] || usage ;;
  status) [ "$#" = 1 ] || usage ;;
  *) usage ;;
esac
cd "$(dirname "$0")/.." || die 'cannot enter the checkout'
[ "$(git rev-parse --is-inside-work-tree 2>/dev/null)" = true ] || die 'not a git checkout'

action=$1
shift
case "$action" in
  check) check "$@" ;;
  guard) guard "$@" ;;
  status) status ;;
esac
