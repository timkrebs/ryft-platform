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
