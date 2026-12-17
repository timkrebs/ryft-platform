# Journal saves need the consent in force (#435, D442 follow-up): review

code-reviewer and security-privacy-reviewer read `32639349` on 17 December 2026. Neither found a blocker.

| # | Severity | Finding | Outcome |
| --- | --- | --- | --- |
| 1 | should fix | D442 still said the journal routes have no consent gate | fixed: D442 has a "Journal saves" entry |
| 2 | should fix | `POST`/`PATCH /v1/behaviors` store erased health data (custom names, tracked behaviors) without a gate or lock | open item for the owner, named in D442; a contract change of its own |
| 3 | should fix | An unexpected store error on the save went to `httpx.Fail` with the Postgres error, which can quote an answer's value | fixed: `putJournal` logs a generic cause, as `recoveryFail` does |
| 4 | nit | `recoveryGrant` is nil both when consent is off and when the user has none; the recheck relies on the gate | accepted: the route is only mounted behind `writeConsent`, as the Train and recovery writes are |
| 5 | nit | A save waits for the apply lock behind a running erasure, with no lock timeout | accepted, as the check-ins; named in D442 |
| 6 | nit | The `off` subtest did not check the row was stored | fixed |
| 7 | nit | `PutJournalDay` (nil grant) stays exported; only tests call it | accepted: the same shape as `SaveSession`/`SaveSessionUnder` |
| 8 | nit | The access line logs the day of the path | there before; a date is not a health value |
