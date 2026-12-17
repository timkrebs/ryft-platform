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
