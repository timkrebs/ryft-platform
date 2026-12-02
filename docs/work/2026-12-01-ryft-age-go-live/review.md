# Review of PR #294 (2026-12-01)

## code-reviewer: no blockers
- S1 OPERATIONS.md RYFT Age rollback cleanup SQL hard-codes `ARRAY[]::text[]` ("empty before January"): after this
  merge it would erase every account's weeks and keys. → fixed: `ARRAY['2026-12-01']`, wording.
- S2 plan.md "Rollback: revert the PR" conflicts with OPERATIONS.md ("A policy PR cannot be reverted as a whole";
  the list is append-only, a revert empties both gate lists). → fixed: roll back traffic, Back, fix forward.
- S3 athlete status "the January version will" (API.md, account.go comment) while D337 does not name it. → fixed.
- Nits: SCORING.md's "no bulk runner" and "empty until January"; STATUS "January privacy version" open item; smoke
  comments say January; the app's 90-day rescore misses one day of the 91-day window. → fixed in docs; smoke
  comments left (comments only).
- Sound: same file set as 3fd6660; deploy smoke never needs `/v1/age` with the flag at 0 %; the job recipe starts.

## security-privacy-reviewer: no blockers
- S1 §2/§3 "kept from your consent on": the rescore also writes the keys onto stored days up to 400 days back. → fixed.
- S2 §8 "deleted at once when you change … weight": only a profile change (`PATCH /v1/me`) erases; a new Apple Health
  weight rewrites the week on the next read. → fixed.
- S3 sleep regularity uses the check-in's bed and wake times, not only time in bed. → fixed.
- Nits: the fingerprint "nothing can be read back" too strong (plain SHA-256) → "cannot practically be turned back";
  the exception sentence names heart-rate minutes outside sleep too → fixed; rescore.go comment (kubectl) → fixed.
- `CONNECT_MIN_POLICY_VERSION` move is per D259, no effect today. No new processor, no DPA change.
