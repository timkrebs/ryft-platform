## Synthetic advice self-test (2026-12-28)

- **PR.** Branch `ci/advice-selftest`, following #504.
- **Done.** Optional manual CI test with four fixed states on main. Reject additional Compose config files in isolated staging. No scanner, production data or new secret.
- **Open.** Confirm the live provider result in the staging-advice job after merge.
- **Deploy.** Standard main workflow only. Run `gh workflow run ci.yml --ref main -f advice_selftest=true` once after rollout. No manual cloud changes.
