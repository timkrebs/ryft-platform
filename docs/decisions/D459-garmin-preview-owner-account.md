## D459 — A Garmin preview for the owner's own account until privacy 2026-12-23 (2026-12-22)

**Whose decision.** The owner, account holder and managing director, on 22 December 2026 (chat):
"Garmin Ausnahme für mein Konto da ich es testen muss ob alles funktioniert bevor wir die ersten Nutzer
onboarden." He asks for his own account to connect to Garmin and to receive his own sleep and HRV before
privacy 2026-12-23 is in force, to test the connection end to end. Nobody else.

**What it is.** An exception to D257's rule that a connection needs a policy in force that names it
(D457 found that 2026-12-17 names none). One function decides whether an account's connection may run now,
`model.ConnectGate` (`Versions`, `PreviewOn`, `Open`), and every gate calls it: api's `served()`, its
refresh step and refresh check, ingest's hook, receiver routes and consumer, and the store's consent
checks in SQL (`StoreInbox`, `lockInbox`, `ClaimRefreshes`, `RefreshConsentCurrent`). Under the preview the
account's health-data consent must be to the policy in force; consent to an older version does not count.

**Its bounds, each enforced in code:**
- only while the policy in force names no direct connection. Once one does, `Versions` ignores the preview,
  and every gate reads the grant as before D459;
- only for the account that is the **only** entry on the `connect.garmin` allow-list, with the flag enabled
  and its rollout at 0 %. The check runs in SQL inside the writing transaction. ingest reads that one flag
  row (migration 0121: a column grant and an RLS policy on `key = 'connect.garmin'`). The owner sets it with
  `scripts/garmin_flag.py`; it is audited like any admin flag write. No account id is in git or in
  `config.env`, and the preview logs none of its own. A request's lines keep the request's `user_id`
  attribute, as on every authenticated route. No Garmin id is logged and no id is a metric label.
  `connect.garmin` is allow-list-only: the admin route refuses a rollout;
- only while `CONNECT_GARMIN_PREVIEW=on` (api and ingest, from `config.env`) **and**
  `CONNECT_GARMIN_USER_CAP=1`. api refuses to start with the switch on and another cap.
  `scripts/check_cloudrun.py` refuses the switch with a cap above 1, and refuses it once
  `PRIVACY_POLICY_VERSION` is on a naming list. So the PR that publishes 2026-12-23 must set it to `off`;
- only sleep, HRV and the two link notices (`deregistrations`, `permissions`). Dailies and activities never
  run under the preview;
- the account's health-data consent in force, to the current version, at the moment of every write. A
  withdrawal stops the deliveries and erases as for any connection. Scoring still reads no Garmin record
  (D452, RFT-110).

**How it ends.** Privacy 2026-12-23 comes into force by 2 January 2027 (D458). On that day the preview has
no effect: his connection stays `connected` and its tokens stay, but his deliveries are dropped as
`no_consent` and his refreshes wait. That lasts until he consents to 2026-12-23 in the app, which asks at
its next start. Nothing is deleted; what Garmin delivers in between is lost (no history at our tier). The
publication PR sets `CONNECT_GARMIN_PREVIEW=off`; a later cleanup may remove the switch and migration 0121's
grant with it.
