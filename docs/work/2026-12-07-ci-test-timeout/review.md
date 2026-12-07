# Review: PR #335, the Go tests back under 10 minutes (D382)

code-reviewer, 2026-12-07, on the fix commit. No blockers.

| # | Rank | Finding | Resolution |
|---|---|---|---|
| 1 | should-fix | The step's 25-min limit can kill `go test` before `test_times.py` runs, so a hang leaves no log | The summary runs as its own step, `if: !cancelled()`, on the partial file |
| 2 | should-fix | `test_times.py` ignores `build-output` (`ImportPath`, Go 1.24+) and prints only failed tests' output, so a timeout's `panic: test timed out … running tests:` text never shows | It prints the build output of every failed build, and the whole output (tail) of every failed package |
| 3 | nit | Orphan-build cleanup `WITH (FORCE)` can kill another run's build when the admin URLs name different databases (the advisory lock is per database) | It drops without FORCE and ignores the error |
| 4 | nit | A session connected to the template (psql, IDE) makes every copy fail | The template gets `ALLOW_CONNECTIONS false` |
| 5 | nit | A failed build is retried by every test, one at a time under the lock | The process remembers the error |
| 6 | nit | Docs: Fresh's "roles exist on return"; D382 shows the full key, the name uses 16 hex characters | Fresh's doc says the build ensures the roles and callers still call EnsureServiceRoles; D382 says 16 hex characters |
| 7 | nit | The copy matches a per-test migrate only while no migration uses `ALTER DATABASE`, `ON DATABASE`, `IN DATABASE` or `current_database()` (not copied by TEMPLATE) | `TestMigrationsCopyWithTheTemplate` scans the migrations for them |

Re-verify (same reviewer, on b731d531): 1, 4, 5, 6 fixed; 3 fixed but for a short window (accepted, local
only). New should-fix on 2: a 30 000-character tail of a package's whole output can lose an early failure and
a timeout's `running tests:` list. Now each failed test's own output is printed, plus the package output from
its `panic:` (or a running test's panic). 7: comments are stripped before the scan, `current_catalog` added.

Checked and sound (reviewer): the Supabase-role branches need `auth.uid()` (per database), so they never
run on plain Postgres; concurrent TEMPLATE copies; rename waits for exiting backends; cleanup order; the
pooler job's per-test name; the arch entry; depguard prefix; the hand-written package-map row.
