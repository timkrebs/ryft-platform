## Privacy 2026-12-08 names the account ID in push payloads (2026-12-09)

- **PR.** Branch `legal/notice-push-account`.
- **Done.** Editorial correction of the notice in force, approved by the owner on 2026-12-09: §6's Apple bullet (EN, and the German draft) says that every notification, silent ones included, carries the RYFT account identifier to Apple (#350, D429). Recorded in `web/docs/LEGAL_CHECKLIST.md` ("Corrected 2026-12-09"). No new version, no new consent.
- **Open.** Nothing.
- **Deploy.** Nothing to deploy: the merge ships it. `deploy.yml`'s site job publishes the page; the services roll with `PRIVACY_POLICY_VERSION` 2026-12-08 unchanged.
