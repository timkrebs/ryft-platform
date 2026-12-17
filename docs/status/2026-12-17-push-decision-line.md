## Notify push decisions in Cloud Logging (2026-12-17)

- **PR.** #428 (stacked on #425).
- **Done.** Notify logs one account-free `push decision` line for each scored morning, its silent refresh, each
  morning-check candidate and each stale candidate: outcome, one of 19 reasons, day, and each device's `env:status`.
  A token APNs reports gone logs `push token dropped`, also on `/push/refresh`. Any APNs acceptance makes the line
  `sent`. Otherwise the kill switch and a failed flag read outrank device skips. APNs reasons are allowlisted.
  The Codex review findings are in `docs/work/2026-12-17-push-decision-line/review.md`.
- **Open.** Fold `docs/work/2026-12-17-push-decision-line/operations-push-decision.md` into OPERATIONS → Push
  (APNs) after #425 merges. `make smoke` cannot run on this Mac (no container runtime); CI's smoke job is the proof.
- **Deploy.** The merge to main rolls notify through `deploy.yml`. Check it with
  `gh run list --workflow deploy.yml --branch main --limit 1`.
