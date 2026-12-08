## RFT-213 A file per decision, a status fragment per change (2026-12-08)

- **PR.** #348 (branch `docs/fragments`).
- **Done.** Added the decision and status directories, the fragment script and Make targets, the CI format and uniqueness step, and the PR guard job. Updated the repository rules and runbooks.
- **Review round 1.** Added a shared heading parser, preserved legacy decision numbers, required exact fold transfers, limited rollout warnings to the listed PRs, and enabled checks against a merge tree.
- **Open.** Listed PRs that edit either log move their entries when they next merge main. RFT-215 adds the pre-merge check in a separate PR.
- **Deploy.** No manual deploy command. The changes affect docs and CI.
