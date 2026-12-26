## The Garmin connection's own policy list (2026-12-22, RFT-238, D455, D458)

- **PR.** `legal/privacy-garmin` into `legal/privacy-import-hydration` (#430), which holds the text.
- **Done.** The code names the Garmin connection only for 2026-12-23 (`garminConnectionPolicyVersions`); every
  connection gate is provider-aware (Go and SQL), with tests for 2026-12-23 admitted and 2026-12-08, 2026-12-17 and
  2026-12-22 refused. The ingest receiver (#464) gates its Garmin routes by that list; the sleep and HRV floors are
  2026-12-23. The text 2026-12-23 (import, drinks and Garmin, D458) is #430's; the wording review of the Garmin
  sentences is in `docs/work/2026-12-22-privacy-garmin/`.
- **Open.** The other naming lists gain 2026-12-23 with its publication (#431). The export of Garmin records, the
  consent before connecting and Garmin HRV scoring (RFT-110) are steps before publication.
- **Deploy.** The merge rolls api and ingest with no change at runtime: 2026-12-17 is on no connection list, and
  Garmin stays unserved. No commands for the owner.
