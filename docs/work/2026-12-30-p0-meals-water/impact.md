# Impact of moving the privacy version to 2026-12-31 (D478)

Nothing in this PR moves it. This is what a later config PR (`PRIVACY_POLICY_VERSION=2026-12-31` in
`deploy/run/config.env` and `docker-compose.yml`, the page `published`, its entry in `privacy-versions.json`, in one PR)
would do.

## Every account consents again
- The version in force is global. From the first revision serving 2026-12-31, every account's current grant
  (2026-12-17 or older) no longer passes the consent gate: syncs, Train writes, check-ins, journal and behaviour writes
  answer `403 consent_required` until the user consents to 2026-12-31 in the app. This is not limited to the pilot.
- What existing accounts see: the app's consent step for the new text on their next sync. Their stored data is
  untouched; reads, deletes, exports and withdrawal keep working. Old grants stay in the history.
- Grants paused during the switch (`consent.grants`, `docs/OPERATIONS.md` → "Pause health-data consent grants for a
  policy cutover (D432)"), withdrawals reachable throughout.

## Drafts refused in the meantime
- The server stores nothing on a refusal (`403`/`404`): no row, no change to a day's total.
- The app keeps refused meal and drink drafts on the phone (app #376) and never sends them on its own after a later
  grant; the user reviews and saves them (`docs/API.md` → Purposes (D478) → iOS handover). A repeat of the same
  `client_request_id` / `client_log_id` after the grant is a first create (201), then 200.

## The pilot account
- Re-consents itself in the app to 2026-12-31. Nobody sets, back-dates or works around a grant (no SQL, no admin route).
- Then `GET /v1/config` should say `purposes.food_diary.write = "open"` and `purposes.hydration.write = "open"` for it
  (with `nutrition.diary_enabled` and `hydration.enabled` allow-listed to it), `not_supported` never again; the control
  account B `off`.

## Preconditions before the switch
1. Counsel and the owner approve the text (OWNER notes resolved); EN and DE.
2. Erasure after withdrawal (#432, D442) on main: §8 of 2026-12-31 promises it.
3. The 2026-12-23 chain (#430 → #462 → #431): either merged first with 2026-12-31 added to its Garmin list (if §4 still
   matches), or 2026-12-31's §4 and change note adjusted to stand alone.
4. Section 1's pilot flag guard is on main: on main today `beta_flags.py --apply` would set the four pilot keys off and
   empty their lists (the handoff's 8 unwanted changes); a run during the switch closes the pilot again.

## Rollout, in order
1. Merge this PR (draft → ready by the owner). `deploy.yml`: `migrate` runs with nothing new; `api` rolls (config field,
   in-tx flag check); `ingest`, `scoring`, `notify` roll with the same image; the `site` job publishes the draft page
   at `/privacy/2026-12-31` (noindex, linked from nowhere). Under 2026-12-17 every diary and water write stays `403`.
2. Owner's switch PR (version, page `published`, version list, compose). Before its merge: pause grants (runbook step 2),
   the smoke account's consent Forward to 2026-12-31 (runbook step 3).
3. After its `deploy.yml` run is green in `deploy` and `site`: compare the site (`check-hosting.mjs --policy-only
   --policy-version 2026-12-31`), `GET /v1/config` (`privacy_policy_version`, `purposes`) for A and B, and
   `PRIVACY_POLICY_VERSION` on every `api` and `ingest` revision with traffic. Reopen grants only when all match;
   otherwise stay paused and correct per the runbook.
4. The pilot account consents in the app; repeat the write test (a meal, 250 ml of water, the repeats).

## Rollback
- This PR: revert; nothing to undo in data.
- The switch: pause grants, a config PR back to 2026-12-17, the runbook's rollback steps. 2026-12-31 grants then stop
  admitting writes (fail closed); nothing is deleted.
