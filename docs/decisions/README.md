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
A fold PR moves each deleted decision file's text unchanged into the legacy decision log. It can also
move deleted status fragments unchanged into the legacy status log. Keep the PR limited to those transfers
and fragment deletions. Leave all other log content as it is. Blank lines may change.
