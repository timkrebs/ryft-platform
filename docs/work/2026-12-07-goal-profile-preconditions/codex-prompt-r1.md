# Codex · PR #333 (CB12, D381) · fix round 1

You are working in the worktree of PR #333 (branch `api/goal-profile-preconditions`). Read `CLAUDE.md` first and
follow it. Then read `docs/work/2026-12-07-goal-profile-preconditions/plan.md`, D381 at the end of
`docs/DECISIONS.md`, the goal-profile section of `docs/API.md` ("Training-to-Nutrition coaching"), and the code:
`backend/cmd/api/coaching.go`, `backend/cmd/api/nutrition.go` (`nutritionAccess`, `n2rConsent`),
`backend/internal/gate/gate.go`, `backend/internal/store/coaching.go`, `backend/internal/store/coaching_eval.go`
(the calibration `UPDATE`), `backend/internal/db/migrations/0102_goal_profile_version.sql` and the existing tests
`backend/cmd/api/coaching_test.go`, `backend/internal/store/coaching_test.go`.

Rules:
- Never write AI attribution text anywhere (no "Generated with", no "Co-Authored-By", no mention of Codex, Claude or
  any AI tool) in code, comments, docs or anything else. Do not commit; the lead reviews and commits.
- One test per finding that **fails without its fix**. Say in your answer how you confirmed that (ran it against the
  unfixed code, or why it cannot fail otherwise).
- Do not touch files outside `backend/` and `docs/` except this folder. No new dependencies.
- Postgres-backed tests may not run locally; they run in CI. Write them anyway, in the style of the existing ones.
- Run `cd backend && gofmt -l . && go vet ./... && go test ./cmd/api/... ./internal/store/... ./internal/model/...`
  and report the result.

## The findings (verbatim)

Findings:
- [medium] Conditional DELETE bypasses goal-profile read gates (backend/cmd/api/coaching.go:100-107)
  With Nutrition access disabled or consent withdrawn, GET refuses an existing profile. The ungated DELETE handler passes a failed If-Match through the shared 412 response, which serializes the full profile and its ETag. A signed-in caller can recover their saved body-fat and heart-rate settings through the erasure route without deleting anything.
  Recommendation: Keep erasure available and apply the GET authorization checks before including current or its ETag in a DELETE conflict. Document the redacted 412 response and test it after both flag removal and consent withdrawal.
- [medium] API rollback breaks goal-profile version guarantees (backend/internal/db/migrations/0102_goal_profile_version.sql:1-4)
  Migration 0102 supplies a UUID on insert. The prior revision's upsert can replace settings while leaving the stored UUID unchanged. The documented rollback restores that revision after the new API can already have issued ETags. After a rollback write and redeploy, an earlier If-Match can therefore overwrite the changed profile. During rollback, the prior DELETE handler also ignores If-Match and can erase a newer enrollment and its coaching history.
  Recommendation: Rotate the UUID in a database trigger on settings writes, including identical replacements, while leaving calibration updates alone. Establish a rollback target that enforces conditional writes before clients start relying on them.

Next steps:
- Add integration coverage for a legacy upsert against migration 0102 and for a stale conditional DELETE across API rollback.

## What to do (the lead's decisions)

### 1. Redacted 412 on DELETE
- `DELETE /v1/users/goal-profile` stays reachable with the standard v1 gates only (no Nutrition flag, no N2R consent):
  unconditional and matching-conditional erasure work exactly as now.
- When the precondition fails, include `current` and the `ETag` **only if the GET gates would pass** for this
  request: the Nutrition pilot flag (`model.FlagNutrition`, as `nutritionGate` checks it) **and** the N2R consent
  check exactly as `n2rConsent` decides it (pilot grant, or the consent gate's mode/consented logic, warn counting as
  pass). Extract a side-effect-free predicate (no response written, no refusal metric, no gate header) and make
  `n2rConsent` / the flag check use the same logic so the two cannot drift. Read flags with the existing store call.
- Otherwise answer a **redacted 412**: same status and `code: precondition_failed`, `error`, `request_id`, **no
  `current` key at all** (absent, not `null`, because `null` already means "removed") and **no `ETag`**. Redact
  uniformly whether the profile exists or not, so the redacted answer does not reveal existence.
- Document it in `docs/API.md` (the goal-profile section: a JSON example of the redacted shape with its
  `<!-- type: ... -->` marker so the contract tests check it, the `412` rows/code-table text adjusted: "`current` is
  present when the account can read the goal profile"; app guidance: a 412 without `current` means "the profile
  cannot be read here; do not resend; offer opt-out again only unconditionally if the user insists" — keep it short),
  a line in the 2026-12-07 changelog row, the Swift mirror if `current` needs to be optional-absent there, and a
  sentence in D381. Add or adjust the model type and schema in `backend/internal/model` (+ `testdata/schemas`) so the
  doc-example tests stay green.
- Tests (handler level, in `coaching_test.go` style): a stale `If-Match` DELETE (a) after the Nutrition flag is
  removed for the user and (b) after N2R consent is withdrawn: `412`, `code` = `precondition_failed`, no `current`
  key in the raw JSON, no `ETag` header, and the profile still exists. Keep/confirm the existing test that a gated-in
  caller still gets `current` and the `ETag`.

### 2. Version rotates in the database
- 0102 is not applied anywhere (it exists only on this PR's branch), so change **0102 itself**; no new migration.
- Add a `BEFORE UPDATE OF settings ON nutrition.user_goal_profiles FOR EACH ROW` trigger whose function sets
  `NEW.version := gen_random_uuid()` on every update that lists `settings`, identical values included (no
  `IS DISTINCT FROM` check). The calibration `UPDATE` in `coaching_eval.go` (gme, tissue_density, sweat, last_calibrated)
  must leave the version unchanged. Pin the function's `search_path`, follow the existing function/trigger style in the
  migrations (e.g. 0049) and check that `ryft_api` (the upsert role) can fire it under the existing grants/RLS; note
  anything a role needs. The store's `version=excluded.version` may stay or go; the trigger is authoritative.
- Integration test (Postgres-backed, store package): run the **pre-#333 upsert SQL verbatim** (the old
  `INSERT ... ON CONFLICT(user_id) DO UPDATE SET settings=excluded.settings,goal=excluded.goal,switched_on=...` with no
  version column) twice with identical settings and assert the version changes each time; run the calibration
  `UPDATE` and assert it does not; and assert a stale `If-Match` from before the legacy write now fails with
  `ErrGoalProfileChanged` on both `PutCoachingGoal` and `DeleteCoachingGoal`.
- Rollback half, docs only (do not build anything more): in D381's **Rollback** bullet and in `docs/OPERATIONS.md`
  where API rollbacks/reverts are described (find the right runbook section; add one short paragraph): no client sends
  `If-Match`/`If-None-Match` yet (the app adopts CB12 later); the trigger keeps versions honest under any API revision;
  but a revision before #333 ignores `If-Match` on DELETE, so once the app relies on conditional writes the rollback
  target for the goal-profile API is #333's merge or later. The column, default and trigger stay on rollback.

## Return
A short list: files changed, per finding what you did and the test name(s), how you confirmed each test fails without
its fix, the command output summary. Nothing else.
