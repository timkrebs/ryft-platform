## D452 — Commit Garmin deliveries before acknowledging them (2026-12-22)

Ingest splits only the envelope and item headers before answering. Under the account apply locks it
resolves active links again, checks each data item's permissions and current consent, and commits
inbox revisions with their outbox events (D101). One admitted item, including a duplicate or stale
revision, earns 200. Busy instances and failed transactions return 503 with Retry-After. The receiver
never flushes inline. Another ingest flush can publish first, otherwise the final outbox sweep of
ingest's 15-minute tick publishes on the next successful pass. Allow up to one tick in normal operation.

The record key scopes each summary id to the first 16 hex digits of the provider account's SHA-256
and to its kind. Hash the summary id too if the key exceeds the inbox limit. A lower change time
cannot replace a newer revision. With no change time the version is zero and unversioned changes
follow arrival order. Only stored revisions emit events. Permissions and deregistration use one key
per notice kind and provider account. They maintain an active link even after health consent or
sharing ends. A link change deletes its inbox, so an old event cannot reach the new owner.

Until RFT-110 the consumer parses and screens each Garmin data row separately and checks the link,
revision, original and current grants and permissions again under lock. A successful check leaves the
payload held, outside scoring, republication, expiry and failure notices. Migration 0120 allows this
state. Purge it 14 days from receipt, or immediately with the connection or account. A switch cannot
replay held data. Enable only the six named deliveries. Other types have no route and items of other
types in a delivery count as bad items and are discarded.
