## Complete the activity contract in Swift (2027-01-02)

- **PR.** #526
- **Done.** Added the ten request and response types to the Swift mirror, closed enums for writes and open codes for reads. The offline fixture check failed on the missing types and now passes. All nine published replacement examples round-trip through the encoder with explicit nulls. The tests distinguish unknown from empty pauses and cover fractional effort, conflicts and deleted rows.
- **Open.** P2 storage, P3 linking and joint device acceptance remain separate. No activity upload route, rollout or GPS activation is included.
- **Deploy.** No new migration. Preserve the D483 pilot limits and D481 GPS allow-list guards. After CI on the current base, set `sha="$(git rev-parse HEAD)"` and use the D428 launcher from `origin/main:docs/OPERATIONS.md` under Before a merge with `pr=526` and that SHA. Only on success run `gh pr merge 526 --squash --match-head-commit "$sha"`, then `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status` for the merge SHA.
