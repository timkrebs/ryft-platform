# A1 · The daily brief: the contract (RFT-170)

Package A1 of the owner's build brief of 2026-12-03 (coach build and meal photo). Contract only: no handler, no
store, no migration, no behaviour. Written by Claude (`api-contract-owner`, `scoring-scientist`), reviewed by Codex
(r1, r2, run by the head-architect). Decision numbers **D358–D361 only**; no migration number.

State at start: `origin/main` `c9b2377` (model 2026.12.3, migrations to 0095, decisions to D352). Open PR #314
(RFT-187, RFT-204; D354–D357, coaching and N2R 1.2.0, sex only under a consent that names it) touches coaching:
this contract reads nothing it changes except the coaching version, and uses no `sex`.

## Tickets

| # | Ticket | Owner | Files | Acceptance |
| --- | --- | --- | --- | --- |
| 1 | Design (this file) | platform-lead | `docs/work/2026-12-03-coach-brief-contract/` | Shape, rules and fixtures fixed before anyone writes |
| 2 | `API.md`: the read, the decision export, the two notifications, changelog, screens row, Swift mirror; Go wire types (no behaviour) so the examples are decoded strictly; the mirror decodes every brief example offline | api-contract-owner | `docs/API.md`, `backend/internal/model/coach_brief.go`, `backend/internal/model/contract_types_test.go`, `backend/internal/model/testdata/schemas/*`, `scripts/check_swift.sh`, `scripts/swift/CheckFixtures.swift` | `make check-api-doc` green; `go vet`, `go test ./internal/model/` green; the fixture step of `make check-swift` green offline |
| 3 | `SCORING.md` → **Daily brief**: stance, fuel term, class from target, confidence, levers, sleep window; vectors that include Mara and Jonas | scoring-scientist | `docs/SCORING.md` | Every rule a pure function spec with pinned vectors; constants with reasons; consistent with the fixtures below |
| 4 | D358–D361, `STATUS.md`, privacy note | platform-lead | `docs/DECISIONS.md`, `docs/STATUS.md`, `privacy-note.md` | Each judgement call recorded |
| 5 | Review | code-reviewer, security-privacy-reviewer (read-only) | `review.md` | No open blocker |

Order: 1 → (2 ∥ 3) → 4 → 5 → PR. Risks: the examples and the vectors drift apart (mitigation: one fixture table
below, both agents use it; the lead cross-checks); check-swift needs a running stack (no container runtime on
this machine: the new fixture step runs offline, the stack step is the owner's or CI-less as before).
Rollback: docs and wire types only; revert the commit.

## Design

### The read: `GET /v1/coach/brief[?day=YYYY-MM-DD]` → `200 CoachBrief`

Its own route, not a field of the day read: it joins scoring, nutrition, the status and (later) the decision log,
it is per account and day rather than per stored day row, and it has its own lifecycle (Plus fields in C1). The
existing `GET /v1/coaching/daily-briefing` stays the Nutrition pilot's read; `/v1/coach/*` is the coach's prefix
(the brief now; the note, the review and the AI consent later).

- **Gates:** auth, App Attest, the beta gate (`invite_required`), like `GET /v1/days`. No consent gate on the read
  (reads keep working), but the status counts only under a consent that names it (D332), and the decision log
  only under one that names it (D361).
- **Flag:** `today.recommendation` (exists, 0 %). Off: `404` without a `code` (the app hides the card). Order:
  `400` / `422`, then the flag's `404`.
- **`day`:** optional. Absent: the account's local today once today has a morning input (a wearable night with a
  recovery, or a current check-in); before that, yesterday's brief if yesterday had one, with `stale: true`;
  otherwise today's (recovery `missing`). Present: that day, from today − 13 to today (`422` outside, or not a
  date: `400`), never stale.
- **Computed on read** from stored values. No stored score moves, no scoring-model version, no rescore.
- **Free:** no field asks the entitlement. `plus` is not in this contract: C1 adds it (additive).
- **No display text:** codes and numbers only; the app writes every sentence. Every enum is **open** in responses.
- Every field is always present; nullable ones are `null`, lists `[]`.

### `CoachBrief`

| Field | Type | Notes |
| --- | --- | --- |
| `day` | string | The brief's local day. |
| `as_of` | timestamp | When the server computed it. |
| `stale` | bool | `true` when `day` is before the account's local today (served before today's morning input). |
| `setup` | `CoachSetup` | `state`: `ready`, `incomplete`, `not_started` (open). `missing`: open codes `birth_year`, `goal`, `height`, `weight`, `nutrition_access`. `not_started` = no goal profile and no N2R profile. |
| `stance` | string | `build`, `hold`, `ease`, `recover`, `paused` (open; unknown → show like `hold`). |
| `train` | `CoachTrain` | `strain_target` `{min, max}?` (the D331 range after the brief's shifts), `shift` `[string]` (open: `load_above_usual`, `load_below_usual`, `fuel_low`, `availability_red`). |
| `fuel` | `CoachFuel?` | `null` without a coaching plan (`setup.missing` says why). `energy_kcal`, `protein_g`, `carb_g`, `fat_g` (int), `deficit` (`active`, `loosened`, `paused`, `none`; open), `deficit_reason` (string?: the plan's `deficit_suspended_reason` values plus `signals`; open), `deficit_signals` (`[string]`: `load_above_usual`, `recovery_low`, `fuel_low` when `deficit_reason` is `signals`, else `[]`; amended by the owner, 2026-12-03), `session_class` (the plan's classes, open), `session_class_source` (`session`, `race`, `target`, `none`; open), `delta` `CoachFuelDelta?` (today minus yesterday's served plan: `energy_kcal`, `protein_g`, `carb_g`, `fat_g` ints, `reason` open: `deficit_paused`, `deficit_loosened`, `deficit_resumed`, `session_class`, `race_window`, `other`; `null` without yesterday's plan). |
| `recover` | `CoachRecover?` | `bedtime_from`, `bedtime_to`, `wake` (local `HH:MM`), `need_min` (int). `null` without a usual wake time. |
| `reasons` | `[CoachReason]` | `code` (open), `pillar` (`training`, `recovery`, `fuel`, or `null`), `value` number?, `usual` number?, `unit` string? (open: `score`, `load_weekly`, `kcal_per_day`, `kcal_per_kg_ffm`), `days` int?, `quality` (`measured`, `estimated`, `missing`). Recovery first, then training, then fuel, then the rest. Codes: `recovery_high`/`_medium`/`_low` (value 0–100), `load_above_usual`/`load_below_usual` (value acute 7-day, usual chronic weekly), `fuel_low` (value the mean daily balance against the plan, `kcal_per_day`, `days`), `availability_yellow`/`availability_red` (value energy availability, `kcal_per_kg_ffm`), `underfueled_yesterday`, `status_sick`/`status_injured`/`status_travelling`/`status_on_break` (pillar `null`). |
| `confidence` | `CoachConfidence` | `overall` (`high`, `medium`, `low`), `training`, `recovery`, `fuel` (`measured`, `estimated`, `missing`). |
| `calibration` | `CoachCalibration?` | `load_days`, `load_days_needed` (21), `nights`, `nights_needed` (7). Non-null while the load has no part with 21 data days or the recovery baseline calibrates with `short_history`. |
| `guardrails` | `[CoachGuardrail]` | `code` (open: `availability_red`, `availability_yellow`), `since` (date), `changed` `[string]` (open: `target_capped`, `deficit_paused`, `energy_raised`, `carb_floor`), `clears_when` `CoachStep`. |
| `yesterday` | `CoachYesterday?` | `strain` number?, `strain_target` `{min,max}?`, `energy_kcal` int?, `energy_target_kcal` int?, `stance` string? (from the decision log, A3; `null` before), `effect` `[string]` (open: `target_lowered`, `target_raised`, `deficit_paused`, `carbs_raised`; `[]` before A3). `null` when yesterday has no score row and no plan. |
| `levers` | `[CoachStep]` | At most two, behaviours only: `eat_to_plan` (`days`), `sleep_window`, `easy_day`, `check_in`. |

`CoachStep`: `code` (open), `days` int?. `CoachRange`: `min`, `max` (0–21, one decimal).

### Rules (pure functions; the scoring-scientist pins them in `SCORING.md` → Daily brief)

**Stance**, first match wins:
1. Status (counted: flag and a naming consent) not normal → `paused`; no target.
2. Availability `RED` on credible intake → `recover`; the target capped at the light range; deficit paused.
3. Fuel low (below) **and** (load above usual **or** recovery not high, `missing` included) → `ease`; fuel shift.
4. Recovery low (< 34) → `ease`; D331's range.
5. Recovery high (≥ 67), load not above usual, no fuel flag, overall confidence not `low`, not calibrating → `build`.
6. Otherwise → `hold` (calibrating and a `null` recovery included; D331's range, or none).

**Fuel term:** fuel is low on credible, complete intake (`energy.CredibleIntake`, `intake_complete`) when
availability is `YELLOW` or `RED`, or yesterday carries `underfueled_high_strain`, or the mean energy balance over the
last three completed days is below the plan by more than a margin (the scientist sets it). Effect: −1.0 on both ends
(proposal), with D331's load shift at most −2.5 in total; never raises; without credible intake the pillar is
`missing` and nothing shifts. Fuel low alone does not touch the deficit (amended by the owner, 2026-12-03, D360).

**Deficit decision** (the owner, 2026-12-03): signals `load_above_usual` (`fatigued`), `recovery_low` (< 34) and
`fuel_low`. Two coincide → deficit `loosened` (half the deficit), three → `paused` (maintenance), `deficit_reason`
`signals`; the brief's availability `RED` → `paused`, `availability`, whatever the count (the architect's reading,
for the owner to confirm); the plan's own reasons first. Extra energy to carbohydrate, protein constant, fat at its
floor. The same plan is served by `GET /v1/coaching/daily-briefing` (A3: a read-time variant beside the frozen plan,
D332's pattern). SCORING → Deficit decision.

**Class from target:** with no planned or recorded session and no race window, the plan's class follows the day's
target instead of `REST` (`session_class_source` `target`); never `KEY_HIGH_INTENSITY`, `TAPER_CARB_LOAD` or `RACE`
from a target; no target → `REST` (`none`). Midpoint < 9 → `ZONE2_LOW`, else `MODERATE`. It only sets the
carbohydrate ceiling within the energy the plan has for `REST` after the deficit decision: no training floor, never
more energy, never a deficit pause (the owner, 2026-12-03).

**What A3 implements on the plan side:** the signal count and the decision's order; the loosened and paused variants
beside the frozen plan (D332's pattern); the class from target as a carbohydrate ceiling within energy; the values
`loosened`, `signals`, `deficit_signals`, `deficit_loosened`; the coaching version moves (not the scoring model);
the N2R budget keeps reading the rule-independent plan.

**Confidence:** training `measured` when a load part has 21 data days, else `missing` (`estimated` reserved).
Recovery `measured` for a wearable recovery outside `short_history`, `estimated` for a check-in or a wearable
recovery while `short_history`, `missing` without one. Fuel `measured` with ≥ 2 credible, complete days of the last 3
completed, `missing` otherwise or without a plan (`estimated` reserved for A5's fat-free mass). Overall: `high` when
all three are `measured`; `low` when recovery is `missing` or two pillars are; `medium` otherwise.

### Fixtures (both agents use exactly these)

| # | Who | Day | Key facts | Stance, target |
| --- | --- | --- | --- | --- |
| 1 | Mara | 2027-01-18 | recovery 72 wearable; load acute 520 / chronic 560 (neutral); fuel measured, no flag; HYPERTROPHY, no session → class `MODERATE` from target; delta +40 g carb (`session_class`) | `build`, 11.2–15.2, confidence high |
| 2 | Jonas | 2027-01-18 | recovery 52 from a check-in; acute 810 / chronic 600 (fatigued, −1.5); 3-day balance −640 kcal/day (−1.0); FAT_LOSS_RECOMP, deficit `loosened` (`signals`: `load_above_usual`, `fuel_low`); class `ZONE2_LOW` from target; levers `eat_to_plan` 2 days, `sleep_window`; yesterday 15.8 against 10.6–14.6, 2010 of 2650 kcal, effect `target_lowered`, `deficit_loosened` | `ease`, 6.7–10.7, confidence medium |
| 3 | calibrating | 2027-01-18 | day 9 of 21 load days, 4 of 7 nights; recovery 61 wearable while `short_history` (estimated); no food log | `hold`, no target, confidence low |
| 4 | paused | 2027-01-18 | status `sick`; protective plan (`deficit_reason` `protective`, class `REST`) | `paused`, no target |
| 5 | guardrail | 2027-01-18 | availability `RED` since 2027-01-16 (energy availability 24 kcal/kg FFM); recovery 58 → 9.8–13.8 capped to the light range; deficit paused `availability` | `recover` |
| 6 | no food log | 2027-01-18 | recovery 70 wearable, neutral load, plan present, fuel `missing` | `build`, 11.0–15.0, confidence medium |
| 7 | not set up | 2027-01-18 | no goal and no N2R profile: `fuel` `null`, `setup` `not_started`, missing `goal`, `height`, `weight`; recovery 55 | `hold`, 9.5–13.5 |
| 8 | stale | 2027-01-17 served 2027-01-18T05:10:00Z | Mara's brief of the day before, `stale: true`; recovery 69 | `build`, 10.9–14.9 |
| 9 | null recovery | 2027-01-18 | phone-only night, no check-in: recovery `missing`; lever `check_in` | `hold`, no target, confidence low |

### Also in the contract

- `GET /v1/coach/decisions?from&to` → `[CoachDecision]` (the decision log's export and history; not served before
  A3): `day`, `brief` (`CoachBrief` as produced), `model_version`, `coaching_version`, `written_at`, `outcome`
  (`CoachOutcome?`: `strain`, `energy_kcal`, `energy_target_kcal`, `athlete_status`, `final_at`). Whatever the flag,
  outside the beta gate (like `GET /v1/me/status`), range ≤ 400 days.
- `MORNING_SCORE` with the stance (A3): new body keys, same category, same title; the old keys stay for builds and
  flags without the brief.
- `COACH_GUARDRAIL`, a new category: at most once per guardrail period, never in quiet hours, no health value in
  the text. Sender: not assigned to A2/A3 in the build brief (question for the owner).

## Needs the user

Nothing to run for A1 (docs and wire types; `deploy.yml` deploys no behaviour change). The January privacy version
must name the decision log (D361, `privacy-note.md`). Owner questions are in the PR body.
