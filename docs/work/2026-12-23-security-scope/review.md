# Security review, scoped (2026-12-23), working notes

Main at c7d795fd. Raw hand-backs of the two read-only reviewers (security-privacy-reviewer) are summarised here;
the facts tables are in the status fragment `docs/status/2026-12-23-security-scope.md`.

## Point 1, account scope (lead's own read)
All proven, nothing to fix:
- train.go PlanExerciseAttempts (876-884): `s.user_id=$1`, every join carries `user_id`; `pe`/`planDayID` come from
  the plan of the account's active enrolment (cmd/api/train.go 385-408), never from the request.
- loadPlan 1403/1417: by plan id only after line 1396 admitted the plan (`user_id IS NULL OR user_id=$1`, ErrNotFound).
- writePlan 1531/1532: callers lock and check the owner first (SavePlan 1464-1472, ImportPlan train_import.go
  183-191); the plan upsert itself is `WHERE plans.user_id = EXCLUDED.user_id` and 0 rows → ErrTaken → rollback.
- plan_enrollments by id (1632, 1699): ids come from the user-scoped selects at 1622/1639, inside the tx.
- ryft_age.go: every statement carries `user_id=$1` (569, 679, 794-797; queueAgeWeek 549-553 inserts `$1` with
  `ON CONFLICT (user_id, week_end)`); the account is the token's (cmd/api/age.go 243) or the sweep's own select.
- push.go RegisterPushToken: by design (D327) the newest binding of an install id or APNs token wins. B can only
  move A's binding by presenting A's install UUID or APNs token (random device-held values no route returns). Then
  A's row is deleted (silenced) and B's pushes would go to A's phone (B's data to A), never A's to B. Not a takeover.
  Residual: a registration without `iat` skips the newer-token guard (push.go 95).
- plus.go: binding goes only to the owner of the `appAccountToken` inside Apple's verified JWS (plusOwnership
  191-209, bindPlus 279-284 `EXISTS (… plus_tokens WHERE user_id=$2 AND token=$5)`); BindPlusFor binds only when
  `state.Candidate == user` (247); the app route verifies the JWS first (cmd/api/plus.go 176-183); B sending A's
  transaction gets `other_account` (409). plus_notifications.go:61 binds via bindPlus too.

## Route review (reviewer A) — other gaps, report only
1. PUT /v1/journal/{day}, POST/PATCH /v1/behaviors: no consent check found (Train writes use writeConsent). Medium. Class 1.
2. BETA_GATE=off, APP_ATTEST=warn in prod config: the gate and AA refuse nobody.
3. POST /v1/wearables/healthkit/sync falls in the default class (10/s) not the sync class (2/s).
4. /internal/tick and /push/* have no limit (OIDC verify per request).
5. POST /v1/feedback only UL-def, exempt from AA and gate.
6. Garmin receiver: secret path segment + CIDR, no body signature; access-log path not traced.
7. Meal-photo daily quota keyed on users.tz; who sets tz not traced.
8. Push: no-iat registration skips the newer-token guard.
9. Admin key skips every rate limit (D222).
Plus: only `nutrition.photo` has a route; checked (meal_photo.go:131; store/nutrition_recognition.go 342-362,
506-541). coach.note/weekly_review/proposals/ask have no server route. `plus.May` has no caller. Confirm of a draft
after Plus ends is not re-checked (no model call; not a paid capability).
ONLY-ADDRESS-LIMIT: 6 (connect callback, App Store webhook, Garmin + Suunto webhooks, waitlist confirm/remove).

## Outbound review (reviewer B) — report only
- Privacy text in force (2026-12-17) does not name Anthropic (meal photo, MEAL_PHOTO_MODEL_CALLS=on) nor Garmin.
  Class 1/consent-adjacent; for the owner/lawyer.
- APNs push text carries the account UUID (`ryft.account`) and health values as loc-args (named in privacy §6).
- Plain partner ids: APPLE_KEY_ID, APNS_KEY_ID (key ids); APPSTORE_ISSUER_ID/KEY_ID allowed plain by
  check_cloudrun.py 166/185; team/bundle ids are public (AASA).
- No google_billing_budget; hand-made "RYFT 50 EUR" budget; no spend alert; meal-photo 80% warning only in the
  06:00 tick slot via ryft_notices (email); GCP budget does not see Anthropic spend.

## Code review of #476 (code-reviewer, 2026-12-23)
No blockers. Taken: (1) the probe proves only 2 of 9 branches → probe column, sequence, PUBLIC table and schema
CREATE too; (2) exclude every `pg_` schema (temp schemas); (5) doc comment says PG17+; (7) fragment PR line = #476;
(8) "every non-system schema except auth". Not taken: (3) service_role (outside the brief's anon/authenticated/
PUBLIC; reported); (6) D entry (numbers come from the head architect only); (9) the brief asks for the tables in
the status fragment.
