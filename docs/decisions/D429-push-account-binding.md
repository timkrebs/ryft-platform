## D429 — Every push payload names its account (2026-12-08)

- **Context.** The review of app #218 found that after an account switch on one phone, a notification
  for the previous account could open under the new account.
- **Rule.** The sole APNs send path, `sendAll`, adds the recipient's lowercase user UUID as `ryft.account`
  on every alert and silent push. The recipient wins over any existing `account` field. If stamping
  fails, that device gets no push. The APNs client resends the same stamped bytes.
- **Why the user id.** It is a random UUID the app already gets in `GET /v1/me`. Apple relays the
  payload to the device over TLS and keeps it only until delivery or its expiry (6 h for `SYNC_STALE`
  and the silent refresh). It keeps nothing for a deliver-now-or-never alert (D327). Apple already holds
  the device token. A stored push that reaches a phone after another account signed in is the case
  `ryft.account` exists for. The UUID adds a
  pseudonymous account key with no health value, name or email. An opaque account key would need a
  migration to store it or a new secret for a keyed hash, plus an app fetch, without improving this
  check against Apple, which already sees the token. Never put a name or email in the payload.
  Keep the stamped id out of logs.
  [APNs requests](https://developer.apple.com/documentation/usernotifications/sending-notification-requests-to-apns),
  [Apple Platform Security](https://support.apple.com/en-ca/guide/security/sec70e68c949/web).
- **Account switches.** D327's binding check before every send and resend remains the server-side guard.
  The app uses `ryft.account` to guard notifications delivered before a switch.
