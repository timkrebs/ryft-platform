## D450 — One optional launch notification, separate from the beta (2026-12-21)

A visitor can request one launch email in English or German without an account. A native POST
from the two beta pages goes to the API outside the app's v1 contract (web D45). This keeps the
static export script-free and leaves the app, its privacy policy version and beta scope unchanged.
The form and notice are review drafts. Keep both switches off until owner approval, mailbox
provisioning and verification of the private storage and cleanup path.

The API must reject submissions from other origins, limit abuse and give the same response for
new and duplicate requests, even if submission of a confirmation email fails. The generic response
does not establish delivery. Operators get a warning without the recipient or provider response.
A GET from a mail scanner cannot confirm or withdraw. Purpose-bound
links carry the secret in the fragment, followed by an explicit POST. Store only digests of the
secrets. Keep subscriptions separate from account and health records. Expire unconfirmed requests
after 24 hours. Remove addresses on withdrawal or after launch handoff. No new mail is eligible
from 2027-01-19 00:00 UTC. The periodic purge removes expired rows and abandoned claims.
Withdrawal and purge remain available even when both delivery and collection are off.
The local retention limits do not control the provider's 90-day message trace.

Opening TestFlight replaces the form on the next site build even if the waitlist switch was left
on. This does not trigger a send. Launch delivery requires its own explicit operator action, a
validated public link and confirmed subscriptions. Prefer a missed notification to a duplicate
when the provider's acceptance is uncertain. See [operations](../WAITLIST.md),
[mail provisioning](../WAITLIST-MAIL.md) and [deployment preflight](../WAITLIST-DEPLOY.md).
