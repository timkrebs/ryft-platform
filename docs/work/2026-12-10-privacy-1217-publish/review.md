# D432 review

## security-privacy-reviewer (2026-12-10, r1)

No blockers. The consent switch is sound: a 2026-12-08 grant opens nothing new. StrainSex returns the midpoint
without a naming grant, and NutritionPilotGrant needs the exact version in force. The cutoff move is correct per D259.

| # | Finding | Decision |
|---|---|---|
| S1 | 12-17 §9 sends readers to "Section 10" for meal-photo drafts and request records; they are in §4a | **Fix now** (EN, DE): not yet published |
| S2 | 12-17 §3: heart-zone minutes "for adults who consented to this version"; code admits 12-01/12-08 grants too | **Fix now** (EN, DE): "a version of this policy that describes them" |
| S3 | `web/messages/en.json` says "no subscription" / free, although Plus is sold (since 12-08 §4b) | Pre-existing since 12-08; follow-up for the owner (marketing copy) |
| S4 | EN support: "Deleting removes everything … at once" claims more than §8 | Pre-existing; follow-up |
| S5 | Support names Suunto as a planned direct connection; 12-17 §4 says it is not available | Pre-existing wording; follow-up |
| S6 | `en.json:389` "sign in with Apple or Google"; §3 says Google is not offered yet | Pre-existing; follow-up |
| S7 | Counsel: English-only publication while DE is a draft (RFT-156, Art. 12); Anthropic SCC transfer; one consent for sex in Strain and coaching | Needs owner/counsel; in the PR's premerge confirm |

## code-reviewer (2026-12-10, r1)

No test weakened. Deploy path works (Sentry gate, cutoff check, smoke-prod preflight). D432's claims match the code.

| # | Finding | Decision |
|---|---|---|
| C1 **blocker** | OPERATIONS RYFT Age rollback SQL lists `ARRAY['2026-12-01','2026-12-08']`; after 12-17 consents it would erase every account's weeks and keys | **Fix**: add `'2026-12-17'` in all three places |
| C2 | No rescore planned: consenting accounts get mixed Strain history (SCORING.md promises a rescore) | **Fix**: runbook step "Rescoring → Every account on GCP" after the consents; D432 says so |
| C3 | The go-live block sits inside the RYFT Age section | **Fix**: move next to **A new policy text** |
| C4 | The legal test's German rule changed without a web decision; web D29 still calls 12-17 a draft | **Fix**: amend web D29 in place (no new web number: numbers come from the head architect) |
| C5 | API.md:3255 "none does yet" (athlete status); 2824/4829 "until the January privacy version" | **Fix** |
| C6 nit | API changelog "403 on writes": the brief (a read) too | Fix |
| C7 nit | D432 names `gate.Consented` for the brief; it is `coach.BriefGrantValid` | Fix |
| C8 nit | Stale "beta draft" comments in three tests | Fix |
| C9 nit | FAQ "Deleted at once" for decision log and guardrail goes beyond §8's "deletes" | Fix wording |
| C10 note | Effective date is compared with UTC midnight: merging before 01:00 CET on the effective day fails the gate | In Needs owner |

**r1 fixes (lead, 2026-12-10):** S1, S2, C1–C9 fixed as decided above; C9's memory check still reads §8's deferral
to §4a (nit kept). S3–S6 go to the owner as follow-ups. The gate was re-run on the final tree: lint, vet, test,
cloudrun-check, web-test, web-build green.

## Lead's own findings while gating

- Codex added `/privacy/<version>` to the sitemap: reverted (the alias is canonical; prior publishes listed only `/privacy`).
- The German-translations test hard-coded the 12-08 archive: replaced by the general rule.
- `profile_test.go` asserted that no published text names sex in Strain: now pins both paths under 12-17.
- The homepage FAQ and support withdrawal lines disagreed with 12-17 §8 (`privacy-copy.test.ts` caught it): copy updated, test pins each §8 deletion.
- SCORING.md "That list is empty today" (sex in Strain): updated.

## Codex r1 (head architect)

Nine findings on PR #363. The web agent fixed F4 and F6 to F9 in round 1; the lead completes the rest.

| # | Finding | Triage | Fix location |
|---|---|---|---|
| F1 | The 455-day rescore (D339) computes the heart-zone keys beyond §3's "up to 400 days back"; `heartZoneGrant` had no lookback (`internal/scoring/heart_zone.go:19`). Pre-existing since 12-01 | **Confirmed, enforced** (not reworded) | PR #365: `ryftage.WithinHeartZoneWindow` (today + 400 local dates) at compute and under the lock in `UpsertDailyScore`; tests for the boundary, a 455-day rescore, RYFT Age `missing` |
| F2 | `scoreSteps` (`internal/scoring/compute.go:346-351`) reads the grant once; `SetWorkoutLoad` and `UpsertDailyScore` wrote sex-weighted Strain after a withdrawal | **Confirmed, fixed** | PR #365: the grant travels with the row; workout loads join the daily row's transaction under `lockApply`; a stale grant rolls back with `ErrConsentChanged`. Residual: a neutral Strain write can still pass a mid-scoring withdrawal (pre-existing) |
| F3 | `nutrition.evaluation_cohorts` (migration 0047:239-251) selects 90 days of `model_evaluation_logs` by date only; withdrawn accounts enter the per-account statistics | **Confirmed, fixed** | PR #367, migration 0109 (assigned by the head architect): the function filters source rows by `nutrition.enabled` eligibility and the current grant to the serving policy before the window functions; an older API's one-argument call fails closed (STRICT, NULL policy). Postgres and HTTP tests: withdrawing one of 11 accounts drops it from the next request |
| F4 | §4c says the coaching uses "feedback such as effort or digestive discomfort"; the pilot also stores workout minutes, body mass before and after, fluid, urine, sweat-patch sodium, carbohydrates, a measured resting metabolic rate, fatigue, a cycle-derived water-weight adjustment and a disturbed-night report | **Fix now** (EN, DE): each measurement named with its use, from `backend/internal/evaluation/calibrate.go`, `internal/periodization` and `internal/store/coaching*.go` | 12-17 §4c (new items), §5 and §13 (EN, DE); `web/tests/privacy-copy.test.ts` |
| F5 | Frozen estimates (`internal/store/coaching_eval.go:124-131`) carry model version 1.3.0 whether or not they used sex; the seed lookups trust the version (D375) | **Confirmed, fixed** | PR #366: `sex_adjusted` in the `plan` jsonb; `latestFrozenTDEE`, `readEarlierFrozenTDEE` and the evaluation forecasts skip marked rows unless the computation uses sex. No migration, version unchanged. Residual: learned calibration (`gme`, `tissue_density`, `energy_bias`) carries no mark |
| F6 | The site ships before the services roll, and the app opens `/privacy` whatever URL the API gives: a tester could read one version and consent to another | **Fix now** (docs): pause grants with `consent.grants` (PR #364), merge #364, #365 and the coaching PR first, reopen after the site, api and ingest serve 2026-12-17 | OPERATIONS → Going live with privacy 2026-12-17; D432 Rollout; `.pr-body.md` premerge block and "On merge" |
| F7 | Before re-consenting a tester also loses access to an existing meal-photo draft (`GET /v1/nutrition/recognition/{id}` answers `404`) and the meal-quality scores (nutrition daily and summary answer `200` unscored, D423) | **Fix now** (docs; verified in code) | `docs/API.md` changelog row 2026-12-10; D432 "What a tester sees"; `.pr-body.md` "What testers see" |
| F8 | EN support: "Deleting removes everything RYFT stores about you at once" contradicts §8; support names "Garmin or Suunto" for connections, §4 says a direct Suunto connection is not available | **Fix now** (EN, DE; this closes S4 and the connection part of S5) | `web/content/legal/{en,de}/support.mdx`; `privacy-copy.test.ts` pins both pages to §8 |
| F9 | §4b says you buy and pay for RYFT Plus in the App Store; in TestFlight a purchase is an Apple sandbox purchase that costs nothing and can unlock Plus (D364, D414); `en.json` says there is no subscription | **Fix now** (EN, DE; this closes S3) | 12-17 §4b and §13 (EN, DE); `web/messages/en.json` (hero facts, cost FAQ); `privacy-copy.test.ts` |
