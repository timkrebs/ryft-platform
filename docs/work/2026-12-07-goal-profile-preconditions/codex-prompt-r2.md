# Codex task · PR #333 (D381) · review round 2 fix — the last round

You are in the worktree of PR #333 (branch `api/goal-profile-preconditions`, head `a7284479`). Read `CLAUDE.md`
first and follow it. Read `docs/DECISIONS.md` (D381) and the `goal-profile` section of `docs/API.md`.

Hard rules:
- Never write AI attribution text anywhere: no "Generated with", no "Co-Authored-By", no mention of Claude,
  Codex, OpenAI or Anthropic in code, comments, docs or messages.
- Do not commit, push, or run `git stash`. Leave the changes in the working tree; the lead commits.
- No new migration, no schema change, no change to `docs/API.md` shapes (additive prose in the existing D381
  text is fine if the behaviour description needs it). Do not touch `.github/`.
- Go stdlib only, no new dependency.

## The finding (Codex r2, verbatim)

Findings:
- [medium] A goal-profile 412 can disclose settings after consent withdrawal (backend/cmd/api/coaching.go:155-170)
  The DELETE conflict check reloads feature flags but takes consent from the user snapshot captured at authentication. A stale conditional DELETE can wait on the profile row lock while another device successfully withdraws consent. Once the lock clears, the request can return `current` with body-fat and heart-rate settings and the ETag even though a fresh GET returns 403. Conditional PUT also returns conflict data based on its earlier gate checks.
  Recommendation: Recheck the live Nutrition flag and consent after the compare-and-set completes and before including `current` or `ETag` in either 412 response. Redact the response if either gate fails or the recheck errors. Preserve DELETE access for erasure.

Next steps:
- Add a regression test that blocks a stale conditional DELETE on the profile row lock, commits consent withdrawal, then releases the lock and verifies that the 412 omits both `current` and `ETag`.

## What to do

1. In `backend/cmd/api/coaching.go`, `canReadCoachingGoal` / `coachingGoalAnswer`: on `store.ErrGoalProfileChanged`,
   for **both PUT and DELETE**, after the store call has returned (i.e. after the compare-and-set), recheck
   **live**: reload the feature flags (as now) **and reload the user's consent from the database** (find the
   existing store method that loads a user / its consent by ID; do not use `userOf(r)`'s snapshot for the
   consent decision). Evaluate `nutritionPilotEnabled` and `gate.ConsentAllows(h.n2rConsentPolicy(fresh), fresh)`.
   If either fails or any reload errors, redact: no `current` in the body and no `ETag` header (the coded
   412 body with error, code and request_id stays). Only when both pass include `current` and the `ETag`.
   Successful writes (200/204) keep their current behaviour; DELETE stays available for erasure without the
   gates (do not add gates to the DELETE itself).
2. Keep the existing tests passing (`TestGoalProfileConditionalRequests`,
   `TestGoalProfileDeleteRedactsConflictWithoutReadAccess`, the store tests). If a PUT 412 under withdrawn
   consent / removed flag is reachable, extend the existing redaction test to cover PUT too where it fits.
3. Regression test in `backend/cmd/api/coaching_test.go` (Postgres-backed, using `newNutritionRig` like its
   neighbours), named `TestGoalProfileStaleDeleteRedactsAfterConcurrentConsentWithdrawal`:
   - flag on and consent given for the user; PUT twice so there is a stale and a current ETag;
   - open a transaction on `rig.pool` and lock the profile row (`SELECT ... FROM nutrition.user_goal_profiles
     WHERE user_id=$1 FOR UPDATE`);
   - start a DELETE with `If-Match: <stale>` in a goroutine through `rig.srv`;
   - wait deterministically until that DELETE is blocked on the lock (poll `pg_stat_activity` /
     `pg_locks` for a waiting backend with a bounded deadline; no bare sleeps as the only synchronisation);
   - withdraw consent and make sure it is committed (via `DELETE /v1/me/consent` if it does not itself need
     the locked row; otherwise via the store or SQL that the consent withdrawal path uses — check which and
     say which you used);
   - commit/rollback the locking transaction, collect the DELETE response, and assert: 412, coded body,
     **no `current`**, **no `ETag` header**, and the profile still exists with the current version.
   The test must fail against the current code at `a7284479` (it returns `current` and the ETag) and pass
   with the fix.
4. Add a short sentence to D381 in `docs/DECISIONS.md` (r2: the 412 recheck reads flag and consent live after
   the compare-and-set) and, if `docs/API.md` describes when `current` is omitted, make it say "the flag and
   consent as they are once the write has been decided".

## Verify and report

Run from `backend/`: `gofmt -l ./cmd/api ./internal/store`, `go vet ./...`, `go build ./...`,
`go test -count=1 ./internal/model/...` (API doc checks), and `go test -count=1 ./cmd/api/ ./internal/store/`.
The Postgres-backed tests need `RYFT_TEST_POSTGRES_URL`; if it is not set they skip — say so, do not try to
start a database. Report: files changed, the store method used for the live consent reload, how the test
synchronises on the lock, and the test commands' output.
