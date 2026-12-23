# Review: journal and behavior writes need consent; both sync paths share one limit (D464)

Commit 7f1aa125 on `origin/main` c7d795fd. Reviewers read only; findings as they came back, then what was done.

## code-reviewer

| # | Class | Finding | Done |
| --- | --- | --- | --- |
| 1 | blocker | `TestJournalAndBehaviorWritesWithoutAnyConsent` compared raw bodies with `bytes.Equal`; every error body has its own `request_id`, so it always fails in CI | Fixed: compares status, `code` and `error` (re-verified by code-reviewer) |
| 2 | nit | `store/locks.go` registry of 7419005 doesn't name the three new writers | Fixed |
| 3 | nit | "Read back under the same lock" is wrong with a nil grant (no advisory lock) | Fixed: "in the same transaction" |
| 4 | nit | `saveCustomBehaviorTx`'s inner `func() error {…}()` wrapper is unneeded | Kept: the code is #437's, reviewed there; no behaviour change |
| 5 | nit | `origin/main` moved to `ac5f7976` (#476) | Rebased |

Checked sound: no dependency on #432; modes (`off` takes no lock); lock order; `SaveCustomBehaviorUnder`'s answers; 500 logs; the tests fail without the change; the direct INSERT matches migration 0016; API.md additive.

## security-privacy-reviewer

No blockers.

| # | Class | Finding | Done |
| --- | --- | --- | --- |
| 1 | should-fix | Rebase so the diff doesn't seem to revert #476 | Rebased |
| 2 | should-fix (report only) | `PATCH /v1/me` stores max HR, the sleep need and birth year without `writeConsent`; `POST /v1/feedback` and `POST /v1/recompute` borderline | Not in this PR (the brief allows no other route); reported to the head architect. `erase_health.go` on #432 already names the profile PATCH as the user's own write, not stopped |
| 3 | nit | `putJournal`'s behaviors read and `writeJournalDay` log the raw store error | Fixed in `putJournal` (`behaviorsFail`); `writeJournalDay` also serves the GET, which this PR doesn't touch: left |
| 4 | nit | An escaped `/v1/wearables/healthkit%2Fsync` is the sync class but 404s | No action: stricter, not a bypass |

Checked sound: gate before the body; never-consented, withdrawn and older-version all 403; absent `CONSENT_ENFORCE` is on; a withdrawal in flight stores nothing; a later grant doesn't replay; reads and DELETE open; exact path and method match for the limit; `smokeAllow` unchanged; no privacy-policy or DPA change.
