# D468 step 3 reviews

## PR A, code-reviewer, 26 Dec (garmin/apply-step3 @ 5e6b0988)

Blocker
1. Three DB tests fail as written: `UPDATE connections SET status='revoked'` alone breaks
   `connections_revoked_cleared` (direct_rank_test.go, garmin_apply_db_test.go); `concat_ws` renders booleans as
   `t`/`f` (garmin-replay main_test.go). → **fix.**

Should-fix
2. Two finals (or two HRV copies) of one night are ordered by apply time, not arrival: an old held copy drained
   after a newer applied one replaces it. → **fix**: stale when the overlapping stored record's inbox row arrived later.
3. A row the database refuses (SQLSTATE 22/23) ends every drain: no row behind it applies for 14 days; kept rows
   restart at the head each tick. → **fix** 22/23 (skip, log, go on); screen `stale` → held row dropped stale.
   Kept-row starvation past 100 rows: accepted (owner-only preview, few rows), logged.
4. Sleep rank and change time share `version`: an id first stored with a change time and resent without one is
   stale for good. → **fix**: sleep version = rank<<40 | changeTime (0 when absent), mixed test.
5. Replay deadline has no margin (republish then expire in one tick). → **fix**: doc deadline 30 Dec 06:00 UTC,
   `-check` prints the hours left and refuses under 2 h.
6. Rows held before the deploy carry version 0: a provisional copy (version 1) replaces a held final. → **accepted,
   documented**: switch on soon after the deploy (the drain applies held finals within a tick); the store rank then
   protects the applied final.

Re-verify: fixed in 01c8bfaa (tests named in the commit); DB tests' first run is CI on #488.

Nits (code-reviewer)
7. `replaceOverlap` deletes only the new record's sample types; comment says whole records. → fix the comment.
8. (see below)

## PR A, security-privacy-reviewer, 26 Dec (#488 @ 01c8bfaa)

No blocker. Consent, link, permission at write time, replay scope, output, logs, retention, confidential content:
verified sound.

Should-fix
S1. `lockInboxIn` does not check the account block at write time; the drain lists, then applies row by row. →
    **fix**: blocked → row unchanged in either state, no data, no event.
S2. `-effect` pulls one account's held payloads and sleep onto the operator's machine with no record. →
    **accepted, documented**: owner's own account only (D459 preview), `sslmode=verify-full`, counts only printed
    (precedent: `cmd/garmin-shapes`).

Nits
S3. `-apply` clears `processed_at`: doc must say precisely why no window grows (refuses under 2 h of receipt + 7 d). → fix.
S4. A blocked account's replayed rows wait pending. → **fix**: `-check`/`-apply` refuse a blocked account.
S5. Pause read once per tick. → **fix**: re-read per page.

Privacy text: 2026-12-08 §4 names sleep and overnight HRV used for recovery, sleep and readiness; 2026-12-17 (in
force) does not name Garmin; the apply runs only under the D459 preview (owner's account). Before any other
account's data is applied, a published text must name direct connections and their scoring use (owner/head architect).

Re-verify: S1, S3–S5 fixed in 3d8fbb89. CI on 01c8bfaa: two DB tests asserted the wrong thing (class `code`,
test side); fixed in 3d8fbb89.

## PR A, sre, 26 Dec (#488 @ 3d8fbb89)

No blocker. Should-fix
R1. The drain can wait the whole tick on an apply lock and starve the outbox sweep. → **fix**: own deadline
    (15 s), `SET LOCAL lock_timeout` in ApplyHeld; a busy row stays held.
R2. A drain error every tick pages TickMissing (policy 3) with no runbook line; kept/refused held rows invisible
    (no /metrics on Cloud Run). → **fix**: OBSERVABILITY runbook line (set off); held rows in the 06:00 notice.
R3. Image rollback drops later sleep updates (old image's version < rank<<40). → **fix (doc)**: rollback = switch
    off, never revert the image.
R4. Version-0 held rows between deploy and switch-on. → **fix**: `-check` prints the held rows from before the
    deploy; the on-PR within minutes of the green deploy.
R5. Runbook: no log command, exit 2 undocumented. → **fix**; nit: exit 3 for a database failure.

## code-reviewer nit 8
8. `-effect` counts days of records that would be stale; a later provisional overwrites an earlier final in
   `nights[d]`. → document as an upper bound.
