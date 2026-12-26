# Proof for 19 January, part A: access, writes, sync, training

Brief: head architect, 25 Dec 2026 (and follow-up 1). Read from `origin/main` e2f59c04. Branch `test/beta19-access`.
Scope: sections 1 (access, consent, isolation), 2 (sync, offline retries, write-route idempotency), 5 (strength
training), state lines 7–13. The numbers (sleep, recovery, strain, nutrition, hydration) are part B, not here.

In force (`deploy/run/config.env`): `PRIVACY_POLICY_VERSION=2026-12-17`, `BETA_GATE=off`, `APP_ATTEST=warn`,
`PLUS_SANDBOX=beta`, `CONNECT_PROVIDERS=garmin` (preview on, cap 1), `CONSENT_ENFORCE` unset (= on). The live flag rows
are in production's database: `prod: owner`.

**Proof classes.**
- `test`: ran green in this session on this Mac (`go test -run … -v`, leaf results read, a parent PASS whose subtests
  all skip counts as a skip).
- `test-ci`: a Postgres-backed test. It skips here (no `RYFT_TEST_POSTGRES_URL`: a scratch server and the compose lock
  both needed approval in this headless session). CI's `test` job runs the whole suite with `RYFT_TEST_POSTGRES_URL`
  set (`.github/workflows/ci.yml:223`), where these tests skip only without that variable. Run 51792313478 on this PR
  (head 5e71b6b6) was green; the job keeps per-test results in a JSON file and prints only failures, so a single
  test's pass is not in its log.
- `code`: read only. `docs`: only documented. `prod: owner`: only production can show it.

Paths are under `backend/` unless they start with `docs/`, `deploy/` or `scripts/`. API.md line numbers are at e2f59c04.

Owner decision 25 Dec: functions the 2026-12-17 policy closes stay in the app, closed, and are no priority for
19 January. For them one proof is enough: they are closed, and deletion and withdrawal still work.

## 1. Access, consent, isolation

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| 1.1 Expired, malformed, foreign-signed, anonymous token → 401 | Authentication (API.md:319–333), Errors 401 (:272) | `internal/auth/auth.go:148` `Middleware`, wraps all of `/v1/` (`cmd/api/main.go:405`) | none, always on | yes | `test` `TestSupabaseRejectsBadTokens` (12 cases: expired, wrong iss/aud, anon/service role, no exp, foreign key, HS256 and `none` algs → 401 with reason); `TestMiddlewareRejectsMissingOrMalformedBearer`; `TestSupabaseUnavailableWithoutKeys` (JWKS down → 503, not 401) | no test goes through `newMux` to `/v1/config` or `/v1/me`; the wiring is one line (main.go:405) | — |
| 1.2 New account, first request | Conventions → Users (API.md:81) | `cmd/api/main.go:442` `ensureUser` → `internal/store/store.go:131` `EnsureUser` (insert on conflict :167, tombstone check :148) | none; with `BETA_GATE=off` a new account gets everything a consent opens | yes, any Sign in with Apple account | `test-ci` `TestRemoteConfig` (config for two fresh users), `TestConsentAndInviteAPI` (new user: no consent, no beta access, grant, withdraw), `TestEnsureUserConsentAndRevisionOneSnapshot` | no HTTP test that a fresh id's `GET /v1/me` is 200 with `consent: null` | platform (P1) |
| 1.3 Existing account: `GET /v1/me`, `GET /v1/config` | `GET /v1/me` (:1776), `GET /v1/config` (:2771) | `cmd/api/main.go:527` `me`; `cmd/api/config.go:21` `remoteConfig` | both in `gateOpen` (`cmd/api/beta.go:27`) and exempt from App Attest | yes | `test` `TestBetaGate` (both served without beta access under `on`); `test-ci` `TestRemoteConfig` (every seeded flag and its default, flag count pinned), `TestRemoteConfigAnalytics` | — | — |
| 1.4 Deleted account's token → 401 `deleted` | Authentication (:325), `DELETE /v1/me` (:2138) | `cmd/api/main.go:457`; `cmd/ingest/main.go:158` | — | — | `test` new `TestEnsureUserDeletedAccountIs401` in `cmd/api` (an ordinary deleted account → 401 reason `deleted`; through `newMux`, `GET /v1/me` and `/v1/days` are 401 with the challenge and count as `deleted`) and `cmd/ingest` (`POST /v1/sync` → 401); `test-ci` `TestDeleteUserErasesEverythingAndStaysDeleted` (`EnsureUser` → `ErrDeleted`) | — | — |
| 1.5 Blocked account | none: API.md has no blocked state | none. `DELETE /v1/admin/users/{id}/access` (`cmd/api/adminauth.go:463`) clears `beta_access`, which does nothing while `BETA_GATE=off` (`cmd/api/beta.go:43`) | — | n/a | `code` | **no way to block one account** short of deleting it; a Supabase ban stops refreshes only, the access token lives until `exp` | owner (decide), then platform |
| 1.6 Invite (beta access) | Errors `invite_required` (:113); `POST /v1/me/invite` (:3241) | `cmd/api/beta.go:42` `betaGate`; `internal/gate` | `BETA_GATE=off`: no route checks the invite | everyone; the invite is irrelevant | `test` `TestBetaGate` (on: 403 `invite_required` outside the open list; off: all pass; warn: served with `X-RYFT-Gate`) | the invite is no access control for 19 Jan, by config | owner (confirm gate off is meant) |
| 1.7 Account state, reinstall, app version, maintenance | Conventions → Device, App token, App build (:90–92) | App Attest per install (`/v1/app-attest/*`); push binding per install (`internal/store/push.go:72`) | `APP_ATTEST=warn`: a request without a valid token is served and logged | yes | `test` `TestAppAttestWarnAndOn`, `TestAppAttestExempt` (internal/gate); `code` for the rest | only two account states (live, deleted). **No minimum app version** (the build header is read nowhere but the warn line). **No maintenance switch**; only per-function flags and the `consent.grants` pause (D432) | owner (decide on forced update and maintenance), iOS |
| 1.8 An absent or unknown flag never opens a function | `GET /v1/config` → flags (:2800, :2857–2879) | `internal/flags` `Enabled` (absent → off); `cmd/api/config.go:28–37` | three explicit exceptions, none opens health data: `sync.gzip` absent → true (config.go:32, D430, transport only); `consent.grants` absent → grants open (pause switch, D432); `push.enabled` stops pushes only on an explicit false (`internal/notify/service.go:644`, D416) | — | `test` `TestEnabled` ("a missing flag is off"; disabled and the allow-list), `TestEvaluateAndKeys`, `TestOn` | API.md:2800 tells the app to use its compiled default for a missing key: a compiled default of on (`train.enabled`, `sleep.planner`) opens a screen when the key is missing | iOS (compiled defaults of gated features off) |
| 1.9 A function's name or flag is no evidence of access: the policy decides | D440 | `internal/model/account.go:95–180` (`Names*` allow-lists by version); checked at `cmd/api/train_import.go:167`, `nutrition.go:117`, `energy.go:64`, `meal_photo_routes.go:69/154`, `hydration.go:170`, `n2r_recompute.go:77`, `internal/notify/coach.go:43`, `model.ConnectGate` (account.go:146) | 2026-12-17 does not name: training import, food diary, hydration, meal photos, direct connections (Garmin preview excepted), coach brief, decision log, nutrition pilot | named: profile body, athlete status, RYFT Age, sex in Strain | `test` `TestPrivacyPolicyInForce` (reads config.env, pins 2026-12-17 and 15 `Names*` answers); `TestUnnamedImportPolicyRefusesBeforeBodyOrFlags` (closed even with `CONSENT_ENFORCE=off`); `test-ci` `TestBetaScopeWrites`, `TestCoreBetaKeepsProfileStatusAndAge`, `TestAPIPolicyRollbackClosesDraftUses` | `GET /v1/config` flags do not fold the policy in (only `sync.fitness_types` does, config.go:35): `train.import` reads on while every import answers 403 (Contradiction C1) | iOS (hide closed functions; don't loop on the consent screen), platform (C1) |
| 1.10 Health data consent | `POST`/`DELETE /v1/me/consent` (:3083–3105) | `cmd/api/beta.go:62` `postConsent` (422 unless the version in force :68; 409 `consent_changed` :83; 503 while paused :79), :102 `deleteConsent` | `consent.grants` pause blocks grants only | yes, under every gate | `test` `TestUnpublishedBetaConsentRefused`; `test-ci` `TestConsentAndInviteAPI` (422 old version, 204 grant, 204 withdrawal), `TestConsentChangedConflict`, `TestConsentRegrantAfterWithdrawal`, `TestConsentRevokeAfterWaitingGrant` | — | — |
| 1.11 Body data (sex, weight) | Errors `consent_required` D306 (:114); `PATCH /v1/me` | `cmd/api/profile.go` (`NamesProfileBody` on the grant's version) | not a separate choice: the health grant opens it when its version names the body (2026-12-17 does) | yes, with a 2026-12-17 grant | `test` `TestNamesProfileBody`; `test-ci` `TestProfileBodyPatch`, `TestProfileWriteRefusesWithdrawnConsent`, `TestRestingInputsNeedProfileBodyConsent` | body data has no yes/no of its own; whether the text needs one is legal | lawyer |
| 1.12 AI per purpose | `POST /v1/me/ai-consent` (:3107) | `cmd/api/meal_photo_routes.go:28` (`coach` → 404 :39; `declined` always stored :46; `granted` needs invite gate, flag, adult, version in force, `NamesMealPhotoAI` :54–69) | flag `nutrition.recognition` off; 2026-12-17 names no meal-photo AI | declined: yes. granted: no (422) | `test` `TestAIConsentPostPurposeOrDefault` (11 purpose shapes); `test-ci` `TestAIConsentRevisionAndHistory`, `TestRecognitionDoesNotStoreAfterWithdrawal` | — | — |
| 1.13 Analytics | `GET /v1/config` → `analytics` (:2805, :2850–2855) | `cmd/api/config.go:58` (null without a project key) | the opt-in is the app's; the server stores none | app-side | `test-ci` `TestRemoteConfigAnalytics` | the server cannot prove the opt-in | iOS |
| 1.14 Crash reports | none | none (server Sentry reports the server's own errors) | — | app-side | none | no contract and no server record for a crash-report choice | iOS; lawyer (is the app's crash reporting in the text in force) |
| 1.15 D464: `PUT /v1/journal/{day}` refused without consent | Errors `consent_required` D464 (:114, :273) | `cmd/api/main.go:364` `writeConsent(h.putJournal)`; `cmd/api/recovery.go:80` (warn acts as on); store recheck under the apply lock (`internal/store/journal.go`) | `CONSENT_ENFORCE` on | yes | `test-ci` `TestJournalSaveNeedsConsent` (403 before the body, nothing stored, GET open, re-grant stores), `TestJournalSaveRefusesAConsentRevokedAfterAdmission`, `TestJournalAndBehaviorWritesWithoutAnyConsent`, `TestPutJournalDayUnderRechecksItsGrant` | — | — |
| 1.16 D464: `POST`/`PATCH /v1/behaviors` refused without consent | same | `cmd/api/main.go:359–360` `writeConsent` | same | yes | `test-ci` `TestBehaviorWritesNeedConsent`, `TestBehaviorWritesRefuseAConsentRevokedAfterAdmission`, `TestBehaviorWritesUnderRecheckTheirGrant` (GETs, impact and DELETE stay open) | — | — |
| 1.17 `POST /v1/sync` refused without consent | `POST /v1/sync` (:1519) | `cmd/ingest/main.go:259` `admitted` → `gate.Consent`, before the body (:265) | `CONSENT_ENFORCE` on; in `warn` a sync is served (unlike D338/D464 writes) | yes | `test` `TestAdmitted` (no consent or an older policy → `consent_required`; consent warn served with header), `TestAPIDocConsentExampleMatchesCode`; `test-ci` `TestHealthKitWithdrawalHonoredByBothSyncStages` | nothing in `scripts/check_cloudrun.py` stops a template from setting `CONSENT_ENFORCE=warn` | platform (P2: pin it) |
| 1.18 Withdrawal clears queued state | `DELETE /v1/me/consent` (:3083–3105) | `internal/store/beta.go:225` `revokeConsent` under `lockApply`: `revoked_at`, RYFT Age, held `provider_inbox`, coach decisions and pending, guardrail claims and periods, consent revision, recognition drafts | never paused (D432) | yes, exempt from beta gate and App Attest | `test-ci` `TestConsentAndInviteAPI`, `TestQueuedConsentGrantAllowsWithdrawalAndDeletion`, `TestGuardrailPeriodStateErasedByWithdrawal`, `TestGarminHeldWithdrawal` | no single test that one withdrawal clears every table at once | platform (P2) |
| 1.19 Withdrawal stops health pushes already queued | Push (:2959 ff.) | `internal/notify/service.go:497–512`, `carriesHealthData` :132; `internal/store/push.go:345` `HoldHealthPushBinding` (consent rechecked per device and per resend) | D435 | yes | `test` `TestHealthPushesCheckConsentAtTheSend` (withdrawal before the first or between two devices; a later grant does not replay), `TestSessionPushesCheckConsentAtTheSend`, `TestGuardrailWithdrawalDuringAPNsPreparation`; `test-ci` `TestHoldHealthPushBindingAsNotify` | — | — |
| 1.20 Withdrawal stops `SYNC_STALE` | Push (:2972) | `internal/notify/service.go:300–346` `CheckStale`; `internal/store/push.go:392–398` `StaleCandidates` | **no consent filter** (compare `NoNightCandidates`, push.go:219) | yes | `code` | **Defect A1** | platform |
| 1.21 Withdrawal stops scoring, retries, sync status | `DELETE /v1/me/consent` text | `cmd/scoring` (queue closed on a no-consent event); `cmd/api/syncstatus.go:121` | `CONSENT_ENFORCE` on | yes | `test` `TestCloseNoConsent`, `TestSyncStatusCacheConsentAndExpiry`; `test-ci` `TestHandleEventClosesTheQueueWithoutConsent`, `TestEngineSkipsWithoutConsent`, `TestDailyScoreWaitsForUncommittedWithdrawal`, `TestSyncStatusWithdrawnConsent`, `TestFoldWorkoutsSkipsAccountsWithoutConsent` | — | — |
| 1.22 Withdrawal stops connection refresh and Garmin deliveries | Connections (:2174) | `cmd/api/connections.go:907` `refreshStep`; ingest hook and consumer | preview, cap 1 | one allow-listed account | `test` `TestRefreshConsentRefusalBeforeOpeningTokens`, `TestConsumerDropsWithoutConsentInForce`, `TestConsentCutoffInHookAndConsumer`; `test-ci` `TestRefreshConsentChangesDuringProviderCall`, `TestInboxStoresNothingWithoutConsentOrForAPendingGrant` | — | — |
| 1.23 Withdrawal and closed functions (import, meal photo, export) | Train import, Meal recognition (:3185) | `cmd/api/train_import.go:167`; `cmd/api/meal_photo_dispatch.go`; `cmd/api/nutrition_export.go:15` | closed by D440 | no | `test` `TestUnnamedImportPolicyRefusesBeforeBodyOrFlags`, `TestImportConsentBlocks`; `test-ci` `TestTrainImportResumesAfterWithdrawal`, `TestRecognitionDoesNotStoreAfterWithdrawal`, `TestOwnerMealExportAfterWithdrawalAndFlagDisable` (export stays open after withdrawal and flag off) | no async export job exists; an image already sent to a provider cannot be recalled | lawyer (text) |
| 1.24 Account switch: push token | `POST /v1/devices/{id}/push` (:2933–2957) | `cmd/api/push.go:24`; `internal/store/push.go:72` (advisory locks; older token `iat` refused :101–109; other bindings removed :111) | ordering by token `iat` (D327) | yes | `test-ci` `TestDelayedPushRegistrationAnswers204AndKeepsTheNewerAccount` (A's delayed POST → 204, install stays B's), `TestPushTokensMoveWithTheInstall`, `TestHoldPushBindingIsTheLoadedRow` (notify cannot send on a binding that moved to B), `TestConcurrentPushRegistrations` | a request without `iat` always moves the binding (apikey mode only) | — |
| 1.25 Account switch: retried upload | `POST /v1/sync` | `cmd/ingest/main.go:263`; unique `(user_id, hk_id)` (migration 0030), `(user_id, id)` (0007) | no batch key; records dedupe per user | yes | `test-ci` `TestTheSameIDForTwoUsersIsFine` (B uploads A's id → B's row; A's delete leaves it), `TestDeletionByKindRemovesOnlyThisUsersRow` | the server writes into the token's account; whether the app resends A's queue with B's token is the app's | iOS (clear queue and anchors on sign-out) |
| 1.26 Account switch: other client ids (sessions, plans, recognition) | Train, Meal recognition | `internal/store/train.go:625–658` `(user_id, id)`; plans `ErrTaken` (train.go:1470); recognition unique `(user_id, client_request_id)` | writeConsent | yes | `test-ci` `TestRecognitionReplay` (another user's key → not found), `TestTrainImportPlanIDsPerAccount`, `TestSaveSessionMergeConflictReplace` ("ids are per user", `internal/store/train_test.go:114–117`: B's PUT of A's session id makes B's own session, A's stays) | — | — |
| 1.27 `DELETE /v1/me` | `DELETE /v1/me` (:2117–2146) | `cmd/api/account.go:188` → `eraseAccount` :206 → `internal/store/store.go:209` (tombstone, Apple token to tombstone :247, connection tokens queued :255, tables :264–341); route skips user lookup, App Attest, beta gate (main.go:392) | none, always open | yes | `test-ci` `TestDeleteUserErasesEverythingAndStaysDeleted` (no rows left, other user untouched, second delete no-op), `TestDeleteUserCoversEveryUserKeyedColumn`, `TestDeleteUserLeavesNoUserKeyedRow`, `TestEnsureUserWaitsForADeletionInProgress`, `TestDeleteMeConnectionsDeregistered` | — | — |
| 1.28 Apple sign-off and its pending retry | `POST /v1/me/apple-authorization` (:2148–2172), `DELETE /v1/me` (:2135) | `cmd/api/account.go:243` (501 without Apple and the admin client; identity :262–284; exchange :285; save :308); revoke `account.go:99`, reconciler :136 (15 min); `internal/store/store.go:347–381` | needs `APPLE_*` and the Supabase service key | yes if loaded in prod | `test-ci` `TestAppleTokenIsStoredEncryptedAndRevokedOnDelete` (forged identity → 422, no exchange; stored sealed; Apple down at delete → `apple_token_revoked:false`, the reconciler revokes later), `TestAppleTokenMovesToTheTombstoneUntilRevoked` (a repeated `DeleteUser` keeps the pending token) | an authorization that crosses a deletion: **Defect A4** | platform; owner (Apple settings live: `prod: owner`) |

## 2. Sync and offline retries

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| 2.1 Upload in two transactions | `POST /v1/sync` (:1519–1774), Deletions → Failure (:1728–1733) | `cmd/ingest/main.go:263–431`; tx 1 `WriteHealthKitRecords` (`internal/store/healthkit_sync.go:89–106`), tx 2 `ApplyHealthKit` (:201–224: workouts, deletions, fold, `score_queue`, outbox, cursor) | consent gate before the body (main.go:259–266), grant rechecked in both (healthkit_sync.go:45–85) | yes | `test-ci` `TestFailingApplyIs503AndLeavesNothingHalfDone` (tx 2 fails → 503 + Retry-After, nothing deleted or queued, the sample kept; the resend completes with one outbox event) | a 503 from tx 2 leaves tx 1's records with no day queued until the client resends (documented :1729); only the 15-minute pass picks up yesterday and today | iOS (always resend a 503) |
| 2.2 The same page twice | :1592–1594, `ignored.duplicate` (:1673) | samples `internal/store/store.go:793–823` (upsert where distinct); sleep :832–854 (do nothing); workouts :877–909 | as 2.1 | yes | `test-ci` `TestSyncGzipStoresSamePageAndPlainReplayIsIdempotent` (replay: `accepted 0`, `duplicate 1`, row unchanged), `TestDeletionResentIsUnknownID`, `TestSyncLateCopyAndStaleReplay`; new `TestSyncReplayOfACommittedPage` (see Tests) | a replay queues its days again (`touchedDays` uses the screened page): one extra scoring pass, harmless | — |
| 2.3 A change and a deletion of the same sample | Deletions → Order (:1703–1705) | upsert first, deletions after, in tx 2 (`internal/store/apply.go:73–114`, :190–212) | as 2.1 | yes | `test-ci` `TestGarminRewriteThenDeleteKeepsTheRecord` (new id plus delete of the old, in one request or two: one row, new value; uploaded and deleted in one request → gone), `TestSampleWithIDAdoptsTheRowOfItsNaturalKey` | — | — |
| 2.4 Swapped order: a deletion before the upload | Deletions → Idempotent (:1706–1709) | workouts remembered (`apply.go:254–265`, `workout_deletions`; upload skipped `healthkit_sync.go:120–153`); samples and sleep not (`apply.go:236–252`) | as 2.1 | yes | workouts `test-ci` `TestSyncReplacementRejectsStaleDeletedWorkout`; samples, sleep `code` | **Defect A3**: a sample or sleep segment whose deletion arrives before its upload stays forever | platform (decide), iOS (confirm page order per stream) |
| 2.5 A late night (and late HRV) queues the right days | Days (:86), Deletions → Rescoring (:1722–1727) | `touchedDays` `cmd/ingest/main.go:590–616` (segment end day; a night sample's day and +24 h) | as 2.1 | yes | `test` `TestTouchedDaysIncludeAWorkoutsEndDate`, `TestTouchedDaysIncludeEveryDateAWorkoutOverlaps` (workouts); new `TestTouchedDaysOfSamplesAndSleep` (see Tests); `test-ci` `TestDeletionQueuesDaysAndWritesTheEvent` (deletion side), `TestEngineRescoreFollowsEveryInput` ("a longer night": the days after equal an in-order score) | +24 h, not the next local date (D178, pinned): a night sample at a spring-forward change can miss D+1 | — |
| 2.6 A timeout after the commit | Conventions → Timeouts (:96), Errors 503 (:283) | `httpx.Timeout` 50 s (`cmd/ingest/main.go:210, 217`) → 503 + Retry-After (:659–662); after tx 2 nothing can fail the answer (:410–424) | as 2.1 | yes | `test` `TestTimeoutAnswers503AndFailHidesDetails`; `test-ci` new `TestSyncReplayOfACommittedPage` (see Tests) | the client cannot see a committed page in any GET (no page id); "resend until 200" is the rule and it is safe | — |
| 2.7 `429` with `Retry-After` | Conventions → Rate limits (:94), Errors 429 (:281) | `internal/auth/auth.go:172–178`; sync class `internal/ratelimit/ratelimit.go:167–170` (both sync paths share one bucket) | none | yes | `test` `TestMiddlewareRateLimitsBeforeTheUserLookup` (429, `Retry-After: 2`, no user lookup), `TestBothSyncPathsShareOneBucket`, `TestUserLimitsClassifiesSync` | stores nothing by construction (the limit runs before the handler) | — |
| 2.8 `503` | Errors 503 (:283) | `cmd/ingest/main.go:659–679` (conflict codes 23505/40P01/40001 → 503, Retry-After 5); `auth.go:230` | none | yes | `test-ci` `TestUpsertConflictsAre503` (three codes → 503 for samples, sleep, workouts; 22023 → 500); `test` `TestSupabaseJWKS503Telemetry` | any other database error in tx 1 is a 500, which the Errors table says to retry "a few times at most" | docs |
| 2.9 A confirmed upload is kept | :1596, :1729 | nothing in the handler deletes after tx 1 | as 2.1 | yes | `test-ci` `TestFailingApplyIs503AndLeavesNothingHalfDone`, `TestConcurrentSyncsWithDeletionsDoNotDeadlockOrLoseRows` | except A3 | — |
| 2.10 One bad value is reported, never silently dropped | Response (:1668–1687) | `screen` `cmd/ingest/main.go:457–534`, counts per kind and reason, never a record id (D326) | as 2.1 | yes | `test` `TestScreen`, `TestScreenInvalidRecords` (26 cases), `TestCountOutcomesInvalid`; `test-ci` `TestSyncKeepsGoodRecordsOnMixedPage`, `TestSyncAllInvalidStillAdvancesCursor` | reported as a count only. Not range-checked, stored as accepted: `heart_rate`, `resting_hr`, `hrv_sdnn`, `spo2`, `respiratory_rate`, `steps`, `active_energy` (a `resting_hr` of 4000 enters baselines). Cleared without a count: oversized `source_bundle_id`, `app_version`, `os_version`, workout `tz_offset_sec` (documented :1555, :1677). An empty workout `activity` becomes `other` (undocumented) | owner (decide on range screens; scoring is frozen to 1 Jan), platform |
| 2.11 Source, freshness, pending computation | `GET /v1/me/sync` (:3345–3558); DailyScore `scoring_state`, `coverage`, `computed_at` (:3674–3679) | `cmd/api/syncstatus.go:121–182`; days `cmd/api/days.go:84–122, 298–407` (`withScoringStates`, syncstatus.go:66–84) | `gate` reports invite and consent | yes | `test` `TestSyncFreshness` (21 cases), `TestSyncFreshnessAnswersInUTC`, `TestSyncSourcesHealthKitStatus` (15), `TestTodayState`, `TestGateFor`; `test-ci` `TestSyncStatusQueuedToday`, `TestSyncStatusLatePastDay`, `TestSyncStatusFreshnessInvariant` | `last_sync_at` moves in tx 1 (`internal/store/store.go:702–709`), so a 503 or 403 after tx 1 advances it (C3). Days re-scored by a cascade are not in `score_queue`: they read `scored` while about to change; only `freshness` covers it, for 10 min. `GET /v1/sleep` and `/v1/trends` carry no pending marker. `POST /v1/recompute` queues no `score_queue` row | platform (C3), iOS (gate range reads on `freshness`) |
| 2.12 Late values re-score the following days | Deletions → Rescoring (:1722), freshness (:3444) | outbox in tx 2 (`cmd/ingest/main.go:351–359`, `internal/store/apply.go:301–312`) → scoring push `cmd/scoring/service.go:48–51, 155–178` → `ComputeDays` → `walk` re-scores up to 30 stored days after each change, never past today (`internal/scoring/compute.go:153–246`) | scoring admits only a consenting account (compute.go:166–169) | yes | `test-ci` `TestEngineRescoresAfterAChangeOnly` (a late HRV on 09-03 re-scores exactly 09-04..10-03, the baseline moves, the rows equal an in-order score), `TestEngineRetryFinishesAHalfDoneRescore`, `TestEngineRescoreStopsAtToday`, `TestEngineRescoreTwiceChangesNothing`; `test` `TestPushAnswersAfterItsPublishes` | no test from `POST /v1/sync` through the outbox to `ComputeDays` (each hop alone). Weekly sleep base: 15-minute pass. RYFT Age weeks: on read. Briefings: no re-announcement of a morning push (by design, `TestEngineRescoreAnnouncesNothing`); coaching briefing and N2R within one 15-minute pass, untracked (:3447–3452) | platform (P1 e2e test), owner (accept "within 15 min") |

### Write routes: repeat, changed body, reading the outcome

Every write under `/v1` (admin and partner webhooks aside). "Lost answer" means the write committed and the client
never saw the response. Closed under 2026-12-17 = (closed); their repeat rules matter once a policy opens them.
`!` = a retry of the app's own committed write gets an error, or makes a second record.

| Route | Identity | Same identity, same body | Same identity, changed body | Reading the outcome after an unclear answer | Proof |
|---|---|---|---|---|---|
| `POST /v1/sync` | per record `hk_id`, else the natural key (samples, sleep); workout id; deletion id | 200, `ignored.duplicate`; repeated deletion `unknown_id` | sample value updated (same key); `hk_id` adopts the natural key's row | resend until 200; `GET /v1/me/sync`, day reads | `test-ci` `TestSyncGzipStoresSamePageAndPlainReplayIsIdempotent`, `TestDeletionResentIsUnknownID`, new `TestSyncReplayOfACommittedPage` |
| `PATCH /v1/me` | user row; no revision | 200; a `weight_kg` repeat moves `weight_manual_at` | last write wins per field | `GET /v1/me` | `code` `internal/store/store.go:463–499` |
| `POST /v1/me/apple-authorization` ! | Apple code (single use) | **422** "already used" though the token is stored | a new code overwrites (upsert) | none shows whether a token is stored | `code` `cmd/api/account.go:287–289` |
| `PATCH /v1/me/notifications` | user | 200 | last write wins | `GET /v1/me` `notifications` | `code` `cmd/api/push.go:105` |
| `POST /v1/me/consent` | (user, policy version) | already granted: 204, no change | another version: 422; a grant read before another device's change: 409 `consent_changed` | `GET /v1/me` `consent` | `test-ci` `TestConsentChangedConflict`; repeat `code` `internal/store/beta.go:190–192` |
| `DELETE /v1/me/consent` | user | 204; revision moves, derived data erased again | n/a | `GET /v1/me` `consent: null` | `code` `internal/store/beta.go:219–254` |
| `POST /v1/me/ai-consent` ! | (user, purpose) + `revision` | declined: 204, one more history row. granted (closed under 2026-12-17): **409 `consent_changed`** to its own grant | declined after granted: 204 | `GET /v1/me` `ai_consents` | `code` `internal/store/ai_consent.go:97–107` |
| `POST /v1/me/invite` | user's `beta_access` | 204, nothing spent | 204, nothing spent | `GET /v1/me` `beta_access` | `test-ci` `TestRedeemReplayBySameAccount`, `TestInviteSameAccountTwiceAtOnce` |
| `POST /v1/feedback` ! | **none** | **a second row**, 204; each repeat uses one of 10 a day | a new row | none for the user | `test` `TestFeedbackRetryAfter` (same body 10 times → 10 rows) |
| `POST /v1/devices/{id}/push` | (install, token) ordered by the auth token's `iat` | 204 upsert | newer replaces; older → still 204, not stored | none | `test-ci` `TestDelayedPushRegistrationAnswers204AndKeepsTheNewerAccount` |
| `DELETE /v1/devices/{id}/push` | (user, install) | 204 | n/a | none | `code` `internal/store/push.go:129` |
| `POST /v1/recompute` ! | (user, from, to); `recompute_requested_at` | within 60 s **429** though queued; after, 202 and queued again | same | day reads later | `test` `TestRecomputeRetryAfter` |
| `PUT /v1/me/status` (closed: 404) | (user, `from`, default today) | 200 same periods; a retry across local midnight without `from` paints from the new day | last write wins | `GET /v1/me/status` | `code` `internal/store/status.go:87–127` |
| `DELETE /v1/me/status` | user | 204 | n/a | `GET /v1/me/status` | `code` |
| `PATCH /v1/behaviors` | (user, behavior) | 200 | last write wins | `GET /v1/behaviors` | `code` `internal/store/journal.go:76–78` |
| `POST /v1/behaviors` | client `id` (required) | 200, update, no second row | updated, 200 | `GET /v1/behaviors` | `code` `internal/store/journal.go:121–131` |
| `DELETE /v1/behaviors/{id}` | (user, id) | 204; built-in 403 | n/a | `GET /v1/behaviors` | `code` `internal/store/journal.go:179–199` |
| `PUT /v1/journal/{day}` | (user, day) | 200, replaced | last write wins (replace) | `GET /v1/journal/{day}` | `code` `internal/store/journal.go:262–290` |
| `POST /v1/app-attest/challenge` | none | a new challenge | n/a | n/a | `code` |
| `POST /v1/app-attest/keys` ! | challenge (single use) | **422 `app_attest_challenge_invalid`** though the key is stored | same | `/token` with the key tells | `code` `cmd/api/appattest.go:215–233` |
| `POST /v1/app-attest/token` | challenge + counter | 422; a new challenge gives a new token | same | n/a | `code` `cmd/api/appattest.go:265–297` |
| `POST /v1/me/connections/{p}/start` (preview only) | (user, provider) | 200, a new state; the first URL dies | n/a | `GET /v1/me/connections` | `code` `internal/store/connections.go:151–160` |
| `POST /v1/me/connections/{p}/confirm` | ticket | inside the window 200; after it 410 `connect_expired` though connected (documented) | another ticket 409 | `GET /v1/me/connections` | `test-ci` `TestConnectFlowAndRepeat`, `TestConfirmExpiredDropsTheGrant` |
| `DELETE /v1/me/connections/{p}` | (user, provider) | 200 `disconnected` | n/a | `GET /v1/me/connections` | `code` `cmd/api/connections.go:662–683` |
| `POST /v1/me/plus/transactions` (closed: 404) | Apple transaction ids (signed) | re-records, 200 | a newer transaction updates the period | `GET /v1/me` `plus` | `code` `cmd/api/plus.go:187–261` |
| `POST /v1/webhooks/app-store` | `notificationUUID` | do nothing on conflict | n/a | n/a | `code` `internal/store/plus_notifications.go:26–27` |
| `DELETE /v1/me` | user id (tombstone) | 200 again (own mux, no user lookup); other routes 401 `deleted` | n/a | any GET → 401 `deleted` | `test-ci` `TestDeleteUserErasesEverythingAndStaysDeleted` (second delete no-op) |
| `POST /v1/exercises` | app `id` | 201, then 200 | 200, replaced, un-archived; a built-in or foreign id 409 | `GET /v1/exercises?include_archived=true` | `test-ci` `TestCreateExerciseUnarchives`, `TestCustomExercises` |
| `PATCH /v1/exercises/{id}` | path id | 200 | last write wins | the list | `test-ci` `TestCustomExercises` |
| `DELETE /v1/exercises/{id}` | path id | 204 | n/a | the list | `test-ci` `TestTrainDeletesNeedNoConsent` |
| `PUT /v1/plans/{id}` | path id + app day and exercise ids | 201, then 200 | replaced whole; foreign id 409 | `GET /v1/plans/{id}` | `test-ci` `TestPlansAndEnrollment` |
| `DELETE /v1/plans/{id}` ! | path id | **404** on the repeat (C7) | n/a | `GET` 404 = done | `code` `internal/store/train.go:1548` |
| `POST /v1/plans/{id}/enroll` | (user, plan) | no body: 200 unchanged; with a position: moved again, can undo an advance made since | moved to the new position | `GET /v1/plans` `active` | `test-ci` `TestEnrollWithAPosition` |
| `DELETE /v1/plans/enrollment` | user | 204 | n/a | `GET /v1/plans` | `test-ci` `TestTrainDeletesNeedNoConsent` |
| `PUT /v1/sessions/{id}` | path id, set ids, per-set `updated_at` | 200 (equal `updated_at` = replay) | newer sets written; an older set → 409 with the server copy; session fields last write wins; see A2, C5 | `GET /v1/sessions/{id}` (404 = not stored) | `test` `TestMergeConflictOnNewerServerSet`; `test-ci` `TestSaveSessionMergeConflictReplace` |
| `DELETE /v1/sessions/{id}` ! | path id | **404** on the repeat (C7) | n/a | `GET` 404 = done | `code` `internal/store/train.go:754` |
| `POST /v1/sessions/{id}/complete` | path id + effective `ended_at` (event id) | 200, same load and `workout_id`, the enrolment moves once | another `ended_at`: new load and event; discarded 409; 503 when the event can't be stored (nothing committed) | `GET /v1/sessions/{id}` `status`, `muscular_trimp` | `test-ci` new `TestCompleteTwiceIsOneSession` |
| `POST /v1/train/import` (closed) | per item UUIDv5 | every item `unchanged` | `updated`, `newer_on_server`, `id_taken` | resend; per-item `results` | `test-ci` import suite |
| `PUT /v1/recovery/checkins/{date}` (allow-list) | (user, wake date) | 200 identical | last write wins | `GET /v1/recovery/checkins/{date}` | `test-ci` `TestRecoveryCheckinScoresAndIsIdempotent` |
| `DELETE /v1/recovery/checkins/{date}` | (user, date) | 204 | n/a | GET 404 | `code` |
| `PUT`/`DELETE /v1/workouts/{id}/rpe` (allow-list) | (user, workout) | 200 / 204 (404 if the workout is gone) | last write wins | the response is the workout | `test-ci` `TestSessionRPERoutes` |
| `POST /v1/nutrition/meals` (closed) | `client_request_id` (required) | 200, as stored | 409; also 409 after the meal was deleted | resend; `GET /meals?from&to` | `test-ci` `TestNutritionMealLifecycleAndGoals` |
| `PATCH /v1/nutrition/meals/{id}` (closed) ! | path id + `revision` | **409** (no replay) | 409 if stale | `GET /meals/{id}` | `test-ci` same |
| `DELETE /v1/nutrition/meals/{id}` (closed) | path id | 204 | n/a | GET 404 | `test-ci` same |
| `POST /v1/nutrition/foods/custom`, `/submissions`, `PUT`/`DELETE /foods/{id}/favorite` (closed) | `client_request_id`; (user, food) | 200 / 204 | custom: 409 | resend | `test-ci` `TestNutritionCatalogPrivacyAndSearch`, `TestNutritionFavoriteOwnershipAndErasure` |
| `PUT /v1/nutrition/goals` (closed) | `revision` | 200, saved revision | 409 | `GET /goals` | `test-ci` `TestNutritionMealLifecycleAndGoals` |
| `PUT`/`DELETE /v1/nutrition/glucose`, `/n2r/profile` (closed) | (user, time) / user | 204 / 200 upsert | last write wins | `GET /n2r/profile` | `code` `internal/store/nutrition_score.go:41–51`, `n2r.go:100–116` |
| `PUT /v1/hydration/tags/{id}` (closed) ! | path id + `revision` | rev 0: 201 then 200; **rev > 0: 409 `revision_conflict`** | 409 | `GET /v1/hydration/changes` | `test-ci` `TestHydrationHTTP`, `TestHydrationWritesAndChanges` |
| `POST /v1/hydration/tags/{id}/restore`, `DELETE /tags/{id}` (closed) | path id + revision | 200 replay / 204 | 409 | `GET /v1/hydration/changes` | `test-ci` `TestHydrationRestoreTombstones` |
| `POST /v1/hydration/logs` (closed) | `client_log_id` + fingerprint | 200, as stored | 409 `hydration_conflict` | resend | `test-ci` `TestHydrationHTTP` |
| `PATCH /v1/hydration/logs/{id}` (closed) ! | path id + revision | **409 `revision_conflict`** | 409 | `GET /v1/hydration/changes` | `test-ci` `TestHydrationHTTP` |
| `DELETE /v1/hydration/logs/{id}` (closed) | path id | 204 | n/a | changes | `test-ci` `TestHydrationHTTP` |
| `POST` recognition image (closed) | `client_request_id` | 200 same draft; 503 `in_flight` while running; no second model call | body ignored | resend the key | `test-ci` `TestRecognitionReplay` |
| `POST` recognition `{id}/confirm` (closed) | draft id | 200, the saved meal | 200 original meal; meal deleted since: 404 | resend; GET draft | `test-ci` `TestRecognitionConfirmTransactions` |
| `DELETE` recognition `{id}`, recognition memory | path id / user | 204 | n/a | GET draft | `code` |
| `PUT /v1/users/goal-profile` (closed) ! | If-Match version / If-None-Match * / none | unconditional 200 (version rotates); **conditional retry 412** | last write wins | GET + ETag | `test-ci` `TestGoalProfileConditionalRequests` |
| `DELETE /v1/users/goal-profile` (closed) ! | as above | 204; If-Match retry 412, `current` null | n/a | GET null | `code` `cmd/api/coaching.go:38–53` |
| `PUT /v1/coaching/feedback/{date}` (closed) | (user, day) | 200 upsert | last write wins | resend | `code` |

Open to testers today and `!`: feedback (a second row, low harm), recompute (429), Apple authorization (422),
App Attest keys (422), repeated plan and session deletes (404). None duplicates health data; each needs the app to read
the 4xx after a lost answer as "probably done".

## 5. Strength training and activities

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| 5.1 Save a session `PUT /v1/sessions/{id}` | Train → `PUT /v1/sessions/{id}` (:6013–6110) | `cmd/api/train.go:481` → `train.CheckSession` (`internal/train/train.go:377`) → `store.SaveSession` (`internal/store/train.go:491`, advisory `lockSession`, `train.Merge` train.go:479) | `writeConsent` before the body (main.go:353); no server flag (`train.enabled` is the app's) | yes, with a current 2026-12-17 consent | `test` `TestTrainWritesRefuseWithoutConsentBeforeTheBody` (403 before the body, on/warn/off); `test-ci` `TestSaveSessionMergeConflictReplace` (older save keeps server-only sets; stale set → 409 with the server copy; completed replaced whole, never reopened) | the merged result is not validated again: **Defect A2**. Session fields (`title`, `notes`, `ended_at`, `bodyweight_kg`, `status`) are last-write-wins with no check. `ended_at` has no upper bound (import caps at 24 h) | platform |
| 5.2 Set order | `Session.exercises` by `position`, `sets` by `set_index` (:6086, :6094) | read `internal/store/train.go:379` (position, id), :399 (set_index, no tie-break); written as sent (:655) | as 5.1 | yes | `test` `TestCheckSessionClampsAndRejects` (a duplicate `set_index` or `position` in one body → 422); new `TestSessionReadsBackInOrder` (see Tests) | duplicates after a merge (A2); no unique constraint (`migrations/0011_train.sql:132–147`) | platform |
| 5.3 Set RPE | `Set.rpe` 1–10, halves (:6057, :6105) | `train.ClampSet` (`internal/train/train.go:443`) | as 5.1 | yes | `test` `TestCheckSessionClampsAndRejects` (14 → 10) | 0 becomes 1 (a client sending 0 for "unrated" stores 1); halves not enforced; set RPE feeds no load | iOS (send null, never 0) |
| 5.4 Session RPE on the workout | Recovery → session RPE (:6763–6812) | `cmd/api/recovery.go:272` (PUT, under `lockApply`), :302 (DELETE, no `lockApply`); moved by `moveRatings` (`internal/store/train.go:1179`) in `ApplySessionPass` | `recovery.checkin` (0 %, allow-list) + writeConsent on PUT; DELETE has neither | allow-listed testers only | `test-ci` `TestSessionRPERoutes` (PUT, re-sync keeps it, DELETE twice), `TestSessionPassRollsBackAndRetries`, `TestSessionPassSwapKeepsBothRatings` | a rating write racing the match can land on the old workout (open question Q3) | platform + iOS |
| 5.5 Complete `POST /v1/sessions/{id}/complete` | Train → complete (:6112–6127) | `cmd/api/train.go:531` → `settle` :626 → `store.CompleteSessionWith` (`internal/store/train.go:705`, update plus outbox row in one transaction, D101) | writeConsent (main.go:355) | yes | `test` `TestTrainWritesRefuseWithoutConsentBeforeTheBody`; `test-ci` `TestAssistedSetsThroughTheAPI` (completes once, checks load), `TestSaveSessionMergeConflictReplace` (a discarded session cannot complete) | — | — |
| 5.6 Completing twice | "repeating it recomputes and returns the same" (:6117) | `cmd/api/train.go:551` `wasCompleted`; enrolment advances on the first completion only (:574–580, optimistic `AdvanceEnrollment` train.go:1734); event id `session:<user>:<id>:<ended_at ms>` (:700) | as 5.5 | yes | `test-ci` new `TestCompleteTwiceIsOneSession` (see Tests) | concurrent completes: two outbox rows (no unique `message_id`), scoring idempotent, one push claim per day and category; `metrics.TrainSessionsCompleted` can count twice | — |
| 5.7 The later HealthKit match | complete, paragraph 2 (:6122–6127) | `internal/scoring/strength_day.go:30` → `MatchWorkout` (`strength.go:379`: strength-like, at least half the session, never `ryft-session`) → `ApplySessionPass` (`internal/store/train.go:978`: attach, load, ratings, delete own workout) | sync gates; scoring under the admitting grant | yes | `test` `TestMatchWorkout` (largest overlap; skips taken, other activities, under half, `ryft-session`); `test-ci` `TestEngineScoresStrengthSessions` (own workout gone, HealthKit workout carries `session_id` and load), `TestEngineAttachesSessionsToTheVisibleWorkout`, `TestCrossSourceSessionLoadLandsOnTheListedWorkout`, `TestFoldNeverFoldsRyftSessionWorkouts` | the pass does not skip a workout held by a session of another day (two sessions either side of midnight can swap one long workout; day strain unaffected). No end-to-end test from `POST /v1/sync` | platform (P2) |
| 5.8 Exactly one session and one strain contribution | SCORING.md → Strength; `DailyScore.strain` | day strain = `StrainFromTRIMP(heart-rate TRIMP + Σ muscular TRIMP of the day's completed sessions)` (`internal/scoring/compute_steps.go:495–509`); muscular TRIMP from sessions (`strength_day.go:67`), not workouts | n/a | yes | `test` `TestStrainScore` (both added once, before compression), `TestMatchWorkout` (one workout per session); `test-ci` `TestEngineScoresStrengthSessions` | by design a match cannot double count; new `TestEngineStrainUnchangedByTheMatch` pins it (see Tests) | — |
| 5.9 A broken upload | Errors; PUT limit 256 KiB (:6018) | `httpx.ReadJSON` (`internal/httpx/httpx.go:151`: unknown fields refused, size limit); one transaction | as 5.1 | yes | `test-ci` `cmd/api/nul_test.go:98,178` (a NUL → 422) | a truncated body → 400, nothing written (by reading); trailing bytes after the JSON value are ignored | platform (P2) |
| 5.10 Two edits at once | Conflict (:6046–6049) | advisory lock per session (`internal/store/locks.go:43`); per-set merge by the app's `updated_at` (`internal/train/train.go:489–494`); 409 returns the server's copy (`cmd/api/train.go:508`) | as 5.1 | yes | `test` `TestMergeConflictOnNewerServerSet`, `TestMergeKeepsServerOnlySetsWhileInProgress`; `test-ci` `TestSaveSessionMergeConflictReplace` (in sequence) | no revision or If-Match; `Session.updated_at` moves on every save (no revision); two devices adding different sets with one index → A2 | platform |
| 5.11 Replaying a queued save after complete or discard | "idempotent, so the app can replay its offline queue" (:6015) | `internal/store/train.go:502–507` | as 5.1 | yes | `test-ci` `TestSaveSessionMergeConflictReplace` (completed → in progress is 422) | a replayed `in_progress` save un-discards a discarded session; after completion it is 422, which the app must treat as done (C5) | iOS (queue in order, 422 = done), platform (docs) |
| 5.12 Training import | Train → import (:6154–6390) | `cmd/api/train_import.go:160–183` | consent, then policy and grant must name it (2026-12-17 does not), then `train.import` | **no**, closed (403) | `test` `TestUnnamedImportPolicyRefusesBeforeBodyOrFlags`, `TestImportSessionMirrorsSession`; `test-ci` `TestTrainImportResumesAfterWithdrawal` | closed for 19 Jan (owner decision) | owner (a policy naming it) |

### Open contract questions (options only, nothing built)

**Q1. Explicit pauses in a strength session (app T-30).** Today a session has `started_at` and `ended_at`; strength
minutes, the own workout and the match window use that span; load depends on sets only.
- A. No pause field; elapsed time stays the truth (matches Apple's elapsed workouts, the match keeps working). No change.
- B. Additive `Session.pauses: [{id, start, end?}]`, merged by id like sets, display only. An open pause survives a
  relaunch; load, match and minutes stay elapsed. Migration, docs, Swift; the frozen model is untouched.
- C. B, and minutes and the own workout use active time. Moves stored numbers (model bump, rescore) and can break the
  "half the session" match rule. Not before the beta.

**Q2. Personal goals (steps, active minutes).** Today no numeric goal exists; `User.goal` is a category; the app
hard-codes 10,000 steps and 150 min over 7 days.
- A. Keep targets in the app. No contract change; not on other devices; coaching can't use them.
- B. Additive `User.activity_goals {steps_per_day?, active_min_per_week?}` on `GET/PATCH /v1/me`: absent = unchanged,
  null = unset (app default), 0 = disabled; effective from the local day of the PATCH; no history.
- C. B plus a dated history and the applied target echoed on `DailyScore`. Exact past views; migration, export and
  deletion coverage; more than the beta needs.

**Q3. An RPE write racing the HealthKit match (app T-38).** Today a rating belongs to a workout id; the pass moves it
under `lockApply`; PUT takes `lockApply`, DELETE does not. Races: PUT on the old own id → 404; PUT on an old HealthKit id
→ 200 on a workout no longer the session's; DELETE after the move → 204 or 404, and the moved rating survives.
- A. Client rule: after a 404 or 204 on a session's rating, `GET /v1/sessions/{id}` and repeat the intent on the new
  `workout_id`. No server change; the 200-on-the-wrong-workout race stays invisible.
- B. Additive `PUT/DELETE /v1/sessions/{id}/rpe` resolving the current workout under `lockApply`. All three races go;
  new route, docs, Swift.
- C. Optional `session_id` in the workout route's body; 409 with the current `workout_id` on mismatch; DELETE takes
  `lockApply`. One route; the client still repeats.

## 7–13. State lines

| Function | Contract (API.md section) | Handler (file:line) | Switch and policy gate | Open to testers today? | Proof | Gap | Who acts |
|---|---|---|---|---|---|---|---|
| 7a Garmin: list, start, confirm, disconnect | Connections (:2174) | `cmd/api/main.go:304–307`; `cmd/api/connections.go:196` `served`, :347 start, :556 confirm, :662 disconnect | `CONNECT_PROVIDERS=garmin`, preview on, cap 1, flag `connect.garmin` (allow-list), `model.ConnectGate` (`internal/model/account.go:139–169`): only the preview path, only a grant to the policy in force | **no**; one allow-listed account. Others: `available: []`, start → 404 `unknown_provider`. Disconnect always open | `test` `TestGarminPreviewAPI` (owner lists and starts; another account 404; a 2026-12-08 grant 403; preview off 404), `TestConnectGate`; `test-ci` `TestUnnamedConnectionPolicyPreservesStateAndDisconnect`, `TestADarkProviderCanStillBeDisconnected`, `TestDisconnectIsExemptFromAppAttestAndTheInviteGate` | the live flag row | owner (confirm the row) |
| 7b Garmin: data receiver | not in the contract (:2193) | `cmd/ingest/connect.go:676–685`; `cmd/ingest/garmin.go:30–42, 67` | sleep and HRV only under the preview; dailies and activities unmounted | held in the inbox, **not scored** (D452) | `test` `TestGarminConsumerHoldsWithoutScoring`, `TestGarminPreviewRoutesAndConsumer`, `TestGarminDataNeedsNamedVersion`, `TestGarminDailyConsentFloor` | API.md:2194 says "scored like a sync" (C2) | platform (docs) |
| 7c Garmin: `history`, `CONNECT_MIN_POLICY_VERSION`, `POST /v1/webhooks/garmin` | `Connection.history` (~:2317) | `cmd/api/connections.go:281, 317` (`"none"`); `cmd/ingest/connect.go:82–87`; webhook `cmd/api/coaching.go:251` | `history` is always `"none"`, no history route; the min version (2026-12-01) is inert under the preview; the webhook is the nutrition pilot's and answers 404 (no secret in `deploy/run/api.yaml`) | n/a | `code`; `test` `TestGarminDailyConsentFloor` | — | — |
| 8a Meal photo: closed under the policy in force | Meal recognition (:973) | `cmd/api/main.go:408` → `cmd/api/meal_photo.go:148` (gates :117–146); AI grant `meal_photo_routes.go:28` | flag `nutrition.recognition` off → 404; `RecognitionPolicy.AIGranted` (`internal/store/nutrition_recognition.go:64–82`) needs both the grant and the policy in force to name meal-photo AI; 2026-12-17 names none | **no** (flag and policy) | `test` `TestNamesMealPhotoAIOnlyNamingVersions` (2026-12-17 closed on both routes), `TestRecognitionPolicyPublicGrant` (2026-12-17 refuses even an allow-listed 2026-12-08 grant), `TestMealPhotoD2_ImageRouteMiddlewareAndBudget`, `TestMealPhotoD2_ConfigWithoutKeyClosesRoute`; `test-ci` `TestMealPhotoD2_Gates` (25 rows) | — | — |
| 8b Meal photo: nothing is a meal before confirm | Meal recognition → confirm | drafts only (`internal/store/nutrition_recognition_drafts.go:117`); a meal only in `ConfirmRecognitionItems` (:367) | as 8a | no | `test-ci` `TestMealPhotoD2_HappyPath`, `TestRecognitionConfirmTransactions` | — | — |
| 8c Meal photo: a refusal does not block manual entry | Nutrition → meals | photo gate `cmd/api/meal_photo.go:117`; diary gate `cmd/api/nutrition.go:114–125` (independent) | manual entry needs `NamesFoodDiary(policy in force)`; 2026-12-17 does not name it → 403 | **no**: manual entry is closed too | `test-ci` `TestBetaScopeWrites` (POST meals and confirm → 403 under 2026-12-17) | the brief's premise does not hold: a photo refusal adds no block, but there is no open fallback (by design, D440) | owner, iOS (hide both) |
| 8d Meal photo and diary: deletion and withdrawal still work | `DELETE /v1/me`, withdrawal (:3104) | `revokeConsent` erases drafts; `eraseUser` | open | yes | `test-ci` `TestMealPhotoD2_ConsentAndErasure`, `TestRecognitionWithdrawalRefundsUnclaimedRecovery`, `TestOwnerMealExportAfterWithdrawalAndFlagDisable`, `TestDeleteUserLeavesNoUserKeyedRow` | — | — |
| 9 RYFT Plus | RYFT Plus (:2531) | `cmd/api/plus.go:108` token, :157 transactions, :290 webhook; `User.plus` (main.go:582–592); `config.plus` (config.go:41) | `plusRoute` (plus.go:90–106): 404 unless App Store config and `plus.enabled`; `PLUS_SANDBOX=beta` | **built and closed**: purchase routes 404; `User.plus`, `config.plus`, the webhook served to all | `test` `TestPlusWebhookRefusals`; `test-ci` `TestPlusSandboxAllowlistAndReadIsolation` | — | owner (release) |
| 10a Coach daily brief, decision log | Coach (:5027) | `cmd/api/coach_brief.go:20` (flag `today.recommendation` → 404 :47–50; `NamesCoachBrief` → 403), :109 decisions | closed by flag and policy; decisions served, nothing written | **built and closed** | `test` `TestCoachBriefRead` (builder), `TestCoachBriefRequestChecks`; `test-ci` `TestCoachDecisionsRoute` | — | — |
| 10b Coach note, weekly review | Coach — the note (:5548) | **absent**: no route (falls to 404, main.go:377); types in `internal/model/coach_note.go`; `ai-consent` purpose `coach` → 404 | — | **absent** | `code` | — | owner |
| 11 Race plans | — (`GoalProfile.race_date`, :897) | **absent**; only `race_date` on the nutrition pilot's goal profile (`cmd/api/coaching.go:38`) | pilot closed | **absent** | `code` | — | owner |
| 12 Nutrition coach | Training-to-Nutrition (:897), N2R (:861) | `cmd/api/coaching.go:33–71`; `cmd/api/nutrition.go:141–184` | `nutrition.enabled` → 404; pilot policy empty → 403 | **built and closed** | `test` `TestNutritionPilotRequiresNamingPolicy`; `test-ci` `TestYesterdayNeedsNamingConsent` | — | — |
| 13a Companion | — | **absent**: no route, type or decision | — | **absent** | `code` (no hit for the word in backend, API.md, decisions) | the app's request (API_REQUESTS "Optional Direction companions") has no server part | owner (define) |
| 13b Profile | `GET`/`PATCH /v1/me` (:1776, :2035), status (:3253) | `cmd/api/main.go:310, 616`; `cmd/api/profile.go:18, 58`; status `cmd/api/status.go:79` | profile body named by 2026-12-17; setting a status stays behind `today.recommendation` → 404 | profile **open**; status set **closed** | `test` `TestProfilePatchValidation`, `TestStatusDates`; `test-ci` `TestCoreBetaKeepsProfileStatusAndAge`, `TestProfileBodyPatch` | preferred name and general height (app request) absent | owner |
| 13c Push categories | `PATCH /v1/me/notifications` (:2918), Push (:2959) | `cmd/api/push.go:78`; `internal/model/push.go:29–37` | four always; `COACH_GUARDRAIL` only with `today.recommendation` | four **open**; guardrail **closed** | `test-ci` `TestGuardrailCategoryServedByFlag` | `SYNC_STALE` after withdrawal (A1) | platform |

### Rows by proof class

Each row counted once, by the proof that carries its case (`test-ci` holds once this PR's CI `test` job is green).

| Section | `test` | `test-ci` | `code` | `docs` | none | Rows |
|---|---|---|---|---|---|---|
| 1 Access, consent, isolation | 15 | 10 | 2 | 0 | 1 (1.14 crash reports: no server part) | 28 |
| 2 Sync | 5 | 6 | 1 | 0 | 0 | 12 |
| 5 Training | 8 | 4 | 0 | 0 | 0 | 12 |
| 7–13 State lines | 8 | 4 | 3 | 0 | 0 | 15 |
| **Total** | **36** | **24** | **6** | **0** | **1** | **67** |

The `code` rows: 1.5 (no block exists), 1.20 (defect A1), 2.4 (defect A3), 10b, 11, 13a (absent). `prod: owner`
appears as a cell, never as a row's only proof: the live flag rows (7a, 9, C14), Apple settings (1.28).

## Contradictions between API.md and the code

Those that would mislead the app team first. The "not served yet" sweep found 87 lines: about 12 true (coach note,
notes export, weekly review, `ai_consent` coach fields), about 35 stale where a handler exists and is closed (Plus
purchase routes, Connections, hydration, meal recognition, coach brief, guardrail push), about 40 stale where the
function is served and open.

| # | API.md line | Says | True | Where |
|---|---|---|---|---|
| C1 | 2910 (`train.import` row) | `train.import` on for every account (D250) | the flag reads on, every import answers 403 under 2026-12-17, and a new grant never opens it | `cmd/api/train_import.go:167`; `TestUnnamedImportPolicyRefusesBeforeBodyOrFlags` |
| C2 | 2194 | a Garmin delivery "is scored like a sync (the silent refresh push follows)" | held in the inbox, not scored, no push | `cmd/ingest/garmin.go:21–22`; `TestGarminConsumerHoldsWithoutScoring` |
| C3 | 3363, 3459 | `last_sync_at` is "the newest accepted sync" | it moves in tx 1, also for a sync answered 503 or 403 afterwards | `internal/store/store.go:702–709` |
| C4 | 4476 | RYFT Age: "no version names it yet", "not served yet" | served; 2026-12-17 names it | `internal/model/account.go:248`; `TestPrivacyPolicyInForce` |
| C5 | 6015 | session PUT is "idempotent, so the app can replay its offline queue" | only for the same body in order: a replayed `in_progress` save after completion is 422, after a discard it reopens the session | `internal/store/train.go:502–507` |
| C6 | 6054–6056, 6094 | `set_index` unique within an exercise, sets ordered by it | a merge can store duplicates in undefined order (A2) | `internal/train/train.go:507–524` |
| C7 | 5954–5955, 6151–6152 | `DELETE /v1/plans/{id}`, `DELETE /v1/sessions/{id}`: 204 | a repeat answers 404 | `internal/store/train.go:754, 1548` |
| C8 | 2174, 2187–2194; Swift 9648 | Connections "not served yet", every route answers 404 | routes are served; list is open to all (`available: []`), start is preview-only | `cmd/api/connections.go:196, 291–321` |
| C9 | 72, 1569–1600, 1836; Swift 8038, 9001 | `basal_energy`, `heart_rate_recovery`, `body_mass` not served yet | stored when `sync.fitness_types` is on and the grant names the body (2026-12-17 does) | `cmd/ingest/fitness_types.go:48–49` |
| C10 | 1834, 1940, 2809, 2823; Swift 9247, 9504 | `User.plus`, `config.plus` not served yet | always present (`active: false` without a purchase) | `cmd/api/main.go:582–592`, `cmd/api/config.go:41` |
| C11 | 3832 | muscle freshness not served yet | `DayDetail.muscles` served (API.md's own changelog at 10313 says so) | `cmd/api/days.go:374–386` |
| C12 | Swift 9350 | `SyncStatus.sources` absent until served | served | `cmd/api/syncstatus.go:231–256` |
| C13 | Swift 8705, 9254 | `User.aiConsents` not served yet | filled on `GET /v1/me` | `cmd/api/main.go:562` |
| C14 | 2877, 2899 | `age.enabled` off at 0 %, not served yet | the route is served; the beta scope sets the flag on for all (`scripts/beta_flags.py:26`; live row `prod: owner`) | `cmd/api/age.go` |
| C15 | 942 | a 412 means "show what changed and ask the user" | after a lost-response retry a 412 (and a 409 on PATCH meals, hydration logs and tags above revision 0) can be the app's own committed write | see the write-route table |

## Defects

Each verified by reading at file:line in this session. None is fixed here (brief). Worst first.

**A1 (P0). `SYNC_STALE` is sent after a withdrawal.** `StaleCandidates` selects every account with a push token and a
heart-rate or step sample in the last 7 days, with no consent condition (`internal/store/push.go:392–398`);
`CheckStale` sends to each (`internal/notify/service.go:300–346`). `NoNightCandidates` has the condition
(`push.go:219`). Reproduction: account with a push token and a heart-rate sample 21 h old; `DELETE /v1/me/consent`;
run `CheckStale` at 10:00 local. Expected: no push (withdrawal stops notifications; review class 1). Got: "Time to sync,
no new data for 21 hours", daily for up to 7 days, computed from the withdrawn account's samples. Since a sync is
refused 403 after a withdrawal, the account's data go stale by construction. Who acts: platform.

**A2 (not P0; breaks the conflict flow). A session merge can store duplicate `set_index` (and `position`) values.**
`PUT /v1/sessions/S` with `sets [A index 0]` → 201; `PUT` with `sets [B index 0]` (A left out: a second device or an
older queued save) → 200; `GET` returns A and B both at index 0 in undefined order; `PUT` of that copy → 422 "set_index
must be unique". Expected: step 2 refused or renumbered. Where: `internal/train/train.go:507–524` (server-only sets
appended, no uniqueness check), `internal/store/train.go:511–517` (no `CheckSession` after `Merge`),
`migrations/0011_train.sql:132–147` (no unique key), `internal/store/train.go:399` (no tie-break). A client that adopts
the server copy after a 409, as API.md tells it to, is stuck on 422. Who acts: platform.

**A3 (not P0 if the app sends each stream in order; P0 if it can reorder). A sample or sleep deletion that arrives
before its upload is lost.** `deleteSamples` and `deleteSleep` delete what exists and remember nothing
(`internal/store/apply.go:236–252`); workouts remember unknown ids for exactly this case (`apply.go:254–265`).
Reproduction: page 2 `deleted: [{kind: sample, id: X}]` → `unknown_id 1`; then an older page 1 with sample X (a retry
after a timeout) → `accepted 1`. Expected: X stays deleted, as for a workout. Got: X is stored and scored for good. Who
acts: platform (decide), iOS (say whether app #293's retries can reorder pages).

**A4 (not P0). An Apple authorization that crosses a deletion leaves an unrevoked Apple grant.**
`appleAuthorization` loads the user, exchanges the code at Apple (`cmd/api/account.go:285`), then inserts the token
with no lock (`internal/store/store.go:347–351`); `apple_tokens.user_id` references `users(id)`
(`migrations/0010_apple_tokens.sql:6`). If `DELETE /v1/me` commits between the exchange and the insert, the insert
fails on the foreign key → 500, and the refresh token Apple just issued is stored nowhere and never revoked.
Expected: the token goes to the tombstone (or is revoked at once). Window: the Apple round trip, right after a
sign-in. Who acts: platform.

Gaps that need a decision, not a fix: no account block (1.5), no minimum app version and no maintenance switch (1.7),
no range screen for scored sample types (2.10), cascade re-scores invisible in `scoring_state` (2.11), a replayed save
reopens a discarded session (5.11), no upper bound on `ended_at` (5.1), one long workout swapping between two sessions
across midnight (5.7).

## Tasks left for iOS

1. Hide every function 2026-12-17 closes: training import, meal photo and the manual food diary, hydration, the coach
   brief, the guardrail category, Plus purchase entry points, Connect (start answers 404 for everyone but one account).
   `User.plus`, `config.plus` and `GET /v1/me/connections` still arrive and must decode.
2. Do not read access from `GET /v1/config` flags alone (C1); keep the compiled default of every gated feature off (1.8).
3. On sign-out clear the upload queue, HealthKit anchors and pending rating writes, so nothing of A is resent with B's
   token (1.25).
4. Resend a sync until 200; treat a replay's `duplicate` counts as success (2.2, 2.6). Say whether app #293 can send a
   deletion page before the page that uploads the record (A3).
5. After a lost answer on a revisioned write (PATCH meals, hydration logs and tags, conditional goal profile), read the
   record back before showing a conflict (C15). After a lost answer: a 429 on `POST /v1/recompute` within 60 s means
   queued, a 422 on `POST /v1/me/apple-authorization` or `POST /v1/app-attest/keys` may mean stored (get a new code or
   challenge only if the next step fails), and `POST /v1/feedback` must not be retried automatically (no key: a second
   row).
6. Session queue: keep it strictly in order; a 422 "cannot be reopened" after a complete means done; a 404 on a
   repeated `DELETE` of a plan or session means done (C5, C7).
7. Set RPE: send `null` for unrated, never 0 (5.3). Session RPE: after a 404 or 204, reload the session and repeat the
   intent on its current `workout_id` until Q3 is decided.
8. RYFT Age, the D304 sample types, `DayDetail.muscles`, `SyncStatus.sources` and `User.ai_consents` are served: do not
   gate them on "not served yet" (C4, C9, C11–C13).
9. Gate range reads (sleep, trends) on `GET /v1/me/sync` `freshness`; those reads carry no pending marker (2.11).
10. Crash reports and analytics: the opt-in lives in the app only (1.13, 1.14).

## Tests

New in this PR, all in existing test files (no product code). Written by test-engineer; Codex is not installed in
this environment, so the "Codex writes" rule could not apply. Each reads green on today's code; none pins a defect.

| Test | Postgres | Proves (row) | Local | Review class |
|---|---|---|---|---|
| `cmd/ingest/main_test.go` `TestTouchedDaysOfSamplesAndSleep` | no | a night HRV sample queues its day and the next, heart rate only its own day, a sleep segment its end day (2.5) | `test` PASS | 5 offline queue |
| `cmd/api/smoke_test.go` `TestEnsureUserDeletedAccountIs401` | no | an ordinary deleted account → 401 `deleted`, through `newMux` (1.4) | `test` PASS | 3 account switch, 6 failure paths |
| `cmd/ingest/smoke_test.go` `TestEnsureUserDeletedAccountIs401` | no | the same for `POST /v1/sync` (1.4) | `test` PASS | 3, 6 |
| `cmd/ingest/sync_deletions_test.go` `TestSyncReplayOfACommittedPage` | yes | a committed page sent again byte for byte: 200, accepted 0, one duplicate per kind, the deletion `unknown_id`, rows identical (2.2, 2.6) | `test-ci` | 4 once only, 5 offline queue |
| `cmd/api/train_scoring_test.go` `TestCompleteTwiceIsOneSession` | yes | complete twice with one `ended_at`: same load and `workout_id`, one row, the enrolment advanced once (5.6) | `test-ci` | 4, 5 |
| `internal/scoring/engine_train_test.go` `TestEngineStrainUnchangedByTheMatch` | yes | after the HealthKit match the day's strain and muscular TRIMP are unchanged, one workout carries the session, no `ryft-session` row is left (5.8) | `test-ci` | 4 once only |
| `internal/store/train_test.go` `TestSessionReadsBackInOrder` | yes | exercises at positions 1, 0 and sets at 2, 0, 1 read back in order (5.2) | `test-ci` | 2 stale state |

Dropped: `TestSessionIDOfAnotherAccount`, because ids are per account by design and an existing test pins it (1.26).

Review classes: 1 consent and withdrawal: not tested here, because A1 would need a red test (the brief forbids
committing one); the existing D435/D464 tests cover the rest (1.15–1.23). 2 stale state: tested (order on read).
3 account switch: tested (deleted token). 4 once only: tested (replay, complete twice, one strain contribution).
5 offline queue: tested (touched days, replay). 6 failure paths: tested (401 on a deleted account). 7 flags: not
applicable (no flag or config changes; 1.8/1.9 cite the existing tests). 8 secrets and logs: not applicable (no log
line or value added; test values are synthetic). 9 numbers: not applicable (no migration, decision, model or policy
number). 10 what the user reads: not applicable (no copy).

Open P0 cases without a new test, in risk order: A1 (needs the fix first), A3 (the same), concurrent completes (5.6,
no deterministic harness), an end-to-end sync → outbox → `ComputeDays` test (2.12), one withdrawal clearing every
table at once (1.18), a new account's first `GET /v1/me` over HTTP (1.2), a truncated train body (5.9).

## Needs the owner

1. Decide whether 19 January needs a way to block one account (1.5), a minimum app version and a maintenance switch
   (1.7). Today there are none.
2. Confirm `BETA_GATE=off` for the beta: the invite is then no access control (1.6).
3. Confirm the live flag rows: `connect.garmin` lists only the preview account, `plus.enabled` off, `age.enabled` on
   (7a, 9, C14). Read-only check in the Supabase SQL editor:
   `SELECT key, enabled, rollout_pct, cardinality(allow_user_ids) FROM feature_flags WHERE key IN ('connect.garmin','plus.enabled','age.enabled','train.import','recovery.checkin') ORDER BY key;`
   (columns from `migrations/0014_feature_flags.sql`; it prints counts, no user ids).
4. Confirm that `APPLE_*` and the Supabase service key are loaded on the api service, so the Apple sign-off is live
   (1.28): `POST /v1/me/apple-authorization` answers 501 without them.
5. Accept or reject: briefings and N2R catch up with late values within one 15-minute pass, untracked (2.12); no range
   screen for scored sample types before the model unfreezes (2.10).
6. Define "companion" (13a): nothing on the server names it.

Questions for the lawyer: body data rides on the health grant with no separate choice (1.11); crash reports in the
app (1.14); an image already sent to a provider before a withdrawal (1.23, closed today).
