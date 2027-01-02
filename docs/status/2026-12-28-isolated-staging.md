## Local isolated staging (2026-12-28)

- **PR.** Branch `chore/isolated-staging`.
- **Done.** Separate internal network and temporary Postgres per project, synthetic smoke checks and isolation regression tests. See [Local staging](../LOCAL_STAGING.md).
- **Open.** Confirm a decision number with the architect before publication. No external model, scanner or live identity integration.
- **Deploy.** Local only. Run `python3 scripts/staging.py up`, then `python3 scripts/staging.py down` to discard the synthetic database. Use `python3 scripts/staging.py test` for a disposable parallel run. No cloud commands.
