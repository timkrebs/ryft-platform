# A1 · Build hand-backs and review

## Hand-backs (2026-12-03)

### api-contract-owner
- API.md: the Coach section (`GET /v1/coach/brief`, `GET /v1/coach/decisions`), push (`MORNING_SCORE` brief keys,
  `COACH_GUARDRAIL`), Screens rows, Errors rows, Conventions open enums, consent withdrawal deletes the decision log,
  Swift mirror, changelog row 2026-12-03. Go wire types `model/coach_brief.go` (types only), `contractTypes`, schema
  snapshots. `scripts/check_swift.sh` gains an offline first step (`scripts/swift/CheckFixtures.swift`) and
  `FIXTURES_ONLY=1`.
- Deviations: Jonas energy 2662 (Atwater-exact); `delta` is against yesterday's morning plan, while
  `yesterday.energy_target_kcal` is the target the day closed with; push args follow the existing locale rule;
  `quality: missing` reserved in reasons; decisions default range 30 days, oldest first.
- Checks: `go vet`/`go test ./internal/model/` ok; `make check-api-doc` ok; `make check-swift FIXTURES_ONLY=1` ok.
- Questions: who sends `COACH_GUARDRAIL`; withdrawal deletes the decision log (D361); consistency with SCORING.md.

### scoring-scientist
- SCORING.md → Daily brief (D359, D360). Margin `max(300 kcal, 15 % of the mean plan target)`; ≥ 2 of the last 3
  completed days credible and complete; the balance against the frozen plan; −1.0 kept, −2.5 kept as a guard; a
  fresh +1.0 dropped on a fuel-low day; RED cap 10.0, 4.0 wide, fuel shift first; class midpoint < 9 → ZONE2_LOW
  else MODERATE; usual wake = median of the last 7 days (≥ 3 nights); bedtime window = full-need bedtime rounded down
  to the quarter hour, + 30 min.
- Differences from plan.md: Jonas's `deficit_reason` `fuel_low` holds only with availability GREEN (D344: no deficit
  without GREEN); levers F3, F7 `sleep_window`, F5 `eat_to_plan` (days null) + `sleep_window`, F9 `check_in` only.
- No model bump. A3 keeps the N2R budget and the adherence evaluation on the frozen plan.

## Lead reconciliation of the hand-backs

- Fixtures aligned with SCORING's levers: F3 gains `sleep_window` (and a sleep window: 4 nights give a usual wake
  time), F4 `paused` has none, F5 `eat_to_plan` with `days` `null` and `clears_when.days` `null`, F7 `sleep_window`.
- F5 shift is `["fuel_low", "availability_red"]`: RED counts as fuel low, the fuel shift applies before the cap.
- F3's plan has `deficit` `none` (a deficit needs availability GREEN, which needs 7 credible days; no food log).
- Jonas keeps `deficit_reason` `fuel_low`: his frozen plan's availability is GREEN (7-day window), stated in the
  caption. SCORING F8: the class comes from a session. `coaching_version` example 1.2.0 (after #314).
- `make check-api-doc` and `make check-swift FIXTURES_ONLY=1` green after the edits (CheckFixtures gains the lever
  and shift assertions).

## Review round 1 (read-only, 2026-12-03)

### code-reviewer
1. Blocker: "recover ⇒ shift has availability_red while a range exists" is false when the cap does not bind (E4:
   R 20, RED → 5.0–9.0, shift `fuel_low` only). The push section's "a recover brief always has a range" is false too.
2. Blocker: "recovery missing ⇒ levers hold check_in" contradicts "paused ⇒ no levers" (sick and no recovery).
3. Should fix: Go nil slices marshal to `null`; the schemas mark lists nullable; the mirror's arrays are not
   optional. Nothing enforces "a list is []".
4. Should fix: SCORING F9 "no flag" is read as the check-in flag, yet it has `check_in`.
5. Should fix: fixture bedtimes equal `wake − need` (100 % efficiency); SCORING uses `wake − need ÷ efficiency`.
6. Should fix: F1/F6 deltas raise energy by the carbohydrate change, while SCORING says the class from the target
   leaves energy alone.
7. Should fix: gaps for A2/A3: "yesterday's brief" for stale undefined; "the plan as served yesterday morning" is
   stored nowhere; "final" means two things in D361; which recovery `recovery_*` reports.
8. Nit: D359 vs SCORING on `eat_to_plan` `null` ("only").
9. Nit: "15 % is the largest round share" is false (16 % also keeps 2 days).
10. Nit: F8 "recorded" run vs a log row written at 06:38.
11. Nit: neither check catches a missing nullable key; the Swift step is not in CI.

### security-privacy-reviewer
1. Blocker: `MORNING_SCORE_BODY_BRIEF_PAUSED` on the lock screen reveals that a status is set (D332: no status in
   push text).
2. Blocker: `outcome.athlete_status` must be a counted status only; `NamesCoachDecisions` ⊆ `NamesAthleteStatus`.
3. Should fix: `recover` ⇔ availability RED, so "Recover today" on the lock screen reveals the guardrail.
4. Should fix: the brief (the fuel term reads the food log) is served without a consent that names it.
5. Should fix: retention "while the account exists" vs a 400-day export window and the default of 30 days.
6. Should fix: "support" and "the model's memory" go beyond the privacy note (operator access; a new processor).
7. Notes for A3: outbox payload only user and day; consent re-check under the account lock; withdrawal deletes in
   the same transaction; account merge; backups in the privacy text.

## Verified (before fixing)

| Finding | Reproduced | Action |
| --- | --- | --- |
| CR1 recover ⇒ `availability_red` | Yes: SCORING E4 (R 20, RED) gives 5.0–9.0 with `fuel_low` only | Bullet now: `max` ≤ 10.0, `availability_red` only when the cap lowered it; push row rewritten |
| CR2 `check_in` vs paused | Yes: sick + no recovery | Bullet: unless `paused`, and only while `recovery.checkin` is on |
| CR3 nil lists → `null` | Yes: `encoding/json` marshals a nil slice as `null`; the mirror's arrays are not optional | A2 invariant (below): every list non-nil, a marshal test per brief; types stay plain |
| CR4 F9 "no flag" | Yes, ambiguous | SCORING F9: "check-ins on, fuel not low" |
| CR5 bedtime vs efficiency | Yes: F1 23:00 = 06:45 − 465 min | Every fixture recomputed at efficiency 90 (F1 22:00–22:30 … F9 22:00–22:30); `CoachRecover` text states the planner's formula |
| CR6 F1/F6 energy | Partly: the rule is energy delta = today − yesterday's target; F6 already obeyed it, F1 and F2 did not | One definition: `delta` against yesterday's plan as served now (= `yesterday.energy_target_kcal`); F1 +90 kcal (+40 g carb, −8 g fat), F2 +12 kcal (+60 g carb, −25 g fat, as the plan's illustration) |
| CR7 gaps | Yes, four | stale = computed now for yesterday; delta defined as above; D361 "final" split into the row (D first final) and the outcome (D over); `recovery_*` reports `R_shown` |
| CR8 "only" | Yes | D359 |
| CR9 15 % "largest" | Yes (16 % keeps 2 days too) | SCORING sentence corrected |
| CR10 F8 recorded vs 06:38 | Yes | "planned" |
| CR11 missing nullable keys | Yes, a limit of both checks | Accepted for A1; A2's marshal tests (below) close it for the server |
| SPR1 PAUSED on the lock screen | Yes: D332 forbids a status in push text | `paused` sends the readiness keys; key removed |
| SPR2 outcome status | Yes | `CoachOutcome.athlete_status` counted only; D361: `NamesCoachDecisions` ⊆ `NamesAthleteStatus` with a test |
| SPR3 recover on the lock screen | Yes: recover ⇔ RED | `recover` sends `_EASE`; key removed |
| SPR4 consent gate on the read | Does not hold as a defect | Declined in D361: covered data like D331, the status and the log under their own consents, the flag held at the allow-list until the January version (owner) |
| SPR5 retention | Yes | 400 days; export asks `from` = today − 399 (API, D361, privacy note) |
| SPR6 support, phase 2 | Yes | D361: aggregate-only calibration, no operator reads, phase 2 only under C1's AI consent; privacy note |
| SPR7 notes for A3 | Yes | D361: event carries account and day only, consent re-checked under the lock, merge rule; backups in the privacy note |

## Invariants A2 and A3 must pin with a test (for their `.codex-prompt.md`)

1. Every list of `CoachBrief` and `CoachDecision` marshals as `[]`, never `null` (a marshal test over each of the
   nine fixture states); every nullable field is present.
2. A `null` recovery is `missing`, never zero, never `build`; overall `low` is never `build`.
3. Fuel never raises the range; total shift ≥ −2.5; RED caps at 10.0 after the fuel shift.
4. No log, no signal: fewer than 2 counting days → no shift, fuel `missing`, **never `recover`, `guardrails` `[]`,
   no fuel reason, no `COACH_GUARDRAIL`, whatever the plan's availability or yesterday's tag** (E15a–c). **The
   brief's availability reads complete days only** (E15d: the gate open, the plan `YELLOW`, the brief `UNKNOWN`).
5. The balance reads the rule-independent plan (`ref`), **never `yesterday.energy_target_kcal`** (E16); the N2R
   budget and the adherence evaluation keep reading it (no stored N2R score moves).
6. The status and the decision log count only under their naming consents; `outcome.athlete_status` likewise. **The
   fuel pillar is read only under `n2rConsent`'s check** (E17: withdrawn → 200, `fuel` null, `setup.missing`
   `consent`, fuel `missing`, D331's range). **Every producer (api, notify, scoring) calls one shared check**, with
   `PRIVACY_POLICY_VERSION` in each template that produces brief data and its `check_cloudrun.py` rows. **The same
   check withholds `yesterday`'s projection** (E17b: stored range → D331's, stance and intake `null`, no fuel effect).
7. **Every brief sends `MORNING_SCORE_BODY_BRIEF` without arguments, whatever the stance** (the payload table at
   recovery 72: five stances, byte-equal); no brief value in logs, metrics or event payloads. `COACH_GUARDRAIL` once
   per guardrail period (`YELLOW` or `RED`, either), on the first day the brief lists it; `YELLOW` → `YELLOW` and
   `YELLOW` → `RED` give byte-equal notification sequences.
8. The decision row is idempotent on `(user, day)`; a withdrawal deletes the rows **and the pending records** in the
   same transaction; **the writer needs the admitting grant (`sameGrant`) under the lock, a grant admits only days
   that fall due after it, the outcome only updates, a merge drops the source's pending records: write → withdraw →
   regrant → replay and end-of-D fallback → export `[]`; a re-consent without a withdrawal rebinds pending records
   (outcome queued under A, accept B, deliver twice → one outcome)**; rows older than 400 days are deleted, and a redrive older
   than that is refused.
9. No field reads the entitlement; no field reads `sex`.
10. The class from target goes through `periodization.Plan`: it may raise energy and pause a deficit with
    `macro_floors` (E18: 2,300 kcal, 304 g, `macro_floors`); pause order plan reasons → `fuel_low` → `macro_floors`.

## Codex r1 (adversarial, 2026-12-03; pasted by the architect)

Verdict needs-attention at 6956b6e: four high, two medium. Owner decisions of 2026-12-03 written in with the fixes:
A3 sends `COACH_GUARDRAIL` (D358, D361, API push section); `today.recommendation` stays allow-list-only until the
January privacy version is live (D358, STATUS).

### Verified (before fixing)

| # | Finding | Holds? | Why |
| --- | --- | --- | --- |
| 1 | Incomplete intake can lower the target | Holds | `periodization.CheckAvailability` filters on `energy.CredibleIntake` only and never reads `IntakeConfirmed`, so 7 credible, incomplete days with low carbohydrate on a high-strain day give `YELLOW`; SCORING's fuel term rule 1 had no day count, rule 2 needs only D − 1, and stance rule 2 took `RED` unconditionally |
| 2 | The API feeds the served variant into the fuel rule | Holds | API.md `CoachYesterday.energy_target_kcal` ("served now", variants included) was called "the `ref` of the fuel term's balance"; SCORING `ref` and D360 exclude the brief's variants. Codex's arithmetic reproduces (−320 vs 330; −520 vs 360) |
| 3 | A delayed replay recreates erased history | Holds | D361 re-checked only the *current* policy under the lock; D332 binds a write to its admitting grant (`sameGrant`, D319). After withdraw + regrant the old event passes and `(user, day)` is free |
| 4 | Fuel computed after Nutrition consent is withdrawn | Holds | `n2rConsent` (cmd/api/nutrition.go) forces the consent check on every Nutrition coaching route whenever a privacy version is configured; the brief read the same plan and food log ungated, and the allow-list does not check consent |
| 5 | Recovery % and capped range disclose RED | Holds | At 72 the lowest ordinary range is 8.7–12.7 (both shifts); `recover` gives 6.0–10.0. Same class: `paused` sent `HOLD_NO_RANGE` where an ordinary non-calibrating day at 72 has a range |
| 6 | Class from target can break the saved deficit | Holds | Reproduced against `periodization.Plan` (throwaway test, deleted): `REST` 1,955 kcal / 224.75 g; `MODERATE` 2,300 kcal / 304 g / fat 51.1 g / `macro_floors`. #314 (7c477e24) changes only `fuelingMinimumG` for race days, not this path |

### Fixes

| # | Change | Pinned by |
| --- | --- | --- |
| 1 | SCORING: `gate` input (plan + ≥ 2 counting days) before every fuel signal; stance rule 2 needs it; gate closed → no `fuel_low`, no `recover`, `guardrails` `[]`, no fuel reason. API `shift`, guarantees; D359, D360; `COACH_GUARDRAIL` only for a listed guardrail | Vectors E15a (`YELLOW`), E15b (`RED`), E15c (tag alone): `hold`, 10.0–14.0, fuel `missing`; CheckFixtures: fuel `missing` ⇒ not `recover`, no fuel shift, no guardrail, no fuel reason; `recover` ⇒ fuel `measured` |
| 2 | API `energy_target_kcal` no longer the balance reference; SCORING `ref` says so; D360 | Vector E16 |
| 3 | D361: pending work bound to its admitting grant in private DB state beside the outbox row, `sameGrant` under the lock, withdrawal deletes pending records; API decisions text | A3 test write → withdraw → regrant → replay → `[]` (invariant 8) |
| 4 | SCORING `plan` input under `n2rConsent`'s check; API route text, `setup.missing` `consent` (open value; Swift `CoachSetupNeed.consent`, Go comment); D358 bullet, D361 decline narrowed | Vector E17; CheckFixtures: `consent` ⇒ `fuel` null |
| 5 | First pass: `ease`/`recover`/`paused` → `EASE_NO_RANGE`. Re-verify showed it incomplete (below), so final: one argument-free `MORNING_SCORE_BODY_BRIEF` for every stance; the five per-stance keys (never served) removed; example, strings, changelog, D358, D361, privacy note | API payload table at recovery 72 (five stances byte-equal), invariant 7 |
| 6 | SCORING Class from target: through `periodization.Plan`, may raise energy and pause with `macro_floors`; pause order; API `session_class_source`; D360 | Table E18 (four rows, pinned against the solver) |

## Round 2 (re-verify, 2026-12-03)

- security-privacy-reviewer: no blocker; all fixes hold; SPR4 decline accepted (relies on the owner keeping the flag on its allow-list until January: in STATUS). New: `paused` now sends `MORNING_SCORE_BODY_BRIEF_HOLD_NO_RANGE` (a readiness key could say "a good day to push" to a sick user); privacy note: "RYFT has no tool that shows your record to its staff". Both applied.
- code-reviewer: CR1, CR2, CR5, delta arithmetic, push table all clear. New: the stale fixture now serves yesterday's plan as served now (2305 kcal, fat 83); the decision outcome's `final_at` moved after the next day's first final scoring; the Swift comment and `outcome` wording say "until the day is over". Applied.
- After the fixes: `make check-api-doc` and `make check-swift FIXTURES_ONLY=1` green; `go test ./...` green.

### Re-verify of the r1 fixes (read-only, 2026-12-03)

**code-reviewer:** 1, 2, 3, 4, 6 OK (E18 and E15–E17 arithmetic checked against `plan.go` and D331; the removed
`MORNING_SCORE_BODY_BRIEF_EASE` is referenced nowhere, `../app` included). 5 partly: "`ease` is ordinary at every
recovery" holds only with the fuel pillar `measured` (rule 3 needs `fuel_low`); without it, "72 % · Ease" can only be
`paused`. New: S1 API push table (~L1811) still says the `COACH_GUARDRAIL` sender is unassigned; S2 pr.body.md stale
(23 vectors, range, gate, sender question); S3 `since` vs a flapping gate (the push never or repeatedly sent); S4 gate
closed but the plan shows `deficit_reason` `availability` with no guardrail (say so; fill E15b). Nits: F1/F6 macros
not solver output; D358 bullet order splits "`day` is optional"; D358 "the range" for every stance; E15a's `YELLOW`
cause; `fuel_low`/`underfueled_yesterday` `value` "against the plan" → `ref`; "profile never read" vs `setup`;
SCORING "nothing else in the plan changes". Owner question: E18 means a target-`MODERATE` rest day pauses that
fat-loss deficit.

**security-privacy-reviewer:** A not closed: a fresh enqueue after a same-day regrant (the "end of D" fallback)
rebuilds an erased day; the outcome write must only update a row with the same grant; merge must drop the source's
pending records; "beside the outbox row" reads as a relayed-then-deleted column (a separate keyed record, deleted on
write; refuse days older than today − 399). B closed on the read; gap for A3: notify and scoring compute the push,
`COACH_GUARDRAIL` and the log row but have no `PRIVACY_POLICY_VERSION` (one shared check, the env, its
`check_cloudrun.py` rows). C not closed (blocker for A3): as code-reviewer 5, plus a `hold` range minus D331's base
shows the −1.0 fuel shift, which with a `COACH_GUARDRAIL` the same morning names `availability_yellow`. Nits: the
allow-list rule in the flag table and the brief section; D359 line length.

### Verified (re-verify findings) and fixes

| Finding | Holds? | Fix |
| --- | --- | --- |
| CR5 / SPR-C `ease` is not ordinary at every recovery | Holds: rule 3 needs `fuel_low`, which needs the gate; without a food log `ease` at R ≥ 34 is only `paused`. A `hold` range 1.0 below D331's base shows the fuel shift | One argument-free `MORNING_SCORE_BODY_BRIEF` for every stance (API push section, payload table of five stances at 72; D358, D361; privacy note §10). Mapping `paused`/`recover` to `hold` was rejected: "keep your usual routine" to someone sick or in a guardrail |
| SPR-A fresh enqueue after a same-day regrant | Holds (the end-of-D fallback) | D361 items 1–5: a separate pending table keyed `(user, day, kind)`; a grant admits only days due after its `granted_at`; writer deletes the record, refuses days older than today − 399; outcome update-only on a same-grant row; merge drops source pending records |
| SPR-B producers outside the api | Holds: `PRIVACY_POLICY_VERSION` only in `deploy/run/api.yaml` and `ingest.yaml` | D358: one shared check, the env and `check_cloudrun.py` rows for every producer (A3) |
| CR S1 push table sender | Holds | "sent by package A3" |
| CR S2 pr.body.md stale | Holds | Rewritten |
| CR S3 `since` vs a flapping gate | Holds | `since` = first day of the plan's availability period; push on the first listed day, once per period; a gate-closed day neither starts nor ends it |
| CR S4 plan pause without a guardrail | Holds | API guarantee text; E15a/b fuel cells |
| Nits | Hold | `ref` in the `fuel_low`/`underfueled_yesterday` values; `setup` without consent; D358 bullet order; E15a's cause; "nothing else changes" scoped; examples' grams and kcal labelled illustrative; allow-list rule in the flag table and the brief section; D359 wrapped |
| Owner question E18 | Recorded | SCORING after the E18 table, D360, PR body |

### Round 3 (re-verify, 2026-12-03)

- security-privacy-reviewer: C closed (one body; guardrail timing leaks nothing new). A not closed: a late first
  final scoring after the end of D could move the due moment past a regrant; merged rows and a re-consent lost the
  outcome. B closed; producers should `RequirePolicy`. Privacy note §10 contradicted `COACH_GUARDRAIL`; the period
  had two definitions. Fixed: due moment = the earlier of first final and end of D, fixed once passed; outcome
  updates any existing row under a current naming grant; merged rows take the target's grant; producers call
  `RequirePolicy` (D358); §10 names the guardrail notification; one period definition (API push table and section).
- code-reviewer: items 2–6 OK. Item 1: D361 "No outflow" still opened with the superseded rule; STATUS said "`ease`
  pushes without a range" and "brief keys"; Swift comment cited D360 for `COACH_GUARDRAIL`. All fixed.

## Codex r2 (adversarial, the last round; 2026-12-03, pasted by the architect)

Verdict needs-attention at a5dc62bc: two high, two medium. No r3: the architect checks the diff, the owner merges.

### Verified (before fixing)

| # | Finding | Holds? | Why |
| --- | --- | --- | --- |
| 1 | Two complete days still let incomplete logs lower the target | Holds | The r1 gate counts complete days, but `avail` stayed the plan's `CheckAvailability`, which never reads `IntakeConfirmed`. Reproduced (throwaway test against `periodization.CheckAvailability`, deleted): 80 kg, FFM 60, D − 2/D − 1 complete at 2,300 kcal and 300 g, D − 7 … D − 3 incomplete at 2,000 kcal and 150 g, D − 5 high strain → `YELLOW` (`low_carbohydrate_availability`, 2.41 g/kg, EA 34.8). Gate open → rule 1 fires → `ease` 9.0–13.0 at R 60. With incomplete days passed as unlogged → `UNKNOWN` |
| 2 | Yesterday's stored recommendation bypasses the Nutrition check | Holds | API `CoachYesterday`: `strain_target` and `stance` from the decision log, `energy_*` from the plan and food log, with no consent condition; D361 deletes rows only on withdrawal, so a policy rollover keeps the RED row and its 6.0–10.0 while today's `fuel` is `null` |
| 3 | Re-consent strands a queued outcome | Holds | D361 item 3 needs `sameGrant` (pending record's grant = current grant); accepting B without a withdrawal changes the current grant, so the outcome record bound to A is refused forever, while item 4 promises the outcome survives a re-consent |
| 4 | The guardrail push exposes a severity change | Holds | API push table and section: "a change from `YELLOW` to `RED` starts a new period", so `YELLOW` → `RED` sends a second `COACH_GUARDRAIL` where `YELLOW` → `YELLOW` sends none |

### Fixes

| # | Change | Pinned by |
| --- | --- | --- |
| 1 | SCORING `avail` = `CheckAvailability` (unchanged) with every day lacking `intake_complete` passed as unlogged (7 complete days or `UNKNOWN`); the plan's own availability still shapes the plan only; fuel-term text, tag bullet, vector defaults; API `shift`, new guarantee (a guardrail ⇒ fuel `measured`; `deficit_reason` `availability` can come with `guardrails` `[]` while fuel is measured); D360 bullet, D359 stance | Vector E15d (pinned against `CheckAvailability`): `hold`, 10.0–14.0, high, `guardrails` `[]`; CheckFixtures: guardrails non-empty ⇒ fuel `measured` |
| 2 | The Nutrition check covers `yesterday`: `strain_target` → D331's range for yesterday, `stance`/`energy_kcal`/`energy_target_kcal` `null`, `effect` load only; the row stays stored and exported. SCORING `plan` input; API field rows, a paragraph, the guarantee, the Swift comments, changelog; D358 | Vector E17b (retained `recover` 6.0–10.0 at R 58 → 9.8–13.8, `stance` `null`, `effect` `[]`); CheckFixtures: `consent` ⇒ yesterday's stance and intake `null`, no fuel effect |
| 3 | D361 item 4: the transaction recording a new grant rebinds the account's pending records to it when its version names the log (deletes them when it does not); a record that exists survived every withdrawal, so nothing erased is rebuilt and no new day is admitted | A3 test (D361): row, outcome queued under A, accept B, deliver twice → one row with one outcome; the withdrawal replay tests stay |
| 4 | Guardrail period = the run of days the brief's `avail` is `YELLOW` or `RED`, either; only `GREEN` ends it; `UNKNOWN` and gate-closed days neither start nor end it; `since` is its first day. API push table and section, `CoachGuardrail.since`, changelog; D358 | A3 test (API push section, D358): `YELLOW` → `YELLOW` vs `YELLOW` → `RED`, byte-equal notification sequences, one `COACH_GUARDRAIL` |

## The owner's rest-day rule (2026-12-03): code-reviewer

Amendment: no blanket rest-day pause; the deficit moves only on coinciding signals (`load_above_usual`, `recovery_low`,
`fuel_low`: two → loosened by half, three → paused, `signals`), `avail` `RED` pauses on its own (architect's reading,
owner to confirm); protein constant, carbohydrate first; the target class only a carbohydrate ceiling within energy.
Written by scoring-scientist (SCORING, D360, plan.md, STATUS) and api-contract-owner (API, Swift, Go, schema,
CheckFixtures). No blocker; arithmetic of (a)–(d), (c′), F2, F5, E2, E8, E16 checked by hand against `Plan`.

| # | Severity | Finding | Fix |
| --- | --- | --- | --- |
| 1 | should fix | `pr.body.md` still describes the first draft (class through the solver, E18's pause) | Lead rewrites the PR body; asks the owner to confirm the RED guard |
| 2 | should fix | API.md 3639/3651: "`macro_floors` only for the class of a planned or recorded session" is wrong: the frozen `REST` plan can hit it (50 kg, FFM 40, base 1,400) | SCORING's wording: the session-derived class, `REST` included, never caused by the target class |
| 3 | should fix | `CoachFuelDelta.reason` `fuel_low` can no longer be produced | Drop it (never served) in API, Go comment, Swift; SCORING's "first draft's `fuel_low` reason" names `deficit_reason` |
| 4 | nit | API 3640/3657 "recovery below 34" should say `R` (withheld while `short_history`; the reason code reads `R_shown`) | Name `R` |
| 5 | nit | plan.md:59 `delta.reason` lacks `deficit_loosened` | Add |
| 6 | nit | STATUS.md:15 names "the class table", gone | Name vectors (a)–(d) and F2 |
| 7 | nit | D360's formula lacks SCORING's `max(Cc, …)` | Match SCORING |

All seven fixed (2–4 by api-contract-owner; 1, 5–7 and SCORING's "first draft's" line by the lead).
`make check-api-doc`, `go vet ./...`, `go test ./internal/model/... ./internal/periodization/...`,
`make check-swift FIXTURES_ONLY=1` green.
