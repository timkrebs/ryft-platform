# RFT-141 · RYFT Age on the platform (2026-11-30)

Brief: head-architect, 2026-11-30 (inline; it replaces `2026-11-18-ryft-age-plattform.md`). Reference for every number:
`docs/work/2026-11-18-ryft-age/science-and-data.md` (the paper itself could not be read from this session: the PDF is
outside `plattform/`, so **"scoring-scientist check against the paper still open"** goes into PR B and the report).
Decisions of 18 November: `docs/work/2026-11-18-ryft-age/plan.md`.

Worktree `.claude/worktrees/ryft-age` from `origin/main` at e49cfce. The main checkout's uncommitted `connect/scoring`
work is not ours; it is left alone.

## Numbers assigned
- D-entries **D333–D339** only. Migrations **0083–0085** only. More → stop and ask head-architect.
- Planned: D333 the model v1 and what is left out (scoring-scientist) · D334 heart-zone minutes per day, the
  coverage threshold for `limited`, the model bump (scoring-scientist) · D335 confidence, interval, trend, what-if
  (scoring-scientist) · D336 `GET /v1/age`, the weekly rows, the gates, consent, export and erasure
  (platform-architect) · D337–D339 held for review findings (the contract review's resolutions went into D333–D336,
  none used).
- Migrations: 0083 the weekly rows table, 0084 the flag `age.enabled` (enabled, 0 %), **0085 `GRANT UPDATE (details)
  ON daily_scores TO ryft_api`** (the column grant for stripping the per-day keys; review S-B2, PR B).

## Hand-check of the vectors (lead, by hand, before any code)
- Worked example: steps (9000−8000)/1000·ln 0.88 = −0.127833 · 0.4773 · 10 = −0.6101; zone minutes 420 lies between
  418 (ln 0.71 = −0.342490) and 500 (ln 0.68 = −0.385662): −0.342490 − 2/82·0.043172 = −0.343543 · 0.6950 · 10 =
  −2.3876; total −2.998. ✓
- RHR 68 / 4,500 / 5.5 h: 0.8·ln 1.08 · 0.7066 · 10 = +0.4351; 3.5·0.127833 · 0.4773 · 10 = +2.1355;
  0.5·ln 1.20 · 0.8790 · 10 = +0.8013; total +3.372. ✓
- VO₂max male 29, 75 kg (165.347 lb), 55: expected 79.9 − 11.31 − 20.999 = 47.591; (55 − 47.591)/3.5 · −0.127833 · 10
  = −2.706. ✓ Best case −0.610 − 2.680 = −3.291 ✓; weights 1.0: −1.278 − 3.857 = −5.135 ✓; regularity 45: +0.742 ✓.

## Tickets

| # | Ticket | Owner | Acceptance |
|---|---|---|---|
| T1 | Design of the weekly rows, the route, the gates (flag, the age rule, consent `NamesRyftAge`), export, erasure, merge; D336 | platform-architect | A design note + D336 text in `docs/work/…/design.md`; numbers within D333–D339 / 0083–0085 |
| T2 | The science decisions: the heart-zone minutes' definition and storage key, the `limited` threshold, the confidence table, the bootstrap, trend, what-if ranking; D333–D335; `docs/RYFT_AGE.md` | scoring-scientist | D-texts + `docs/RYFT_AGE.md`; every number traced to the science file |
| T3 | `docs/API.md`: `GET /v1/age` with every example, `age.enabled`, the heart-zone day keys (typed `DailyScore` fields), the Swift mirror, a changelog entry | api-contract-owner | `make check-api-doc` / `check-swift` green on CI; all examples of the brief |
| T4 | Contract PR (`docs: RYFT Age, the contract`) | lead | CI green, `RFT-141` in the body |
| T5 | `.codex-prompt.md`, one Codex run for PR A and PR B | lead / Codex | `CODEX_NOTES.md`; the files split by PR |
| T6 | Behaviour review: vectors re-derived, mapping checked; fixes | lead, scoring-scientist | All section 7 vectors in a table test, ±0.005 |
| T7 | Reviews: code-reviewer (A, B), security-privacy-reviewer (B), sre (B) | reviewers | Findings in `review.md`, blockers fixed, re-verified |
| T8 | PR A `scoring: heart-zone minutes per day`, PR B `age: the model, the weekly rows and GET /v1/age` | lead | Each from `origin/main`, CI green, `RFT-141` in the body |

What each PR carries after the contract review (`review.md`): **PR A** the two day keys under the storage gate (a
naming grant **and** `year(day) − birth_year ≥ 19`, rechecked under `lockApply`), the typed optional
`DailyScore.heart_zone_minutes` / `hr_minutes_awake` with the same serving rule, the model bump. **PR B** the table,
the flag, the route, the age rule `≥ 19`, migration 0085, the strip at a withdrawal, at a birth-year change and in
the sweep, the weekly-row deletion on any `PATCH /v1/me` changing sex, weight or birth year, the digest without
profile fields, the operator export SQL in OPERATIONS.

## Order
T1 ∥ T2 → T3 → T4 → T5 → T6 ∥ T7 → T8. PR B does not need PR A's code: it reads the stored day value by its
`details` key (fixed by the contract) and reports the component `missing` while no day has it. So both PRs branch
from `origin/main`, not stacked.

## Risks
- The paper is not readable here; the science file stands in. The scoring-scientist's check against Supplementary
  Table 1 is open until head-architect does it.
- Consent: RYFT Age needs a privacy version that names it (January). Until then no environment can compute or store
  an age; tests inject the list, the smoke asserts the gate (as D332).
- The per-day heart-zone value is new derived health data; settled in D336: stored only under a naming grant for an
  adult by the day's year, a day measure of its own (not tied to the flag), stripped at a withdrawal.
- **PR B before January:** the erasure (the strip, 0085) must be in production before the January privacy version is
  in force, or a withdrawal would leave day keys behind.
- The model bump needs the routine rescore after deploy; the rescore that fills the keys runs after January (owner's
  commands).

## Rollback
Contract: docs only. PR A: additive key in `details`; revert the commit, the key is ignored and leaves each day at its
next rescore. PR B: new table, flag and column grant, read only by its route; flag off stops every effect; the
migrations are additive and stay. After a revert of PR B the operator runs the reset and the strip by hand (D336).

## Lead decisions on the open questions (2026-11-30, after T1 and T2)
`design.md` (D336) and `science-decisions.md` (D333–D335) stand, with these resolutions:
1. **Gate order:** `birth_year_missing` and `unavailable` precede `403 consent_required` (design §7). Accepted: a minor
   sees nothing, not a consent screen; neither check reads health data.
2. **Headline = a live window ending yesterday** (E = the last finished local day), computed on every read from the
   day rows, never stored. `history[]` = the stored closed weeks (E = Sunday). On a Monday both coincide. The trend
   and the what-if come from the live window.
3. **The day key is `heart_zone_minutes`**, a neutral key: the brief's own rule keeps another maker's feature name out
   of code and the API; the copy says "heart-zone minutes". With it `hr_minutes_awake`.
4. **The day value is stored only under a `NamesRyftAge` consent** (D311's mechanism) **and for an adult by the day's
   year** (review S-B1). The app sends `POST /v1/recompute` for the last 180 days after a grant to a naming version;
   the owner's rescore that fills it runs after the January version is in force. PR A still bumps the model
   (2026.11.3); its rescore is the routine one.
5. **Window 91 days** (13 whole blocks), a RYFT data rule; documented in D333 and `RYFT_AGE.md`.
6. **Flag off:** rows kept, not readable in the app; on request (privacy §9) through the operator export SQL
   (OPERATIONS → RYFT Age). Legal review (RFT-155) gets the per-feature-switch question.
7. **Sick/injured periods (D332) do not leave the window in v1:** the status needs its own consent, and a sick week
   with fewer steps is still a week of data. Revisit with the user's own two weeks.
8. **`NamesRyftAge`** (empty) is needed by PR A (the storage gate) and PR B (the route): both PRs carry the identical
   hunk in `internal/model`, so whichever merges second merges cleanly.
9. **The contract review's resolutions** (`review.md`) are in D333–D336: the age rule `year − birth_year ≥ 19`, the
   strip and 0085, the weekly rows deleted on a profile change, no profile field in the digest, the operator export.

## Needs you (collected at the end)
Merges in order; the routine rescore after PR A's deploy; PR B in production before January; the January privacy
version names RYFT Age and the per-day values (with `NamesRyftAge`), then the rescore that fills the day keys; the
flag; the paper check.
