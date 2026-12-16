## Privacy 2026-12-17, the beta-scope text, in force (2026-12-16, D440)

- **PR.** Branch `legal/privacy-1217-in-force`.
- **Done.** English 2026-12-17 published (effective 2026-12-17) and the `/privacy` alias; German stays a
  draft. `PRIVACY_POLICY_VERSION=2026-12-17` in `config.env` and compose. A test pins each naming list
  against the version in force. The smoke checks the refusal for training import and direct connections,
  which the text doesn't name. Runbook: OPERATIONS → **Going live with privacy 2026-12-17, the beta-scope text (D440)**.
- **Open.** The site copy (homepage FAQ, principles, privacy summary, support steps, EN and DE) still words
  §8/§9 as 2026-12-08 does; 13 copy-agreement tests in `web/tests/privacy-copy.test.ts` hold the PR until
  the owner decides on that copy. The Postgres tests and `make smoke` run only in CI (no container runtime).
- **Deploy.** Merge #364, then #365, each deploy finished; pause grants; smoke consent 2026-12-17; merge this
  PR after 01:00 Berlin time on 17 December; check site, api and ingest; reopen; consent; `make smoke-prod`;
  rescore; `beta_flags.py --policy-in-force 2026-12-17`.
