## Privacy draft 2026-12-23, the Garmin connection (2026-12-22, RFT-238)

- **PR.** `legal/privacy-garmin` into `main`.
- **Done.** Privacy 2026-12-23 drafted in English and German (`status: draft`) on top of 2026-12-17: §4 direct
  connection to Garmin ported from 2026-11-26 / 2026-12-08 (Suunto out, still "not yet available"), the five
  points of the Garmin program (use, recipients, no sale, AI, rights). The code names the Garmin connection only
  for 2026-12-23 (`garminConnectionPolicyVersions`); every connection gate is provider-aware (Go and SQL), with
  tests for 2026-12-23 admitted and 2026-12-17 refused. 2026-12-23 joins profile body, athlete status, RYFT Age and
  sex in Strain. The wording review is in `docs/work/2026-12-22-privacy-garmin/`.
- **Open.** The owner approves each new sentence. Before publication: take in 2026-12-22's additions once that
  chain (#430, #431, #432, #435, #437) is on `main`, and add 2026-12-23 to the lists it extends. Publication is
  its own PR (status, effective, `PRIVACY_POLICY_VERSION`, privacy-versions.json, the site copy tests).
- **Deploy.** None for this PR: 2026-12-17 stays in force and the new page is served only at its draft permalink.
  The publication PR's `premerge` block carries `smoke-consent 2026-12-23`.
