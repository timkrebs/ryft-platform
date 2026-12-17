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

## code-reviewer: the diff and the API check

| # | Severity | Finding | Evidence | Outcome |
| --- | --- | --- | --- | --- |
| 1 | should fix | Gap 4 misses two app lists: crash reports, and sex and weight | `CrashReporting.swift:30`, `ConsentState.swift:163` | fixed |
| 2 | should fix | The owner's commands: the undo can fail, and a trailing comment in zsh sends the admin key to another host | `OPERATIONS.md:24` | fixed |
| 3 | nit | `make smoke` allow-lists a hydration account only; the import stops before that | `scripts/check_api.py` | fixed |
| 4 | nit | Nothing asserts that the English draft is noindex, unlinked and not in the sitemap | `web/tests/output.test.ts:422` | fixed |
