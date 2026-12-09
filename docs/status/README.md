# Status fragments

Write one fragment per session or PR in `<yyyy-mm-dd>-<slug>.md`. Use a real date and a lowercase slug.

```markdown
## <title> (<yyyy-mm-dd>, D<n>…, migration <nnnn>…)

- **PR.** #<number> (the branch name until the PR is open)
- **Done.** What shipped.
- **Open.** What remains, or "Nothing."
- **Deploy.** The exact commands in order, what deploy.yml does on merge, or "Nothing to deploy: the merge ships it."
```

Run `make status` to see the current view. [`docs/STATUS.md`](../STATUS.md) holds everything before RFT-213 and is no longer edited by individual PRs.
