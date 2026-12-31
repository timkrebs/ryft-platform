## D483 — The four pilot flags: one account, no rollout, conditional writes (2026-12-31, proposed)

**What.** `nutrition.diary_enabled`, `hydration.enabled`, `activities.manual` and `activities.recording` are the
pilot keys of the internal beta (pilot handoff, section 1). They are protected against `scripts/beta_flags.py`
(main's plan turned all four off and emptied their lists) and against a blind admin PUT. Plan, review and logs:
`docs/work/2026-12-31-pilot-flags-guard/`. No migration.

1. **Server.** The four keys are `flags.AllowListOnly`: a PUT with `rollout_pct != 0` is 422, and an old stored
   percentage grants nothing. A pilot key holds at most one account: a PUT with two ids is 422. A stored row with two
   ids (even a duplicate) is off for everyone, as `connect.garmin` (D459). The percentage filter checks no identity.
2. **Row version = `updated_at`.** Every flag write moves it strictly forward
   (`greatest(now(), updated_at + 1 µs)`). `PUT` and `DELETE /v1/admin/flags/{key}` take an optional `If-Match`
   (the row's `updated_at` as GET returned it) and `If-None-Match: *` (create only), checked in the statement.
   A mismatch is `412 flag_changed` and the row stays. Without the headers nothing changes. A column and migration
   0138 were not needed.
3. **The script.** The pilot keys have their own target. A valid row gets no PUT: absent (locked), disabled (off), or
   enabled at 0 % with an empty list or exactly the target. Any deviation blocks `--apply` before the first write.
   The target id comes only from a file named by `BETA_PILOT_ACCOUNT_FILE`, which must be the operator's own, mode 0600
   and outside the repository. It is checked against `GET /v1/admin/users/{id}` before `--pilot-assign`. An
   unknown identity widens nothing. `--pilot-stop` always works. The reconcile never re-adds the account to an emptied
   list, so a deliberate lock or a deletion stays. Every write sends `If-Match`. A 412 stops the run. A timeout is
   read back first. Restore entries are conditional on the script's own write, never a snapshot. Output shows keys,
   counts and reasons, never an id.

**Open.** The admin user detail has no block state, so a blocked account is checked by hand (OPERATIONS). #431 must
keep `hydration.enabled` in the pilot set (not `policy`).
