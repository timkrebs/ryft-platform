## Synthetic staging in CI (2026-12-28)

- **PR.** Branch `chore/isolated-staging`.
- **Done.** Gate ci-ok on an isolated smoke run with synthetic fixtures and no production credentials. Check account isolation, notify and log canaries. Remove the device UUID from sync logs. Optional main-only OpenAI triage accepts fixed job states.
- **Open.** Confirm the decision number with the architect. Optional provider access is disabled. See [Local staging](../LOCAL_STAGING.md) for the controls and test scope.
- **Deploy.** PR checks run on GitHub Actions. Only after merge, follow `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status` for the ingest logging change. No database or infrastructure action.
