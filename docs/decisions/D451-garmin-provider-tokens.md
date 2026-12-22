## D451 — Garmin grants and permission changes (2026-12-22)

Amended 2026-12-22 (owner's facts)

Garmin uses the existing direct provider interface. The api builds the PKCE authorization URL and exchanges
the code, then reads the provider account and its permissions. At activation the api pins the
client id, client secret and five confidential endpoints to numbered Secret Manager versions (D456)
and sets a cap from 1 to 1,000. Until then the provider list stays empty and the cap stays zero.
Ingest has no OAuth credentials. The generic hook returns 404. Dedicated routes follow D452–D454.

Authorization sends only `response_type=code`, `client_id`, `code_challenge`, `code_challenge_method=S256`,
`redirect_uri` and `state`. There is no scope parameter. The token request uses a form body, including
`redirect_uri` on exchange. The api defaults to HTTP Basic with the raw id and secret. An absent,
empty or `basic` value of `CONNECT_GARMIN_TOKEN_AUTH` selects Basic. Only `form` moves the credentials
into the body and omits Basic. Refuse other settings at startup. Confirm the mode on first connect.

The identity response contains a string `userId`. The permissions response contains a string list
`permissions`. A usable grant needs `HEALTH_EXPORT` (sleep and HRV); `ACTIVITY_EXPORT` is checked per kind,
so a user who shares health data only stays connected. Other names are accepted
and grant no additional access. Token lifetimes `expires_in` and `refresh_token_expires_in` are seconds.
The api ignores the returned `scope` and `jti`.

The api replaces both sealed tokens on every successful refresh. It schedules the next rotation seven days
from now or thirty days before refresh expiry, whichever comes first, with a minimum delay of one hour.
Assume a 90-day refresh lifetime when none is given. Only deregistration needs the access token after
exchange. Refreshing daily would add unnecessary opportunities to lose the rotated token in a crash.
If identity or permission lookup fails after exchange, the adapter makes one bounded attempt to end the
grant with the issued access token before returning the original error.

Consent gates the refresh claim and the check immediately before the provider call. If consent changes
during the call, the api still saves the rotated credentials because the provider has spent the old pair.
Health writes still require consent under the apply lock. Successes and failures compare the claimed
`refresh_enc` so late replies cannot change a replacement grant. A permanent refusal during scheduled
refresh sets `needs_reauth` with reason `refresh_failed`.

An inline deregistration claims its queue row like the tick. DELETE uses the bearer token. A 2xx
ends the registration and 403 confirms it already ended (`ErrGone`). Other failures, including
404 and 410, go to retry. On 401 (`ErrInvalidGrant`) refresh once. The api attempts to persist the
rotated pair and retries DELETE with the new access token even if sealing or saving failed. If saving the pair
and deleting the registration both fail, the api tries once more to save the pair under the same
comparison before backing off. Only a successful DELETE or confirmation that the registration is gone
counts as ended. A credential refusal during
deregistration counts as `invalid_grant`, reports `deregistered: false` and stays on the normal retry
schedule until the 30-day limit.

Permission notices share one inbox record per provider account. Disconnect clears that inbox, so confirm
sets `connections.permissions_at` to the exchange time (`connection_pending.created_at`). Ingest drops a
dated notice as `stale` unless its change time is strictly newer, then records that time with the list.
A version of zero means no change time. Those notices follow arrival order, even after a dated notice.
Ingest uses receipt time without moving the timestamp backwards and stores the sorted, distinct list
with the status change. Losing a required permission sets `needs_reauth` with
reason `permissions`. Restoring it cannot clear a failed refresh. Under the same lock as the write, ingest
checks each data kind against the current list and discards an unshared payload with `not_shared` (0119).

Garmin also sends a deregistration after our DELETE. A valid notice without a live grant
(`unknown_user`, `no_consent` or `not_shared`) counts under that outcome and receives 200 without
a write or event. This avoids seven days of retries. Other refusal and retry rules still apply.
