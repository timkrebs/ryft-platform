# RFT-213 A file per decision, a status fragment per change (2026-12-08)

Brief from the head architect (8 Dec). Of the last 80 PRs on `main`, 61 changed `docs/DECISIONS.md` and 50
`docs/STATUS.md`. Every PR wrote to the same place in each, so two open PRs conflicted almost every time. This PR
changes where new entries go. It changes no service, no migration, no deploy.

## Names

| What | Where |
| --- | --- |
| A new decision | `docs/decisions/D<n>-<slug>.md`, heading `## D<n> — <title> (<date>)` as today; the number from the head architect |
| A session's status | `docs/status/<yyyy-mm-dd>-<slug>.md`: a `## ` heading with the date, then `- **PR.**`, `- **Done.**`, `- **Open.**`, `- **Deploy.**` |
| The script | `scripts/docs_fragments.sh check \| guard <base> <head> \| status`, test `scripts/tests/docs_fragments_test.sh` |
| Targets | `make status` (the current view: fragments newest first, then `docs/STATUS.md`), `make docs-check`; `make lint` runs the check |
| CI | `bytes` job: `docs_fragments.sh check` on every run (unique numbers, well-formed files). New job `docs-guard` on pull requests, in `ci-ok` |

## Tickets

| # | What | Owner | Acceptance |
| --- | --- | --- | --- |
| 1 | Decision files, `decision_refs.sh` reads both places | Codex, lead verifies | A decision in a file counts as defined; `decision_refs.sh` reports the same total of 397 on today's tree; its test pins a decision that is only in a file |
| 2 | A number is used once | Codex | `check` fails on a duplicate number in two files, in a file and `DECISIONS.md`, or inside `DECISIONS.md`, naming both places. It runs in `bytes`, so it checks the merge result on a PR and runs on main as well |
| 3 | Status fragments and `make status` | Codex | Fragments print newest first, then `STATUS.md` without its pointer line |
| 4 | `docs-guard` | Codex | Fails when a PR adds a `## D<n>` heading to `DECISIONS.md` or appends to it, or edits `STATUS.md`. Each failure says what to do instead. A fold passes. The script is covered by tests in `make test-scripts` |
| 5 | Open PRs spared | Codex | A branch whose merge base predates the script gets warnings, not failures (the cut-off) |
| 6 | Rules | Codex (tracked), owner (untracked `.claude/`) | `CLAUDE.md`, `AGENTS.md`, `AGENT_FLEET.md`, the PR template, the runbook lines that said "note in STATUS.md" |

## Calls made in this PR (no D-number taken; the head architect can give one)

- **Sparing the open PRs is a cut-off, and the cut-off is the merge base.** A PR whose merge base does not yet
  contain `scripts/docs_fragments.sh` was cut before RFT-213 merged: the guard prints its findings as warnings and
  passes. Once that PR merges `main` (which it must do anyway to resolve a conflict), its merge base contains the
  script and the guard fails it until its entries are moved. There is no list of PR numbers to maintain and no SHA
  to hard-code. This PR is spared the same way (its two pointer lines).
- **A fold is recognised by its diff, not by a label or title:** only the two files and the two directories change;
  the directories only lose files; and every `## D<n>` heading added to `DECISIONS.md` belongs to a decision file
  deleted in the same PR. A fold is optional. The files never conflict, so they can stay where they are.
- **An in-place amendment of an old entry in `DECISIONS.md` still passes.** Such an edit is rare and does not touch
  the end of the file. New headings and appended lines fail. `STATUS.md` is frozen without exception (only a fold
  may change it).

## Open PRs that edit either file (2026-12-08)

All are spared (warnings) until they next merge `main`. Then each one moves its entries: every new `## D<n>` to
`docs/decisions/D<n>-<slug>.md`, its STATUS section to `docs/status/<date>-<slug>.md`, and both big files back to
`main`'s text.

| PR | Adds | Has to do |
| --- | --- | --- |
| #347 | D425–D426, a STATUS section | Move both decisions and the section |
| #345 | D418–D420, a STATUS section | Its numbers clash with D418–D420 on `main` (#346): get three new numbers from the head architect, then files; the section to a fragment |
| #235 | D257–D260 by its title (the diff is too large for the API), a STATUS section | Move them; D257 is on `main` already |
| #234 | D257 | D257 is on `main` already: drop the duplicate (or renumber it) |
| #232 | D253–D256, a STATUS section | Move them |
| #231 | D251–D252, a STATUS section | Move them |
| #228 (draft) | D248, a STATUS section | Move them |
| #310, #243 (draft), #233 | a STATUS section | Move it to a fragment |

## Risks and rollback

- An old branch that merges `main` fails `docs-guard` until it moves its entries. That is intended. The message
  says what to do.
- Two PRs can still take the same number if the head architect hands it out twice. `check` on the merge result
  catches it on the second PR. If both merge, the run on main turns `ci-ok` red, as with migrations.
- Review (code-reviewer, 2026-12-08). Two guard bugs were fixed and tested: rewording an old heading ("amended by
  D<n>") counted as a new decision, and rewording the last line counted as an append. `make lint` also no longer
  trips on hidden files such as `.DS_Store`. Accepted as is:
  - Two decision files with the same number no longer conflict in git. A PR's checks do not rerun when main moves,
    so the second PR can merge green, and main's `check` then turns `ci-ok` red. Migrations have the same exposure.
    "Require branches to be up to date" or a merge queue would close it; that is the owner's call.
  - A fold PR may rewrite `STATUS.md` freely. Folds are rare and reviewed by hand.
- Rollback: revert the PR. The decision and status files stay readable as Markdown.

## Needs the owner

Apply these edits to the untracked agent files (the session was refused writes under `.claude/`):

- `.claude/agents/platform-lead.md`:
  - Step 1: read `make status` and the newest `docs/decisions/` files next to the `DECISIONS.md` tail.
  - Step 7: "A status fragment `docs/status/<yyyy-mm-dd>-<slug>.md` (date, PR, done / open / deploy commands), a
    decision file `docs/decisions/D<n>-<slug>.md` per judgement call (number from the head architect)" instead of
    "`docs/STATUS.md`, `DECISIONS.md`".
- `.claude/agents/platform-architect.md`:
  - Line 18: add `docs/decisions/`.
  - Line 29: "**`D<n>` file** `docs/decisions/D<n>-<slug>.md`".
  - Line 37: "You write only under `docs/work/` and `docs/decisions/`".
- `.claude/agents/backend-engineer.md` line 33: "without a decision file (`docs/decisions/`)".
- `.claude/skills/ryft-platform-conventions/SKILL.md`:
  - Lines 26–27: the two new directories.
  - Lines 55–56: "a decision file `docs/decisions/D<n>-<slug>.md` … a status fragment `docs/status/…`; CI's
    `docs-guard` fails a PR that appends to `DECISIONS.md` or edits `STATUS.md`".

## Not built: the other hot files (report)

- `docs/API.md` (48 of 80): the collisions are in the Changelog table, where every PR inserts its row directly
  under the header (a certain conflict), and in the Swift mirror's `extension APIError` tail. The body sections rarely
  collide. Changelog fragments would remove most of these conflicts. The app's contract job
  (`../app/scripts/contract/extract.py`) reads only the ```json blocks under the endpoint headings, not the changelog,
  so a generated changelog would not affect it.
- `docs/ARCHITECTURE.md` (39): almost every hunk is in the generated package map (lines ~231–285, the per-package
  counts from `scripts/pkgmap.sh`). Fragments would not help. Generating the map into its own file, or dropping the
  test counts, would.
- `docs/OPERATIONS.md` (27): the changes are spread across the body, mostly new runbook sections in different places.
  True collisions are rare and fragments would not help.
