# Review: push texts DE/EN and the readiness invariant

## code-reviewer, round 1 (2026-12-21): ready, no blocker
Invariant independently confirmed. `UpsertDailyScore` (store.go:1508) is the only writer of both columns. The
ryft_age UPDATEs touch `details` only. `MergeUsers` rescores and doesn't copy. The check-in path only reads
(recovery.go:728). No migration after 0002 writes either column. The Postgres test is sound for CI: `persist` always
upserts, days are UTC, the with/without counters stop a vacuous pass, and ci.yml:222 sets `RYFT_TEST_POSTGRES_URL`.
The 24 texts are byte-equal between Catalog and both API.md tables (all 7 ’). Keys and arguments are unchanged.
No test lost an assertion.

Nits:
1. engine_calibrating_test.go, subtest "before its strain": it doesn't assert that a strain was stored. → fixed: it
   asserts `Strain != nil` after the HR samples.
2. messages.go doc comment: the notify test pins the wiring (body ← readiness, title ← recovery), not the stored
   invariant. → fixed: reworded.
3. For the owner (wording, not code): "Dein Tagesüberblick" is both MORNING_NO_NIGHT_TITLE and the start of
   MORNING_SCORE_BODY_BRIEF; DE `_STRAINED` doesn't carry the EN "save a little energy for later"; the app's
   Direction.xcstrings still says "Bereitschaft" (app side). → reported, not changed (texts are the owner's).
