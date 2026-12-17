## Notify push decisions in Cloud Logging (2026-12-17)

- **PR.** #TBD (stacked on #425).
- **Done.** Notify logs account-free decisions for scored mornings, their silent refreshes, morning checks and stale
  checks. APNs responses that mark a token gone produce an account-free pruning line, including on standalone refresh.
  The log schema tests cover all 19 reasons, the D416 kill switch, and redaction. The operations fragment is ready to
  fold into Push (APNs) after #425 merges.
- **Open.** Run the full notify test gate in CI because the local sandbox blocks loopback listeners. Run the smoke
  gate there because this Mac has no container runtime.
- **Deploy.** The merge to main ships the logging change through `deploy.yml`. Check the rollout with
  `gh run list --workflow deploy.yml --branch main --limit 1`.
