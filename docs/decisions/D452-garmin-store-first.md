## D452 — Commit Garmin deliveries before acknowledging them (2026-12-22)

The policy in force names sleep and nightly HRV. Both routes require at least 2026-12-08.
The later of the kind's minimum and the configured consent cutoff applies at receipt and again
under the consumer's lock. Daily summaries and activities have no minimum version, so they have
no route. Keep their synthetic mappings for a later PR that names them in a new privacy version.
Count items from other arrays or kinds as `bad_item` and discard them. Drop an inbox revision
for a disabled kind as `no_consent` before parsing it. Deregistration and permissions maintain a
live link even after consent or sharing ends.

Ingest splits only the envelope and item headers before answering. Under the account apply locks it
resolves active links again, checks each data item's permissions and current consent, and commits
inbox revisions with their outbox events (D101). One admitted item, including a duplicate or stale
revision, earns 200 unless any item hits the pending cap or collides with another owner. In those
cases and on storage failure return 503 so the whole delivery can retry safely. Busy instances
return 429. Both responses include Retry-After. The receiver has a 20-second budget and never
flushes inline. Another ingest flush can publish first, otherwise the final outbox sweep of
ingest's 15-minute tick publishes on the next successful pass.

The record key scopes each summary id to the first 16 hex digits of the provider account's SHA-256
and to its kind. Hash the summary id too if the key exceeds the inbox limit. A lower change time
cannot replace a newer revision. With no change time the version is zero and unversioned changes
follow arrival order. Only stored revisions emit events. Permissions and deregistration use one key
per notice kind and provider account. A deregistration stores only `{}` as payload. Applying it
deletes the notice along with the rest of the link's inbox so a new owner can reuse the key.

Until RFT-110 the consumer parses and screens each Garmin data row separately and checks the link,
revision, original and current grants and permissions again under lock. A successful check advances
`last_data_at` and holds the payload outside scoring, republication, expiry and failure notices.
Migration 0120 limits the held state to data. Withdrawal deletes the account's holds in the same
transaction. An applied permission notice deletes only holds the new list no longer covers.
Disconnect and account deletion erase them too. A switch cannot replay held data.

Held payloads are unprocessed for scoring and absent from the account export. Purge them 14 days
from receipt. Before activation the owner checks the privacy text against this retention and the
Article 15 access process for held records.
