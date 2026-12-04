RFT-170 · package A3 of the coach build: the loop closes. Contract on main: #316 (A1, D358–D361), #321 (A2, D376).
Plan, design and the review record: `docs/work/2026-12-03-coach-loop/` (`plan.md`, `design.md`, `review.md`).

## What changes

- **Fuel term** (D360): `fuel_low` only through the gate (2 of the last 3 days credible, complete, with a frozen plan), from `avail` on complete days, D − 1's `underfueled_high_strain` tag, or the balance against `ref` (the rule-independent plan; E16). −1.0 on both ends, total shift floored at −2.5; the fresh +1.0 is dropped on a fuel-low day. `eat_to_plan` days, fuel reasons, guardrails with `since`.
- **The owner's rest-day rule** (D360): one signal never moves a fat-loss deficit; two of {`load_above_usual`, `recovery_low` (R < 34), `fuel_low`} halve it (`loosened`, M − deficit/2), three pause it, `avail` `RED` alone pauses it. Protein constant, carbohydrate first, fat at its floor; the class from the target only sets the carbohydrate ceiling within the energy. Frozen rows save the macro fit (`fit`, `recovery_off_fit`, `protective_fit`, `protective_recovery_off_fit`); the N2R budget and the evaluation keep reading the rule-independent plan. `GET /v1/coaching/daily-briefing` serves the same variant while the flag is on.
- **Served now:** Jonas `ease` 6.7–10.7, deficit `loosened` 2,900 / 182 / 398 / 64, `deficit_signals` [`load_above_usual`, `fuel_low`]; the guardrail example `recover` 6.0–10.0 with its `availability_red` guardrail. The golden test's A3 mask table is gone (D376 amended: closed by A3).
- **Decision log** (D361, D379): `internal/coach` assembles the brief for the api, the daily-briefing variant and notify. scoring enqueues a due marker and grant-bound pending work with the existing `scored` outbox event (morning hook; an end-of-day step after the scoring pass, 3-day lookback); notify drains it under `lockApply` (pending grant = current = the brief's, naming the log), the outcome only updates; withdrawal deletes rows, pending work and guardrail claims; re-consent rebinds; merge drops the source's pending; 399-day guard, 400-day retention. `GET /v1/coach/decisions` (whatever the flag, outside the beta gate, no `grant_id`). `model.NamesCoachDecisions` is empty, so **no row is written for anyone** until the January privacy version names it.
- **Notifications** (D358, D380): `MORNING_SCORE_BODY_BRIEF` by flag (one key, no argument; still one morning notification; the five-stance payloads byte-equal). `COACH_GUARDRAIL` once per YELLOW/RED period (YELLOW→YELLOW and YELLOW→RED sequences byte-equal), delivered now or never, never deferring the event, never logged next to a user, claims pruned after 61 days; the category is served per account with the flag.
- **Codex r1 on #324** (fix round 1; each finding shown red on CI first, draft #326, run 47184309005):
  1. *Failed morning enqueue moved the consent cutoff:* `UpsertDailyScore` writes the due marker in the first-recovery statement; the enqueue admits against the stored `due_at` and sets `emitted_at`; the sweep retries unemitted markers (D379).
  2. *Frozen 1.2.0 plans bypassed the RED pause (safety):* the brief rebuilds a legacy row's fit (`periodization.RebuildFit`, read-only, live walk); without a usable fit, `avail` RED still pauses at a fail-safe energy never below maintenance. E18 (d) and (c) through a real 1.2.0 JSON row (D360).
  3. *Guardrail dedup:* `coach_guardrail_periods` (0101) tracks the period until a GREEN day (a GREEN anywhere in the window counts; UNKNOWN keeps it; a gap over 14 days drops it); erased on withdrawal, merge, deletion; pruned after 15 days unseen (D380).
  4. *Quiet hours:* a fresh clock right before the claim and the send; a claim made just before quiet hours is given back with its period (D380).
  5. *Flag off:* no new rows, but existing rows get their outcomes; the sweep no longer reads the flag (D379).
- **Codex r2 on #324** (the last round; each finding shown red on CI first, draft #328, run 47201573475; supersedes r1 items 2–4 where they differ):
  1. *Quiet hours after the binding read:* the day and quiet hours are read again after each device's binding read and before a resend; a delivery the gate stopped with no device accepting gives the claim and its period back (D380).
  2. *No timeout on a guardrail period:* the 14-day gap rule and the 15-day prune are gone; one alert per period until a GREEN day, through any sync gap; the period is observed on every served brief, also when the category is muted or no device is registered (D380).
  3. *Late observations:* an observation needs the current grant and is ignored when older than the claim (D380).
  4. *Legacy fit:* the walk's mass counts only when it reproduces the 1.2.0 row with no slack; otherwise a held fit at the row's validated maintenance (carbohydrate held at the frozen grams, the plan's own class). RED never serves above maintenance: E18 2,300 kcal / 156 g protein on both paths (was 2,443.75 on the fallback); 2,172.22 without a validated maintenance (D360, SCORING.md).
  5. *Late naming grant:* the stored due moment gates new rows only; a surviving row's outcome is admitted under the current naming grant (D379).
  Owner decisions recorded: `avail` RED alone pauses the deficit (confirmed 2026-12-03, D360); quiet hours win over the guardrail push (D380).
- **#321 Codex r2 residual:** `TestFrozenShownVsRecoveryOff` reads a frozen row whose shown and `recovery_off` plans differ with `recovery.checkin` on and off: exact target each time, each equal to the live walk.

## Numbers

Migrations 0097 (`coach_decisions`, `coach_decision_pending`, `coach_decision_due` with `emitted_at`; RLS, grants), 0100 (notify's read grants for the brief) and 0101 (`coach_guardrail_periods`; RLS, notify and api grants). Decisions D379, D380; D376 amended. Coaching version 1.2.0 → 1.3.0 (still seeding). **No scoring `ModelVersion`, no rescore, no stored score moves** (scoring goldens unchanged).

## Tests

Every `SCORING.md` vector is a test: E18 a, a-with-session, b, c, c′, d (rows 1 and 2), F2's fuel block (`TestBriefDeficitVectorsE18`, `TestBriefDeficitF2FuelBlock`); F2, F5, E1–E4, E8, E11–E17 (`TestCoachBriefFuelTermVectors`, `TestCompleteAvailabilityE15d`); the −2.5 floor (`TestCoachBriefShiftFloor`); single signals never move (`TestBriefDeficitSingleSignalsNeverMove`); protein equal on every variant. Through the store: F2, F5, E11, E16 (both), E17, E17b. D361's scenarios: `TestCoachLogWithdrawRegrantReplay`, `TestCoachLogOutcomeAcrossReconsent`. **No local Postgres was available in the session** (every Postgres binary was refused, Codex's sandbox too), so CI's postgres:17 ran the database tests first. Round 1 found four test-rig bugs and a compose anchor (8d9aabcb, rigs only, no production code); round 2 failed only the coverage gate (`internal/coach` at 30.8 % because the moved code is covered through `cmd/api`), fixed by unit tests to 100 % (51458140).

## Review

Behaviour first (lead), then security-privacy-reviewer (1 blocker: guardrail log lines next to `user_id`; fixed and re-verified, no blocker), then code-reviewer (1 blocker: three migration tests pinned notify's old privileges; fixed). Every finding verified before fixing: `review.md`. Codex r1's fix round was reviewed by code-reviewer and security-privacy-reviewer (no blockers; an unobserved GREEN day and a failed release that retried the event, both fixed with tests; docs amended).

## On merge (`deploy.yml`)

1. The migrate job applies 0097, 0100 and 0101.
2. api, scoring and notify roll (notify gets `PRIVACY_POLICY_VERSION` from `config.env` and 512 MiB; it refuses to start without the version).
3. No Pub/Sub topology change, no Terraform change. The site job is unaffected.

Behaviour on merge: only accounts on `today.recommendation`'s allow-list see the fuel term, the variants, the brief body and the guardrail push. No decision row is written for anyone.

## Owner steps

1. Before widening `today.recommendation`: an app build with `MORNING_SCORE_BODY_BRIEF` and `COACH_GUARDRAIL_*` strings (A4).
2. The January privacy version must name the decision log, notify's reads of Nutrition, check-in and status data, the guardrail claims (61 days), the guardrail period (alert day and last-seen day; ended by a GREEN day, deleted then or on withdrawal, merge or account deletion; no timeout), the per-day due markers (every scored account, 7 days, kept across a withdrawal so it can be enforced) and the guardrail push via APNs; an Art. 15 access answer lists the period and the markers (they aren't in the export); then add the version to `coachDecisionPolicyVersions` and `athleteStatusPolicyVersions` in the same PR as the text.
3. Optional check after the deploy: `cd infra/gcp && terraform plan` → "No changes".

## Open questions

- **The sex rule for load** (A2's finding, not changed here): the brief's load ignores sex, while `GET /v1/days` applies the Strain sex rule (`StrainSex(user)`). Both naming lists are empty, so nothing differs today; once a version names sex for Strain only, an account with rated workouts can see a different `form_state` and `yesterday.strain_target` in the brief than in the day read. Decide with D375's open item before any Strain-sex version ships.
- **Quiet hours win (owner, 2026-12-03; D380):** with `MORNING_SCORE` muted and quiet hours covering the first morning sync every day, the guardrail push never sends (the brief still lists the guardrail). A4's notification settings may revisit it.
- **Legacy 1.2.0 rows that can't be rebuilt** (a weight backfilled after the capture): a held fit at the row's validated maintenance (E18 under RED: 2,300 / 156 / 224.75 / 86.33); no class from the target for them (it needs the mass) (D360). Only days captured before the deploy.
- **"First final"**: the due moment is the `MORNING_SCORE` hook because `final` isn't implemented in Go (D379).


