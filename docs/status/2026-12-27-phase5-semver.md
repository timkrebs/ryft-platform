## Patch semver in website tooling (2026-12-27)

- **PR.** `fix/phase5-semver`.
- **Done.** Lock semver 6.3.2 and 7.8.6 for GHSA-rfgr-cjwv-66j6. The patched lockfile passed npm audit.
- **Open.** Verify the hosted site after merge.
- **Deploy.** Merge through GitHub and check `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status`.
- **Verification.** Web tests and static build passed against the pinned app revision. The CI-mode hosting run passed with 614 browser tests, 32 science documentation tests and 54 Lighthouse runs on 18 pages. The two phone failures and the load-time failure under concurrent local builds did not recur. Local backend verification and smoke passed.
