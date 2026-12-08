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
4. Migration 0106 leaves the copied UUIDs in `plus.enabled.allow_user_ids` (harmless; note in D414).

## Checked and sound
No remaining allow-list-only path; rollout and flag-off at admission, claim, final check; lock order (no cycle);
admin routes (key-only writes, 404/422, audit); migration grants/RLS like 0098; merge destination-wins; spend
tick conversions and zero ceiling; OPERATIONS step 2 snippet passes check_cloudrun.py.

## Resolution
See the fix commit on the branch.

## Round 1

- PR #344 keeps 0105 (and D397–D410). This branch uses `0107_plus_sandbox_testers.sql` and D412–D417. CI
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

## Round 2 (Codex r2, on 0296e9ae; last round)

1. [high] A config revert (`PLUS_SANDBOX=beta`, marker empty) passes render and skips both revision checks after a
   marked release. Direction: persist the cutover in production state, read by deploy and both rollback paths,
   fail closed when set and the commit asks for beta or clears the marker, and when unreadable.
2. [medium] The rollback guard accepts any literal `PLUS_SANDBOX=allowlist`; pre-PR revisions advertise that but
   read the flag allow-list instead of `plus_sandbox_testers`. Direction: a config marker
   `PLUS_SANDBOX_SCHEMA=testers`, required by preflight and both rollback paths, with a test rejecting a pre-PR
   allowlist revision.
3. [medium] The public photo rollout runs under privacy 2026-12-08, whose §4a limits the feature to invited testers.
   Direction: an account admitted only by the rollout percentage needs a `meal_photo` grant under 2026-12-17
   (a naming list), checked at consent and at dispatch; allow-listed testers keep 2026-12-08; runbook and API.md
   name 2026-12-17 in force as the prerequisite for a rollout above 0.

Lead note on 1: `ryft-deployer` holds no Secret Manager or Cloud Storage role (iam.tf, tests/iam.tftest.hcl), so
no existing store qualifies. This round adds one secret container, `plus-sandbox-cutover`, readable by the
deployer alone. The owner applies it before the merge and writes the one version at cutover.

## Round 2 resolution

1. D418 persists the cutover in Secret Manager, fails closed before migration, and applies the effective date to rollback.
2. D419 requires literal allowlist and tester-table markers in preflight, automatic rollback, and manual restore.
3. D420 requires a public-beta meal-photo grant for percentage-only access at consent, admission, claim, and the final dispatch check.
