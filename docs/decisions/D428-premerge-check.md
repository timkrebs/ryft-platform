## D428 — Steps before a merge are declared in the PR body and checked by a read-only script (2026-12-08)

- **Context.** The privacy merge reached deploy before the smoke account had consented to the new version.
  The Plus cutover also needed a Secret Manager container before its merge.
- **Rule.** The PR body declares `none` or steps of kind `smoke-consent`, `secret-version`, `secret`,
  `repo-variable`, `merged` or `confirm` in one `premerge` block. The check runs fixed read-only probes
  and displays the accompanying owner commands when steps fail. The commands in the PR body are text.
- **Derived checks.** Compare the PR tree with its merge base for new secret version pins, including the
  rendered Sentry pin, and new secret containers. Compare added migration and decision numbers with main and
  the other open PRs, and check for duplicates in the PR. Every merge deploys and every deploy runs the
  preflight, so the check always requires consent to the exact version the merge will deploy. The deploy
  preflight still checks consent before migration and rollout.
- **`confirm` is the owner's tick.** Nothing can tell the owner's edit of a PR body from an agent's (both use the
  owner's GitHub account), so a ticked `confirm` is an assertion, not a proof. Only the owner ticks it; an agent
  writes `- [ ] confirm …` and never ticks it. Prefer a kind with a probe whenever one fits.
- **Read-only, as the preflight is.** The consent read mints a Google ID token of `ryft-smoke` (an IAM audit
  entry) and calls `GET /v1/me`, which, like every authenticated request, updates the smoke account's
  `users.last_seen_at` at most once per 5 minutes. That is the deploy preflight's own path; nothing else is
  written. Secret reads are metadata (`describe`), never `versions access`.
- **Its own configuration.** Only `PREMERGE_*` names are read (`PREMERGE_REPO`, `PREMERGE_GCP_PROJECT`,
  `PREMERGE_GCP_PROJECT_NUMBER`, `PREMERGE_API_URL`, `PREMERGE_INGEST_URL`, `PREMERGE_SMOKE_TOKEN`).
  Drop `API_URL`, `INGEST_URL`, `SMOKE_*` and `GCP_PROJECT` left in the shell by a smoke against another
  stack. The report header names the API host and the project the checker used.
- **Secret Manager identity.** Keep `CLOUDSDK_CONFIG` and `CLOUDSDK_ACTIVE_CONFIG_NAME` for the login and
  replace other inherited `CLOUDSDK_*` settings. Pin the Secret Manager endpoint to
  `https://secretmanager.googleapis.com/`, the universe to `googleapis.com` and the project to the configured
  project. Each describe reply must carry the exact resource name under the expected project number.
  Versions must also be `ENABLED`. Read the number from `origin/main:deploy/run/config.env` unless
  `PREMERGE_GCP_PROJECT_NUMBER` is set. A missing or invalid number blocks the secret probes.
- **Launcher and head pin.** Fetch `origin main` and verify the checker exists before extracting it into
  a temporary file. Run it only if the extraction succeeds and the file is non-empty. Pass its exit status
  back to the caller. Stop if the subject PR's ref cannot be fetched or verified, or if its head or base
  disagrees with the PR view. The runner checks and merges one PR at a time. It stops on a non-zero check
  and uses `gh pr merge <pr> --match-head-commit <sha>` with the same pinned SHA.
- **Main snapshot.** Fetch `main` again before reporting success. If it moved, refresh the open PR list
  and rerun every check, declared and derived, once against the new SHA. Discard all results from the
  earlier SHA, including the consent read. If `main` moves again, stop and ask the operator to rerun.
- **Trust and failure.** Run the check and its smoke helper from `origin/main` and treat PR content as data.
  The PR body's own command is printed under its own label, never as one of the check's `run:` lines.
  Redact account UUIDs and long numeric IDs and strip control characters from the log. An unreadable head
  for another open PR blocks a PR that adds a migration or decision number.
