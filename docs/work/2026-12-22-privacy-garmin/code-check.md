# RFT-238 · Privacy 2026-12-23 · code check

Checked on 2026-12-22. Backend paths below start in `backend/`. App references start in `Ryft/Features/Profile/` at the revision pinned in `web/.app-ref:1` (`903cc9ad2e46ee4048e34aeecfec9acf72390494`), inspected read-only. The references below give the line numbers in both revised drafts.

| Section | [English](../../../web/content/legal/en/privacy/2026-12-23.mdx) | [Deutsch](../../../web/content/legal/de/privacy/2026-12-23.mdx) |
| --- | --- | --- |
| §2 Availability | 19 | 21 |
| §4 Authorization, uses, retention, AI, disconnect and terms | 43–51 | 45–53 |
| §5 Explicit consent | 73 | 75 |
| §6 Recipients and sale | 89–100 | 91–102 |
| §8 Deletion and revoked connections | 143–144 | 145–146 |
| §9 Access and disconnect | 162–166 | 164–168 |
| §13 Changes | 190 | 192 |

## Availability and consent (§§2, 4 and 5)

- **No change in live behavior.** The policy in force remains 2026-12-17 in `deploy/run/config.env:13`, `docker-compose.yml:124,172` and `web/content/legal/privacy-versions.json:1`. It names neither connection list. Only the test adapter can be registered (`cmd/api/connections.go:126-137`, `cmd/ingest/connect.go:88-104`). The Garmin rollout is zero (`scripts/beta_flags.py:48`, `internal/db/migrations/0042_connections.sql:310`). The Apple Health source mapping remains in `internal/connect/source.go:38-44`. The availability paragraph in §2 comes from the English 2026-11-26 text at line 17 and the German 2026-12-08 text at line 20, narrowed to the planned connection.
- **Start and authorization.** The app shows the data and history before the user starts the browser flow (`DirectProviderDetailView.swift:23,48,75-80`, `DirectConnectionsModel.swift:140-156`). The contract and handlers require a start, provider authorization and account-bound confirmation (`docs/API.md:2199-2209`, `cmd/api/connections.go:328-368,454-501,537-578`, `internal/store/connections.go:299-345,460-470`). The sign-in experience at Garmin remains unverified until there is an adapter.
- **Explicit consent** — differs: the enforced gate checks for current health consent. A user with a current grant need not give RYFT the same consent again (`internal/gate/gate.go:15-16`, `cmd/api/connections.go:185-212`). §5 includes the direct data under existing explicit consent. §4 describes authorization at Garmin.
- **Terms and role.** Delivery on the user's instruction under the terms and privacy policy of Garmin, and the statement that Garmin does not process data for RYFT, carry forward the relationship described in `web/content/legal/en/privacy/2026-11-26.mdx:43` and `web/content/legal/de/privacy/2026-12-08.mdx:52`. These are contractual statements for owner review. The code establishes the authorization flow only.

## Data and uses (§4)

| Claim | Evidence and limits |
| --- | --- |
| Sleep stages and times, overnight heart rate variability | The direct interface supports sleep and HRV plus permission and deregistration messages. See `internal/connect/provider.go:27-39,92-99`, `internal/connect/fake/fake.go:59-68,230-265`, `cmd/ingest/connect.go:368-383,456-498` and `internal/store/direct.go:177-223`. These are planned capabilities based on the interface and test adapter. The Apple Health limitation concerns overnight HRV as RMSSD (`docs/API.md:2176-2178`, `docs/DECISIONS.md:6421`). |
| Data permitted at Garmin | `internal/connect/provider.go:66,79,97,112-113`, `cmd/api/connections.go:488-499` and `cmd/ingest/connect.go:409-411` read the reported permissions and check required grants. Enforcement by Garmin itself awaits the adapter. |
| Daily summaries, resting heart rate, steps and activities | differs: there is no such direct record or activity display path. The separate parser in `internal/wearables/partner.go:105-125,135-186` recognizes daily and activity messages including resting heart rate, with no steps field. Its coaching relay is restricted by `cmd/api/coaching.go:223-231,292-310`, `internal/store/coach_brief.go:85-89` and `internal/model/account.go:229`. §4 retains the original requirement for a new policy before receiving further kinds of data, including activities for coaching. |
| History check (outside the ported §4 wording) | `docs/API.md:2181-2182,2317`, `cmd/api/connections.go:262,296-297` and `DirectProviderDetailView.swift:78-80` specify no history. differs: `cmd/ingest/connect.go:456-462` checks a rolling time window. It does not reject every pushed timestamp before connection. The ported §4 makes no independent promise about a timestamp cutoff. |
| Recovery, sleep, readiness, personal baselines and private display | Sleep feeds scoring and personal baselines through `internal/store/store.go:961-965`, `internal/scoring/compute_steps.go:90-104,156-170,487`, `internal/scoring/compute.go:355-356`, `internal/scoring/learn.go:46-66,82-95` and `cmd/scoring/main.go:115-131`. Day and sleep reads are scoped to the signed-in user (`cmd/api/days.go:85,476-498`, `internal/store/store.go:1778`). “Only you” refers to the in-app view. differs: the test adapter records RMSSD (`internal/connect/fake/fake.go:265`), while scoring reads SDNN (`internal/scoring/compute_steps.go:100`). The scoring claim covers sleep. |
| RYFT Age (§4) | `internal/store/ryft_age.go:239-264,290-303` reads sleep duration, start and end from `daily_scores` and constructs the night. `internal/ryftage/window.go:161-175,193-195,241-245` derives average duration and variability in sleep midpoints. Both duration and regularity contribute to RYFT Age (`internal/ryftage/compute.go:99`). |
| Notifications | The optional morning notification for a processed night can be sent when the first recovery score is ready (`cmd/scoring/service.go:74-103`, `internal/notify/coach.go:26-46`, `internal/notify/service.go:178-234`, `cmd/scoring/main.go:78-87`). differs: `internal/notify/service.go:775-804` can find previously scored workouts, but the direct interface cannot ingest an activity. Omitted activity alerts. |
| Connection record and credentials | Account identifier, permissions, connection time, latest delivery and encrypted access and refresh credentials are handled in `cmd/api/connections.go:32-35,482-502,576-595`, `internal/store/connections.go:460-478` and `internal/store/direct.go:220-223`. Only the API service receives the connection key in `deploy/run/api.yaml:102`. |
| Delivery retention | `internal/store/inbox.go:26-32,202-220,319-329,363-383` and `internal/store/direct.go:164,349-352` clear processed payloads and retain receipts for 30 days. The receipt includes kind, record ID, checksum and timestamps. The 14 days in §4 combine seven days pending and seven more after failure. differs: failure can occur earlier and both sweeps run periodically in batches, so the code alone cannot guarantee the absolute 14-day deadline restored from the earlier policy. Sleep and HRV use the same health tables as Apple Health records (`internal/store/direct.go:177-223`). Direct records are separately identifiable for deletion. |

## Recipients, sale and AI (§§4 and 6)

- Google Cloud, Supabase and the Apple push service, including notification text, were already covered. See `web/content/legal/en/privacy/2026-12-23.mdx:89-94` and `internal/notify/service.go:178-234`. No missing service was identified. Garmin is the only recipient added. The no-sale and no-advertising statement at line 100 now explicitly covers the data and its derivatives.
- No current model path for these records was found. The 2026-12-23 draft is absent from the coach brief, coach decision, nutrition pilot, sex in coaching and meal photo lists, including public meal photos (`internal/model/account.go:167,213,229,277,356-367`). See `internal/coach/day.go:95`, `internal/store/coach_decisions.go:25`, `internal/store/coach_brief.go:88`, `internal/store/nutrition_recognition.go:62-81` and `cmd/api/meal_photo_routes.go:33-69`.
- Never training, evaluating or improving models with these data or their derivatives, separate revocable consent before any future AI use, and the ban on sale and advertising are policy commitments. The code check covers current routes and grants. There is no Garmin AI feature or associated consent screen today.

## Disconnect, deletion and access (§§4, 8 and 9)

| Claim | Evidence and limits |
| --- | --- |
| Disconnect in the app | `DirectConnectionsModel.swift:166-179`, `cmd/api/connections.go:643-689,753-790` and `internal/store/connections.go:497-561,572-593` remove the link from the list, delete direct data and queued deliveries and arrange provider revocation. `internal/store/direct.go:25-47` limits deletion by source and provider, preserving Apple Health copies. Affected days are queued for recalculation. |
| Up to 30 days for revocation, including account deletion | `internal/store/store.go:251-264,300-307`, `internal/store/connections.go:35,497-561,716-734` and `cmd/api/connections.go:753-790,966-983` cover active and pending credentials, retry and expiry. The queue retains both account identifiers, encrypted credentials and operational retry fields. §§4 and 8 name both identifiers and the same period. Reconnection can prevent revoking a live grant. |
| End at Garmin | A verified deregistration can pass with consent withdrawn. When processed, it removes direct health data and other inbox records, clears the provider identifier and permissions, queues recalculation and records the revocation (`cmd/ingest/connect.go:174-215,347,403-411`, `internal/store/direct.go:361-394`). The API purge removes leftover credentials on its next run (`internal/store/connections.go:885-892`). §9 specifies when the deletion described in §4 takes place. |
| 90-day revoked listing (§8) | `internal/store/connections.go:36,432-452,541-555,885-892` covers the purge interval and moving the same provider account to another RYFT account. differs: replacing the Garmin account on the same RYFT account deletes the old link. §8 limits the 90-day listing to termination at Garmin or moving the same Garmin account to another RYFT account. Cleanup timing depends on the purge run. |
| Export | differs: `DataExport.swift:13-42,161-210` exports account, day, workout and manual data. It does not include raw direct samples, sleep segments or connection records. §9 retains the right to request a copy under the existing access provision (`web/content/legal/en/privacy/2026-12-23.mdx:162,166`). It makes no promise that the JSON export contains every delivery. |

## Gate review

- `internal/model/account.go:121-164,184,200,243,262` names Garmin only for 2026-12-23, keeps earlier direct versions for other providers and extends the four existing 2026-12-17 scopes. The unscoped refresh check accepts either list. Serving and individual refresh use the provider (`cmd/api/connections.go:185-198,284,331-335,454-458,549-552,855-886`).
- Refresh selection, the last check before calling the provider and the locked save use the provider and latest grant (`internal/store/connections.go:766-798,815-825`). Hook and consumer checks are in `cmd/ingest/connect.go:193-220,347-350,448-450`. Admission and application use the provider, cutoff and latest unrevoked grant. Application also checks the admitting grant, including the fallback for older records without a grant ID (`internal/store/inbox.go:115-149`, `internal/store/direct.go:298-321`). Transaction boundaries and the verified deregistration exception remain intact.
- Reviewed the diff and new files against all six traps and ten classes. No publication, configuration, route, flag, job, infrastructure, translation catalog or older policy changed. No migration, decision number or model version was added. `docs/API.md:2174-2216` names no qualifying dates. No new test file changed the package map.

## Verification

In round 3, both model checks passed against the current list and a temporary publication fixture that included 2026-12-23. The model and store packages and vet passed. The new PostgreSQL cases compiled and skipped locally. The full suite again encountered sandbox restrictions on local listeners. The detailed runs below are from round 1.

`cd backend && go vet ./... && go test ./...` ran with a writable temporary Go cache and downloads disabled. **Vet passed. The full test run failed.** The sandbox denied local listener binds, including HTTP test servers. Listener-dependent tests also timed out. A bounded rerun showed failures in the same 14 packages. Focused tests in `internal/model`, `internal/store`, `cmd/ingest` and `cmd/api` passed with PostgreSQL cases skipped. **DB** below means skipped locally, awaiting CI.

A temporary in-memory test, `TestGarminOfflineStart`, exercised the real start handler with the flag enabled and the draft serving. It passed with 200 for a 2026-12-23 grant, 403 `consent_required` for 2026-12-17, 404 for the test provider and only one state write. This supplementary test ran via a Go overlay outside the tree.

`node web/scripts/check-policy-version.mjs --strict` passed for 2026-12-17. `git diff --check` passed. Web targets and smoke were left to the lead as requested.

| Review class | Coverage |
| --- | --- |
| 1. Consent and withdrawal | tested: `TestGarminPushAndConsumerPolicy`, `TestConsentCutoffInHookAndConsumer`, `TestConsumerDropsWithoutConsentInForce`, `TestUnnamedPolicyAcceptsOnlyVerifiedDeregistration`. DB — `TestGarminPushLatestGrantOnPostgres`, `TestProviderConsentForRefreshAndInbox`. |
| 2. Stale state | tested: `TestRefreshConsentRefusalBeforeOpeningTokens`. DB — `TestRefreshConsentChangesDuringProviderCall`. |
| 3. Account switch | tested: `TestConsumerIgnoresMismatchedEvents`. DB — `TestConfirmRelinkMovesTheProviderAccount`. |
| 4. Once only | tested: `TestConsumerIsIdempotent`. DB — `TestApplyDirectIsIdempotentAndReplacesTheNight`, repeated delivery in `TestGarminPushLatestGrantOnPostgres`. |
| 5. Offline queue | tested: `TestUnnamedServingPolicyRefusesDirectPushAndQueuedItem`. DB — `TestInboxRevisionNotRevivedByRegrant`, `TestGarminInboxAdmittingGrant`. |
| 6. Failure paths | tested: `TestHookStoreFailureIs503AndFlushesNothing`, `TestRefreshConsentRefusalBeforeOpeningTokens`. |
| 7. Flags, rollouts and configuration | tested: `TestPrivacyPolicyInForce`, `TestConnectRegistryRefusesAProviderWithoutAnAdapter`, `TestConnectionPolicyByProvider`, `TestGarminOfflineStart`. DB — `TestGarminStartRequiresNamingPolicyAndGrant`, `TestSyncStatusProviderListing`. |
| 8. Secrets and logs | tested: `TestHookLogLineCarriesNoIdentity`, `TestConsumerLogCarriesNoPayload`. |
| 9. Numbers | tested: `TestConnectionPolicyByProvider`, `TestSensitivePolicyVersionsMatchPrivacyPages`, `TestBetaScopeNamingListsMatchPublishedVersions`. DB — `TestDeregistrationQueue`, `TestPurgeConnect`. |
| 10. What the user reads | tested: `TestSensitivePolicyVersionsMatchPrivacyPages`. Reviewed both drafts side by side in `new-sentences.md`. Draft and output checks in `web/tests/legal.test.ts` and `web/tests/output.test.ts` await the lead's web run. |
