## D478 — Meals and water writable manually in the internal beta: two gates, a draft text, a status per account (2026-12-30, proposed)

**What.** Brief P0 of the head architect (2026-12-30; section 2 of the app's pilot handoff of 2026-12-29). A meal and a
drink can each be saved by hand, independently, without Plus or AI, once a privacy version naming the purpose is in
force and the account consented to it. Plan, review and the impact note are in `docs/work/2026-12-30-p0-meals-water/`.
No migration.

1. **Two gates, each in four parts.** Food diary (`POST/PATCH /v1/nutrition/meals`, custom foods, favourites, goals,
   submissions) and water (`POST/PATCH /v1/hydration/logs`, tag put and restore) are gated apart: the flag
   (`flags.FoodDiaryOn`: `nutrition.enabled` or `nutrition.diary_enabled`; `flags.HydrationOn`: `hydration.enabled`),
   the policy in force naming the purpose, the account's current grant naming it, and the consent mode. One predicate
   per purpose (`diaryWriteState`, `hydrationWriteState`) decides both the write and the reported state.
2. **Re-checked in the write transaction.** After the grant check under `lockApply` (unchanged), the store reads the
   purpose's flag rows `FOR SHARE` (`requireDiaryFlags`, `requireHydrationFlag`): a flag closed before commit stores
   nothing and answers `404`, as the route does with the flag off (review class 7). Meals keep Repeatable Read; a flag
   changed after the snapshot fails with 40001 and the retry then answers `404`. The photo-meal confirm gets the same
   re-check. Deletes, reads and exports never read it.
3. **`GET /v1/config` → `purposes`** (additive, per account): `read` and `write` ∈ `off` / `not_supported` /
   `consent_required` / `open`, so iOS can tell "read available", "consent missing" and "purpose not yet covered"
   apart before saving. The write-time answer stays authoritative.
4. **Privacy draft 2026-12-31** (an ID, not a date it takes effect, as in D440): the unpublished 2026-12-23 draft
   (#431's text) plus the manual food diary, ported from 2026-12-08 and narrowed (no photos, AI, recipes,
   recommendations, N2R, CGM, coaching, Plus). Not in force: `PRIVACY_POLICY_VERSION` stays 2026-12-17 and 2026-12-31
   is not in `privacy-versions.json` (`web/scripts/lib/policy.mjs` needs its last entry to be the version in force).
   Naming lists gain 2026-12-31 for the diary, hydration, the training import, profile body, athlete status, RYFT Age
   and sex in Strain; direct connections and Garmin stay off it on main (D455: Garmin's list lives on #462).
   Activity summaries recorded or entered in the app are covered by none of 2026-12-17, 2026-12-23 or 2026-12-31.
5. **A text in review is not built (follow-up 1, 2026-12-31).** On main every legal `draft` is exported at its
   permalink (noindex), so merging would have made 2026-12-31 reachable before the owner approves it. A third status,
   `review`, keeps the file in `web/content/legal/` (the naming-list page checks need it) and out of the build: no page,
   no permalink, nothing in `out/`. Only the owner moves it to `draft` or `published`. An unknown status still fails the
   build.
6. **A `404` stays bare (follow-up 1).** On a create it means only "purpose closed"; on a `PATCH` it can also mean the
   entry is gone. No new code: after a refusal the app reloads `GET /v1/config`, and `write: "off"` tells them apart.
   The owner's app branch `fix/fuel-purpose-drafts` keeps refused meals and water apart from totals and automatic
   sending; the server stores nothing on a refusal and answers a later explicit save with the same ID `201`, `200` or
   `409`.
7. **Not done here:** moving the version in force, any grant, flag, merge or deploy. A later grant never replays a
   refused write: the server stores nothing on refusal, and the app keeps refused drafts for the user to review.

**Why.** 2026-12-17 names neither purpose, so every diary and water write answers `403` today; the flag was read only
before the transaction; and the app could not explain a refusal before the save.

**Owner decisions open.** The text with counsel (seven OWNER notes); erasure after a withdrawal, promised by §8 and
not on main (#432, D442) — it must land before 2026-12-31 goes into force; whether 2026-12-31 follows or replaces
2026-12-23 (and so whether `garminConnectionPolicyVersions` gets 2026-12-31 on the chain's merge); custom foods and
goal history in the export; whether manual `POST /meals` should refuse the `photo_*` / `natural_language` input
labels; the switch date. Supersedes nothing.
