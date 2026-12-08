# Review: plus/beta-live (f7f37e82)

code-reviewer, 2026-12-08, read-only, no Postgres (DB-backed tests unrun locally). No blockers.

## Should fix
1. The spend WARN logs on every api tick at ≥ 80 %. Policy 6 (notices) closes after 5 minutes without a line,
   so every tick reopens an incident: about one email every 15 minutes until month end. OBSERVABILITY.md promises
   "never every 15 minutes"; the connect notices log once a day in the 06:00–06:14 UTC tick.
   Fix: gate the WARN to the daily window (gauge every tick); fix wording in OBSERVABILITY, OPERATIONS, alerts.tf.

## Nits
2. OPERATIONS step 5: flag PUTs without `allow_user_ids` empty the allow-list. Say so.
3. `backend/internal/model/plus.go:5` comment still says the flag names the sandbox allow-list.
4. Migration 0105 leaves the copied UUIDs in `plus.enabled.allow_user_ids` (harmless; note in D410).

## Checked and sound
No remaining allow-list-only path; rollout and flag-off at admission, claim, final check; lock order (no cycle);
admin routes (key-only writes, 404/422, audit); migration grants/RLS like 0098; merge destination-wins; spend
tick conversions and zero ceiling; OPERATIONS step 2 snippet passes check_cloudrun.py.

## Resolution
See the fix commit on the branch.
