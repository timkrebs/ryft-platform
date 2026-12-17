# Review — behaviors writes need the health-data consent (commit 84c46642)

App check (app `main` d8620e79, read-only): `PATCH`/`POST /v1/behaviors` are one-attempt settings writes
(`Ryft/Features/Journal/JournalStore.swift:72-119` through `SettingsWrite.answer`, no outbox). A `403` is
`SettingsWriteFailure.refused` (`Ryft/Features/Profile/SettingsWriteFailure.swift:31`: no retry, `rereads` false), the
switch goes back with "RYFT couldn't save this change, so it's back as it was." and `APIClient` reports the
`consent_required` gate app-wide (`Ryft/Networking/APIClient.swift:752-756` → `APIStatus.observe`), as for the journal
and Train writes. The Direction screens use `JournalSheetModel.message(for:)` (`DirectionLiveJournal.swift:300`), which
shows the `403 consent_required` text. Class 5 holds: nothing queued, nothing retried.

| # | From | Severity | Finding | Outcome |
| --- | --- | --- | --- | --- |
| 1 | code-reviewer | should-fix | API.md route section said "then send again"; the app makes no automatic resend | fixed: the user makes the change again after the consent step |
| 2 | code-reviewer | nit | `SaveCustomBehaviorUnder` read the saved row after commit, outside the lock: an erasure in between gave a 500 | fixed: read inside the transaction |
| 3 | code-reviewer | nit | first half of the in-flight test can't tell gate from recheck; the stale-user half proves it | accepted, same as #435 |
| 4 | code-reviewer | nit | D338 still lists journal/behaviors as follow-ups | not changed: history; D442 records the follow-up |
| 5 | code-reviewer | nit | `behaviorsFail` is the fifth copy of the fail helper | not changed: out of scope |
| 6 | security-privacy | nit | `h.behaviors` (also the PATCH's answer) logs the raw store error on 500 | fixed: `behaviorsFail` |
| 7 | security-privacy | nit | DELETE's 500 logs the raw error; no name in it | not changed |

Security/privacy: no blockers; the erasure deletes `user_behaviors` and custom `behaviors` (archived too); DELETE only
archives an existing row and stays open; no new processor or data flow.
