# A2 review (RFT-170)

## Lead's behaviour review of the Codex draft (before the reviewers)

| # | Finding | Verified | Action |
| --- | --- | --- | --- |
| L1 | The route had its own auth chain and a private user loader (`CoachBriefAccount`): a deleted account got `401 unknown_user` instead of the shared loader's answer, and the brief's user lacked fields the shared gates read. The brief asked for "exactly like `GET /v1/days`". | Read `main.go` and `EnsureUser` | Removed; the route sits on the shared `/v1` chain. Store tests use `EnsureUser(MustExist)`; the SQL-trace test skips the shared loader's query |
| L2 | `n2rConsent` middleware gained `n2rConsented(user) \|\|`: redundant (same predicate as `gate.Consent`'s pass), a diff on a Nutrition gate for nothing | Read `gate.Consented` | Reverted; the helper stays for the brief |
| L3 | Rules vs SCORING (stance order, tenths, the −2.5 floor, the recover cap, R vs R_shown, overall confidence, lever order, wake median, quarter-hour floor, the gate's counting days) | Read `scoring/brief.go` line by line against SCORING → Daily brief | Hold |
| L4 | Invariants 1, 3, 4, 5, 8, 9, 10 | Read the path: pure rules, gate closed without 2 counting days, null recovery → missing/low, no entitlement, no model call, fixed error bodies, codes only | Hold |

## code-reviewer

| # | Severity | Finding | Verified (before fixing) | Action |
| --- | --- | --- | --- | --- |
| C1 | blocker | `coach_brief_test.go` inserts `daily_scores` without `calibrating`; the column defaults to `true` with a NULL reason, so the wearable 58 reads as `short_history` and the test fails on Postgres | `0001_init.sql`: `calibrating boolean NOT NULL DEFAULT true`; `shortRecoveryHistory` treats a NULL reason as short history | Fixed: the rows set `calibrating=false` and baseline counts |
| C2 | should-fix | Every 503 drops `err` (no log) | Read the handler | Fixed: logged with the route, no values (also S1) |
| C3 | should-fix | The brief's load passes a nil strain sex, `GET /v1/days` passes `StrainSex(user)`; diverges once a Strain-sex version ships | Holds; today no difference (`NamesSexInStrain` empty) | Kept by design (D375: coaching reads sex only under `NamesSexInCoaching`); recorded in D376 |
| C4 | nit | `data.days[len-15:len-1]` panics if a future early return shortens the walk | Holds as a latent risk | Fixed: a length guard returns an error (503) |
| C5 | nit | Timezone load before 422/404 | Holds; the timezone decides 422 | Not changed: the account's today needs it; a broken tz is already broken on every route |
| C6 | nit | A saved plan with `DeficitSuspended` and no reason serves `paused` with `deficit_reason` `null` | Holds for old frozen rows only | Not changed: no contract value to invent; listed as a contract gap |
| C7 | nit | API.md still says "not served yet"; no changelog row | Holds | Fixed: changelog row and the section's served note |

## security-privacy-reviewer

| # | Severity | Finding | Verified (before fixing) | Action |
| --- | --- | --- | --- | --- |
| S1 | should-fix | 503s log nothing | = C2 | Fixed |
| S2 | should-fix | `yesterday.energy_kcal` is `0` for a day with meals but no item carrying energy (missing map key read as 0) | `nutritionEnergyTotals` sets `energy_kcal` only when `known > 0`; the brief read `Nutrients["energy_kcal"].KnownSubtotal` unconditionally | Fixed: `null` unless the key exists. A partly known day keeps the known subtotal, as the day read serves it |
| S3 | should-fix | Diary-only yesterday intake is fine only while the flag stays allow-list (the flag is also the strain target's) | Holds | Recorded in D376 |
| S4 | nit | `n2rConsented` comment overstates equivalence with the middleware when the policy version is empty | Holds (test rigs only; the api requires a version) | Comment fixed |
| S5 | nit | E17's table list omits some tables | Holds; code gated correctly | Not changed |

No blocker open.

## Codex r1 (the architect's adversarial review of `d59ca80`, round 1 of 2)

### Verified (before fixing)

| # | Severity | Finding | Verified (before fixing), by reading `d59ca80` | Test that fails on `d59ca80` | Action |
| --- | --- | --- | --- | --- | --- |
| X1 | high | A failed read logs the raw error; a DB error can carry a private value | Holds. `coachBriefUnavailable` logs `"err", err`. `nutritionEnergyTotals` casts `nutrients->'energy_kcal'->>'amount'` to `numeric`; Postgres's `22P02` message quotes the rejected text, and the handler sends that message to the log. The `503` body was already fixed | `TestCoachBriefUnavailableLogsNoErrorText` (5 cases) and `TestCoachBriefReadFailureLogsNoStoredValue` (route, a non-numeric energy amount) fail on `d59ca80`: the sentinel is in the log | Fixed: the log carries `op` and an SQLSTATE or class only |
| X2 | high | Scores and check-ins come from two snapshots, so the brief can drop back to yesterday | Holds. `CoachBriefScores` and `CurrentCheckinRecoveries` (`today.go`) are separate pool queries. The second query hides a check-in through `NOT EXISTS (… daily_scores … wearable night)`. A wearable score for D committed between the two reads leaves D with neither input, so the brief serves D − 1 with `stale: true` | `TestCoachBriefMorningInputsComeFromOneSnapshot` fails on `d59ca80` ("fell back to 2026-11-25 (stale true)") | Fixed: `CoachBriefMorning`, one RepeatableRead read-only tx |
| X3 | medium | A day with both plans frozen still runs the live 60-day calculation and the live morning biometrics | Holds. `ReadCoachBriefNutrition` always calls `loadCoaching` (45 + 14 days), and that calls `morningN2R` for `lastKey`. A frozen plan replaces the live one only after both run. Live data is needed only for today and for a sick day whose row has no protective variant (before D332) | `TestReadCoachBriefNutritionFrozenDaysNeedNoLiveBiometrics` fails on `d59ca80` (direct and through PgBouncer: "timeout: context deadline exceeded" under the lock) | Fixed: `frozenCoachBriefPlans`, falling back to `liveCoachBriefPlans`; equivalence and fallback tests added |
| X4 | medium | A legacy frozen pause with no saved reason is served as `paused` with `deficit_reason` `null` | Holds (= C6 above, deferred in r0). Before D344 (`a8586935^`) a fat-loss deficit was suspended on `availability != GREEN \|\| class ∈ {RACE, CARB_LOAD} \|\| protective`, and no reason was saved. The saved plan keeps `availability.state` and `session_class`, but nothing in it shows a protective readiness | `TestCoachBriefFuelLegacyPausedReason`: 10 of 13 cases fail on `d59ca80` (reason nil) | Fixed: `briefDeficitReason`; open `unknown` (D358 and D376 amended, API changelog, Swift) |
| X5 | next step | End-to-end E15d (route + store) | No route or store test covers E15d; the golden test bypasses both | n/a (coverage) | Added `TestCoachBriefE15dGateOpenAvailabilityOnIncompleteLogs`; it passes on `d59ca80` too |

Proof run: the new tests alone on `d59ca80` (a draft PR, #322, closed and its branch deleted). CI run 47128120901,
jobs `test` and `pooler`, failed in exactly the tests above.

Lead's fixes after the re-verify:
- R1 and R4: API.md says `TAPER_CARB_LOAD` and "set and not `GREEN`".
- R2: D376 and D358 amended.
- R3: the rig saves the 11-24 session before the capture, and the equivalence test asserts `PlannedSession` true there.
- R6: D = today returns to the live walk before reading frozen rows.

Not changed:
- R5: no evidence of the variant inside `BriefFuel`.
- S8: same on both paths, gate-neutral.
- S6 and S7: a follow-up outside the brief (STATUS).

Hand-backs (2026-12-03, recorded on arrival):
- X1 (backend-engineer): `coachBriefUnavailable` logs `op=coach_brief_read` plus `sqlstate` (a `*pgconn.PgError` whose code matches `^[0-9A-Z]{5}$`) or `class` (`timeout`, `canceled`, `other`). Tests in `cmd/api/coach_brief_log_test.go`: `TestCoachBriefUnavailableLogsNoErrorText` (no DB) and `TestCoachBriefReadFailureLogsNoStoredValue` (a DB route test with a non-numeric `energy_kcal` amount). Shared raw-error logs outside the brief: `auth.fail` (401/503, including user-loader DB errors), `httpx.Recover` (the panic value) and `httpx.Fail` (not on this route). Left unchanged, as out of scope.
- X2 (backend-engineer): `Store.CoachBriefMorning` reads the scores and the check-ins in one RepeatableRead read-only transaction. `CurrentCheckinRecoveries` is unchanged for days/today. Test: `TestCoachBriefMorningInputsComeFromOneSnapshot` (`cmd/api/coach_brief_snapshot_test.go`), where a tracer commits today's wearable score after the scores query.
- X3 (backend-engineer): `frozenCoachBriefPlans` is tried first and `liveCoachBriefPlans` (the old walk) is the fallback. Tests: `TestReadCoachBriefNutritionFrozenDaysNeedNoLiveBiometrics` (`store/coach_brief_bounded_test.go`, a lock on the biometrics table with a 3 s deadline), and `TestFrozenCoachBriefPlansEqualTheLiveWalk` and `…FallBackToTheLiveWalk` (`store/coach_brief_frozen_test.go`, which uses the new functions and so doesn't compile on `d59ca80`). Accepted: the bounded path skips `loadCoaching`'s `RMR > 0` check (a frozen row implies it held at capture).
- X4 (scoring-scientist): `briefDeficitReason` keeps a saved reason; otherwise it projects `availability` (state set, not GREEN), then `race_window` (RACE/CARB_LOAD), else `unknown`. Test: `TestCoachBriefFuelLegacyPausedReason` (13 cases). On `d59ca80`, 10 of them fail (the agent's check). Contract (api-contract-owner): API.md lines 811 and 4019, Swift `CoachDeficitReason.unknown`, and the A2 changelog row amended. `check-api-doc` green; `check-swift` decoded the fixtures, then stopped at its live-server step (no stack).
- Re-verify on `8db9e2b` (read-only; both reviewers report no blocker):
  - code-reviewer should-fix:
    - R1: API.md writes `CARB_LOAD`; the class is `TAPER_CARB_LOAD`.
    - R2: D376 doesn't cover `unknown`, the projection order, the `RMR` skip or the log policy.
    - R3: the bounded test's `PlannedSession` check is vacuous, because the session is saved after the capture and the frozen class is REST.
  - code-reviewer nits:
    - R4: an empty availability state gives `unknown`; the docs should say "set and not GREEN".
    - R5: protective vs `unknown` on a protective variant.
    - R6: the default request (D = today) reads the frozen rows and then walks live anyway.
  - security-privacy-reviewer, no blocker:
    - S6: follow-up. `httpx.Recover` logs `debug.Stack()`, whose hex arguments could carry a whole-number value.
    - S7: follow-up. `auth.fail` logs raw token and loader errors (before the handler, nothing the brief reads).
    - S8: nit. `FrozenEnergy` uses the shown plan whatever `checkinsOn` is, on both paths; the gate checks `> 0` only.
- X5 (test-engineer): `TestCoachBriefE15dGateOpenAvailabilityOnIncompleteLogs` (`cmd/api/coach_brief_e15d_test.go`). Exact: R 60, 10.0–14.0, the plan `YELLOW`, 2.41 g/kg. Approximate: EA ≈ 33.9 (the D − 5 walk), `ref` ≈ 2,300 ± 345. The `sleep_window` lever is not reproduced.
