# A3 · Review record

## Hand-backs (recorded on arrival)

### scoring-scientist (rules 1–2), 2026-12-03

- Files: `periodization/plan.go` (Plan → internal `plan()`, same expressions; bit-for-bit test), `periodization/deficit.go`
  (new), `periodization/availability.go`, `scoring/brief.go`; tests `periodization/deficit_test.go`,
  `scoring/brief_fuel_test.go`. SCORING.md untouched; every vector matched exactly.
- Call order: `periodization.CompleteAvailability(days, mass, ffm, sex, recovery)` → `scoring.EvaluateBriefFuel(hasPlan,
  history, taggedYesterday, avail)` → `term.Inputs(&in)` → `scoring.EvaluateBrief(in)` (+ `DeficitSignals`) →
  `periodization.DecideDeficit(frozenPlan, goal, term.AvailRED, signals)` → `periodization.ClassFromTarget(class,
  planned, target)` → `periodization.Variant(frozenPlan, fit, d, class)` → `scoring.BriefFuelDecided(...)`.
- Frozen rows must save a `periodization.Fit` beside each plan: `fit`, `recovery_off_fit`, `protective_fit`,
  `protective_recovery_off_fit`. Pre-A3 rows (no fit) serve their plan unchanged, no decision.
- Coaching version: `coachingModelVersion` `store/coaching_eval.go:23` 1.2.0 → 1.3.0, and add 1.3.0 to
  `seedingModelVersions` (`store/coaching.go:649`) in the same change (else forecasts stop seeding → stored calorie
  targets move). Do not touch `N2RVersion` or `verifiedN2RExposureVersions`.
- Tests: `TestBriefDeficitVectorsE18`, `TestBriefDeficitF2FuelBlock`, `TestCoachBriefFuelF2Served`,
  `TestBriefDeficitSingleSignalsNeverMove`, `TestBriefVariantsKeepProteinAndFillCarbohydrateFirst`,
  `TestBriefClassFromTarget`, `TestCompleteAvailabilityE15d`, `TestCoachBriefFuelE15d`, `TestCoachBriefFuelTermVectors`,
  `TestCoachBriefShiftFloor`.
- Store gaps for the draft: (1) `store/coach_brief.go:171,:236` pass the raw saved plan's energy as `ref`, ignoring
  `recovery_off`/protective; (2) frozen days can't compute `avail` (need carbs, net exercise, high-strain days,
  recovery markers); (3) the read doesn't pass D − 1's `underfueled_high_strain` tag.
- Choices to confirm: reason values rounded (`fuel_low`, `underfueled_yesterday` whole kcal; `availability_*` one
  decimal); `active` after `loosened` reports `deficit_resumed`.

### platform-architect (design for 3–5), 2026-12-03

- `design.md` in this folder, D379/D380 drafts. No Terraform or topology change.
- notify computes the brief and writes the log (needs the fuel term for `COACH_GUARDRAIL` anyway); read-only grant
  expansion for `ryft_notify` incl. nutrition, alone in 0100. The brief moves to `internal/coach`. The `scored` event
  is the trigger (scoring enqueues at the MORNING_SCORE hook and at end of day via a scoring tick step; body gains
  `due`); each delivery processes every pending record up to its day. 0097: decisions, pending records, due markers
  (the due marker survives a withdrawal so the end-of-day fallback can't rebuild an erased day). Guardrail
  once-per-period via `notifications_sent`; `since` looked up 14 days back (60 if the walk hits the limit). Morning
  body depends on the flag alone.
- Found: "first final" isn't implemented in Go (due moment tied to the MORNING_SCORE hook); scoring produces no brief
  data so gets no `PRIVACY_POLICY_VERSION`; API's `MORNING_SCORE_BODY_BRIEF` example omits `loc-args` while the payload
  always writes `[]` (fix the doc); `since` unbounded in the contract (14 days); check-in-only accounts never get
  `COACH_GUARDRAIL`; a guardrail claim reveals an episode (D380 deletes claims on withdrawal; January text should
  mention them); rollback: remove the version from the naming list rather than revert once a version names the log.

### Codex draft (8ae0fb42), 2026-12-03

Codex's own report (`codex-notes.md`): nine API examples unmasked and passing; vet, lint, cloudrun-check,
check-api-doc, topology check, offline Swift fixtures green. **No DB-backed test ran** (its sandbox: no Postgres 17,
Postgres 14's initdb denied shared memory, loopback denied).

### Lead's behaviour review (before the reviewers), 2026-12-03

Read `coach/day.go`, `coach/drain.go`, `store/coach_decisions.go`, `notify/coach.go`, `store/push.go`
(`ClaimGuardrail`), `store/beta.go` (revoke). No invariant break found: the writer needs pending grant = current =
the brief's grant, under `lockApply`; outcome is update-only; `yesterday.stance` only with the Nutrition check and a
naming grant (and the row read by the current grant id); morning body by flag, no argument; producer logs carry
`op` + SQLSTATE/class only; `scored` with `due=end_of_day` sends no push. Non-DB `go test ./...` and `go vet` green.

### debugger (DB run), 2026-12-03

Could not run: every Postgres binary (`initdb`, `pg_ctl`, `pg_isready`, `psql`) needs approval in this headless
session (the lead was refused the same). Only Homebrew postgresql@14 is installed. Without a DB: vet clean, lint 0
issues (16 pre-existing `decision_refs` warnings), check-api-doc ok, all packages ok (DB tests skip), scoring golden
tests ran with no diff (no stored score moved). **CI (postgres:17) is the DB test bed for this PR.**

### security-privacy-reviewer (on 85d6ccb0..8ae0fb42), 2026-12-03

| # | Sev | Finding | Fix | State |
| --- | --- | --- | --- | --- |
| S1 | blocker | `notify/service.go:305,377,399,485` log `category=coach`; prod lines carry `user_id` (`cmd/notify/service.go:52` `fieldsOf`), so a line says "this user hit a guardrail" — Art. 9 inference in Cloud Logging, unreachable by erasure. `TestNoCoachValueInLogs` uses a plain handler, misses `user_id` | no success line for the guardrail (metric only); refused/binding/error lines without user fields; test with the logx handler asserting no `user_id` | open |
| S2 | should-fix | `COACH_GUARDRAIL` claims in `notifications_sent` (`store/push.go:344`) never pruned, not exported | notify retention tick deletes claims older than 61 days; SUPABASE.md + privacy note | open |
| S3 | should-fix | guardrail push queued at APNs up to 6 h (`notify/messages.go:131`); the category is the inference; D327 made value-bearing alerts deliver-now-or-never | `apns.Immediately` for the category; amend API.md "expires after 6 hours" | open |
| S4 | nit | 0100's read policies on `consents`, `athlete_status_periods`, `recovery_checkins`, `workouts`, `workout_ratings` are `USING (true)` (all accounts), contradicting 0064/0082 notes and D332 "only the api reads status/check-ins" | amend D332/D291 notes via D379, SUPABASE.md | open |
| S5 | nit | merge reads the target's grant before the copied-consent branch: a target without consent loses the source's rows (safe side) | record in D379 | open |
| S6 | nit | `coach_decision_due` undocumented operational data | SUPABASE.md | open |
| S7 | nit | a quiet-hours deferral of a scored event with MORNING_SCORE off and the guardrail on happens only because of the guardrail: check the eventbus defer log | verify | open |

Privacy-policy consequence (for the January version): the decision log; the guardrail push via APNs (category
reveals it); notify reading Nutrition, check-in and status data; retention of claims and due markers.

### backend-engineer (S1–S3, S7), 2026-12-03

- S1: `logx.WithoutFields(ctx)` (`internal/logx/logx.go`, `TestWithoutFieldsDropsEveryContextField`); guardrail "push"
  and "push binding changed" lines removed; "apns refused" and `pushError` log without user fields; test rewritten
  with the real logx handler (`internal/notify/coach_logs_test.go`, `TestNoCoachValueInLogs`, five scenarios).
- S2: `PruneCoachLog` deletes COACH_GUARDRAIL claims older than 61 days (`GuardrailClaimDays`), 5000/tick;
  `TestPruneGuardrailClaims` (DB; not run locally).
- S3: `Expiration()` → `apns.Immediately` for COACH_GUARDRAIL; `TestGuardrailIsDeliverNowOrNever`; API.md text and
  the A3 changelog row amended.
- S7: the guardrail never defers on its own; quiet hours drop it without a claim; `TestGuardrailNeverDefersTheEvent`.
- Could not show red-before-green (revert refused). Left `coach log write failed` with `user_id` (no guardrail fact).

### code-reviewer (on 85d6ccb0..8ae0fb42), 2026-12-03

| # | Sev | Finding | Fix | State |
| --- | --- | --- | --- | --- |
| B1 | blocker | three DB tests still pin notify's old privileges that 0100 grants: `db/migrate_nutrition_test.go:23` (USAGE on `nutrition`), `db/migrate_duplicates_test.go:235` (`workouts.duplicate_of`), `db/migrate_connections_test.go:265` (`daily_scores.hrv_metric`) → first CI run red | update the three pins to the new grants, comment D379 | open |
| Ca | should-fix | a refused guardrail push (400/403) sets `lastErr` → handler error → redelivery until DLQ, brief computed twice per retry | refusal final (count `failed`, nil); retry only transport/429/5xx | open |
| Cb | should-fix | `coach due` tick runs before `scoring pass` and takes `lockApply` per naming account × 3 days: can starve scoring once a version names the log | run after the scoring pass; select (user, day) pairs without a marker in one query first | open |
| Cc | should-fix | `TestVariantsLeaveN2RAndAdherence` passes by construction (nothing reads `fit`); `TestCoachLogRecheckUnderLock` refused by the deleted pending record, not by `sameGrant` | loosened day (Jonas): N2R budget and adherence equal the rule-independent plan; grant B between compute and write → `errCoachPendingChanged`, no row | open |
| Cd | should-fix | `scripts/sql/consent_smoke_account.sql:92-95` changes consents outside `RevokeConsent`/`grantConsent`: no log/pending/claim deletes, no rebind | add the deletes and the rebind | open |
| Cn1 | nit | `cmd/api/coaching.go:62` `out.Plan = result.Plan` without nil check (brief applies `RyftAgeAdult`, the briefing doesn't) | keep the briefing's plan when the brief has none | open |
| Cn2 | nit | `GET /v1/me` fails on the flag read; `PATCH /v1/me` reads the flag before writing | accept (same store) | open |
| Cn3 | nit | 422 message at `push.go:91` doesn't list `COACH_GUARDRAIL` | add | open |
| Cn4 | nit | `store/locks.go` lock list doesn't name the coach writers / `ClaimGuardrail` | add | open |
| Cn5 | nit | `coach_decisions_test` rig uses Go UTC dates vs the DB clock in `admitCoachDue`: flakes near UTC midnight | derive dates from the DB clock in the user's tz | open |
| Cn6 | nit | `/v1/coach/decisions` range check allows 401 days | `to − from` > 400 → 422 per API.md; check off-by-one | open |
| Cn7 | nit | F1, F5, F6 examples use hand-built `Fit` values tuned to the JSON; only Jonas goes through `PlanWithFit` | note in D379; accept |  open |

### Verified (before fixing) and round 2, 2026-12-03

| # | Verified | Fix (backend-engineer, round 2) | Test | State |
| --- | --- | --- | --- | --- |
| S1 | holds: `cmd/notify/service.go` wraps every handler ctx in `logx.WithFields(fieldsOf(m))` (user_id) | round 1 | `TestNoCoachValueInLogs`, `TestWithoutFieldsDropsEveryContextField` | fixed |
| S2 | holds: no delete of COACH_GUARDRAIL claims outside withdrawal | round 1 | `TestPruneGuardrailClaims` (CI) | fixed |
| S3 | holds: `Expiration()` gave 6 h | round 1 | `TestGuardrailIsDeliverNowOrNever` | fixed |
| S4 | holds (0100 policies `USING (true)` for notify) | documented in D379 (lead) | — | fixed (docs) |
| S5 | holds (safe side) | recorded in D379 (lead) | — | fixed (docs) |
| S6 | holds | SUPABASE.md (lead) | — | fixed (docs) |
| S7 | holds weakly: pubsub `push.go:250` logs "event deferred" with the handler's user fields | round 1: the guardrail never defers on its own | `TestGuardrailNeverDefersTheEvent` | fixed |
| B1 | holds: the three pins exist as quoted | pins updated, D379 comments; no other pin found | the three tests (CI) | fixed |
| Ca | holds: refusal → `lastErr` → error → redelivery | refusal final, claim kept; retry on transport/429/5xx | `TestGuardrailRefusalIsFinal` | fixed |
| Cb | holds: tick order coach due → scoring pass | order swapped; candidates are (user, day) pairs without a marker | `TestCoachDueCandidatesSkipMarkedDays` | fixed |
| Cc | holds for both | loosened day with Fit (2450 vs 2200); grant B between compute and write | `TestVariantsLeaveN2RAndAdherence`, `TestCoachLogRecheckUnderLock` | fixed |
| Cd | holds | deletes + rebind in the script | `TestConsentSmokeAccountScript` | fixed |
| Cn1 | holds | `servedPlan` | `TestServedPlanKeepsTheBriefingsOwnWhenTheBriefHasNone` | fixed |
| Cn2 | holds; accepted: same store, a failing flag read fails the read as any store error would | — | — | not changed |
| Cn3 | holds | message lists served categories | `TestGuardrailCategoryServedByFlag` | fixed |
| Cn4 | holds | `store/locks.go` | — | fixed |
| Cn5 | holds | rig date from the DB clock in the user's tz | — | fixed |
| Cn6 | **does not hold**: API.md defines the limit on `to − from` ("over 400 days (to − from)" → 422); the code rejects `to − from > 400` exactly, as `recovery.go`'s range read does | — | — | not changed |
| Cn7 | holds; accepted: the examples' bodies aren't given in API.md, so fits are chosen to reproduce them; Jonas runs through `PlanWithFit`, and E18/F2 are pinned against `periodization.Plan` in the scientist's tests | noted in D379 | — | not changed |

Scientist's two choices accepted: reason values rounded (whole kcal; availability one decimal, as the API examples);
`active` after `loosened` reports `deficit_resumed` (an existing open value).

### Re-verify (security-privacy-reviewer, working tree after round 2), 2026-12-03

S1, S2, S3, B1, Ca, Cd fixed; S7 fixed with a new gap. **Blockers: none.**
- S7′ (medium): MORNING_SCORE muted + quiet hours covering the first morning sync every day → the guardrail push
  never sends in the period. Accepted and recorded in D380 ("Known gap") and the PR's open questions.
- Nits, not changed: an unattributed "apns refused" line next to a user's MORNING_SCORE "push" line could be linked by
  timing (low); `coach log write failed` carries `user_id` but no guardrail fact; `CoachDueCandidates` joins
  `pg_timezone_names` per tick (correct, costly).

### CI round 1 (PR #324, head 6c115543, run 47169019529), 2026-12-03

The DB tests' first run. Red: `manifests` (docker-compose.yml's `PRIVACY_POLICY_VERSION` is a YAML anchor
`&privacy-policy`, the check wants config.env's 2026-12-01), and in `test`/`pooler`: `TestF2JonasThroughStore`
(`cmd/api/coach_loop_test.go:235`, not loosened), `TestCoachProducerAsNotifyRole` (`db/coach_producer_test.go:61`,
`[]uuid.UUID` encode with OID 0), `TestReadCoachBriefNutritionServesTheSamePlan` (`store/coach_brief_test.go:47`),
`TestVariantsLeaveN2RAndAdherence` (`store/coaching_killswitch_test.go:236`, NULL into float64). Everything else green
(smoke, lint, secrets, topology, vulns). → debugger.
- debugger: (1) compose literal `"2026-12-01"` for notify (anchor removed); (2) F2 rig used the default 15 %
  adjustment, SCORING's F2 body is 20 % (2,650 frozen) — rig fixed, assertion widened to 398 g / 64 g and the
  signals; (3) the role test's `AfterConnect` dropped `registerTypes` (`[]uuid.UUID` in `PutFlag`) — restored, no
  production query affected; (4) stale assertion: on a counted sick day `ref(d)` is the protective energy (SCORING →
  Inputs), flag-off case added; (5) the rig's meal had no carbohydrate (NULL adherence) — 200 g set, assertions
  unchanged. Production code unchanged.

### CI round 2 (head 8d9aabcb, run 47173692568)

Every test green, smoke, pooler, manifests green. Red only on the coverage gate: `internal/` 83.81 % → 82.76 % (allowed 1.0), because `internal/coach` (moved code, exercised from `cmd/api`) was 30.8 %. test-engineer: five non-DB test files, `internal/coach` 100 %; no production bug found.

## Codex r1 (architect's adversarial review on 51458140), fix round 1 of 2, 2026-12-03

Owner decisions recorded with this round (no new D number): complete-day `avail` `RED` pauses the deficit on its own
(RED-S safety; **confirmed by the owner 2026-12-03**, D360 amended); quiet hours win over the guardrail push (D380).

### Verified (before fixing)

Read on `5145814` by the lead; each gets a test that must fail there (non-DB locally, DB ones on a draft-PR CI run).

| # | Sev | Finding | Verified on 5145814 | Red test | Fix | State |
| --- | --- | --- | --- | --- | --- | --- |
| X1 | high | failed morning enqueue moves the consent cutoff | **holds**: `scoring/compute_steps.go:608` fires the hook after `UpsertDailyScore` committed; `cmd/scoring/service.go:78` only logs a failed `EnqueueCoachDue`, whose rollback drops the marker; `FirstRecovery` never fires again, so the sweep inserts the marker at midnight (`coachDue`, `due = end of D`) and `admitCoachDue` admits a grant from noon (`GrantedAt.Before(due)`) | Red run below | Fix hand-backs below | fixed |
| X2 | high, safety | frozen 1.2.0 plans bypass the RED pause and the signal variants | **holds**: `coach/day.go:239` returns the plan undecided when `Fit.Mass <= 0`; a 1.2.0 row decodes `fit` as zero (`store/coaching.go` `readFrozenCoachDays`, `briefFit`), on both the frozen fast path (`frozenCoachBriefPlans`) and the live walk (`state.Fit = saved.briefFit`) | Red run below | Fix hand-backs below | fixed |
| X3 | medium | guardrail dedup forgets old claims and GREEN resets | **holds**: `store/push.go` `ClaimGuardrail` uses `day − 60` when the walk is open: a claim 61 days old (and pruned at 61, `PruneCoachLog`) lets a continuous period send again; GREEN → 15 UNKNOWN → RED finds the pre-GREEN claim and suppresses a new period | Red run below | Fix hand-backs below | fixed |
| X4 | medium | guardrail can send after quiet hours begin | **holds**: `notify/coach.go:76` takes `now` before `coach.Day` and reuses it for `QuietUntil` at :91 | Red run below | Fix hand-backs below | fixed |
| X5 | medium | flag off leaves existing decisions without outcomes | **holds**: `EnqueueCoachDue` admits nothing with the flag off (`store/coach_decisions.go:56`), and `coachDue` skips flag-off accounts (`cmd/scoring/service.go:126`); D's outcome record is only queued by D+1's admission | Red run below | Fix hand-backs below | fixed |

**Red run** (commit `ccf991a9` = `5145814` + tests only; draft #326, CI run 47184309005, closed after): every new test
failed for its finding, the controls passed.
- X1 `TestCoachFailedMorningEnqueueDoesNotAdmitALaterGrant` ("a grant given after the morning score admitted today's
  decision row"); guard `…StillAdmitsAnEarlierGrant` green.
- X2 `cmd/api` `TestX2LegacyFrozenPlanUnderAvailabilityREDThroughTheLiveWalk` (`active` 1955/156/225/48, want paused
  2300/156/304/51), `TestX2LegacyFrozenPlanTwoSignalsOnTheFrozenFastPath` / `…OnTheLiveWalk` (want E18 c loosened
  2128/156/268/48); `internal/coach` `TestX2ZeroFitPlanUnderAvailabilityRED*` (4); `TestX2ControlSavedFit*` green.
- X3 `TestGuardrailPeriodAcrossLongSequences`: 61 continuous days claims [0 61] (want [0]), pruned claim [0 61], GREEN
  → 15 UNKNOWN → RED [0] (want [0 17]); the UNKNOWN-only and short-GREEN controls and
  `TestGuardrailPeriodStateErasedByWithdrawal` green.
- X4 `TestGuardrailQuietHoursBeginDuringBriefRead`: 1 claim, 1 push (want none).
- X5 `TestCoachFlagOffStillFinalizesTheExistingDecision`: D kept no outcome.
- lint red only on the package map's counts (new test files), fixed with the round.

### Fix hand-backs (recorded on arrival), 2026-12-03

- **backend-engineer (X1, X5):** `UpsertDailyScore` is a CTE `up` plus a data-modifying CTE `marker` that inserts
  `coach_decision_due` (first recovery, `sleep_actual_min > 0`, DB-clock local today; any flag or consent), RETURNING
  unchanged. 0097: `emitted_at`, `ryft_scoring UPDATE (emitted_at)` (pinned in `roles_test.go`). `EnqueueCoachDue`:
  unemitted marker → admit against its stored `due_at`, emit, set `emitted_at`, one transaction; emitted → morning
  emits without admitting, end-of-day no-op. `CoachDueCandidates` returns unemitted markers. Flag off: marker fixed,
  only outcomes of days with a row (or a row in flight), emit only when admitted (or the morning trigger); a flag-off
  sweep that admits nothing sets `emitted_at` without emitting. `cmd/scoring` `coachDue(st, versions func, enqueue)`
  no flag read. Test helper `failedMorning` now asserts an unemitted marker (not "no marker"); the X1/X5 assertions
  unchanged. New: `TestUpsertDailyScoreFixesTheMorningDueMarker`, `TestCoachFailedMorningRetryEmitsOnceAndSettles`,
  `TestCoachDueCandidatesListUnemittedMarkers`, `TestCoachFlagOffFixesTheMarkerAndQueuesNoRow`,
  `TestCoachDueSweepsEveryCandidateWhateverItsFlag`, `TestCoachDueSweepKeepsGoingAndWaitsForAPolicy`. Notes: every
  scored account gets a marker a day (pruned at 7 days); the DB clock decides "today" near midnight.
- **scoring-scientist (X2):** `periodization/fit_legacy.go` `RebuildFit` (maintenance from `projected_kcal`, deficit =
  maintenance − energy, protein and class ceiling from the plan, mass from the walk; refuses rows it can't reconcile).
  Live walk gives legacy plans (and protective variants) the rebuilt fit on the brief's read only (capture, N2R and
  adherence see the row as saved). Fast path: a served plan without a fit falls back to the live walk. Fail-safe in
  `coach.variant`: no usable fit under RED → `PauseWithoutFit`: E + min(500, 0.25 × (E − 0.72 × net exercise)),
  protein the plan's, fat max(plan fat, 20 % of energy), rest carbohydrate (E18: 2,443.75, ~144 above 2,300).
  `fit_legacy_test.go` pins E18 c/d through the legacy path and the rebuild against the captured fit on 13 shapes.
  Fixture `TestFrozenShownVsRecoveryOff` gains `recovery_off_fit` (as a 1.3.0 capture writes). Risks: a backfilled
  weight after capture → rebuild refused → RED still pauses (fail-safe), 2/3-signal days stay active; a legacy day
  whose profile lost mass/height gets no fuel block (the fast path used to serve it).
- **backend-engineer (X3, X4):** 0101 `coach_guardrail_periods` (`claimed_on`, `seen_on`, CHECK, index; RLS; notify
  SELECT/INSERT/DELETE/UPDATE(seen_on), api SELECT/DELETE; pinned in new `db/migrate_guardrail_periods_test.go`).
  `store/push.go`: `ObserveGuardrailPeriod` + pure `GuardrailPeriodEnds` (GREEN, a precise walk starting after
  `claimed_on`, or `seen_on` > 14 days back delete the row; else `seen_on` = day); `ClaimGuardrail` (same signature)
  writes the period row and the claim in one transaction; `PruneGuardrailPeriods` (15 days unseen) in notify's tick.
  Withdrawal (`beta.go`), merge (`MergeTable`), the consent smoke script delete it; deletion cascades. X4:
  `guardrailMayGo` reads a fresh clock before the claim and before the send; a release deletes the claim and the
  period row claimed that day (`ReleaseNotification`, also on transport-error retries). New:
  `TestGuardrailQuietHoursBeginBetweenClaimAndSend`, `TestGuardrailAlertsOncePerPeriodAcrossGreenAndUnknownDays`.
  Deviation: the 14-day gap rule is only in Observe, not Claim (keeps `TestClaimGuardrailAcrossDaysAndWithdrawal`).
  Security note: a failed release leaves a claim with no send (period silent); Observe writes nothing without a grant.

### Reviews of the fix round (working tree vs 51458140), 2026-12-03

code-reviewer: **no blockers**. security-privacy-reviewer: **no blockers**.

| # | Sev | Finding | Fix | State |
| --- | --- | --- | --- | --- |
| R1 | should-fix (code) | an unobserved GREEN day (no brief that day) followed by UNKNOWN days keeps the period (`seen_on` moves, the walk runs only on YELLOW/RED days), so a RED on day 17 is suppressed | the observation carries the latest GREEN date of the brief's 14-day window; a GREEN after `claimed_on` ends the period (lead: `coach.Result.LastGreen`, `GuardrailObservation.LastGreen`; test case "a green day without a brief of its own", `TestLastGreen`, `TestGuardrailPeriodEnds` rows) | fixed |
| R2 | should-fix (security) | `notify/coach.go:118` a failed release returns the error → redelivery logged "handle event failed" with user fields, only because of a guardrail; the retry can't send anyway | log through `WithoutFields`, return nil (lead; `TestGuardrailFailedReleaseDoesNotFailTheEvent`) | fixed |
| R3 | should-fix (both) | D379 (marker now written by the score for every scored account, `emitted_at`), D380 (60-day lookback text; the period table, prune, gap rule; rollback must delete `coach_guardrail_periods`), SUPABASE.md (table, markers), OBSERVABILITY.md (period prune; `stale` also means the day turned during the read); judgement calls (14-day gap drop, `PauseWithoutFit`, the lost fuel block on 1.2.0 rows) unrecorded | amend D360/D379/D380 (no new D number), SUPABASE.md, OBSERVABILITY.md | fixed (lead; also SCORING.md, STATUS.md, PR body) |
| R4 | nit (code) | Go clock (hook) vs DB clock (marker) at midnight: with the DB behind, no marker is written, the sweep's midnight marker can admit a grant given later on D | accepted: Cloud Run and Supabase clocks are NTP-synced (sub-second); the window is the skew; recorded in D379 | accepted |
| R5 | nit (code) | a stale brief (yesterday served) records yesterday's availability under today's date | harmless: notify reads `explicit=true` (never stale) | not changed |
| R6 | nit (security) | 0097 edited in place | not on main; PR CI's Postgres is ephemeral; no Supabase project runs unmerged migrations (deploy.yml's migrate job runs on main) | accepted |
| R8 | nit (narrow re-review of R1/R2, no blockers) | `LastGreen > claimedOn` misses a claim day a later sync turned GREEN | `>=` (safe: a GREEN served day already ends it); `TestGuardrailPeriodEnds` row | fixed |
| R9 | nit (narrow re-review) | a failed release is only a WARN line, already counted `quiet`; the period stays open until a GREEN day | accepted: a store error the WARN line shows; the RED-S cost is one missed alert in a period whose brief still lists the guardrail | accepted |
| CI | red (run 47191605556, head b5ebda44) | only `TestMigrateSupabaseShape`: 51 service policies for 50 listed tables (0101's table missing from `db/roles_test.go` `betaTables`); every other job and test green, smoke and pooler included | `coach_guardrail_periods` added to `betaTables` and to notify's and the api's table grants | fixed |
| R7 | nit (security) | the period table and markers aren't exported | operational/inferred; Art. 15 access answers must list them; January privacy text names them | recorded (PR body) |
