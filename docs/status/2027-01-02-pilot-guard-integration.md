## Preserve the single-account pilot on the current base (2027-01-02)

- **PR.** #528
- **Done.** Integrated main and retained D483 guards for the diary, water, manual activities and recording. Synthetic tests verified both policy modes, conditional updates and stop behavior. Both pending and confirmed restore commands use a zero percentage. Disabled and multi-entry legacy rows restore as disabled with an empty list. No pilot changes were made.
- **Open.** An assignment and any policy change require separate approval. Recording remains closed pending the supported client floor.
- **Deploy.** No new migration. No flag script is part of deployment. After CI on the current base, set `sha="$(git rev-parse HEAD)"` and use the D428 launcher from `origin/main:docs/OPERATIONS.md` under Before a merge with `pr=528` and that SHA. Only on success run `gh pr merge 528 --squash --match-head-commit "$sha"`, then `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status` for the merge SHA.
