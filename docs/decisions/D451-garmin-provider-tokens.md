## D451 — Garmin grants and permission changes (2026-12-22)

Garmin uses the existing direct provider interface. The api builds the PKCE authorization URL and exchanges
the code, then reads the provider account and its permissions. The five public endpoint URLs come from
the environment. The activation PR must pin both the client id and the client secret to numbered
Secret Manager versions (D456) and set a cap from 1 to 1,000. Until then the provider list stays empty
and the cap stays zero. Ingest has no OAuth credentials. The generic push hook returns 404 for this
provider. Dedicated routes come separately.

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

An inline deregistration claims its queue row like the tick. After a 401 the api attempts to persist the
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

The owner will confirm the response and notice fields, permission mapping, token lifetime field, scope,
client authentication and already-removed response against recorded shapes (D454). The provisional wire
names live in `internal/connect/garmin/provisional.go`.
