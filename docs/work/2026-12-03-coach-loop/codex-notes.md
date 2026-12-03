# RFT-170 A3 handoff

The changes are in the `feat/coach-loop` working tree. The brief, decision log
and notification code are wired. PostgreSQL integration and stored-score golden
verification are pending.

## Files

| Files | Change |
| --- | --- |
| `backend/internal/coach/{day,inputs,drain,errors,doc}.go` | Shared assembly and read helpers, plan variants, yesterday projection, ordered pending drain and redacted errors. |
| `backend/internal/energy/brief.go`, `backend/internal/scoring/{brief,brief_guardrail}.go` | Shared gate evidence for the frozen fast path and live assembly, period calculation, guardrail changes and prior-day effects. |
| `backend/internal/periodization/plan.go` | Exposes the existing plan and fit in one call. |
| `backend/internal/store/{coach_brief,coaching,coaching_eval,n2r,n2r_calibration,store}.go` | Saves and selects the four fits, keeps both verified forecast seeds, reads complete availability and the prior intake day's N2R tag. The N2R and adherence reads still select the rule-independent plan. |
| `backend/internal/db/migrations/{0097_coach_decisions,0100_coach_producer_grants}.sql` | Adds the three RLS tables and the producer's scoped reads. |
| `backend/internal/store/{coach_decisions,beta,merge,push}.go` | Fixes due moments, binds and consumes pending work, handles expiry, withdrawal and merge, and claims the push period under the grant used to read it. |
| `backend/internal/model/{account,coach_brief,events,push}.go`, `backend/internal/model/testdata/schemas/ScoredEvent.json`, `backend/internal/events/events.go` | Adds the empty policy list, category and additive end-of-day nudge with a distinct message ID. |
| `backend/cmd/api/{beta,coach_brief,coaching,days,main,nutrition,push,status,today}.go` | Shares day inputs, serves the variant and ungated export, validates date ranges, and serves the category only with the account's flag. |
| `backend/cmd/scoring/service.go` | Enqueues in the scored outbox transaction and sweeps due work before scoring. |
| `backend/internal/notify/{coach,messages,service}.go`, `backend/cmd/notify/{main,service}.go` | Chooses the morning body by flag, computes and claims the guardrail, drains work and prunes the log. Requires the policy env. |
| `deploy/run/notify.yaml`, `docker-compose.yml`, `scripts/check_cloudrun.py`, `scripts/tests/{check_cloudrun_test,cloudrun_render_test}.sh` | Adds the notify policy env and 512 MiB limit and checks the rendered config. |
| `docs/{API,ARCHITECTURE,DECISIONS,OBSERVABILITY,OPERATIONS,STATUS,SUPABASE}.md` | Records the served contract, producer, lifecycle, operations and deploy requirements. `scripts/swift/CheckMirror.swift` checks the flag-scoped category list. |

Notify sends the morning push before the decision drain. This keeps the morning
path independent of brief work and its 40-second budget. Errors from the drain
still participate in the scored delivery result. The prior intake day's N2R
breakdown is stored under the following wake date, so the brief for D reads the
D−1 intake tag on wake date D.

## Tests

- `backend/internal/coach/coach_brief_examples_test.go` moves `TestCoachBriefAPIExamples`
  and removes every mask. It adds `TestProducerCheckFailsClosed`.
- `backend/cmd/api/coach_loop_test.go` adds `TestCoachDecisionsRoute`,
  `TestGuardrailCategoryServedByFlag`, `TestDayEqualsRoute`,
  `TestF2JonasThroughStore`, `TestF5GuardrailThroughStore`,
  `TestE16BalanceUsesRuleIndependentPlanThroughStore`,
  `TestE16YesterdayVariantDoesNotMoveReference`, `TestYesterdayNeedsNamingConsent`,
  `TestE17NutritionWithdrawnThroughStore`, `TestE11YesterdayN2RTagThroughStore`
  and `TestDailyBriefingServesBriefVariant`. E15d retains its existing route test.
- `backend/internal/store/coach_decisions_test.go` adds
  `TestEnqueueCoachDueFixesTheDueMoment`, `TestEnqueueRefusesGrantAfterDue`,
  `TestCoachLogWithdrawRegrantReplay`, `TestCoachLogOutcomeAcrossReconsent`,
  `TestCoachLogReplayWritesNothingNew`, `TestCoachLogRecheckUnderLock`,
  `TestOutcomeNeverInserts`, `TestCoachLogRefusesDayOlderThan399`,
  `TestCoachLogRetention`, `TestRevokeDeletesLogKeepsMarkers`,
  `TestGrantRebindsOrDropsPending`, `TestMergeCoachLog`,
  `TestNewCoachingVersionSeeds` and `TestClaimGuardrailAcrossDaysAndWithdrawal`.
- `backend/internal/store/coach_brief_frozen_test.go` adds
  `TestFrozenShownVsRecoveryOff`. The existing frozen tests now distinguish
  the bounded path from an open fuel gate. The delete coverage tests include
  all three tables, and `coaching_killswitch_test.go` adds
  `TestVariantsLeaveN2RAndAdherence`.
- `backend/internal/db/coach_producer_test.go` adds
  `TestCoachProducerAsNotifyRole`. `TestServiceRoleGrants` and
  `TestMigrateSupabaseShape` cover the new grants and RLS.
- `backend/internal/model/coach_policy_test.go` adds
  `TestNamesCoachDecisionsEmpty` and `TestCoachDecisionVersionsNameAthleteStatus`.
- `backend/internal/notify/coach_test.go` adds
  `TestMorningBriefBodyByteEqual`, `TestMorningScoreImpliesBriefMorningInput`,
  `TestGuardrailYellowYellowVsYellowRed`, `TestGuardrailPeriod`,
  `TestGuardrailQuietPrefsExpiry`, `TestEndOfDayScoredSendsNoPush` and
  `TestNoCoachValueInLogs`. The notify startup suite adds
  `TestNotifyRequiresPrivacyPolicyVersion`.
- Day and sleep tests use the shared helpers. Service construction tests pin
  the new tick steps, and the notification catalog and render tests cover the
  new keys and required configuration.

## Verification and open review

- Passed `go vet ./...`, `make lint`, `make cloudrun-check`,
  `make check-api-doc`, the Pub/Sub topology check, both Cloud Run shell test
  suites, the offline Swift mirror fixtures and targeted unit tests.
  The nine API examples pass with no masks. The scientist's pure-vector tests
  and their expected values were retained.
- The full test run with `RYFT_TEST_POSTGRES_URL` set was blocked. PostgreSQL
  17 is absent and the network could not resolve the package host. The
  installed PostgreSQL 14 failed in `initdb` because shared-memory allocation
  was denied. The sandbox also denied loopback connections to port 54329 and
  socket binds in existing HTTP tests. No database was left running and
  `.pgdata-a3/` was removed by the failed initialization.
- The unmasked golden and notification tests were run red before implementation.
  The remaining DB tests were added and compiled without a database-backed red
  or green run. The nine exact JSON fixtures exercise shared assembly.
  `TestDayEqualsRoute` compares a database-backed fixture through both entry
  points, and the vector tests exercise the route separately.
- The naming list is intentionally empty. PostgreSQL 17 CI needs to confirm
  the producer grants, retention and deletion behavior, route fixtures and
  the stored-score goldens before the lead review.
