# Review: muscle freshness (C1 PR 6, D309)

One code-reviewer pass on the working tree before the first commit (2026-11-27). No blockers.

## Should fix

1. **Request cost** (`internal/store/freshness.go`). `session_sets` has no index on `completed_at`, so the 14-day query
   reads the account's whole set history, like the all-time one: two history scans plus `HasCompletedSession`, three
   round trips on every `GET /v1/days/{day}`. D309 → Known limits understated it. Fix: one statement.
   **Resolution:** `MuscleHistory` reads the working sets once (a CTE used twice), returns the 14-day rows, the latest
   time per muscle and the completed-session check in one round trip; D309 corrected.
2. **Cardio counts as full hard sets** (`internal/scoring/freshness.go`). Cardio exercises carry muscle tags (rowing,
   jump rope, sled), so ten jump-rope rounds left calves at 40, like ten heavy calf raises; Strength weights cardio at
   0.3. **Resolution:** a set of kind `cardio` counts `× 0.3` (`DefaultLoadFactor(cardio)`) in the fatigue; it is still
   a working set for `sets_7d` and `last_trained_at` (the contract's definition). Pinned (ten rounds: 76), D309 and
   SCORING.md say so.
3. **The "today" path is untested** (`cmd/api/days.go`). It read `time.Now()` directly. **Resolution:** the handler
   reads a clock (`h.now`), and `TestDayMuscleFreshness` covers today with a set 1 s before and 1 s after now.

## Nits

4. `docs/STATUS.md` named the drafting tool. **Resolution:** removed.
5. `freshnessScale = 10 / (math.Ln10 - 2*math.Ln2)` is correct but obscure. **Resolution:** `10 / math.Log(2.5)`.

## Checked and sound (reviewer)

Contract fidelity (null vs 18 entries, order, evaluation time, thresholds, `sets_7d`, `last_trained_at`, keys);
tenant isolation on every joined table and exercise visibility; the microsecond bound helper; `unnest`/`max` with
empty arrays; every pinned number recomputed; the Postgres fixtures exist with the shapes used; no new logging, no
new table.

## Codex round 1 (c429df8, 2026-11-30)

1. **[medium] A skipped local midnight ends the day an hour early.** Reproduced: in America/Santiago
   `time.Date(2026, 9, 6, 0, …)` and `d.AddDate(0, 0, 1)` answer 2026-09-05 23:00 -04 (03:00 UTC); the date begins
   at 04:00 UTC. **Resolution:** `scoring.DayStartIn` (the first instant of a civil date: the zone transition after a
   skipped midnight, the first occurrence of a repeated one), `TestDayStartIn` (Santiago both ways, Berlin 23 h and
   25 h days, Havana's repeated midnight; failed on Santiago before the fix), and `TestDayMuscleFreshnessSkippedMidnight`
   through the handler. The other ranges in `day` (workouts, sessions) still use `d`/`d.AddDate`, as on main: a
   follow-up, not this PR's.
2. **[medium] The day read scans the account's whole set history.** Confirmed by reading: the CTE had no lower bound
   and `session_sets` no index on `completed_at`. **Resolution:** migration 0078 (`session_sets_user_completed`,
   partial: completed, not warm-up), the CTE bounded to `(until − 90 d, until)` (`scoring.FreshnessLookback`), so
   `last_trained_at` is `null` after 90 days (D309, SCORING.md, API.md: additive wording and a changelog entry).
   `TestMuscleHistoryPlan` seeds four years for eight accounts, `ANALYZE`s and fails unless `EXPLAIN` reads
   `session_sets` through the new index. No local Postgres in this session: the plan check runs in CI. Its first
   CI run (a79bb05) failed as it should have: without statistics on `exercises` (2 rows guessed) the planner drove
   from the account's `session_exercises` and probed `session_sets_exercise` per entry, the whole history again.
   The range is now its own `MATERIALIZED` CTE, so `session_sets` is read by its own predicate whatever the join
   estimates, and the test `ANALYZE`s `exercises` as production's autovacuum does.
