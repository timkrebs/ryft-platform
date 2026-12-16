## Privacy 2026-12-17, the beta-scope text, in force (2026-12-16, D440)

- **PR.** Branch `legal/privacy-1217-in-force`.
- **Done.** English 2026-12-17 published (effective 2026-12-16, the owner's choice; the version ID stays 2026-12-17) and the `/privacy` alias; German stays a
  draft. `PRIVACY_POLICY_VERSION=2026-12-17` in `config.env` and compose. A test pins each naming list
  against the version in force. The smoke checks the refusal for training import and direct connections,
  which the text doesn't name. Runbook: OPERATIONS → **Going live with privacy 2026-12-17, the beta-scope text (D440)**.
- **Copy.** The owner chose option A (2026-12-16): the homepage withdrawal answer follows text A §8 (two
  sentences, `docs/work/2026-12-16-privacy-1217-in-force/copy-for-approval.md`); the copy-agreement tests
  check text A's §8/§9 sentences. No other copy changed.
- **Open.** The Postgres tests and `make smoke` run only in CI (no container runtime); local `web-e2e` lacks
  WebKit, so CI's run is the proof for those four specs.
- **Deploy.** #364 and #365 are merged and deployed; pause grants; smoke consent 2026-12-17; merge this
  PR (any time from 16 December); check site, api and ingest; reopen; consent; `make smoke-prod`;
  rescore; `beta_flags.py --policy-in-force 2026-12-17`.
