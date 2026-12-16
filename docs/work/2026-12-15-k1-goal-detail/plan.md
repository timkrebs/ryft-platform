# K1: `goal_detail` and `focus_metrics` on `/v1/me` (D436, migration 0113)

Beta launch package K1 (scope rows 1 and 3). Branch `me/goal-detail-focus`. Decision **D436**, migration **0113**
(numbers from the head architect; never take another).

## Problem
The Direction onboarding's Goal step offers five choices (Get fitter, Build strength, Prepare for an event, Sleep and
recover better, Stay healthy). `User.goal` stores five other values, so the app can map two. Today's "My Focus ·
Based on your goals" has no source.

## Shape (additive only, nothing renamed or removed, no model version change)
```json
{ "goal": "performance", "goal_detail": "event", "focus_metrics": ["hrv", "rhr", "sleep"] }
```
- `User.goal_detail` (string?, on every `User` answer: `GET /v1/me`, `PATCH /v1/me`). **Open** in responses
  (show an unknown value like `null`); **closed** in `PATCH`: `get_fitter`, `strength`, `event`, `sleep_recovery`,
  `health` or `null`. Anything else is `422` with the existing error shape, message `invalid goal_detail` (D436:
  refused, not stored as an open string).
- `User.focus_metrics` (`[string]`, always present, never `null`; `[]` = no claim). Ordered; entries **open**
  (today only `hrv`, `rhr`, `sleep`, `spo2`). The app shows the first one it knows under "Based on your goals"; with
  `[]` it shows HRV without that line.

## The one table (new package `backend/internal/goals`, pure functions, table test)
| goal_detail | goal (written with it) | focus_metrics |
|---|---|---|
| `get_fitter` | `endurance` | `["rhr", "hrv"]` |
| `strength` | `strength` | `["hrv", "sleep"]` |
| `event` | `performance` | `["hrv", "rhr", "sleep"]` |
| `sleep_recovery` | `health` | `["sleep", "hrv"]` |
| `health` | `health` | `["rhr", "hrv", "spo2"]` |
| `null` | — | `[]` |

The served detail for a goal without a compatible stored detail (old clients, rows from before 0113):
`endurance` → `get_fitter`, `strength` → `strength`, `performance` → `event`, `health` → `health`,
`body_composition` → `null`, `null` → `null`.

## Rules
1. **Write with `goal_detail`** (value): `goal_detail` = the value, `goal` = its mapped goal, in the same UPDATE.
   `goal_detail: null` clears both (`goal` = `null`).
2. **Both keys in one body**: `goal` must equal the mapped goal of `goal_detail` (both `null` is fine), else `422`
   `goal does not match goal_detail`. Nothing is written.
3. **Old client, `goal` only**: `goal` as sent; the stored `goal_detail` stays when it maps to the new goal (e.g.
   `sleep_recovery` survives `goal: "health"`), otherwise it is set to `NULL`. Decided inside the UPDATE against the
   row's current value (`CASE WHEN goal_detail = ANY($compatible::text[]) THEN goal_detail END`), so a concurrent
   newer PATCH is never torn (review class 2).
4. **Read**: served `goal_detail` = stored when it maps to the stored `goal`, else the served default of `goal`
   (table above); `focus_metrics` = the row of the served detail. Applied in `scanUser`, so every `User` answer has it.
   This also covers a rollback: an old revision that writes `goal` alone leaves a stale `goal_detail` that is never
   served.
5. **No pair constraint in the DB** (only the value CHECK): an old revision during the rollout or after a rollback
   would otherwise 500 on a `goal` PATCH for a row with a `goal_detail`.
6. **Consent**: like `goal`, `goal_detail` is not gated (D316 gates only `sex`/`weight_kg` values). A body that also
   sets `sex`/`weight_kg` without consent is refused whole, as today.
7. **Send only when the last `GET /v1/me` had the key `goal_detail`** (a server before D436 answers `400` to the
   unknown field).

## Migration 0113 (`0113_profile_goal_detail.sql`)
`SET LOCAL lock_timeout = '5s'`; `ALTER TABLE users ADD COLUMN IF NOT EXISTS goal_detail text CONSTRAINT
users_goal_detail_check CHECK (goal_detail IN ('get_fitter','strength','event','sleep_recovery','health'))`. No
backfill (rule 4 serves a default). Grants: the existing table grants cover it (as 0068). Erasure deletes the row.

## Tests (each review class that applies)
- goals: table test pins all five rows, the served defaults, focus lists, validation.
- handler/store: each of the five values round-trips (PATCH then GET); the goal mapping; old-client PATCH with
  `goal` only (compatible detail kept, incompatible cleared, served default); `goal_detail: null` clears both;
  mismatch `goal`+`goal_detail` → 422 and nothing written; unknown value (`"Event"`, `"marathon"`, `""`, `5`) → 422;
  account isolation (A's write not visible on B); stale state: the two PATCHes (new client detail vs old client goal)
  in both orders, and concurrently, never leave a torn pair.

## Docs
`docs/API.md` (fields table under `GET /v1/me`, **Goal, sex and weight**, `PATCH /v1/me`, screens table row, the
open-enum paragraph, Swift mirror, changelog entry 2026-12-15, JSON examples for GET and PATCH);
`docs/decisions/D436-goal-detail-focus.md`; `docs/status/2026-12-15-k1-goal-detail.md`. Not `STATUS.md`/`DECISIONS.md`.

## Don't touch
`internal/scoring`, `internal/notify`, `web/`, `deploy/`, `infra/`, the app.

## On merge
`deploy.yml`: the migrate job applies 0113 (one nullable column, no rewrite), then api rolls. Nothing for the owner
to run. Rollback: revert the PR; the column stays and is ignored.
