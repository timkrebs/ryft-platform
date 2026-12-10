## Privacy 2026-12-17 early publication (2026-12-10, D432)

- **PR.** Pending on branch `legal/privacy-1217-publish`.
- **Done.** Prepared the English D421 notice for publication with effect from 10 December. Both editions
  describe staged TestFlight access. The English alias, version list, service configuration and connection
  consent cutoff move to 2026-12-17 together. The German permalink remains a draft and its alias redirects.
- **Open.** Owner to grant the smoke account consent and merge. If the merge day changes, first update
  the effective date and its test expectations to that day. CI must still verify the Go, web and smoke suites.
  Counsel’s binding-language review (RFT-156) remains open.
- **Deploy.** Immediately before the merge, run `scripts/sql/consent_smoke_account.sql` in the Supabase
  SQL editor with `<PRIVACY_POLICY_VERSION>` set to `2026-12-17`. Confirm one current grant and merge
  with nothing in between. `deploy.yml` ships the site and rolls api and ingest. Each tester consents
  in the app. Check the serving versions and beta logs under **A new policy text** in OPERATIONS and
  run `make smoke-prod`. After the consents, rescore every account (**Rescoring → Every account on GCP**)
  so a consenting account's stored Strain follows its profile sex (OPERATIONS → **Going live with privacy
  2026-12-17**).
