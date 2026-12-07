# CB12 — a conditional goal-profile write (D381, migration 0102)

App requests CB9 (P3, partial write) and CB12 (P2, conditional write) from the app's `docs/API_REQUESTS.md`:
the setup reads `GET /v1/users/goal-profile`, edits goal/height, and sends the whole profile back with
`PUT`. A write or an opt-out from another device in between is lost (or reversed). CB12 asks for a version,
`If-Match` for an update, `If-None-Match: *` for a create, `412` on a failed condition. Screens:
`coach/setup-1-goal`, `coach/setup-2-body`, Nutrition settings → Training goal.

Owner: platform-lead decides the contract; Codex implements (docs + code + tests) in this worktree;
platform-lead reviews, runs the checks, commits, opens the PR. No deploy, no migration apply, no merge.

## The contract (decided; implement exactly this)

1. **`GoalProfile.version`** (string, opaque, always present on a profile the server returns; the app must
   not parse it). A fresh random UUID (Postgres `gen_random_uuid()`) on **every applied `PUT`**, create or
   update, also when the body is identical. Calibration updates to the row (`coaching_eval.go`) do not
   change the `GoalProfile` and do **not** change the version.
   **Removal:** `DELETE /v1/users/goal-profile` deletes the row, so a removed profile has **no version**
   (the `GET` answers JSON `null`, no `ETag`). Versions are random and never reused, so an `If-Match`
   taken before the removal can never match a profile created after it: a stale update gets `412` with
   `current: null` and cannot resurrect the profile. Only `If-None-Match: *` (or no header, today's
   behaviour) creates.
2. **`GET /v1/users/goal-profile`**: body `GoalProfile` with `version`, or JSON `null` as today; with a
   profile the response carries `ETag: "<version>"` (a strong, quoted entity tag).
3. **`PUT /v1/users/goal-profile`** accepts one of:
   - `If-Match: "<version>"` — apply only if a profile exists and its version is one of the listed tags.
     Accept the tag quoted (`"v"`) or bare (`v`), and a comma-separated list. `If-Match: *` = apply only if a
     profile exists. A weak tag (`W/"v"`) never matches.
   - `If-None-Match: *` — apply only if no profile exists (create-if-absent). Any other `If-None-Match`
     value is `400` (plain error, no code).
   - Both headers in one request: `400` (plain error, no code).
   - **No header: today's behaviour** (unconditional replace / create), so old builds keep working.
   - A `version` key in the request body is accepted and **ignored** (the app may echo the GET body); it is
     never a precondition and never stored in `settings`.
   - The `200` response is the stored `GoalProfile` with the new `version` and `ETag: "<new version>"`.
     A create is still `200` (not `201`), as today.
   - Order: a body that fails decoding is `400` and fails validation (`periodization.ValidProfile`) is `422`
     whatever the headers (as today); otherwise, inside the transaction, the precondition is evaluated first
     (→ `412`), then the age rule (→ `422`, unchanged).
4. **`DELETE /v1/users/goal-profile`** (opt-out; stays ungated as today): accepts `If-Match` with the same
   rules (delete only if the current version matches; absent profile with `If-Match` → `412`, `current: null`).
   `If-None-Match` on `DELETE` → `400`. No header: today's behaviour, `204` also when nothing was there.
5. **`412 Precondition Failed`**, body (a new model type, e.g. `model.GoalProfilePreconditionFailed`):
   ```json
   {"error":"the goal profile changed since it was read","code":"precondition_failed","request_id":"…","current":{…GoalProfile with version…}}
   ```
   `current` is always present: the current `GoalProfile` or `null`. With a current profile the `412` also
   carries `ETag: "<current version>"`. `precondition_failed` is a new `code` in the closed enum of API.md →
   Errors (both tables / the mirror's `APIErrorCode` and the code constant `model.CodePreconditionFailed`,
   whatever the doc checks require). The app's move: show what changed, ask, and send again with the
   `current.version` (or with `If-None-Match: *` when `current` is `null`).
6. **No race:** the compare-and-set runs inside the transaction the write already uses:
   `SELECT version … FOR UPDATE` on the row; for a create (`If-None-Match: *`) the `INSERT … ON CONFLICT
   (user_id) DO NOTHING` and 0 rows affected → `412` with the row that won (read it in the same tx). Never a
   read in one transaction and a write in another.
7. **CB9's question (answer in D381 and the API section):** `GET` and `PUT /v1/users/goal-profile` are **not**
   open without Nutrition access: they sit behind the Nutrition pilot flag (`404` without it) and the N2R
   consent gate (`403 consent_required`); `DELETE` is open to every signed-in account (no flag, no consent),
   because deleting one's own data needs neither. CB9's `PATCH` of named fields is **not** added: the
   preconditions close the lost update for the read-modify-write the app already does, and one write shape
   is simpler to keep correct (CB12 supersedes CB9's suggestion).

## Files

- `backend/internal/db/migrations/0102_goal_profile_version.sql`: `ALTER TABLE nutrition.user_goal_profiles
  ADD COLUMN version uuid NOT NULL DEFAULT gen_random_uuid();` (backfills existing rows), with a header
  comment (D381). Check grants: the api role must read and write it (look at how the role gets access to
  this table in earlier migrations; `ryft_notify` has column grants and does not need it).
- `backend/internal/model/coaching.go`: `Version` on `GoalProfile` (`json:"version"` in responses); keep it
  out of the stored `settings` JSON; the 412 body type.
- `backend/internal/model/testdata/schemas/*.json`: regenerate/update the snapshot the way the repo does
  (see `schema_snapshot_test.go`).
- `backend/internal/store/coaching.go`: `CoachingGoal` returns the version; `PutCoachingGoal` and
  `DeleteCoachingGoal` take a precondition (a small type: none / if-match list or any / if-none-match any) and
  return a sentinel error (e.g. `store.ErrGoalProfileChanged`) together with the current profile (or nil) on
  a failed condition. `readCoachingProfile` reads the version.
- `backend/cmd/api/coaching.go`: parse the headers (400 cases), set `ETag`, map the sentinel to the 412 body.
  `nutritionBody` is generic; write the PUT handler explicitly rather than bending the generic helper.
- Tests (handler tests in `backend/cmd/api/coaching_test.go`; store integration tests in
  `backend/internal/store/coaching_test.go` following that file's Postgres harness, which skips without
  `RYFT_TEST_POSTGRES_URL`): **match, mismatch, create when absent, create when present, update after removal
  (stale `If-Match` → 412 `current: null`), no header (old behaviour)**, plus: GET sets ETag and `version`;
  PUT with a `version` in the body is accepted and ignored; both headers → 400; `If-None-Match: <tag>` → 400;
  DELETE with matching / mismatching / absent `If-Match`; the 422 age rule unchanged; `version` changes on
  every applied PUT and not on a 412; `settings` JSON in the table has no `version` key; the concurrent create
  (two `If-None-Match: *` creates: one 200, one 412) if the harness allows goroutines against Postgres.
- `docs/API.md`: in **Training-to-Nutrition coaching**: the table rows for GET/PUT/DELETE, a short
  "Conditional writes (D381)" paragraph with the header rules, a JSON example of the `GoalProfile` with
  `version` and of the 412 body (use the `<!-- type: model.… -->` markers so the doc checks decode them), the
  CB9 answer; the new error code row in **Errors**; a **Changelog** row dated 2026-12-07 (additive; old
  builds: no header = unchanged; new field `version` ignored by old decoders; the app: send `If-Match` with the
  last `version`, `If-None-Match: *` when the GET was `null`, handle `412` by reloading `current`). Swift
  mirror: add `precondition_failed` to `APIErrorCode` if the mirror has it; there is no Swift `GoalProfile` in
  the mirror today — don't add one.
- `docs/DECISIONS.md`: append **D381** (format of D380): the decision, the removal-versioning argument, why
  random UUIDs and not a counter (no reuse after delete + re-create, ABA), why no PATCH, the CB9 access answer,
  the evaluation order.

## Not to touch
`web/`, `infra/`, `deploy/`, other routes, applied migrations, `internal/scoring`.

## Checks (platform-lead runs them; Codex runs what it can)
`cd backend && gofmt -l . && go vet ./... && go test ./cmd/api/ ./internal/store/ ./internal/model/ ./internal/httpx/ ./internal/gate/`,
`make check-api-doc`, `make lint` (golangci-lint if present, pkgmap, session-state, decision refs).

## Rollout and rollback
Merge → `deploy.yml` migrate job applies 0102 (additive column with default; a table rewrite on a small
table), then the api rolls. Old builds send no header: unchanged. Rollback: revert the PR; the column can stay
(nothing else reads it).
