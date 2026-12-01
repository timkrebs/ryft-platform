RFT-141 · RYFT Age, deliverable 3 (PR B). Contract: #290 (D333, D335, D336). From `main`, not stacked; merge after #290 and PR A.

## What changes
- **`internal/ryftage`**, pure functions:
  - the published formula unchanged; all section 7 vectors are pinned at ±0.005 years;
  - the 91-day window of 13 seven-day blocks: a complete day has steps and a night, a valid week has two complete days, five valid weeks make the age full, two to four preliminary;
  - the inputs from stored day rows, with quality and state per input;
  - the confidence table (D335);
  - the 90 % bootstrap: 1,000 resamples, seeded per account and window end;
  - tenths that sum exactly to the rounded delta;
  - the trend: 4 newest blocks against 13;
  - the what-if: steps, sleep and heart-zone minutes only, in the user's own week-to-week spread, at most three options.
- **`GET /v1/age`**, behind `age.enabled` (migration **0084**, enabled at 0 %). The checks, in order:
  1. the beta gate;
  2. `404` when the flag is off;
  3. `locked` `birth_year_missing` (no health table read);
  4. `unavailable` unless the birth year lies 19 calendar years back (no health table read);
  5. `403 consent_required` until the current consent is to a version in `model.NamesRyftAge`, whatever `CONSENT_ENFORCE` says;
  6. then `locked` `not_enough_data` with progress, `preliminary`, or `ok`.
  The headline is a live window ending yesterday and is never stored.
- **`ryft_age_weeks`** (migration **0083**): only `ryft_api` can use it, RLS is on in Supabase, and `CHECK ≥ 18`.
  - One row per closed week, written on read under `lockApply` when due (new model, changed inputs, changed fitness part). At most 52 rows.
  - An input digest with no profile fields decides when a week is due.
- **Erasure:**
  - A withdrawal erases the weeks and strips the per-day heart-zone keys. Migration **0085** grants `UPDATE (details)` on `daily_scores` to `ryft_api`, as a column grant.
  - The api tick's sweep does the same for accounts without a naming grant, without a birth year, and for weeks or days that aren't adult.
  - A `PATCH /v1/me` that changes sex, weight or birth year erases the weeks.
  - Account deletion, the deletion catalog and merge (the source account's weeks are dropped and counted) cover the table.
- **No outflow:** no age, delta, input value, week date or birth year in log attributes, error strings or metric labels. One fixed line, `ryft age weeks not saved`, with a closed `reason`.
- **Docs and smoke:** `OPERATIONS` → RYFT Age (the flag, the sweep, a reset after rollback, an operator export for a flag-off account, the rescore after January), `OBSERVABILITY`, `SUPABASE`. The smoke expects `403 consent_required` (flag on) or `404`.
- **Shared with PR A, identical hunks:** `model.NamesRyftAge` and `RyftAgeAdult`, `store/age_error.go`, the consent helper in `main.go`, and the day-write gate in `store.go`.

## Review status
- **Settled confidence rule:** one point for each core input (resting HR, steps, sleep, heart-zone minutes) that is `estimated`, `missing` or `limited`, and one point for `preliminary`. 0 points is `high`, 1 is `medium`, 2 or more is `low`. VO₂max and regularity never count.
- **Vectors:** every one matched. Formula and vectors were re-derived by hand by the lead and the scoring-scientist.
- **scoring-scientist check against the paper still open:** the PDF is outside `plattform/` and the session could not read it. Every number comes from the science file (re-read from the paper by head-architect on 30 November).
- **Tests:** the Postgres-backed suites (store, roles, the route's query tracer) run in CI only.

## On merge
`deploy.yml`: the migrate job applies **0083, 0084, 0085** (all additive) before the services; `api` rolls (route, tick sweep). Nothing is visible: the flag is at 0 % and no privacy version names RYFT Age, so every account would get `404`, or `403` if allow-listed.

## Rollback
Turn the flag off, revert, and let `deploy.yml` ship. The table, the flag row and the grant stay. After a rollback, run `DELETE FROM ryft_age_weeks;`: an older image does not erase rows on a withdrawal. The rows are derived and rebuilt on read (`OPERATIONS.md` → RYFT Age).

## Needs you, in order
1. Merge #290, then PR A, then this PR. After each merge, merge `main` into the next one; the shared hunks are identical, so it merges cleanly.
2. The January privacy version names RYFT Age, with its version added to `model.NamesRyftAge` and `NamesProfileBody` in the same PR (`docs/work/2026-11-30-ryft-age-platform/privacy-note.md`).
3. After it is in force: the rescore of PR A (per account, 400 days).
4. Turn the flag on for your own account first (`PUT /v1/admin/flags/age.enabled`). Compare two weeks of your own numbers with the paper's worked examples, then turn it on for testers.
