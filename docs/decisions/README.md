# Decision files

Write one decision per file in this directory. Name it `D<n>-<slug>.md`.
Use lowercase letters and digits in the slug, with single hyphens between words.
The number comes from the head architect. Never take the next free one.
Start the file with exactly one decision heading, for example:

```markdown
## D421 — Describe the decision (2026-12-08)
```

Follow the heading with the decision and its reasoning.
[`docs/DECISIONS.md`](../DECISIONS.md) keeps D1–D420 unchanged. Amend an old entry in place when needed.
A later fold PR can add decision headings to the legacy log and delete the corresponding decision files.
The fold may also move status fragments into the legacy status log. Keep the PR limited to the logs and the fragment deletions.
