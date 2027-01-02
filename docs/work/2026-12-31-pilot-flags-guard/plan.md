# P0-b: protect the four pilot flags (D483)

Brief P0-b of 2026-12-31 (owner's P0 for #522, item 2); source: section 1 of the app's
`docs/work/2026-12-29-platform-pilot-handoff/README.md`. Branch `feat/pilot-flags-guard` from main 6b47f4f4.
No migration (0138 stays unused: `updated_at` is the row version).

Pilot keys: `nutrition.diary_enabled`, `hydration.enabled`, `activities.manual`, `activities.recording`.

## Interface (agreed before the tickets)

- **Row version.** `feature_flags.updated_at` (already in every `GET /v1/admin/flags` row). Every PUT/DELETE moves
  it strictly forward: `updated_at = greatest(now(), feature_flags.updated_at + interval '1 microsecond')`.
- **`If-Match`** on `PUT` and `DELETE /v1/admin/flags/{key}` (optional, additive): the value is the row's
  `updated_at` exactly as `GET` returned it (RFC 3339 with fraction, quotes optional). The write happens only if the
  stored row has that `updated_at`, checked atomically in the statement. Otherwise **412** with
  `{"error":"flag changed since it was read","code":"flag_changed"}` and the row is untouched. A missing row with
  `If-Match` is 412 too. **`If-None-Match: *`** on PUT: create only, 412 if the row exists. An unparsable header → 400.
- **Pilot keys server side.** `flags.AllowListOnly` holds the four (PUT with `rollout_pct != 0` → 422 as today; an
  old stored percentage grants nothing). PUT with more than one `allow_user_ids` entry for a pilot key → 422
  (`allow_user_ids holds at most one account for the <key> pilot`). Evaluation: a pilot key is on only if enabled,
  and its list is exactly one id, and that id is the user (a stored row with two ids is off for everyone: the D459 rule
  for `connect.garmin`).
- **Script.** The target id comes only from a file named by `BETA_PILOT_ACCOUNT_FILE` (mode 0600, owned by the user,
  outside the repository). The id is never printed. Default run = reconcile: pilot rows that are valid (absent; or disabled; or
  enabled, 0 %, list empty or exactly the target) get **no PUT**; any deviation blocks the whole apply before the
  first write. `--pilot-assign` adds the target (after `GET /v1/admin/users/{id}` shows it active and not deleted)
  to the four keys; `--pilot-stop KEY|all` empties a key's list. Every script write sends `If-Match`; a 412 stops the
  run. After a timeout it reads back first. The restore entries are conditional on the script's own write's `updated_at`.
  No UUID in any output.

## Tickets

| # | Owner | Files | Criteria |
| --- | --- | --- | --- |
| T1 | backend-engineer | `internal/flags`, `internal/model` (constants), `internal/store/flags.go` + tests, `cmd/api/config.go` + tests, `docs/API.md` admin section and changelog | `go test` names below pass; PUT >0 % → 422; old pct grants nothing; 2 ids → off; If-Match 412 leaves the row; `GET /v1/config` A all four, B none |
| T2 | backend-engineer (second) | `scripts/beta_flags.py`, `scripts/tests/beta_flags_test.sh`, `docs/OPERATIONS.md` "The beta's flags" | the handoff's reproduction prints 0; second unchanged run 0 pilot PUTs; the brief's failure cases; no UUID in stdout/stderr |
| T3 | code-reviewer, security-privacy-reviewer | read-only | findings in `review.md` |

## Frozen paths (Garmin freeze, #497)
`backend/internal/store/flags.go` and the store tests wait for the after-check. Draft PR only.

## #431 after this PR
#431 sets `hydration.enabled: "policy"` (→ 100 %). It must keep `hydration.enabled` in the pilot set (drop it from
`SCOPE`'s policy line and `POLICY_FOR`), keep `train.import: "policy"` as it is, and keep the guard tests green.

## Rollback
Revert the PR. The rows don't change (no migration, no flag write). The If-Match header is optional, so old callers work.

## Needs the owner
Merge after the freeze ends; then `BETA_PILOT_ACCOUNT_FILE` on the operator machine; a preview run before any `--apply`.
