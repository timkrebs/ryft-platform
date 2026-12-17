# Package O: review log

## Lead review of round 1 (2026-12-16)

**PR T (infra/beta-alerts)**
- Blocker: `local.service_max_scale` read `../../deploy/run/*.yaml` with `file()`. A CLI-driven HCP plan from
  `infra/gcp` uploads only that directory, so the owner would have had to change the workspace's working directory and
  upload a `git archive`. Fix (r2): pin the map in `alerts.tf`, cross-check the YAML in the tftest only.
- Docs over-edited: "When an alert fires" intro, the backlog row and "What no policy covers" were paraphrased and lost
  detail. Fix (r2): restore them and change only what D441 changes.
- The instance alert on the maxScale-1 services (scoring, notify; CPU throttled) fires when the one instance stays
  active for 15 min. Accepted as a warning. D441 and the row say what to do.
- Checked: notify's push handler answers 204 to deferrals and 5xx only on real failures (events/pubsub/push.go:160-183),
  so "notify 5xx ≥ 3 in 10 min" doesn't page on routine deferrals. APNs 400/410 are excluded (bad or unregistered
  device tokens).

**PR C (ops/beta-hardening)**
- Good: Retry-After handler tests (feedback, recompute); `sync scored` drops user_id and keeps request_id; the Sentry test
  event only when the label matches `[A-Za-z0-9._-]{1,64}`, the scrubber keeps only that fixed message; the script no
  longer echoes response bodies.
- r2: `CHECK_ACCOUNTS_PAUSE=on`, an opt-in pause before deletions (EOF/Ctrl-C still delete), for the runbook.
- Watch at merge: C and D both touch OPERATIONS → Sentry (C adds a table row and step 4, D fixes the
  `SENTRY_ENABLED` row and step 3). The hunks don't overlap; verify with a trial merge.

**Gate failures sent back to Codex:** T r3, `built_with_alerting_still_has_six_conditions` (edge.tftest.hcl:663,
8 ≠ 6) → fixed, 99/99. C r3, staticcheck ST1005 (sentry.go:155) → fixed.

## Codex adversarial review of #417 (classes 4, 7, 8), lead's triage
- [high] notify-failing misses Cloud Run 5xx that never reach a container (request_count excludes them). **Partly
  accepted:** the same limit applies to the existing 5xx policy since D236. For notify, platform-rejected pushes stay
  unacked, and the backlog alert (15 min) and the instances alert cover them. D441 gets one sentence saying so. No
  query change.
- [medium] clearing `alert_app_channel` deletes the policies, and restoring it recreates them (a possible second page).
  **Rejected as pre-existing:** every policy has been gated this way since D236/D237. Not new in this PR.
- [medium] after a traffic rollback to a revision with a different maxScale, the threshold follows the repo.
  **Accepted as a note:** maxScale changes are rare config PRs. "When an alert fires" says to compare with the
  serving revision.
- [medium] after a targeted apply, `terraform output monitoring` can be stale. **Accepted:** the fragment and PR body now
  verify in Cloud Monitoring directly (`gcloud alpha monitoring policies list`), not via the output.

## Codex adversarial review of #418, lead's triage
- [medium] The `SENTRY_TEST_EVENT` label accepts a UUID, which would go verbatim to Sentry. **Accepted:** the variable becomes
  a switch (`on`; anything else off). There's no free-text label, and the release (git SHA) identifies the deploy.
- [medium] A failed signup of B leaves A behind (users registered after both are created). **Accepted.**
- [medium] One cleanup exception stops erasure of both, and a failed platform DELETE still removes the sign-in.
  **Accepted:** cleanup runs per account, platform erasure is checked before the Supabase delete, and failures are
  reported after both are tried.
- [medium] SIGTERM during the pause skips `finally`. **Accepted:** a SIGTERM handler raises SystemExit.
- [medium] An uncaught urllib error prints the URL. **Accepted (cheap):** fixed diagnostics. The URL is host and path,
  not personal.

## Codex adversarial review of #419, lead's triage
- [high] If the cleanup deploy fails, deploy.yml's rollback restores revisions that still carry the switch. **Accepted:**
  14b.4 checks the env of the serving revisions after the cleanup and says what to do.
- [high] Account leftovers. **Accepted** via #418's cleanup fix. The runbook fallback no longer needs the discarded
  password, and the sign-in stays until platform erasure is confirmed.
- [medium] A missing notice in 14b.7 sends the operator to 14a.9, which loops back to a full run (a second feedback).
  **Accepted:** point to the read-only checks.
- [medium] Replaying the budget create block duplicates a budget. **Accepted:** list by display name in the same block,
  then create.
- [medium] The billing account ID is on argv, and `gcloud auth login` shows the email. **Rejected:** not a secret and not
  personal data of users; it's the owner's own machine.
- [medium] The rollback smoke could inherit `ADMIN_API_KEY`. **Accepted:** unset it.
- [medium] The scoring-lag gate passes while work is stalled. **Accepted (light):** also check that the backlog policy had
  no incident in the window.
- [medium] 14b.1's "Send test notification" isn't a documented end-to-end check. **Accepted:** reuse 11.4's controlled
  incident.
- [medium] Fractional euro amounts. **Accepted:** whole euros, rounded up.
- [medium] Restore during a partial migrate. **Accepted (light):** one sentence on comparing `schema_migrations` rows.

**PR D (docs/beta-ops)**
- 14b.6 used `awk` + `python3 -m pdb` to break before the delete. That's fragile and depends on PR C's source
  layout. Fix (r2): use C's pause.
- 14a.9's smoke-token feedback (always 403) is replaced by the throwaway account; 14a.7's stale schema_version 36 is
  fixed.
