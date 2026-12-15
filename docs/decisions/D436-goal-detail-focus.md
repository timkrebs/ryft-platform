## D436 — Goal detail and focus metrics on the profile (2026-12-15)

The Direction goal step stores one of five choices in `users.goal_detail`. Each choice maps to the
app-wide `goal` and an ordered list of focus metrics. Responses carry both new fields. Clients treat
an unknown response detail like `null` and skip unknown focus metrics. The API refuses unknown
strings in writes with `422 invalid goal_detail`, and wrong JSON types get the existing `400`.

A detail write sets both columns in one update, and a detail clear clears both. A body with both
keys must agree or the entire request is refused. A goal-only update keeps a compatible detail
from the row at update time and clears an incompatible detail. The profile keeps last-writer-wins
semantics without a revision. Like `goal`, the detail can be set without health-data consent.
The existing D316 consent rule still applies to any body setting sex or weight to a value.

On reads, a compatible stored detail wins. Old clients and rows with no compatible detail get the
goal's default. Endurance serves `get_fitter`, strength serves `strength`, performance serves
`event`, and health serves `health`. Body composition and a missing goal serve `null` with an
empty focus list.

Migration 0113 adds a nullable column with a value check and leaves existing rows as they are.
A database constraint on the pair would reject valid goal-only writes by an older API revision
during rollout or rollback. Older revisions can continue writing `goal`, and newer revisions
read through the default when they find a stale detail. The column remains in place on rollback.
Clients send the new field only when their last `GET /v1/me` carried the key `goal_detail`.
