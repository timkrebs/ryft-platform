## Privacy 2026-12-17 beta draft (2026-12-09, D421–D424, web D29, migration 0106)

- **PR.** #345 (branch `legal/privacy-beta`).
- **Done.** The EN and DE beta drafts have their own permalinks and draft banners; the published English alias and
  the configured consent version stay 2026-12-08, and the draft's naming entries take effect only after
  publication and a current grant (D421). Review round 1 binds Nutrition pilot processing to the current naming
  grant, the daily brief to current health-data consent, and guardrail delivery to the admitting grant per attempt
  (D422). Round 2 locks pilot writes against withdrawal, holds the guardrail grant through each APNs request write
  and makes the API and scoring worker use the configured serving policy for draft-only processing (D423).
  §7 names the beta's analytics events with the app's final values (app #218); §4a describes M12's weekly
  correction counts as merged (#344, D405). Synced with main after #344, #346–#349: decisions renumbered from
  D418–D420, the push kill switch (D416) merged into the guardrail send path, and #350's binding hold (D429)
  ordered after the guardrail's grant lock, as deletion and merge order them (D424).
- **Review fixes.** Each guarded attempt now takes one transaction inside the binding slot and reads the live
  push flag there. The EN and DE drafts disclose the account identifier in all pushes, the cleanup cutoff for
  correction contributions and the daily and monthly limits behind the photo-limit analytics outcome.
- **Open.** Before publication: match the GPS, Bluetooth, C2, Garmin and M12 disclosures to the beta build, review
  the [legal checklist](../../web/docs/LEGAL_CHECKLIST.md), and add 2026-12-17 to the app's naming lists. The
  publish steps are in D421. The PostgreSQL regression and smoke checks are pending CI. The Apple disclosure
  for the published 2026-12-08 notice is drafted for the owner.
- **Deploy.** The merge rolls the services with migration 0106 (deploy.yml's migrate job, then api, ingest,
  scoring, notify) and ships the site with the draft permalinks; nothing comes into force. The publish PR that
  moves `PRIVACY_POLICY_VERSION` to 2026-12-17 needs, before its merge, `scripts/sql/consent_smoke_account.sql`
  with 2026-12-17 (OPERATIONS); `scripts/premerge-check.sh` checks it.
