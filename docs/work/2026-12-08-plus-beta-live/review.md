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
4. Migration 0106 leaves the copied UUIDs in `plus.enabled.allow_user_ids` (harmless; note in D413).

## Checked and sound
No remaining allow-list-only path; rollout and flag-off at admission, claim, final check; lock order (no cycle);
admin routes (key-only writes, 404/422, audit); migration grants/RLS like 0098; merge destination-wins; spend
tick conversions and zero ceiling; OPERATIONS step 2 snippet passes check_cloudrun.py.

## Resolution
See the fix commit on the branch.

## Round 1

- PR #344 keeps 0105 (and D397–D410). This branch uses `0107_plus_sandbox_testers.sql` and D411–D416. CI
  checks the merge result for duplicate migration versions, and the migrator rejects them before applying SQL.
  This allocation supersedes the initial plan. Lead correction: Codex used 0106 as briefed, but PR #345 holds
  `0106_coach_checkin_recovery.sql`, so the lead moved it to 0107.
- The release workflow checks for an allowlist API revision before recording the cutover and again
  before automated rollback. The runbook gives the smoke, entitlement and manual rollback checks.
- Notify checks the live `push.enabled` flag before APNs requests and resends, and suppression releases
  claims for pushes no device accepted.
- Lead correction: Codex evaluated the flag per account (rollout and allow-list) and added a migration
  (`0107_push_enabled_default.sql`) to raise an untouched 0 % seed to 100 %. A row an operator had set to testers
  only would then have silenced every other registered device on merge, and the migration would also have flipped
  the app's prompt for everyone. The server now stops sends only on `enabled: false` (for everyone); rollout and
  allow-list keep gating the app's prompt. That migration is removed; the test pins that an enabled row at 0 %
  still sends.
