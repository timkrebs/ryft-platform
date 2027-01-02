## Overnight signal preparation (2027-01-02)

- **PR.** #501, connect/garmin-signal-switches, integrated through 56161438. The owner confirmed the D479 check and lifted the freeze.
- **Done.** Both switches stay off. Explicit policy lists default to empty. The renderer and ingest require a separate release for each series.
  No derived logs for disabled series. Preserve the rank from 0132 across corrections, including retained points outside a shifted night.
  Reject mixed oxygen units. An invalid or oversized series cannot erase stored points. Independent budgets preserve long nights.
  Synthetic tests cover long nights, consent configuration, disabled telemetry, corrections, duplicate delivery and scoring on PostgreSQL.
- **Open.** D471 and D472 remain proposed. Confirm units, offset semantics and cadence privately, require a non-empty oxygen example,
  publish the relevant consent text and verify grants. Respiration requires a separate model release. No changes to the pilot cap,
  policy, score version or stored history in this release. No replay or re-delivery.
- **Deploy.** Run the D428 launcher from main for the reviewed head, then gh pr merge 501 --squash --match-head-commit "$sha".
  Only deploy.yml rolls out the merge. Run gh run list --workflow deploy.yml --branch main --limit 3 and gh run watch RUN_ID --exit-status.
  Verify both series remain off in the deployed revision. Revert through a PR if needed before activation.
