## Keep erased imports out of personal records (2027-01-02)

- **PR.** #432
- **Done.** Merged current main. Completion, edit, deletion and account merge now read the retained sets and write the records under the same account lock as erasure. User requests recheck the admitting grant. The PostgreSQL regression failed on the previous handler and passes with the fix, including withdrawal followed by a new grant.
- **Open.** Policy publication and any operator erasure stay separate. No backfill or change to the active policy.
- **Deploy.** Migrations 0116 and 0117 run through deploy.yml. After CI on the current base, set `sha="$(git rev-parse HEAD)"` and use the D428 launcher from `origin/main:docs/OPERATIONS.md` under Before a merge with `pr=432` and that SHA. Only on success run `gh pr merge 432 --squash --match-head-commit "$sha"`, then `gh run list --workflow deploy.yml --branch main --limit 3` and `gh run watch RUN_ID --exit-status` for the merge SHA.
