# Plus purchasable in the beta, the meal photo for every Plus user (kill switches stay)

Owner's decisions, 2026-12-08: the public TestFlight beta (1 Jan 2027) ships every feature on for good; the photo
log stays Plus-only, so Plus must be purchasable; kill switches stay for meal-photo model calls, Plus purchases and push.

Branch `plus/beta-live`, one PR. Codex writes the code; the platform lead corrects, tests, commits and opens the PR.
Decisions start at D411 (#344 holds D397–D410; #345 holds D407 as planned at the start). Migrations: #344 holds
0105, #345 holds 0106, this PR 0107 (round 1).

## Tickets

1. **Rollout for `nutrition.recognition`.** `rollout_pct` 0–100 accepted by the admin route and honoured in every
   evaluation (gates, consent grant, the store's dispatch check, `GET /v1/config`). `enabled=false` still stops every
   new admission, claim and final check on the next request (no cache in the way). `MEAL_PHOTO_MODEL_CALLS=off` stays
   the hard stop. New decision; D384 and D386 point to it.
   *Accept:* tests: a user in the rollout bucket and not on the list passes every gate; flag off refuses admission,
   claim and final check; the admin route accepts 100 and refuses 101.
2. **Ceiling.** `MEAL_PHOTO_MONTHLY_CEILING_USD=150` in `deploy/run/config.env` (code default stays 0, fail closed).
   Per-user 20 photos a day unchanged. A gauge on `/metrics` (spend + reserved over ceiling) and a notice line on the
   api tick at or above 80 %; the notice joins `ryft_notices` in `infra/gcp/monitoring.tf` (owner applies).
   *Accept:* a pure function for the ratio and the threshold with a test; the tick logs the notice once per tick
   while at or above 80 %, nothing below; `terraform fmt/validate/test` pass.
3. **Sandbox testers split from the flag.** Table `plus_sandbox_testers` (account FK, cascade on erasure, reason,
   who, when), admin routes to list, add and remove, audited; the migration copies `plus.enabled`'s current
   allow-list. `plus.enabled` is only the purchase kill switch and may go to 100 %. New mode `PLUS_SANDBOX=beta`:
   every verified sandbox purchase counts, allowed on Cloud Run. `allowlist` counts only for the table's accounts.
   *Accept:* entitlement tests for refuse/allowlist/beta/accept; the plus.enabled allow-list no longer opens the
   sandbox; delete coverage; check_cloudrun accepts allowlist or beta.
4. **OPERATIONS → RYFT Plus → "Going live for the beta".** The owner's checklist.
5. **API.md** changelog row if the app sees anything new.

## Risks
- `beta` gives every public TestFlight tester Plus free (TestFlight purchases are never charged). Bounded by 20
  photos a day per account, the $150 ceiling and the Console's spend limit; the switches stop it.
- Migration number collides with #344 (0105): whichever merges second renumbers.

## Rollback
Revert the PR; the migration only adds a table (drop it in a new migration if the revert lands after apply).

## Needs the owner
App Store Connect setup, the key's secret version and pin, the notifications URL, `terraform apply` for the notice,
the flag commands. See OPERATIONS → RYFT Plus → Going live for the beta.
