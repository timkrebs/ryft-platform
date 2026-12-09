## D423 — Recheck pilot writes at commit and named uses at serving time (2026-12-08)

Written as D420 before the merge of main; the head architect assigned D423 (2026-12-09).

- N2R profile, coaching goal and coaching feedback writes take the same consent lock as glucose
  upload before reading or changing pilot state. A withdrawal or replacement that wins the lock
  produces the existing `403 consent_required`. Erasure and account-data access retain their
  existing routes.
- Guardrail dispatch prepares the APNs provider token and connection before taking the consent
  lock. Each attempt checks its admitting grant and quiet hours under that lock and releases it
  when the request write ends. A failed or interrupted write closes its isolated connection
  before releasing the lock. The initial send and the expired-token resend use the same path.
  Trade-off: a guarded attempt opens its own HTTP/2 connection and closes it after the answer,
  instead of reusing the shared pool. Guardrail alerts are rare (one per period), so the extra
  TLS handshakes are acceptable; other pushes keep the pooled connection.
- With main's server push kill switch (D416, #346): `sendAll` checks the push flag and the binding first, then
  the transport's write gate checks the grant and quiet hours. A disabled flag counts as gated, as on main; a
  withdrawn grant returns the consent refusal and leaves the claim to the withdrawal.
- Current health-data consent enables diary quality scoring from meal data and saved goals.
  The pilot gate controls CGM, N2R and timing inputs. With the pilot closed, brief and day
  recommendations recompute N2R-derived check-in recovery from the report and its sleep and
  check-in history. Migration 0106 (from the head architect; #344 holds 0105, #346 0107 and #347 0108)
  grants the notification producer the additional read columns. Retained check-ins keep their stored values
  for owner access.
- The API and workers require a serving policy that names sex in Strain, sex in coaching,
  athlete status, the coach decision log and the Nutrition pilot, alongside the naming grant.
  The scoring worker and offline rescore use the same policy configuration. General scoring
  retains its existing consent rule. The configured and published policy remains 2026-12-08.
- Two tests follow the new order rather than lose their point. A withdrawal can no longer commit while
  a stale goal-profile PUT waits for its row (the PUT holds the grant lock), so the PUT case asserts
  that the withdrawal waits for it, and that a withdrawal committed after admission refuses the PUT
  with no current profile and no ETag (the DELETE case is unchanged). The coaching briefing test
  serves and grants 2026-12-17, which names sex as a coaching input, so it expects the profile's sex.
- web: the two e2e specs that predated web D29 now follow it: `/privacy` shows the newest published
  version (each draft permalink still shows the banner), and the German draft's language switch
  goes to `/privacy`.
