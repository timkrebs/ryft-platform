**This PR puts nothing into force.** It deploys `PRIVACY_POLICY_VERSION` 2026-12-08, unchanged. Policy 2026-12-17 activates only in the later publish PR, and only once the consent smoke account has consented at 2026-12-17. The owner's merge runner runs `scripts/premerge-check.sh` (#349), which checks the smoke account's consent for the version a merge deploys: 2026-12-08 for this PR, 2026-12-17 for the publish PR.

## Steps before the merge

```premerge
- smoke-consent 2026-12-08
  run: nothing new for this PR (2026-12-08 is the version in force). For the later publish PR: Supabase SQL editor of production, as postgres: scripts/sql/consent_smoke_account.sql with 2026-12-17
```

## What this is

The owner decided on 2026-12-08 that the public TestFlight beta on 2027-01-01 ships every flagged feature on for good, plus GPS recording, live Bluetooth heart rate, the AI coach note (C2) and the Garmin direct connection. "We don't let the lawyer hold us up": the text is written accurately now, and counsel reviews it afterwards.

Privacy **2026-12-17** (EN and DE) is a **draft, not in force** (D421, web D29). `/privacy` keeps serving 2026-12-08. `PRIVACY_POLICY_VERSION`, `privacy-versions.json`, `config.env` and compose don't move. No flags change. Review round 1 adds consent gates in code (D422, below).

**Decision numbers (head architect, 2026-12-09): D421, D422, D423, and D424 (the spare, used for the lock order below).** This PR first wrote them as D407–D409, then as D418–D420. #344 holds D397–D411, #346 holds D412–D420, #347 holds D425–D427 and #349 holds D428. Commit messages before this sync still use the older numbers. Since #348 the decisions are files: `docs/decisions/D421-privacy-beta-draft.md`, `D422-pilot-brief-guardrail-consent.md` and `D423-pilot-writes-recheck.md`. The status is in `docs/status/2026-12-09-privacy-beta-draft.md`, and `docs/DECISIONS.md` and `docs/STATUS.md` are unchanged against main. Migration stays `0106` (#344 has 0105, #346 0107, #347 0108).

## Sync with main (2026-12-09)

`origin/main` (after #344, #346, #347, #348 and #349) is merged in, with no rebase and no force-push. One code conflict came up: `internal/notify/service.go` `sendAll`. Main's server push kill switch (D416) and this PR's guardrail write gate (D423) now both apply. `check` reads the push flag and the binding. The transport's `BeforeWrite` gate checks the admitting grant and quiet hours under the grant lock. `errPushDisabled` counts as gated, as on main. A consent refusal returns at once and leaves the claim to the withdrawal. Two of this PR's tests now use main's unexported `apns` field. The package map was regenerated.

**Second sync: #350 (D429) landed during CI, so this needed one code decision, D424.** #350 holds the push-token row `FOR SHARE` from the binding check until APNs answers. Merged as written, a guardrail attempt would hold that row and then wait for the per-user `lockApply` in `BeforeWrite`. `DeleteUser` and `mergeUsers` take `lockApply` first and then the rows. The two notify locks sit on separate connections of one goroutine, so Postgres can't see the cycle. An account deletion would wait until the notify request timed out. Now a guarded delivery takes the grant lock first, then the row hold, then re-reads the guardrail's time window. Unguarded pushes behave exactly as #350 has them. Test: `TestGuardrailTakesTheGrantLockBeforeTheBindingHold` (send, expired-token resend, transport retry, hold failure, late refusal). A code-reviewer pass is in `docs/work/2026-12-08-privacy-beta/review.md`. It found no blocker. Its major finding is the notify pool: two connections, both taken by a guarded attempt. That finding is a **blocker for the publish PR**, recorded in D424 with two fix options. It isn't exposed by this merge, because the guardrail can't run while 2026-12-08 is in force (D422).

## §7 analytics for the beta (owner 2026-12-08; final values from app #218)

- **Hydration:** the action list is now complete and exhaustive. It covers setting up a sticker, logging a drink by scanning a sticker, scanning a sticker RYFT doesn't know, adding a drink by hand and undoing a log. It also covers answering the sticker's question whether you drank half a portion, and switching writing drinks to Apple Health on or off. These are `tag_set_up`, `tag_scan_logged`, `tag_scan_unknown`, `manual_added`, `undone`, `half_answered`, `health_write_on` and `health_write_off`. The place is one of a sticker scan, Quick log, the hydration card or Settings (`nfc`, `quick_log`, `card`, `settings`). There is no "for example" any more.
- **Opened notifications:** only the group is sent: scores, sleep, coach, sync or journal (`score`, `sleep`, `coach`, `sync`, `journal`). The text now says that the exact kind is not sent. The finer examples (morning score, personal record, bedtime and so on) are gone.
- **PostHog, as the owner set it:** client IP discarded, GeoIP off, retention 30 days, DPA signed. §§6–8 already state each of these in EN and DE, so nothing changed there. "At most 12 months (currently after 30 days)" stays, per D421.
- The other events (meal photo, brief, check-in, Plus, onboarding, screens) are unchanged from round 3. Legal basis and withdrawal are unchanged.

## §4a correction counts, aligned with #344 as merged (D401, D405, D409)

The text now describes weekly counts (Monday to Sunday, UTC), per catalog food or one "other" group, language and outcome, with each account counted once per count. While a week is open, RYFT keeps the list of contributing accounts, so that an erasure can take a contribution back. When the week closes, that list is deleted. The operator sees a closed week only if at least 20 accounts contributed. A count is hidden under 5 accounts, or when under 5 of the week's accounts are outside it. The totals are kept for 400 days. The rule is the same as the store's query (`w.accounts >= 20 AND count >= 5 AND w.accounts - count >= 5`). §8 names the weekly totals and the deletion of the open-week list. §9 adds access to the account's open-week contribution (D404).

## Review round 1 (Codex r1, D422)

- **Pilot gated by the policy (high).** N2R, CGM and coaching reads, writes and background jobs need a grant to a version in the new `nutritionPilotPolicyVersions` (2026-12-17 only). `nutrition.enabled` alone admits nothing. Glucose writes recheck the admitting grant in the insert transaction. Test: `TestNutritionPilotRequiresNamingPolicy`.
- **Brief after withdrawal.** `GET /v1/coach/brief` needs a current grant before it reads inputs, and otherwise answers `403 consent_required`. Stored records stay reachable through the account-data paths.
- **Guardrail.** Every send and resend rechecks the admitting grant after the binding read. Test: `TestGuardrailDispatchRequiresAdmittingGrant`.
- **Text only.** GPS routes and chest-strap samples apply once activity recording is in the app. The Garmin direct connection and the coach note apply "where available in your app version". The operator's recognition export is named, and saved crash-report answers carry over.

## Review round 2 (Codex r2, D423): all five fixed

- **Pilot writes (high).** N2R profile, coaching goal and coaching feedback take the admitting grant and `lockGrant` in their transaction. Test: `TestPilotWritesRejectWithdrawalAfterAdmission`.
- **APNs (high).** The guardrail holds the grant lock across the final check and the request write, on the send and on the expired-token resend, and releases it before Apple answers. Tests: `TestGuardrailWithdrawalDuringAPNsPreparation`, `TestGuardrailReleasesGrantAfterWriteBeforeAPNsResponse`.
- **Diary scoring.** Meal-only quality scores stay under the current health grant. Test: `TestPublishedPolicyKeepsMealOnlyNutritionScore`.
- **Retained N2R.** With the pilot closed, the brief and day recommendations use check-in recovery recomputed without N2R. Migration `0106` grants notify the read columns it needs. Test: `TestRetainedN2RDoesNotChangeClosedPilotRecommendations`.
- **Rollback.** The serving policy must also name each draft-only use, in the API, the scoring worker and the offline rescore. Tests: `TestAPIPolicyRollbackClosesDraftUses`, `TestEnginePolicyRollbackRescoresWithoutProfileSex`.

## The app must do these before this version goes into force

1. Add `2026-12-17` to `CrashReportingPolicy.namingPolicyVersions`, and verify the reconsent flow in the beta build.
2. Handle `403 consent_required` on `GET /v1/coach/brief` (D422) by offering the consent screen.
3. Add 2026-12-17 to `ConsentState.profileBodyVersions` and to every event's version list in `AnalyticsCatalog.swift`.

## Naming lists (inert until the version is in force)

2026-12-17 joins `profileBodyPolicyVersions`, `athleteStatusPolicyVersions` (first), `coachDecisionPolicyVersions` (first), `ryftAgePolicyVersions`, `sexInStrainPolicyVersions` (first), `sexInCoachingPolicyVersions` (first), `mealPhotoAIPolicies` (Anthropic route), `hydrationPolicyVersions`, `nutritionPilotPolicyVersions` (first) and `check_api.py`'s `HYDRATION_POLICIES`. `POST /v1/me/consent` returns 422 for any version except the one in force, so nobody can consent to 2026-12-17 before the publish PR.

## Assumptions (please check)

- **C2, GPS, the BLE strap, Garmin and partner relays:** unchanged from the earlier rounds. See D421 → Sources. Garmin's role stays open (U8).
- **Sex as a Strain input:** 2026-12-17 is its first naming version. The owner can reverse this by dropping it from `sexInStrainPolicyVersions` before the publish PR.
- **M12 (meal-photo memory):** §4a now matches #344 as merged. Whether the default may be on under Art. 9 is still counsel's question (D398).

## On merge

`deploy.yml`: the migrate job applies `0106_coach_checkin_recovery.sql` (column grants to `ryft_notify`, nothing else). Then api, ingest, scoring and notify roll with the same `PRIVACY_POLICY_VERSION` (2026-12-08), which scoring now receives too. The site job ships the two draft permalinks.

**What changes for users (D422, D423):** while 2026-12-08 is in force, the Nutrition pilot (N2R, CGM, coaching and the guardrail push) closes for every account, including the owner's test accounts with `nutrition.enabled` on. It reopens when 2026-12-17 goes into force and the account consents. Meal-only Nutrition quality scores stay on.

**Nothing for the owner to run on merge** beyond the merge runner's `scripts/premerge-check.sh 345 <sha>`.

## The later publish PR (owner)

0. Before it: fix notify's guarded-push pool use (D424 → Cost, option a or b). Also name the account ID that #350 (D429) puts into every APNs payload in §6's Apple bullet. The draft still says only "your push token and the notification text".
1. Run `scripts/sql/consent_smoke_account.sql` with 2026-12-17 (OPERATIONS). Its `premerge` block declares `smoke-consent 2026-12-17`, and the check refuses the merge until this is done.
2. In that PR: set `status: published` and `effective` on the EN page, and update `privacy-versions.json`, `PRIVACY_POLICY_VERSION` in `config.env` and compose, `CONNECT_MIN_POLICY_VERSION`, and the 2026-12-08 pins in the web tests.
3. Merge. Every account consents again.

## Counsel

`web/docs/LEGAL_CHECKLIST.md` §4 lists every open item (U1–U15, P1–P8, the 25 meal-photo items) and marks the ones this version answers by disclosure.
