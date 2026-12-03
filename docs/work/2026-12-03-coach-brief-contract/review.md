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
4. No log, no signal: fewer than 2 counting days → no shift, fuel `missing`.
5. The balance reads the rule-independent plan; the N2R budget and the adherence evaluation keep reading it (no
   stored N2R score moves).
6. The status and the decision log count only under their naming consents; `outcome.athlete_status` likewise.
7. The morning push never sends `recover` or `paused` wording; no brief value in logs, metrics or event payloads.
8. The decision row is idempotent on `(user, day)`; a withdrawal deletes the rows in the same transaction; rows older
   than 400 days are deleted.
9. No field reads the entitlement; no field reads `sex`.

## Round 2 (re-verify, 2026-12-03)

- security-privacy-reviewer: no blocker; all fixes hold; SPR4 decline accepted (relies on the owner keeping the flag on its allow-list until January: in STATUS). New: `paused` now sends `MORNING_SCORE_BODY_BRIEF_HOLD_NO_RANGE` (a readiness key could say "a good day to push" to a sick user); privacy note: "RYFT has no tool that shows your record to its staff". Both applied.
- code-reviewer: CR1, CR2, CR5, delta arithmetic, push table all clear. New: the stale fixture now serves yesterday's plan as served now (2305 kcal, fat 83); the decision outcome's `final_at` moved after the next day's first final scoring; the Swift comment and `outcome` wording say "until the day is over". Applied.
- After the fixes: `make check-api-doc` and `make check-swift FIXTURES_ONLY=1` green; `go test ./...` green.
