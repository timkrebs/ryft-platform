**Before the merge that moves `PRIVACY_POLICY_VERSION` to 2026-12-17: run `scripts/sql/consent_smoke_account.sql` with 2026-12-17 (OPERATIONS).** That merge is a separate, later PR. This one moves nothing into force.

## What this is

The owner decided on 2026-12-08 that the public TestFlight beta on 2027-01-01 ships every flagged feature on for good, plus GPS recording, live Bluetooth heart rate, the AI coach note (C2) and Garmin direct connection. "We don't let the lawyer hold us up": the text is written accurately now, counsel reviews it afterwards.

Privacy **2026-12-17** (EN and DE) is a **draft, not in force** (D418, web D29). `/privacy` keeps serving 2026-12-08. `PRIVACY_POLICY_VERSION`, `privacy-versions.json`, `config.env` and compose don't move. No feature code and no flags change.

## Sections added (against 2026-12-08)

- §2: the beta's scope. The 2026-12-08 sentence that N2R, CGM and coaching "are not part of this version" is gone.
- §3: morning check-in and session RPE with the estimated recovery (F16's missing parts), sex as a Strain input, GPS recording, live Bluetooth heart rate, tracker catalog and IDs, the import's exercises.
- §4: Garmin direct connection (what Garmin sends, tokens, revocation, retention, role). Suunto stays on Apple Health.
- §4a: the meal-photo correction memory (M12).
- §4b: Plus purchase history and the App Store Server API.
- §4c (new): N2R, CGM and weight imports, coaching (with sex as a coaching input), the jobs, partner relays (off).
- §4d (new): daily coach brief, athlete status, decision log, guardrail push.
- §4e (new): the AI coach note (purpose `coach`, Plus only, Vertex AI `eu` with Anthropic's models, what is and isn't sent, retention).
- §§5, 6, 8, 9, 12, 13: the matching bases, recipients, retention, rights and change line.

## Naming lists (inert until the version is in force)

2026-12-17 joins `profileBodyPolicyVersions`, `athleteStatusPolicyVersions` (first), `coachDecisionPolicyVersions` (first), `ryftAgePolicyVersions`, `sexInStrainPolicyVersions` (first), `sexInCoachingPolicyVersions` (first), `mealPhotoAIPolicies` (Anthropic route), `hydrationPolicyVersions` and `check_api.py`'s `HYDRATION_POLICIES`. `POST /v1/me/consent` returns 422 for any version except the one in force (`backend/cmd/api/beta.go`), so nobody can consent to 2026-12-17 before the publish PR.

## Site mechanism (web D29)

`/privacy` and the policy check follow the newest **published** English page. A newer English page must be `status: draft`. It is served only at its permalink, `noindex`, not in the sitemap and not linked. This replaces D248's "drafts live in docs/work".

## Assumptions (please check)

- **C2 (coach note):** written from the merged contract (`docs/COACH.md`, D366–D372, #330/#331): purpose `coach` in `ai_consents`, Plus only, Vertex AI `eu` running Anthropic's models, COACH.md's allow-listed input (no status days, never `deficit_reason`, no account, device or note IDs), Vertex request logging off, notes 90 days, request records 7 days. The C2 service isn't built yet, so the text holds it to that contract.
- **GPS:** from the app's ADR 0005 and API_REQUESTS R19. The platform has no route endpoint yet. The text says the route is used only while recording, is trimmed by privacy zones on the iPhone (the zones never leave it), and is stored with the activity on the iPhone and, once the activity is saved to the account, on RYFT's servers. It's deleted with the activity or the account. If the beta keeps routes on the phone only, the publish PR narrows the sentence.
- **BLE chest strap:** processed on the iPhone; samples stored with the activity like HealthKit heart rate (same consent and deletion), and uploaded with the activity (`hr_samples`, R19). The text doesn't say whether the app writes them to Apple Health: no source either way.
- **Garmin:** from D257–D260 and the code on #234/#235: sleep stages and overnight HRV (RMSSD) only; tokens encrypted, api only; inbox 7 + 7 days, digests 30 days; revocation retried for 30 days; a revoked connection is listed for 90 days. **Role:** 2026-12-08's wording (on the user's instruction, not RYFT's processor). D257 leaves the role to phase 2, so U8 stays open.
- **M12 (meal-photo memory):** from #344 (D397–D411, merged dark): on by default, switchable, entries 12 months after last use, correction rates without an account ID kept 400 days, small counts hidden. Whether the default may be on under Art. 9 is counsel's question (that branch's D397).
- **Sex as a Strain input:** 2026-12-17 is its first naming version, so Strain starts using the profile sex for accounts that consent. This is reversible by the owner: drop it from `sexInStrainPolicyVersions` before the publish PR.
- **Partner relays:** off (D275, fixtures only), so none is named as live.
- **D numbers:** D418–D420, because M12 (#344) holds D397–D411 and #346 holds D412–D417. Migration 0106, because #344 and #346 each add a 0105.

## The app (ios-lead, separate PR)

The app's own lists need 2026-12-17 before the publish PR: `Ryft/Environment/ConsentState.swift` `profileBodyVersions`, and every event's version list in `Ryft/Analytics/AnalyticsCatalog.swift` (`sync_triggered`, `sync_completed`, `quick_log_action`, …), plus any check-in, Plus or coach list the app keeps.

## On merge

Docs, tests, the Go lists and the site. `deploy.yml`: the migrate job has nothing new; api, ingest, scoring and notify roll with the same `PRIVACY_POLICY_VERSION` (2026-12-08); the site job ships the two draft permalinks. Nothing changes for users.

## The later publish PR (owner)

1. `scripts/sql/consent_smoke_account.sql` with 2026-12-17 (OPERATIONS), right before the merge.
2. In that PR: `status: published` and `effective` on the EN page, `privacy-versions.json`, `PRIVACY_POLICY_VERSION` in `config.env` and compose, `CONNECT_MIN_POLICY_VERSION` → 2026-12-17 (a new purpose), and the 2026-12-08 pins in `web/tests/legal.test.ts`/`output.test.ts`.
3. Merge; every account consents again.

## Counsel

`web/docs/LEGAL_CHECKLIST.md` §4 lists every open item (U1–U15, P1–P8, the 25 meal-photo items) and marks the ones this version answers by disclosure.
