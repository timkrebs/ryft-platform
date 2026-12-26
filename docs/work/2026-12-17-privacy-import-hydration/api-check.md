# API check: training import and hydration (2026-12-17)

**Result.** Every route the app calls is in the deployed code and passes its tests. Neither feature can be used in
production yet: the policy in force (`2026-12-17`) names neither, so the server refuses the import and every
hydration write with `403 consent_required`, also with the flag on.

**What was checked, and how**

- Deployed code: `deploy.yml` run 50061909383 (commit `399b5a36`) finished with all jobs green. It contains both
  features and migrations 0028 and 0104.
- Behaviour: `main`'s CI at `1a4230f1` (run 50067542151): the Postgres-backed tests of `cmd/api` and
  `internal/store`, and `make smoke`, which puts one throwaway account on hydration's allow list. The import's smoke
  stops at the refusal, before it would do the same.
- **Not checked: production itself.** This session may not call `api.ryftlab.de` or read the admin key. No production
  flag was read or changed, so nothing needs undoing. The commands for a live check are at the end.
- `make smoke` proves only the refusal today, because the policy in force names neither feature. The accepted
  paths are proven by the Go tests, which use a policy version that names them.

## Routes

"Flag off" is the answer for an account that is not on the allow list.

| Route | Flag off | Flag on, policy 2026-12-17 | Flag on, policy that names it | Result |
| --- | --- | --- | --- | --- |
| `POST /v1/train/import` | `403 import_not_enabled` ¹ | `403 consent_required` | `200` per item | ok in code; blocked by the policy |
| `POST /v1/exercises`, `POST /v1/plans/{id}/enroll` | no flag | open with current consent | the same | ok |
| `GET /v1/sessions`, `/v1/plans`, `/v1/me/sync` | no flag | open | open | ok |
| `GET /v1/hydration/tags`, `/tags/{id}`, `/changes`, `/daily` | `404` | `200`; a tag not set up `404` | the same | ok |
| `PUT /v1/hydration/tags/{id}`, `POST …/restore` | `404` | `403 consent_required` | `201` / `200` | ok in code; blocked by the policy |
| `POST /v1/hydration/logs`, `PATCH …/logs/{id}` | `404` | `403 consent_required` | `201` / `200` | ok in code; blocked by the policy |
| `DELETE /v1/hydration/tags/{id}`, `…/logs/{id}` | `204` | `204` | `204` | ok: needs neither flag nor consent |
| `GET /v1/hydration/summary`, `GET /v1/me/hydration-export` | `404` / `200` | `200` | `200` | ok; the app calls neither |

¹ Consent is checked before the flag, so under `2026-12-17` the answer is `403 consent_required` here too.

Tests: `TestHydrationHTTP`, `TestHydrationConsentMustNameHydration`, `TestHydrationBetaAndExport`,
`TestTrainImportGates`, `TestTrainImportRefusals`, `TestTrainImportPolicyCutover`,
`TestUnnamedImportPolicyRefusesBeforeBodyOrFlags`, `TestBetaScopeWrites`.

## Consent

Both features need the health-data consent (`POST /v1/me/consent`). The server compares exact versions with a list
per feature. The policy in force (`PRIVACY_POLICY_VERSION`) **and** the account's consent must both be on it.

| Feature | List | Versions | `2026-12-17` |
| --- | --- | --- | --- |
| Import | `backend/internal/model/account.go` `trainImportPolicyVersions` | 2026-10-26 … 2026-12-08 | not on it |
| Hydration | `backend/internal/model/hydration.go` `hydrationPolicyVersions` | 2026-12-08 | not on it |

`CONSENT_ENFORCE=warn` acts as `on` for both. Reading drinks needs the flag only, deleting needs neither.

## Gaps (not fixed here)

1. **The policy blocks both features.** The PR that puts the new text in force must add its version to
   `trainImportPolicyVersions` and `hydrationPolicyVersions`, and to every other list that has to stay open
   (profile body data, athlete status, RYFT Age, sex in Strain). Without that, those features close for everyone on
   the day the version changes. All users are asked for consent again.
2. **`scripts/beta_flags.py` turns both flags off.** Its scope has `hydration.enabled` and `train.import` as `off`.
   The next run would undo the owner's switch.
3. **The sticker page says the feature is not in the beta.** `web/messages/en.json` ("Hydration stickers are not part
   of this beta…") and the German text.
4. **The app's own version lists.** The app compares exact versions too, so an app update with the new version has to
   ship before the version changes:
   - `AnalyticsCatalog.swift:74`: without it no hydration event, and those for sync, Quick log, notifications, the
     check-in, Plus and onboarding stop. Today `hydration_action` is allowed under `2026-12-17`, whose §7 does not
     name it; it does not matter while the flag is off.
   - `CrashReporting.swift:30`: without it crash reports stop for everyone who consents to the new version.
   - `ConsentState.swift:163` (sex and weight) ends at `2026-12-01`: it already lacks the version in force. Until it is
     added, the app holds an entered sex and weight back, and the guide value can fall back to 2.5 l.
5. **App export.** `GET /v1/me/hydration-export` returns both drinks and tags, but the app's export does not call it
   (checked again on 17 Dec at app `8e10a9fe`), so they are missing from the file. Policy `2026-12-17` §9 says they "have
   a separate account export".
6. **App clean-up.** `HydrationHealth/<hash>.json` (the identifiers of the Apple Health entries RYFT wrote) is not
   deleted at sign-out or account deletion. The owner decided on 17 Dec that the app deletes it; the draft says so, so
   the app change has to ship before the text is in force.
7. **German alias.** `/de/privacy` follows the newest German file. If the owner publishes German `2026-12-17` while a
   newer German draft exists, the alias keeps redirecting to English.
8. **Stale docs.** `docs/API.md` calls hydration "not served yet"; `docs/OPERATIONS.md` says `train.import` is on for
   everyone since 2026-11-22.
9. **No erasure on request.** §8 promises to erase health data within one month after a withdrawal, without deleting the
   account. Neither the code nor `docs/OPERATIONS.md` has a way to do that, for any data: a withdrawal deletes only RYFT
   Age, the heart-zone values and the coach's state (`revokeConsent`, `backend/internal/store/beta.go`). A separate PR adds
   the operator's erasure and its runbook.

## Live check for the owner, after the new version is in force

Use a test account that is neither yours nor the smoke account (the smoke account gets `403 smoke_route` here).
`adm` and `$API` come from `docs/OPERATIONS.md` → "The admin key, never on screen". `PUT` replaces the whole flag, so
the first block saves it, and nothing is written if that fails. Run it for `hydration.enabled`, then for
`train.import`. The blocks hold no comments on purpose: zsh would pass them to `curl` as further addresses.

Save the flag and add the test account to its allow list:

```bash
FLAG=hydration.enabled
TESTER='<test account uuid>'
BEFORE=$(adm "$API/v1/admin/flags" | jq -ce --arg k "$FLAG" '.[] | select(.key==$k) | {enabled, rollout_pct, allow_user_ids: (.allow_user_ids // [])}')
echo "$BEFORE"
[ -n "$BEFORE" ] && adm -X PUT "$API/v1/admin/flags/$FLAG" -d "$(jq -c --arg u "$TESTER" '.enabled = true | .allow_user_ids = (.allow_user_ids + [$u] | unique)' <<< "$BEFORE")"
```

With the test account, `GET /v1/config` shows the flag `true` and the feature works in the app. An account outside the
allow list and the rollout still gets `false`. If the saved flag is `enabled: false` with a rollout above 0, stop: this
would open it for that share of accounts. Then put the flag back:

```bash
[ -n "$BEFORE" ] && adm -X PUT "$API/v1/admin/flags/$FLAG" -d "$BEFORE"
```
