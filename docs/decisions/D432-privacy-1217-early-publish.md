## D432 — Privacy 2026-12-17 in force before the beta (2026-12-10)

On 2026-12-10 the owner decided to publish D421’s English policy. He wanted to use Nutrition coaching
before the public beta (“vor dem Beta-Start selbst nutzen”). The owner’s `GET /v1/coaching/daily-briefing` returned
`403 consent_required` (request `01a25f32-3b3d-7a00-981a-ef37cebdf789`). For a pilot account,
`nutritionGate` calls `NutritionPilotGrant`, which requires a current grant to a version in
`nutritionPilotPolicyVersions`. Its only entry is 2026-12-17. While the API served 2026-12-08,
`POST /v1/me/consent` refused 2026-12-17 because it accepts only the version in force.

**Readiness.** In both languages §2 now describes the small TestFlight group, the subsequent public
beta and the per-account rollout. The January date would go stale, and the old wording suggested the
features would be open to everyone. GPS, live Bluetooth heart rate, Garmin direct and the AI coach
note already have availability conditions in §2, including “once activity recording is available in
your app” and “where available in your app version”. None of those four processes data today.
The app has no location or Bluetooth recording code, `CONNECT_PROVIDERS` is empty and no coach-note
service runs. D421’s conditional server-storage wording for routes and samples stays because it
already describes more processing than happens today. §§4c and 8 already describe the hosted
coaching relays as disabled (D272, D274, D275). The privacy review found two more sentences, fixed in
both languages before publication. §9 sent readers to "Section 10" for the meal-photo drafts and request
records, which §4a describes. §3 limited the heart-zone minutes to adults "who consented to this version",
while every version in `ryftAgePolicyVersions` (2026-12-01 onwards) admits them. It now reads "a version of
this policy that describes them".

**Version and date.** Keep the ID 2026-12-17. The body gives no effective date. §13 refers to
“the version of 2026-12-17”. The page shows “Version 2026-12-17” and, from `effective`,
“In force since 10 December 2026”. A new ID would require changing every naming list, including
`mealPhotoPublicPolicyVersions`, the `HYDRATION_POLICIES` smoke list and the app’s exact-version
analytics gates (D421). The owner would need a new app build before consenting. The Sentry gate
in `deploy.yml` runs `web/scripts/check-hosting.mjs` and refuses a future effective date.
If the merge moves to a later day, set the English `effective` to that day before merging.

**Fix round 1 (the head architect's Codex review, 2026-12-10).** Publishing activates code paths that the
naming lists already admitted, so the text and the code had to agree first. Text, EN and DE: §4c names each
optional coaching measurement and its use (workout and fluid data for the sweat rate and the after-session
fluid, sweat sodium, carbohydrates, discomfort and effort, fatigue and a measured resting metabolic rate in
the low-energy-availability check, a disturbed night only in aggregate checks of at least 10 accounts, and
the cycle water-weight adjustment only with at least two tracked cycles). §4b says a TestFlight purchase is
a free Apple sandbox purchase. §§5 and 13 follow. The owner approves this wording. Code, each in its own PR
ahead of this one: #364 (`consent.grants`, the cutover pause), #365 (the heart-zone keys only within the
disclosed 400 days, enforced rather than reworded; the Strain sex rechecked under the consent lock), #366
(frozen coaching estimates mark sex use, so seeds respect the grant, D375) and #367 (migration 0109, number
from the head architect: `nutrition.evaluation_cohorts` filters its source rows by the pilot flag and the
current grant to the serving policy before the per-account statistics, so a withdrawn account leaves the
next metrics request).

**Language and connections.** German stays a draft pending counsel’s decision about the binding
language (TODO RFT-156). Its permalink retains the draft banner and `noindex`, and `/de/privacy`
keeps its 301 to `/privacy`. The text changes health processing, including what a Garmin
connection delivers (sleep stages and overnight RMSSD; Suunto only through Apple Health), so
`CONNECT_MIN_POLICY_VERSION` moves to 2026-12-17 under D259. The cutoff has no effect
while ingest serves no provider.

**Rollout.** Four separate deployments come first, in this order: PR #364 (the flag `consent.grants`), PR #365
(the rescore of the heart-zone keys only within 400 days, the Strain sex rechecked at write), PR #366 (frozen
coaching estimates mark sex use; seeds respect the grant, D375) and PR #367 (migration 0109, consent-filtered
evaluation cohorts). Merge one PR. Wait until its `deploy.yml` run succeeds and its new api revision serves
100 % of traffic, which is step 1's check in #364's runbook. Only then merge the next PR. After #366, record
its api revision. That revision is the earliest rollback target for this chain, and step 7 uses it in place of
`REV364`. After #367 serves, follow #364's runbook: the pause (step 2), the smoke consent and the merge of #363
(step 3), and the reopen (steps 4 to 6). Pause
grants: `adm -X PUT "$API/v1/admin/flags/consent.grants" -d '{"enabled":false,"rollout_pct":100}'`. An
explicit `"enabled": false` makes `POST /v1/me/consent` answer `503` with `Retry-After: 60` and record
nothing; withdrawals are never paused. The pause is needed because the site ships before the services
roll, and the app opens `/privacy` whatever URL the API gives, so in that window a tester would read one
version and consent to another. Give the smoke account consent to 2026-12-17 immediately before the
merge. Merge with nothing in between. `deploy.yml` ships the site and rolls api and ingest with the new
policy. Reopen grants only after the merge commit’s `deploy.yml` jobs `site` and `deploy` succeed and
step 5 of PR #364’s **Pause health-data consent grants for a policy cutover (D432)** confirms that
https://ryftlab.de/privacy, `privacy_policy_version` from `GET /v1/config` and `PRIVACY_POLICY_VERSION`
on every api and ingest revision receiving traffic all show `2026-12-17` (keep grants paused on failure
or rollback and follow step 7 before a later rollback). Then every account consents again in the app.

**What a tester sees.** The app's consent sheet for 2026-12-17 opens at the next start. Until the
tester consents, `gate.Consented` fails for a 2026-12-08 grant: sync, Train, check-in, RPE, nutrition,
hydration and meal-photo writes and connection starts answer `403 consent_required`. So does
`GET /v1/coach/brief` (`coach.BriefGrantValid`), which worked under 2026-12-08. Two more things stop until
the tester consents. An existing meal-photo draft: `GET /v1/nutrition/recognition/{id}` turns a stale
health grant into `404` (`RecognitionDraft` in `internal/store/nutrition_recognition_drafts.go`, called by
`getRecognition`), and consenting restores access only while the draft is within its 24-hour lifetime.
And the meal-quality scores: nutrition daily and summary still answer `200` but unscored (D423, "scores
under current diary consent"; `nutritionDaily` scores only when `coachingConsent` holds). Reads (days, trends, workouts, `/v1/me`, nutrition
daily and summary without scores, as above, `/v1/age`), every `DELETE` including account deletion, the exports and the
decision log keep working. Scoring keeps admitting any grant that is not withdrawn, and the morning
push has no consent check. No naming list holds 2026-12-08 without 2026-12-17, so no feature is
lost by consenting: profile body data, RYFT Age, hydration and meal photos name both. An
allow-listed tester's meal-photo AI grant under 2026-12-08 stays valid; a percentage-only account
needs a new one under 2026-12-17 (D420). After consenting, the pilot, the coaching brief, athlete
status, the decision log and both sex uses open where their flags allow. Strain then weights by
the profile sex: `training_load` moves at once (computed on read), stored day scores only when
they are scored again (a grant starts no rescore). So the go-live order (OPERATIONS → **Going live with
privacy 2026-12-17**) ends with a rescore of every account after the consents, as D337's did. Without it a
consenting account's Strain history mixes midpoint and sex-weighted days.

**Residuals at publication.** The leads of #364 to #367 left these gaps open. Each one says what the
2026-12-17 text promises and what the code does instead.
- **#365: older heart-zone values are dropped.** A day-401 rescore keeps the stored heart-zone and
  awake-heart-rate minutes only if model 2026.12.3 or later wrote them. It drops values from older models
  instead of keeping them. RYFT keeps less than §8 says, not more.
- **#366: N2R night tags carry no sex-use provenance.** Night scoring stores N2R tags in
  `nutrition.daily_biometric_baselines.n2r_score_breakdown` (for example `underfueled_high_strain`) without
  recording whether the sex was used. After a withdrawal or a switch to `unspecified`, the next day's
  readiness can still read one sex-shaped tag through `readCoachNights`, for about one day. The fix needs
  provenance on the night breakdown, which is a scoring change.
- **#367: the operator can difference the evaluation metrics.** The same admin key that reads the metrics also
  changes the pilot allow-list. So two releases for overlapping cohorts can reveal one tester's
  contribution. `docs/API.md` no longer calls the metrics anonymized. A control across releases would itself
  have to store the contributor sets.
- **German text.** DE 2026-12-17 stays a draft (counsel's RFT-156). German-speaking testers consent to the
  English version, and `/de/privacy` redirects to it.

Sex as a Strain input (D310, D421) now applies to accounts
that consent. The owner can reverse that decision only with a new policy version.
Correct a published text by issuing a new version. Never revert this publication.
