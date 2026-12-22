## D451 — Garmin grants and permission changes (2026-12-22)

Garmin uses the existing direct provider interface. The api builds the PKCE authorization URL and exchanges
the code, then reads the provider account and its permissions. The client id and five endpoint URLs come
from the environment. The activation PR must pin the client secret to a numbered Secret Manager version
and set a cap from 1 to 1,000. Until then the provider list stays empty and the cap stays zero. Ingest has
no OAuth credentials. The generic push hook returns 404 for this provider. Dedicated routes come separately.

The api replaces both sealed tokens on every successful refresh. It schedules the next rotation seven days
from now or thirty days before refresh expiry, whichever comes first, with a minimum delay of one hour.
Assume a 90-day refresh lifetime when none is given. Only deregistration needs the access token after
exchange. Refreshing daily would add unnecessary opportunities to lose the rotated token in a crash.
A permanent grant refusal uses the existing `needs_reauth` status and `refresh_failed` reason.
Successes and failures compare the claimed token so late replies cannot change a replacement grant.
An inline deregistration claims its queue row like the tick. After a 401 it persists the rotated pair
before retrying DELETE so a temporary failure leaves usable credentials for the next attempt.

Permission notices share one inbox record per provider account. A change time orders them when present.
Without one the version is zero and two unversioned notices can only follow arrival order. Ingest stores
the sorted, distinct list with the status change. Losing a required permission sets `needs_reauth` with
reason `permissions`. Restoring it cannot clear a failed refresh. Under the same lock as the write, ingest
checks each data kind against the current list and discards an unshared payload with `not_shared` (0119).

The owner will confirm the response and notice fields, permission mapping, token lifetime field, scope,
client authentication and already-removed response against recorded shapes (D454). The provisional wire
names live in `internal/connect/garmin/provisional.go`.
