# Impact of moving the privacy version to 2026-12-31 (D478)

Nothing in this PR moves it. This is what a later config PR (`PRIVACY_POLICY_VERSION=2026-12-31` in
`deploy/run/config.env` and `docker-compose.yml`, the page `published`, its entry in `privacy-versions.json`, in one PR)
would do. Updated 2026-12-31 after the owner's iOS review (follow-up 1).

## Merging #522 publishes nothing
2026-12-31 carries `status: review` (EN and DE): held for counsel and the owner, **not built**. No page and no
permalink (`/privacy/2026-12-31` and `/de/privacy/2026-12-31` answer 404), nothing in the sitemap, the version list,
"previous versions", the German paths, the hosting rules or anywhere in `out/` (`web/tests/output.test.ts`
"holds a text in review out of the build (D478)", `web/e2e/behaviour.spec.ts` checks the 404). Until then, on main every
`draft` is served at its permalink (noindex). Only the owner moves it on: `review` → `draft` (served at its permalink,
noindex, for counsel's read on the live site) → `published` (with the switch PR).

## Every account consents again, and what each group sees
The version in force is global. From the first revision serving 2026-12-31, a grant to 2026-12-17 or older no longer
passes the consent gate. Syncs, Train writes, check-ins, journal and behaviour writes answer `403 consent_required`
until the user consents to 2026-12-31 in the app. Stored data is untouched; reads, deletes, exports and withdrawal keep
working; old grants stay in the history.
- **The pilot account (A), on the fixed TestFlight build:** the consent step for 2026-12-31 on its next sync. After it
  consents, `purposes.food_diary.write` and `purposes.hydration.write` are `open` (both flags allow-listed to it).
- **Other testers (no diary or water flag):** the same consent step; `purposes.*` stays `off` (`read: false`), so
  nothing about meals or water appears.
- **Accounts that never consented or withdrew:** unchanged; they see the consent step as before, and withdrawal stays
  reachable.
- **Old builds** (they ignore `purposes`): the consent step from the `403` as before. A pilot on an old build would hit
  the water defect below, which is why precondition 1 is a fixed build.
- **Grants are paused during the switch** (`consent.grants`, `docs/OPERATIONS.md` → "Pause health-data consent grants
  for a policy cutover (D432)"); withdrawals stay reachable throughout.

## Drafts refused in the meantime
- The server stores nothing on a refusal (`403 consent_required` or `404`): no row, no request key, no change to a
  day's total (`TestP0ConsentMissingStaleAndLaterGrant`, `TestP0ChangesDuringTheWrite`).
- **Today's app** protects refused **meal** drafts only (app #376). Its `HydrationStore` **removes** the affected water
  entries on `403 consent_required`; on `404` they stay in the queue. `RemoteConfig` ignores `purposes`.
- **The target** (the owner's app branch `fix/fuel-purpose-drafts`; `docs/API.md` → Purposes (D478) → iOS handover):
  meals and water released separately by their own `write`; after a `403` or `404` the app reloads the config; refused
  entries stay on the phone, apart from the daily total and from automatic sending; saving again only by the user, with
  the same ID. The server answers that save `201` (the refusal stored nothing), `200` (an earlier attempt committed and
  only its answer was lost) or `409` (another payload under the ID, or a deleted entry). A discarded water draft sends
  no `DELETE` (it would record an unknown-ID marker, D396, and the same ID would then be `409`).

## Preconditions, in order, before anything opens for the pilot
1. **App `fix/fuel-purpose-drafts` merged and in the pilot's TestFlight build.** Nothing opens (no version switch, no
   flag for the pilot) before that build is on the pilot's phone.
2. **#432 (erasure after withdrawal, D442) merged first**: §8 of 2026-12-31 promises it.
3. **The pilot-flag guard (handoff section 1) on main**: no `beta_flags.py --apply` before it. On main today `--apply`
   sets the four pilot keys off and empties their lists (the handoff's 8 unwanted changes).
4. **The global re-consent accepted by the owner** (the groups above), and counsel's and the owner's approval of the text
   (OWNER notes resolved, EN and DE). The 2026-12-23 chain (#430 → #462 → #431) either merged first with 2026-12-31 added
   to its Garmin list (if §4 still matches), or 2026-12-31's §4 and change note adjusted to stand alone.
5. **The draft is not public before approval**: true at #522's merge (`status: review`, above). The owner moves it to
   `draft` or `published` himself, never as a side effect of another merge.

## Rollout, in order
1. Merge #522 (draft → ready by the owner). `deploy.yml`: `migrate` with nothing new; `api` rolls (config field, flag
   re-read in the write transaction); `ingest`, `scoring`, `notify` roll with the same image; the `site` job builds
   without 2026-12-31. Under 2026-12-17 every diary and water write stays `403` and `purposes.*.write` is
   `not_supported` or `off`.
2. Preconditions 1–4.
3. The owner's switch PR (version, both pages `published`, version list, compose). Before its merge: pause grants
   (runbook step 2), the smoke account's consent Forward to 2026-12-31 (runbook step 3).
4. After its `deploy.yml` run is green in `deploy` and `site`: compare the site (`check-hosting.mjs --policy-only
   --policy-version 2026-12-31`), `GET /v1/config` (`privacy_policy_version`, `purposes`) for A and the control account
   B, and `PRIVACY_POLICY_VERSION` on every `api` and `ingest` revision with traffic. Reopen grants only when all match;
   otherwise stay paused and correct per the runbook.
5. The pilot account consents itself in the app (nobody sets, back-dates or works around a grant). Then the write test
   again: a meal, 250 ml of water, a lost-answer repeat (200), a changed payload (409), B sees nothing of A.

## Rollback
- #522: revert; nothing to undo in data.
- The switch: pause grants, a config PR back to 2026-12-17, the runbook's rollback steps. 2026-12-31 grants then stop
  admitting writes (fail closed); nothing is deleted.
