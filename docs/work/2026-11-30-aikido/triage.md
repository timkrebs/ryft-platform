# Aikido AI findings RFT-78 and RFT-74: triage (2026-11-30, D330)

Two "AI code analysis" findings with no file or line. Method: a read-only Codex audit of `origin/main` at 692fca4
(the prompt asked for every store of personal data and every trust boundary, with file:line), then each hit read
again in the code by the lead. "Verified" below means read in the code on 692fca4, not in the docs.

## RFT-78: incomplete data deletion

**Verdict: no data is left behind. The coverage was guaranteed by convention only, so the PR adds a test that
enforces it.**

`DELETE /v1/me` (`cmd/api/account.go` `deleteMe` → `eraseAccount`) runs `store.DeleteUser`, which holds
`lockUser` and `lockApply` and runs `eraseUser` (`internal/store/store.go`) in one transaction. Then `afterErase`
revokes the Sign in with Apple token, deletes the Supabase auth user and ends the provider grants. Whatever fails
there is retried by the reconciler every 15 minutes (`reconcile`; `PendingAppleRevocations`,
`PendingAuthDeletions`, `ResurrectedUsers`) or by the deregistration queue. The account merge erases `from` with the
same `eraseUser`, inside its own transaction (D302).

| Where personal data sits | How deletion covers it | Status |
|---|---|---|
| `users` and the tables in `public` (`devices`, `samples`, `sleep_segments`, `workouts`, `daily_scores`, `push_tokens`, `apple_tokens`, `consents`, journal, train, recovery, connections, App Attest, `feedback`, `score_queue`, `notifications_sent`, `user_sources`, …) | an explicit `DELETE` in `eraseUser` | covered |
| `session_exercises`, `session_sets`, `journal_entries`, `connection_tokens` | composite FK `ON DELETE CASCADE` (0011, 0016, 0042), and an explicit delete for the last two | covered |
| `smoke_account`, `beta_invite_uses`, `app_attest_*`, `connections`, `connection_pending`, `connection_states`, `provider_inbox`, `recovery_checkins`, `workout_ratings` | FK `ON DELETE CASCADE` on `users` (and an explicit delete for most) | covered |
| the whole `nutrition` schema: `meal_requests` → `meals` → `meal_items`, `goal_revisions`, `foods` (own) → `submissions`, `food_favorites`, `glucose_samples`, `n2r_profiles` → `daily_biometric_baselines`, `user_goal_profiles` → `coaching_feedback`, `daily_energy_states`, `model_evaluation_logs`, `wearable_links` → `wearable_inbox`, `wearable_nights`, `wearable_weights`, `wearable_activity`; `canonical_workouts`, `wearable_sync_cursors` | FK `ON DELETE CASCADE` chains to `users` (0043, 0044, 0046, 0047, 0055) | covered |
| `outbox` (event payloads waiting to publish) | `user_id` without FK, explicit `DELETE` | covered |
| `feature_flags.allow_user_ids` | `array_remove` in `eraseUser` (D249) | covered |
| `beta_invite_codes.email`, `note` of a code the account redeemed | cleared in `eraseUser` (D159, D249) | covered |
| `deleted_users` | the tombstone, the id only (plus the sealed Apple token until Apple confirms the revocation) | by design (D39) |
| `connection_deregistrations` | sealed tokens until the provider confirms, at most 30 days | by design (D257), disclosed in the privacy policy §4 |
| `admin_audit` (`target_user`, `actor_user`) | append-only, no FK, the pseudonymous id only | by design (D88) |
| `admin_accounts` | operator allow-list; the gate refuses an id with a tombstone | by design (0032) |
| Supabase auth (`auth.users`, identities, sessions) | `auth.Admin.DeleteUser` after the commit, retried by the reconciler | covered |
| Sign in with Apple grant | revoked after the commit, retried (D39) | covered |
| Provider grants (direct connections) | deregistration queue, retried for 30 days (D257) | covered |
| Pub/Sub messages already published | ids and days only, 7 days (14 in a DLQ), then gone; a late push for a deleted account fails its FK | bounded; disclosed (§8) |
| Cloud Logging | pseudonymous ids, 14 days (`infra/gcp/logging.tf`) | bounded; disclosed (§8) |
| PostHog | the app only. The random analytics id is not linked to the account, so there is nothing to erase by account (Art. 11 GDPR); 12 months retention | by design (D231, D290); disclosed (§7, §8) |
| GCS | none: no bucket holds user data | n/a |

**Consent withdrawal.** `RevokeConsent` stops uploads and scoring. It keeps the stored data until the account is
deleted, as privacy policy §8 says. On request, health data is erased within one month (Art. 17(1)(b)) by the
operator. Automating that erasure is the open brief **B-6** (`docs/work/2026-11-28-privacy-bundle/codex-triage.md`).
It is not new here. A withdrawal of `health_processing` also empties any wearable delivery not yet processed
(trigger `discard_revoked_wearable`, 0049).

**Single deletions** (a meal, a session, a check-in, a push token, a HealthKit deletion in a sync) delete the row,
and its children cascade. A meal keeps its opaque retry key in `meal_requests`, which holds no content.

**What was missing.** The coverage was correct but not enforced. `owned()` in `store/delete_test.go` counts a
hand-kept list of 29 tables and skips the whole `nutrition` schema, the journal, `consents` and
`plan_enrollments`. A new table with a `user_id` and no FK would leak on deletion and no test would fail. This PR
adds `store/delete_coverage_test.go` (drafted by Codex, reviewed by the lead):

- `TestDeleteUserCoversEveryUserKeyedColumn` walks `pg_catalog` in `public` and `nutrition`. It finds every `uuid` or
  `uuid[]` column whose name holds `user`, or that is part of a foreign key to `users`. Each must be **anchored**: part
  of a foreign key, composite included, into `users` or into a table that is anchored itself (a fixed point). Any
  delete action counts. `CASCADE` removes the row, `SET NULL` clears it, and `NO ACTION` makes a forgotten delete
  fail loudly instead of leaking. A column that is not anchored must be listed with its reason in
  `erasedWithoutForeignKey` (`outbox.user_id`, `feature_flags.allow_user_ids`) or `keptOnPurpose`
  (`admin_audit.target_user` and `.actor_user`, D88; `admin_accounts.user_id`, 0032;
  `connection_deregistrations.user_id`, D257). A stale entry fails too.
- `TestDeleteUserLeavesNoUserKeyedRow` seeds two accounts with `seedUser`, plus a private food, a favourite, a meal
  and a shared flag allow-list. It deletes one account, then counts every user-keyed column that is not kept on
  purpose. The deleted account must have 0 rows, and the other account's counts must be unchanged.
- Limit: the walk sees uuid columns. Personal data keyed by text (an invite's email, a provider's user id) is
  covered by the explicit statements in `eraseUser` and their own tests (`TestDeleteUserClearsTheBoundEmailOfItsCode`,
  `TestDeleteUserQueuesTheTokensAndCoversEveryConnectionTable`). `deleted_users.id` (the tombstone, D39) is named
  `id` and is outside the walk by construction.

## RFT-74: insufficient verification of data authenticity

**Verdict: every boundary authenticates and fails closed. The one unverified signature is allowed by the spec.**

| Input | Who may call | Authentication and integrity | Status |
|---|---|---|---|
| `/v1/*` on api and ingest | the app | Supabase JWT: JWKS, issuer, `aud=authenticated`, exp, role (`internal/auth/supabase.go`); apikey mode refused on Cloud Run (`config.refuseAPIKeyOnCloudRun`, `check_cloudrun.py` P5) | covered |
| `/push/*`, `/internal/*` on all services (Pub/Sub pushes, ticks) | Pub/Sub, Scheduler | Google OIDC checked in the service: RS256, Google issuer, `aud` exactly `PUSH_AUDIENCE`, email and `sub` of the push account (`internal/auth/google.go`); `ALLOW_INSECURE_PUSH` refused on Cloud Run (`config.go`) | covered (D218) |
| `/v1/admin/*` | operators | admin key (SHA-256 + `ConstantTimeCompare`) or a Supabase token with `aal2` + TOTP and an `admin_accounts` row without a tombstone (`cmd/api/adminauth.go`); every call audited (D88) | covered |
| `POST /connect/{provider}/push` (ingest) | providers | the provider's `VerifyPush` over the raw body before parsing, body cap and read deadline, `401` when unverified, `503` when unable (`cmd/ingest/connect.go`); consent cutoff before storing (D259) | covered; no real provider is live (`CONNECT_GARMIN_USER_CAP=0`) |
| `POST /v1/webhooks/{garmin,suunto}` (api) | partners | HMAC-SHA256 of the raw body, `hmac.Equal`, a key of at least 32 bytes, body cap, one signature header, content type; enqueued only for a linked and consented account; duplicates dropped by digest (`cmd/api/coaching.go`, `wearables/partner.go`, 0049) | covered; `404` in production (no partner key in `api.yaml`) |
| App Attest | the app | assertion with an HMAC app token (D245, D247) | rollout: `APP_ATTEST=warn` in `deploy/run/config.env`; `on` is the user's step |
| `POST /v1/me/apple-authorization` | the app | the code is exchanged with Apple by our client secret over TLS; the returned `id_token` is read with `ParseUnverified`, then issuer and audience are checked and its `sub` must be one of the account's Supabase Apple identities (`internal/apple/apple.go` `subject`) | by design: OIDC Core 1.0 §3.1.3.7(6) lets TLS from the token endpoint stand in for the signature. This is the most likely source of the Aikido hit. |
| HealthKit samples in `/v1/sync` | the app | user-asserted data; Apple does not sign HealthKit samples; validated by shape and size (`validate` in `cmd/ingest/main.go`) | by design |
| Nutrition imports (USDA, OFF, BLS) | the operator's job | every source checked before the first write, a digest on every USDA write (D323) | covered |

## Codex hits refuted or folded in

The audit (Codex task, read-only, 10 minutes) agreed with the tables above and raised 14 further "gaps". Each was
read again in the code; the verdicts follow.

| # | Codex hit | Verdict |
|---|---|---|
| 78-A | an unused invite code bound to the deleted account's email keeps the email and note; a merge moves `from`'s redemption before the scrub | **By design.** A code the account never redeemed is the operator's record of whom they invited, not the account's data. `PurgeInviteEmails` clears its email and note 30 days after it stops being redeemable (D161, D249). A merge joins two accounts of the same person, who keeps an account. Loose end for the operator: a code with no `expires_at` keeps its address until it is revoked. |
| 78-B | `PutFlag` can put a tombstoned id back into an allow-list | **Accepted before** (D249): an operator write. 0038 and every later deletion clean it. |
| 78-C | scoring and notify can insert an outbox row for an account erased meanwhile (`user_id` has no FK) | **Bounded.** The row holds the pseudonymous id and a day (like the Pub/Sub copy, disclosed in §8). It is published at once, and `Outbox.clean` deletes it 7 days later. A row that cannot publish raises `ryft_outbox_stuck`. Consumers drop events for a missing account. |
| 78-D | an account whose Apple authorization code was never captured has no token to revoke | **Inherent.** Without a refresh token nothing can be revoked. The app sends the code after sign-in (`POST /v1/me/apple-authorization`), and Supabase still deletes the identity. |
| 78-E | in-process caches (sync status, insights, limiter buckets) keep account-keyed entries until expiry or restart | **By design.** Memory only, never persisted, gone on capacity eviction or restart. The deleting instance forgets its own entries (`h.cache.forget`). |
| 78-F | a score or meal admitted before a withdrawal can be written after it | **Accepted race**, milliseconds wide. Ingest's writes recheck the grant under `lockApply` (D319, D320). A score of data stored before the withdrawal is the processing §8 already says stops "at once", not new data. Raise it with the consent work if it should be closed. |
| 78-G | deleting a Train session: the PR refresh and rescore are best-effort after the commit | **Failure path only.** The session, its sets and its workout go in the delete. A personal record derived from it survives only if the refresh right after fails with a database error. The next completed or edited session of that exercise recomputes it, and scoring's periodic pass rescores the last two days. Follow-up candidate, not a leak of deleted content. |
| 78-H | a provider's deregistration notice is dropped after a withdrawal (consent cutoff) | **Dark.** No provider is served (`CONNECT_GARMIN_USER_CAP=0`, no adapter but `fake`). Handed to the connect owner for Garmin phase 2: a deregistration should be admitted as a control message regardless of the consent cutoff (D259). |
| 78-I | the merge's nutrition and connection prechecks run before its transaction | **Known.** The transactional recheck is D302's recorded follow-up. A merge is an operator action (admin key). |
| 74-A | `GET /v1/me` with `X-RYFT-Device-ID` names another account's provider and last sync | **By design** (D91, `account_hint`): only for an account without data, only "someone else, provider, last sync". It needs the other installation's random device UUID, which no response exposes. |
| 74-B | registering an APNs token moves it from another account without proof of the installation | **Owned elsewhere:** the token's ownership rules are open PR #231 (`push/device-token-follows-account`). An APNs token is per app installation and not exposed by any route. |
| 74-C | a synced workout may claim the server-owned source `ryft-session` | **Real. Fixed in #284.** Workouts with a `ryft-direct-` or `ryft-session` source are now counted `ignored.workouts.unknown_type`. |
| 74-D | `ReadJSON` stops after the first JSON value; trailing bytes are accepted | **Not an authenticity gap.** The request is authenticated, bounded and typed, and the ignored tail changes nothing that is stored. Hardening candidate: `ReadSingleJSON` exists. |
| 74-E | `cmd/nutrition-import` local mode can skip the digest and reopens the file after hashing it | **Operator tool.** Its input is a local file the operator chose. Production imports run the Python ETL job, which requires a digest on every USDA write and hashes the bytes it extracts (D323). |

## Outcome

- RFT-78: no data left behind; deletion coverage is now enforced by the catalog (this PR).
- RFT-74: one real gap, a workout's reserved source (#284). Everything else authenticates and fails closed.
- Follow-ups for others: 78-H to the connect owner (Garmin phase 2), 78-I is D302's, 74-B is #231's, B-6 (erasing
  health data after a withdrawal without deleting the account) stays open from the privacy bundle.
- D330 records the verdicts.
