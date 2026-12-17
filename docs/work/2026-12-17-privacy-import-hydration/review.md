# Review, 2026-12-17

App evidence is at app commit `8e10a9fe`.

## security-privacy-reviewer: the text against the code

| # | Severity | Finding | Evidence | Outcome |
| --- | --- | --- | --- | --- |
| 1 | blocker | §9: the app's export holds only a summary of each session, no sets, exercises, body weight, plans or custom exercises | `DataExport.swift:19,180`, `Models.swift:3235` | fixed |
| 2 | blocker | §8: deleting a custom exercise only archives it | `backend/cmd/api/train.go:145`, `API.md` | fixed |
| 3 | should fix | §8: erasure on request after a withdrawal does not name drinks and stickers | §5, §8 | fixed, with a question on imported training |
| 4 | should fix | §8: after a withdrawal the app can still use the weight for the guide value offline | `HydrationStore.swift:355-360` | fixed |
| 5 | should fix | §5: Art. 6(1)(b) stated as fact for the import | `API.md` calls the sessions Art. 9 data | fixed: the article moved into the question |
| 6 | should fix | §3: turning writing off does not stop reading other apps' water | `HealthKitHydrationSync.swift:47,166` | fixed |
| 7 | should fix | §8: "clears its contents at once" is true of the servers; the iPhone keeps a deleted sticker's settings | `HydrationStore.swift:494` | fixed |
| 8 | should fix | §3 logs: Google's entries for blocked and failed requests keep the address | `infra/gcp/logging.tf:42-72` | fixed |
| 9 | nit | §8: the sync row also holds the time of the last save | `0104_hydration.sql:12` | fixed |
| 10 | nit | §3 logs: EN and DE differ on the days an import logs | `train_import.go:572` | fixed |

**Re-check at `5167fd99`.** All ten are resolved and no blocker is open. Two wording nits came up and were fixed after
it: an import not yet sent is in the export in full (§9, DE), and "what became of them" refers to the plans and
workouts (§3 logs, EN). It also found no erasure runbook: gap 9 in `api-check.md`.

## security-privacy-reviewer: the text after the owner's answers, at `141b888b`

| # | Severity | Finding | Outcome |
| --- | --- | --- | --- |
| 1 | blocker | §7 says no drink times are sent, but every event carries the time of the action | fixed |
| 2 | blocker | §9 still has the `[OWNER: …]` marker | fixed: the owner answered on 17 Dec that the app's export carries them, and the marker is gone |
| 3 | blocker | §8's erasure is not in the code | the erasure PR, before the text is in force |
| 4 | should fix | §5 gives no purpose for drinks | fixed |
| 5 | should fix | §3: after a sign-out the app may not find its Apple Health entries | fixed; the app change must confirm it |
| 6 | should fix | §3 drops the 2026-12-17 text's notes and links of earlier imports | fixed |
| 7 | nit | §6: a sampled trace can hold a tag ID; §3: version numbers are stored with a drink | fixed |

**For the lawyer.** Do the analytics events about drinks need Art. 9 consent next to Art. 6(1)(a)? Imported training
rests on Art. 9 consent and training logged in RYFT on the contract, though both can hold a body weight. After a
withdrawal, imports and drinks stay until the user asks (Art. 17(1)(b)), and the app still reads other apps' water and
can use the weight on the phone. How long may we keep the proof of an erasure (dates and account identifier)? §8 names
no period yet.

**After the erasure PR (#432).** §8 now lists what its `DELETE /v1/admin/users/{id}/health-data` erases and what stays.
If that list changes there, §8 changes here.

**Not checked.** The app's code: whether "the app's last 20 requests" in a problem report can contain a tag ID.

## code-reviewer: the diff and the API check

| # | Severity | Finding | Evidence | Outcome |
| --- | --- | --- | --- | --- |
| 1 | should fix | Gap 4 misses two app lists: crash reports, and sex and weight | `CrashReporting.swift:30`, `ConsentState.swift:163` | fixed |
| 2 | should fix | The owner's commands: the undo can fail, and a trailing comment in zsh sends the admin key to another host | `OPERATIONS.md:24` | fixed |
| 3 | nit | `make smoke` allow-lists a hydration account only; the import stops before that | `scripts/check_api.py` | fixed |
| 4 | nit | Nothing asserts that the English draft is noindex, unlinked and not in the sitemap | `web/tests/output.test.ts:422` | fixed |

## The publishing PR (#431), both reviewers at `d1b5d32d`

| # | Severity | Finding | Outcome |
| --- | --- | --- | --- |
| 1 | should fix | Nothing in CI stops a merge before 22 December | the runbook and the premerge block say it; a CI check is not built |
| 2 | should fix | In production `beta_flags.py` cannot read the deployed version (`401`), so only the owner's argument, the page and the date decide | the same as for the check-in and documented; the API refuses both features without the consent, so the cost is a visible feature that answers `403` |
| 3 | should fix | Step 4 reused a check that cannot match `2026-12-22` | fixed: `check-hosting.mjs --policy-only` |
| 4 | should fix | No warning about a service rollback after grants reopen | fixed |
| 5 | should fix | The RYFT Age rollback SQL lacked `2026-12-17` and `2026-12-22`: run as written it would delete those accounts' weekly values and heart-zone minutes | fixed |
| 6 | should fix | A merge after 22 December would publish a wrong "In force since" | fixed in the runbook |
| 7 | should fix | `/support` (English) contradicted §8 on deletion and withdrawal | fixed |
| 8 | nit | The runbook said the import is on for everyone and told the owner to allow-list hydration | fixed |
| 9 | nit | The flag script assumes that later versions keep naming both features | left: the server's lists decide |

## security-privacy-reviewer: the approved erasure sentences (#430 at `3d516ea3`, #431 at `b7581fe6`)

Every approved sentence is in both languages word for word, and no other sentence of the privacy text changed.

| # | Severity | Finding | Outcome |
| --- | --- | --- | --- |
| 1 | blocker for the merge | #432 is not in this branch: without its deploy first, a withdrawal starts no erasure | already a step before the merge, in the runbook and the premerge block |
| 2 | should fix | The FAQ did not say which consent starts the erasure | fixed: it opens with §8's approved words |
| 3 | should fix | §4d still says that RYFT keeps an earlier athlete status "until the period ends or you remove the status" („bis der Zeitraum endet oder du den Status entfernst“); a withdrawal erases it too | open: needs the owner's approval |
| 4 | nit | §8 keeps the heart-zone minutes "like the day scores, until you delete your account" („wie die Tageswerte bis zur Kontolöschung“); the next words do say that a withdrawal deletes them at once | open: needs the owner's approval |
| 5 | nit | EN §8: "; backups follow within 7 days, as above" now follows the sentence about writing to support, not the one about the erasure | open: approved as it stands |
| 6 | nit | DE change note: „löscht RYFT deine Gesundheitsdaten jetzt“ can read as "right now" instead of "from this version on" | open: the owner reads this sentence anyway |
| 7 | should fix in #432 | The first try may take 40 s, each retry 25 s: an account too large for that is never finished by itself, and "within one month at the latest" then rests on the operator acting on the 24-hour alert | open: #432 stays as it is until the owner answers |
